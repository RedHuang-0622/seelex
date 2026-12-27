package hubapp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/RedHuang-0622/seelex/contract/dto"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
	storedot "github.com/RedHuang-0622/seelex/store/dot"
	"github.com/RedHuang-0622/seelex/store/pointer"
)

type fakeMemoryBackend struct {
	mu           sync.Mutex
	enqueueCalls int
	lastEnqueue  contracthub.MemoryEnqueueRequest
	statusCalls  int
	rollbackCall int
	pauseCalls   int
	resumeCalls  int

	enqueueErr  error
	statusErr   error
	panicOnCall bool
}

func (f *fakeMemoryBackend) Enqueue(_ context.Context, req contracthub.MemoryEnqueueRequest) (contracthub.MemoryEnqueueResponse, error) {
	if f.panicOnCall {
		panic("simulated memoryd crash panic")
	}
	f.mu.Lock()
	f.enqueueCalls++
	f.lastEnqueue = req
	err := f.enqueueErr
	f.mu.Unlock()
	if err != nil {
		return contracthub.MemoryEnqueueResponse{}, err
	}
	queueKey := req.Scope + ":" + req.ProjectID
	if req.Scope == "dot" {
		queueKey = "dot:" + req.DotID
	}
	return contracthub.MemoryEnqueueResponse{
		Accepted:   true,
		QueueKey:   queueKey,
		QueueDepth: 1,
	}, nil
}

func (f *fakeMemoryBackend) Status(_ context.Context, _ contracthub.MemoryStatusRequest) (contracthub.MemoryStatusResponse, error) {
	if f.panicOnCall {
		panic("simulated memoryd status panic")
	}
	f.mu.Lock()
	f.statusCalls++
	err := f.statusErr
	f.mu.Unlock()
	if err != nil {
		return contracthub.MemoryStatusResponse{}, err
	}
	return contracthub.MemoryStatusResponse{
		Status: dto.MemoryConsolidationStatus{
			Running:            true,
			MaxConcurrentSlots: 2,
		},
	}, nil
}

func (f *fakeMemoryBackend) Rollback(_ context.Context, req contracthub.MemoryRollbackRequest) (contracthub.MemoryRollbackResponse, error) {
	f.mu.Lock()
	f.rollbackCall++
	f.mu.Unlock()
	return contracthub.MemoryRollbackResponse{
		ConsolidationID: req.ConsolidationID,
		Scope:           req.Scope,
		Restored:        1,
	}, nil
}

func (f *fakeMemoryBackend) Pause(_ context.Context, req contracthub.MemoryPauseRequest) (contracthub.MemoryPauseResponse, error) {
	f.mu.Lock()
	f.pauseCalls++
	f.mu.Unlock()
	return contracthub.MemoryPauseResponse{
		ScopeKey: req.Scope + ":" + req.DotID + req.ProjectID,
		Paused:   true,
	}, nil
}

func (f *fakeMemoryBackend) Resume(_ context.Context, req contracthub.MemoryPauseRequest) (contracthub.MemoryPauseResponse, error) {
	f.mu.Lock()
	f.resumeCalls++
	f.mu.Unlock()
	return contracthub.MemoryPauseResponse{
		ScopeKey: req.Scope + ":" + req.DotID + req.ProjectID,
		Paused:   false,
	}, nil
}

func TestHubMemoryJurisdictionRejectsUnauthorizedBeforeMemoryd(t *testing.T) {
	dataRoot := t.TempDir()
	pointers := storedot.NewPointerStore()
	if _, _, err := pointers.Register(dataRoot, "worker-1", "proj-alpha", "dot-owner"); err != nil {
		t.Fatalf("Register pointer: %v", err)
	}
	if _, err := pointers.Share(dataRoot, "dot-owner", "worker-1", "dot-guest", []string{pointer.GrantContinue}); err != nil {
		t.Fatalf("Share pointer: %v", err)
	}

	backend := &fakeMemoryBackend{}
	router := NewHubMemoryRouter(HubMemoryRouterOptions{
		DataRoot: dataRoot,
		Backend:  backend,
	})

	// 1. Unauthorized Dot MUST be rejected with not_in_jurisdiction BEFORE reaching memoryd.
	unauthReq := contracthub.MemoryEnqueueRequest{
		Scope:      "dot",
		DotID:      "dot-intruder",
		SourceKind: dto.MemorySourceManagedWorker,
		WorkerDeliveries: []contracthub.MemoryWorkerDelivery{
			{ProjectID: "proj-alpha", SessionID: "worker-1", Summary: "done"},
		},
	}
	raw, _ := json.Marshal(unauthReq)
	_, protoErr := router.Dispatch(context.Background(), contracthub.MethodMemoryEnqueue, raw)
	if protoErr == nil {
		t.Fatalf("expected unauthorized dot enqueue to fail")
	}
	if protoErr.Code != pointer.RefusalNotInJurisdiction {
		t.Fatalf("got error code %q, want %q", protoErr.Code, pointer.RefusalNotInJurisdiction)
	}
	if backend.enqueueCalls != 0 {
		t.Fatalf("memoryd must NOT be called on unauthorized request; got %d calls", backend.enqueueCalls)
	}

	// 2. Project mismatch on delivery MUST be rejected with not_in_jurisdiction.
	mismatchReq := contracthub.MemoryEnqueueRequest{
		Scope:      "dot",
		DotID:      "dot-owner",
		SourceKind: dto.MemorySourceManagedWorker,
		WorkerDeliveries: []contracthub.MemoryWorkerDelivery{
			{ProjectID: "proj-other", SessionID: "worker-1", Summary: "wrong project"},
		},
	}
	rawMismatch, _ := json.Marshal(mismatchReq)
	_, protoErr = router.Dispatch(context.Background(), contracthub.MethodMemoryEnqueue, rawMismatch)
	if protoErr == nil || protoErr.Code != pointer.RefusalNotInJurisdiction {
		t.Fatalf("expected project mismatch to fail with not_in_jurisdiction, got %+v", protoErr)
	}
	if backend.enqueueCalls != 0 {
		t.Fatalf("memoryd must NOT be called on project mismatch; got %d calls", backend.enqueueCalls)
	}

	// 3. Redline 1: dot_chat / managed_worker MUST NOT flow into project or global scope.
	reverseLeakReq := contracthub.MemoryEnqueueRequest{
		Scope:      "global",
		SourceKind: dto.MemorySourceDotChat,
		SessionID:  "dot-chat-1",
	}
	rawLeak, _ := json.Marshal(reverseLeakReq)
	_, protoErr = router.Dispatch(context.Background(), contracthub.MethodMemoryEnqueue, rawLeak)
	if protoErr == nil || protoErr.Code != pointer.RefusalNotInJurisdiction {
		t.Fatalf("expected reverse leakage to be rejected with not_in_jurisdiction, got %+v", protoErr)
	}
	if backend.enqueueCalls != 0 {
		t.Fatalf("memoryd must NOT be called on reverse leakage; got %d calls", backend.enqueueCalls)
	}

	// 4. Owner Dot succeeds and reaches memoryd.
	ownerReq := contracthub.MemoryEnqueueRequest{
		Scope:      "dot",
		DotID:      "dot-owner",
		SourceKind: dto.MemorySourceManagedWorker,
		WorkerDeliveries: []contracthub.MemoryWorkerDelivery{
			{ProjectID: "proj-alpha", SessionID: "worker-1", LineFrom: 1, LineTo: 20, Summary: "l1 delta"},
		},
	}
	rawOwner, _ := json.Marshal(ownerReq)
	res, protoErr := router.Dispatch(context.Background(), contracthub.MethodMemoryEnqueue, rawOwner)
	if protoErr != nil {
		t.Fatalf("expected owner enqueue to succeed, got %+v", protoErr)
	}
	enqResp := res.(contracthub.MemoryEnqueueResponse)
	if !enqResp.Accepted || enqResp.QueueKey != "dot:dot-owner" {
		t.Fatalf("unexpected enqueue response: %+v", enqResp)
	}

	// 5. Granted Guest Dot succeeds (Redline 3: each Dot gets its own dot:<id> queue).
	guestReq := ownerReq
	guestReq.DotID = "dot-guest"
	rawGuest, _ := json.Marshal(guestReq)
	res, protoErr = router.Dispatch(context.Background(), contracthub.MethodMemoryEnqueue, rawGuest)
	if protoErr != nil {
		t.Fatalf("expected granted guest enqueue to succeed, got %+v", protoErr)
	}
	if resp := res.(contracthub.MemoryEnqueueResponse); !resp.Accepted || resp.QueueKey != "dot:dot-guest" {
		t.Fatalf("unexpected guest enqueue response: %+v", resp)
	}
	if backend.enqueueCalls != 2 {
		t.Fatalf("expected 2 authorized backend calls, got %d", backend.enqueueCalls)
	}

	// 6. After Revoke, guest Dot MUST be rejected before reaching memoryd.
	if _, err := pointers.Revoke(dataRoot, "dot-owner", "worker-1", "dot-guest"); err != nil {
		t.Fatalf("Revoke pointer: %v", err)
	}
	_, protoErr = router.Dispatch(context.Background(), contracthub.MethodMemoryEnqueue, rawGuest)
	if protoErr == nil || protoErr.Code != pointer.RefusalNotInJurisdiction {
		t.Fatalf("expected revoked guest to be rejected with not_in_jurisdiction, got %+v", protoErr)
	}
	if backend.enqueueCalls != 2 {
		t.Fatalf("revoked guest must not reach memoryd; calls=%d", backend.enqueueCalls)
	}
}

func TestAuthorizedDotsForWorkerMultiDotAndFallbacks(t *testing.T) {
	dataRoot := t.TempDir()
	pointers := storedot.NewPointerStore()
	dots := storedot.New()

	// Case 1: Pointer owner + two shared guests.
	if _, _, err := pointers.Register(dataRoot, "worker-shared", "proj-1", "dot-b"); err != nil {
		t.Fatalf("Register: %v", err)
	}
	if _, err := pointers.Share(dataRoot, "dot-b", "worker-shared", "dot-a", []string{pointer.GrantContinue}); err != nil {
		t.Fatalf("Share dot-a: %v", err)
	}
	if _, err := pointers.Share(dataRoot, "dot-b", "worker-shared", "dot-c", []string{pointer.GrantEnd}); err != nil {
		t.Fatalf("Share dot-c: %v", err)
	}

	got := AuthorizedDotsForWorker(dataRoot, "worker-shared")
	want := []string{"dot-a", "dot-b", "dot-c"}
	if len(got) != len(want) || got[0] != want[0] || got[1] != want[1] || got[2] != want[2] {
		t.Fatalf("AuthorizedDotsForWorker = %v, want %v", got, want)
	}

	// Revoke dot-c -> only dot-a, dot-b remain.
	if _, err := pointers.Revoke(dataRoot, "dot-b", "worker-shared", "dot-c"); err != nil {
		t.Fatalf("Revoke: %v", err)
	}
	got = AuthorizedDotsForWorker(dataRoot, "worker-shared")
	if len(got) != 2 || got[0] != "dot-a" || got[1] != "dot-b" {
		t.Fatalf("after revoke = %v, want [dot-a dot-b]", got)
	}

	// MarkSessionGone -> zero authorized dots.
	if _, _, err := pointers.MarkSessionGone(dataRoot, "worker-shared"); err != nil {
		t.Fatalf("MarkSessionGone: %v", err)
	}
	if got := AuthorizedDotsForWorker(dataRoot, "worker-shared"); len(got) != 0 {
		t.Fatalf("session_gone should have 0 authorized dots, got %v", got)
	}

	// Case 2: Fallback to Dispatch ledger when no pointer record exists.
	if err := dots.AppendDispatch(dataRoot, storedot.TaskDispatch{
		DispatchID: storedot.NewDispatchID(),
		OwnerDotID: "dot-dispatch-owner",
		Key:        storedot.DispatchKey{SessionID: "chat-k", MessageID: "m1"},
		Workers: []storedot.WorkerAssignment{
			{WorkerSessionID: "worker-disp", TargetWorkspaceID: "proj-2", Status: storedot.WorkerRunning},
		},
	}); err != nil {
		t.Fatalf("AppendDispatch: %v", err)
	}
	got = AuthorizedDotsForWorker(dataRoot, "worker-disp")
	if len(got) != 1 || got[0] != "dot-dispatch-owner" {
		t.Fatalf("dispatch fallback = %v, want [dot-dispatch-owner]", got)
	}

	// Case 3: Fallback to Ownership ledger (GrantRead).
	now := time.Now().UTC()
	if err := dots.WriteDotRecord(dataRoot, storedot.DotRecord{
		SchemaVersion: storedot.SchemaVersion,
		Dot:           storedot.Dot{ID: "dot-reader", Name: "reader", CreatedAt: now, UpdatedAt: now},
		UpdatedAt:     now,
	}); err != nil {
		t.Fatalf("WriteDotRecord: %v", err)
	}
	if err := dots.AppendOwnership(dataRoot, storedot.Ownership{
		DotID:     "dot-reader",
		SessionID: "worker-own",
		Role:      storedot.RoleMember,
		Grants:    []string{storedot.GrantRead},
		Recorded:  true,
	}); err != nil {
		t.Fatalf("AppendOwnership: %v", err)
	}
	got = AuthorizedDotsForWorker(dataRoot, "worker-own")
	if len(got) != 1 || got[0] != "dot-reader" {
		t.Fatalf("ownership fallback = %v, want [dot-reader]", got)
	}
}

func TestHubMemoryDispatchAllMethodsAndComposerActivity(t *testing.T) {
	backend := &fakeMemoryBackend{}
	fixedNow := time.Date(2026, 12, 25, 10, 0, 0, 0, time.UTC)
	router := NewHubMemoryRouter(HubMemoryRouterOptions{
		DataRoot:     t.TempDir(),
		Backend:      backend,
		IdleCooldown: 180 * time.Second,
		Now:          func() time.Time { return fixedNow },
	})

	// memory.status
	res, protoErr := router.Dispatch(context.Background(), contracthub.MethodMemoryStatus, nil)
	if protoErr != nil {
		t.Fatalf("memory.status: %+v", protoErr)
	}
	if !res.(contracthub.MemoryStatusResponse).Status.Running {
		t.Fatalf("expected status running=true")
	}

	// memory.pause & memory.resume
	pauseRaw, _ := json.Marshal(contracthub.MemoryPauseRequest{Scope: "project", ProjectID: "proj-1"})
	res, protoErr = router.Dispatch(context.Background(), contracthub.MethodMemoryPause, pauseRaw)
	if protoErr != nil || !res.(contracthub.MemoryPauseResponse).Paused {
		t.Fatalf("memory.pause failed: res=%+v err=%+v", res, protoErr)
	}
	res, protoErr = router.Dispatch(context.Background(), contracthub.MethodMemoryResume, pauseRaw)
	if protoErr != nil || res.(contracthub.MemoryPauseResponse).Paused {
		t.Fatalf("memory.resume failed: res=%+v err=%+v", res, protoErr)
	}

	// memory.rollback
	rbRaw, _ := json.Marshal(contracthub.MemoryRollbackRequest{Scope: "project", ProjectID: "proj-1", ConsolidationID: "c-42"})
	res, protoErr = router.Dispatch(context.Background(), contracthub.MethodMemoryRollback, rbRaw)
	if protoErr != nil || res.(contracthub.MemoryRollbackResponse).ConsolidationID != "c-42" {
		t.Fatalf("memory.rollback failed: res=%+v err=%+v", res, protoErr)
	}

	// session.composer_activity
	actRaw, _ := json.Marshal(contracthub.ComposerActivityRequest{SessionID: "sess-1", ProjectID: "proj-1"})
	res, protoErr = router.Dispatch(context.Background(), contracthub.MethodSessionComposerActivity, actRaw)
	if protoErr != nil {
		t.Fatalf("session.composer_activity failed: %+v", protoErr)
	}
	actResp := res.(contracthub.ComposerActivityResponse)
	if !actResp.Accepted || actResp.NextConsolidationAt == nil || !actResp.NextConsolidationAt.Equal(fixedNow.Add(180*time.Second)) {
		t.Fatalf("unexpected composer_activity response: %+v", actResp)
	}
	if ts, ok := router.LastComposerActivity("sess-1"); !ok || !ts.Equal(fixedNow) {
		t.Fatalf("LastComposerActivity = (%v, %v), want (%v, true)", ts, ok, fixedNow)
	}

	// unknown method
	_, protoErr = router.Dispatch(context.Background(), "memory.nonexistent", nil)
	if protoErr == nil || protoErr.Code != contracthub.LocalCodeUnknownMethod {
		t.Fatalf("expected UNKNOWN_METHOD, got %+v", protoErr)
	}
}

func TestHubMemoryCrashIsolationDoesNotPanic(t *testing.T) {
	var logBuf bytes.Buffer
	backend := &fakeMemoryBackend{panicOnCall: true}
	router := NewHubMemoryRouter(HubMemoryRouterOptions{
		DataRoot: t.TempDir(),
		Backend:  backend,
		Out:      &logBuf,
	})

	reqRaw, _ := json.Marshal(contracthub.MemoryEnqueueRequest{
		Scope:      "project",
		ProjectID:  "proj-1",
		SessionID:  "sess-1",
		SourceKind: dto.MemorySourceSession,
	})
	_, protoErr := router.Dispatch(context.Background(), contracthub.MethodMemoryEnqueue, reqRaw)
	if protoErr == nil {
		t.Fatalf("expected error on backend panic")
	}
	if protoErr.Code != contracthub.ErrCodeHostUnreachable {
		t.Fatalf("got code %q, want %q", protoErr.Code, contracthub.ErrCodeHostUnreachable)
	}
	lastErr, lastAt := router.LastError()
	if !strings.Contains(lastErr, "simulated memoryd crash panic") || lastAt.IsZero() {
		t.Fatalf("expected recorded failure, got (%q, %v)", lastErr, lastAt)
	}
	if !strings.Contains(logBuf.String(), "memoryd isolation error") {
		t.Fatalf("expected isolation log output, got %q", logBuf.String())
	}

	// Transport error isolation.
	backend.panicOnCall = false
	backend.statusErr = errors.Join(ErrMemorydUnavailable, io.EOF)
	_, protoErr = router.Dispatch(context.Background(), contracthub.MethodMemoryStatus, nil)
	if protoErr == nil || protoErr.Code != contracthub.ErrCodeHostUnreachable {
		t.Fatalf("expected HOST_UNREACHABLE on transport error, got %+v", protoErr)
	}
}

func TestMemorydRPCClientLazyLaunchAndCrashRecovery(t *testing.T) {
	var launches atomic.Int32
	var activeMu sync.Mutex
	var activeLn net.Listener

	startFakeMemoryd := func(_ context.Context, addr string) (io.Closer, error) {
		ln, err := net.Listen("tcp", addr)
		if err != nil {
			return nil, err
		}
		launches.Add(1)
		activeMu.Lock()
		activeLn = ln
		activeMu.Unlock()

		go func() {
			for {
				conn, acceptErr := ln.Accept()
				if acceptErr != nil {
					return
				}
				go func(c net.Conn) {
					defer c.Close()
					reader := contracthub.NewFrameReader(c)
					writer := contracthub.NewFrameWriter(c)
					frame, readErr := reader.ReadFrame()
					if readErr != nil {
						return
					}
					var reply contracthub.Frame
					switch frame.Method {
					case contracthub.MethodMemoryEnqueue:
						reply, _ = contracthub.NewResultFrame(frame.ID, contracthub.MemoryEnqueueResponse{
							Accepted:   true,
							QueueKey:   "project:proj-1",
							QueueDepth: 1,
						})
					case contracthub.MethodMemoryStatus:
						reply, _ = contracthub.NewResultFrame(frame.ID, contracthub.MemoryStatusResponse{
							Status: dto.MemoryConsolidationStatus{Running: true, MaxConcurrentSlots: 2},
						})
					default:
						reply = contracthub.NewErrorFrame(frame.ID, contracthub.NewUnknownMethodError(frame.Method))
					}
					_ = writer.WriteFrame(reply)
				}(conn)
			}
		}()
		return ln, nil
	}

	var logBuf bytes.Buffer
	sup := NewMemorydSupervisor(MemorydSupervisorOptions{
		DataRoot:     t.TempDir(),
		DialTimeout:  500 * time.Millisecond,
		CallTimeout:  2 * time.Second,
		Out:          &logBuf,
		StartProcess: startFakeMemoryd,
	})
	router := NewHubMemoryRouter(HubMemoryRouterOptions{
		DataRoot:   t.TempDir(),
		Supervisor: sup,
		Out:        &logBuf,
	})
	defer router.Close()

	// Lazy launch: 0 launches before first RPC.
	if launches.Load() != 0 {
		t.Fatalf("expected 0 launches before first RPC, got %d", launches.Load())
	}

	// First RPC launches fake memoryd and succeeds.
	resp, err := router.Enqueue(context.Background(), contracthub.MemoryEnqueueRequest{
		Scope:      "project",
		ProjectID:  "proj-1",
		SessionID:  "sess-1",
		SourceKind: dto.MemorySourceSession,
	})
	if err != nil {
		t.Fatalf("first Enqueue failed: %v", err)
	}
	if !resp.Accepted || resp.QueueKey != "project:proj-1" {
		t.Fatalf("unexpected Enqueue response: %+v", resp)
	}
	if launches.Load() != 1 {
		t.Fatalf("expected 1 lazy launch, got %d", launches.Load())
	}

	// Simulate memoryd crash by closing listener.
	activeMu.Lock()
	_ = activeLn.Close()
	activeMu.Unlock()

	// Next call sees transport failure (isolated, clean error) and marks supervisor unhealthy.
	if _, err := router.Status(context.Background(), contracthub.MemoryStatusRequest{}); !errors.Is(err, ErrMemorydUnavailable) {
		t.Fatalf("expected ErrMemorydUnavailable after crash, got %v", err)
	}

	// Subsequent call lazily relaunches memoryd and recovers cleanly.
	statusResp, err := router.Status(context.Background(), contracthub.MemoryStatusRequest{})
	if err != nil {
		t.Fatalf("expected recovery after relaunch, got %v", err)
	}
	if !statusResp.Status.Running {
		t.Fatalf("expected running=true after relaunch")
	}
	if launches.Load() != 2 {
		t.Fatalf("expected 2 launches after crash recovery, got %d", launches.Load())
	}
}

func TestNewHubMemoryRouterFromOptionsWiresDefaultBackendWithoutStorePath(t *testing.T) {
	router := newHubMemoryRouterFromOptions(HubOptions{
		StateDir: t.TempDir(),
		Out:      io.Discard,
	})
	if router == nil {
		t.Fatalf("expected non-nil router")
	}
	if router.supervisor == nil {
		t.Fatalf("expected supervisor to be wired even when StorePath is empty")
	}
	if router.backend == nil {
		t.Fatalf("expected backend to be wired even when StorePath is empty")
	}
}

func TestMemorydSupervisorWaitsForListenerReady(t *testing.T) {
	sup := NewMemorydSupervisor(MemorydSupervisorOptions{
		DataRoot:    t.TempDir(),
		DialTimeout: 500 * time.Millisecond,
		CallTimeout: 2 * time.Second,
		Out:         io.Discard,
		StartProcess: func(_ context.Context, addr string) (io.Closer, error) {
			var mu sync.Mutex
			var ln net.Listener
			stopped := make(chan struct{})
			go func() {
				timer := time.NewTimer(150 * time.Millisecond)
				defer timer.Stop()
				select {
				case <-timer.C:
				case <-stopped:
					return
				}
				l, err := net.Listen("tcp", addr)
				if err != nil {
					return
				}
				mu.Lock()
				select {
				case <-stopped:
					_ = l.Close()
				default:
					ln = l
				}
				mu.Unlock()
			}()
			return closerFunc(func() error {
				close(stopped)
				mu.Lock()
				defer mu.Unlock()
				if ln != nil {
					return ln.Close()
				}
				return nil
			}), nil
		},
	})
	defer sup.Close()

	addr, err := sup.EnsureStarted(context.Background())
	if err != nil {
		t.Fatalf("EnsureStarted failed: %v", err)
	}
	conn, err := net.DialTimeout("tcp", addr, 100*time.Millisecond)
	if err != nil {
		t.Fatalf("expected listener to be ready when EnsureStarted returns, got dial error: %v", err)
	}
	_ = conn.Close()
}

type closerFunc func() error

func (f closerFunc) Close() error { return f() }
