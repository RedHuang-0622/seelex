package memorydapp

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/RedHuang-0622/seelex/contract/dto"
	"github.com/RedHuang-0622/seelex/contract/hub"
	"github.com/RedHuang-0622/seelex/kernel/memory/consolidate"
	"github.com/RedHuang-0622/seelex/store/memory"
)

type stubJurisdiction struct {
	mu      sync.Mutex
	allowed map[string][]consolidate.DotTarget // key: projectID + "/" + sessionID
}

func (j *stubJurisdiction) AuthorizeWorkerForDot(_ context.Context, dotID, projectID, workerSessionID string) error {
	j.mu.Lock()
	defer j.mu.Unlock()
	for _, t := range j.allowed[projectID+"/"+workerSessionID] {
		if t.DotID == dotID {
			return nil
		}
	}
	return consolidate.ErrNotInJurisdiction
}

func (j *stubJurisdiction) AuthorizedDotsForWorker(_ context.Context, projectID, workerSessionID string) ([]consolidate.DotTarget, error) {
	j.mu.Lock()
	defer j.mu.Unlock()
	targets := j.allowed[projectID+"/"+workerSessionID]
	out := make([]consolidate.DotTarget, len(targets))
	copy(out, targets)
	return out, nil
}

type stubReplayer struct {
	mu    sync.Mutex
	calls []consolidate.WarmReplayRequest
	fn    func(req consolidate.WarmReplayRequest) (consolidate.WarmReplayResponse, error)
}

func (r *stubReplayer) Replay(_ context.Context, req consolidate.WarmReplayRequest) (consolidate.WarmReplayResponse, error) {
	r.mu.Lock()
	r.calls = append(r.calls, req)
	fn := r.fn
	r.mu.Unlock()
	return fn(req)
}

func (r *stubReplayer) CallCount() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.calls)
}

func (r *stubReplayer) Calls() []consolidate.WarmReplayRequest {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]consolidate.WarmReplayRequest, len(r.calls))
	copy(out, r.calls)
	return out
}

func waitUntil(t *testing.T, timeout time.Duration, cond func() bool, desc string) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for: %s", desc)
}

func mustJSON(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("marshal json: %v", err)
	}
	return string(b)
}

func TestMemorydEndToEndLoopbackLifecycle(t *testing.T) {
	dataRoot := t.TempDir()
	proj1Dir := t.TempDir()
	proj2Dir := t.TempDir()
	dotID := "dot-alpha"
	dotBaseDir := memory.DotBaseDir(dataRoot, dotID)

	jurisdiction := &stubJurisdiction{
		allowed: map[string][]consolidate.DotTarget{
			"proj-1/s-worker-1": {{DotID: dotID, BaseDir: dotBaseDir}},
		},
	}

	replayer := &stubReplayer{
		fn: func(req consolidate.WarmReplayRequest) (consolidate.WarmReplayResponse, error) {
			switch {
			case req.Scope == memory.ScopeProject && req.ProjectID == "proj-1" && req.SessionID == "s-worker-1":
				plan := consolidate.ExtractionPlan{
					L1Ops: []consolidate.CRUDOp{
						{
							Action:     "add",
							ID:         "p1-rule",
							Kind:       memory.KindDecision,
							Confidence: memory.ConfidenceObserved,
							Salience:   0.9,
							Title:      "Use timestamp for order dates",
							Body:       "Order system stores created_at as unix timestamp.",
							Evidence:   []memory.Evidence{{SessionID: "s-worker-1", FromTurn: 1, ToTurn: 2, Quote: "use unix timestamp"}},
						},
					},
					GlobalPromotions: []consolidate.PromotionCandidate{
						{
							ID:         "ps51-chaining",
							Kind:       memory.KindGotcha,
							Confidence: memory.ConfidenceObserved,
							Title:      "PowerShell 5.1 does not support double ampersand",
							Body:       "Windows PowerShell 5.1 rejects double ampersand command chaining use semicolon instead",
							Evidence:   []memory.Evidence{{SessionID: "s-worker-1", FromTurn: 1, ToTurn: 2, Quote: "PowerShell 5.1 rejects &&"}},
						},
					},
				}
				return consolidate.WarmReplayResponse{
					Text:         mustJSON(t, plan),
					InputTokens:  1200,
					OutputTokens: 150,
					WarmCacheHit: len(req.ReplaySnapshot) > 0,
				}, nil

			case req.Scope == memory.ScopeProject && req.ProjectID == "proj-2":
				// Project 2 promotes an almost identical global rule -> should hit L2 MinHash dedupe (>= 0.85).
				plan := consolidate.ExtractionPlan{
					L1Ops: []consolidate.CRUDOp{
						{
							Action:     "add",
							ID:         "p2-rule",
							Kind:       memory.KindFact,
							Confidence: memory.ConfidenceObserved,
							Salience:   0.9,
							Title:      "Project 2 uses PowerShell 5.1",
							Body:       "Build scripts run under Windows PowerShell 5.1.",
							Evidence:   []memory.Evidence{{SessionID: "s-worker-2", FromTurn: 1, ToTurn: 1, Quote: "PowerShell 5.1"}},
						},
					},
					GlobalPromotions: []consolidate.PromotionCandidate{
						{
							ID:         "ps51-chaining-dup",
							Kind:       memory.KindGotcha,
							Confidence: memory.ConfidenceObserved,
							Title:      "PowerShell 5.1 does not support double ampersand",
							Body:       "Windows PowerShell 5.1 rejects double ampersand command chaining use semicolon instead",
							Evidence:   []memory.Evidence{{SessionID: "s-worker-2", FromTurn: 1, ToTurn: 1, Quote: "PowerShell 5.1 rejects &&"}},
						},
					},
				}
				return consolidate.WarmReplayResponse{
					Text:         mustJSON(t, plan),
					InputTokens:  900,
					OutputTokens: 120,
					WarmCacheHit: true,
				}, nil

			case req.Scope == memory.ScopeProject && req.ProjectID == "proj-1" && req.SessionID == "s-paused":
				plan := consolidate.ExtractionPlan{
					L1Ops: []consolidate.CRUDOp{
						{
							Action:     "add",
							ID:         "p1-after-resume",
							Kind:       memory.KindFact,
							Confidence: memory.ConfidenceObserved,
							Salience:   0.9,
							Title:      "Resumed task committed",
							Body:       "Queued while paused and committed after resume.",
							Evidence:   []memory.Evidence{{SessionID: "s-paused", FromTurn: 3, ToTurn: 4, Quote: "resumed task"}},
						},
					},
				}
				return consolidate.WarmReplayResponse{
					Text:         mustJSON(t, plan),
					InputTokens:  500,
					OutputTokens: 80,
					WarmCacheHit: true,
				}, nil

			case req.Scope == memory.ScopeDot && req.SourceKind == dto.MemorySourceManagedWorker:
				// Verify redline: managed_worker never receives worker raw ReplaySnapshot.
				if len(req.ReplaySnapshot) != 0 {
					return consolidate.WarmReplayResponse{}, fmt.Errorf("managed_worker unexpectedly received ReplaySnapshot")
				}
				plan := consolidate.ExtractionPlan{
					L1Ops: []consolidate.CRUDOp{
						{
							Action:     "add",
							ID:         "dot-proj1-delivery",
							Kind:       memory.KindFact,
							Confidence: memory.ConfidenceObserved,
							Salience:   0.9,
							Title:      "proj-1 adopted timestamp",
							Body:       "Worker s-worker-1 delivered timestamp decision for proj-1.",
							Evidence:   []memory.Evidence{{SessionID: "s-worker-1", FromTurn: 1, ToTurn: 2, Quote: "timestamp decision"}},
						},
					},
				}
				return consolidate.WarmReplayResponse{
					Text:         mustJSON(t, plan),
					InputTokens:  300,
					OutputTokens: 70,
				}, nil

			default:
				return consolidate.WarmReplayResponse{Text: `{"l1_ops":[],"global_promotions":[]}`}, nil
			}
		},
	}

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen loopback: %v", err)
	}

	app, err := Run(Options{
		Version:      "test-v2",
		DataRoot:     dataRoot,
		Replayer:     replayer,
		Jurisdiction: jurisdiction,
		Listener:     ln,
	})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}

	serveErrCh := make(chan error, 1)
	go func() {
		serveErrCh <- app.Serve()
	}()

	addr := ln.Addr().String()
	client, err := Dial(addr)
	if err != nil {
		t.Fatalf("Dial(%s): %v", addr, err)
	}
	defer func() { _ = client.Close() }()

	// 1. Enqueue L1 project task for proj-1 (triggers L1 write + instant L2 promotion + Dot fan-out).
	enq1, err := client.Enqueue(hub.MemoryEnqueueRequest{
		ProjectID:      "proj-1",
		BaseDir:        proj1Dir,
		Scope:          memory.ScopeProject,
		SessionID:      "s-worker-1",
		RightLine:      20,
		TokenEstimate:  4000,
		ExpireAt:       time.Now().Add(4 * time.Minute),
		DeltaText:      "Order system uses unix timestamp; PowerShell 5.1 rejects &&",
		ReplaySnapshot: []byte(`[{"role":"user","content":"use unix timestamp"}]`),
		SourceKind:     dto.MemorySourceSession,
	})
	if err != nil {
		t.Fatalf("Enqueue proj-1: %v", err)
	}
	if !enq1.Accepted || enq1.QueueKey != "project:proj-1" {
		t.Fatalf("unexpected enqueue response: %+v", enq1)
	}

	// Wait for L1, L2, and Dot fan-out to all land on disk.
	waitUntil(t, 5*time.Second, func() bool {
		p1State, _, err1 := memory.LoadWithIndex(proj1Dir, memory.ScopeProject)
		l2State, _, err2 := memory.LoadWithIndex(dataRoot, memory.ScopeGlobal)
		dotState, _, err3 := memory.LoadWithIndex(dotBaseDir, memory.ScopeDot)
		return err1 == nil && len(p1State.Entries) == 1 &&
			err2 == nil && len(l2State.Entries) == 1 &&
			err3 == nil && len(dotState.Entries) == 1
	}, "proj-1 L1 + L2 promotion + Dot fan-out")

	// Verify Dot entry carries cross-layer ref to proj-1:p1-rule.
	dotState, _, err := memory.LoadWithIndex(dotBaseDir, memory.ScopeDot)
	if err != nil {
		t.Fatalf("load dot memory: %v", err)
	}
	if len(dotState.Entries) != 1 || dotState.Entries[0].ID != "dot-proj1-delivery" {
		t.Fatalf("unexpected dot entries: %+v", dotState.Entries)
	}
	if len(dotState.Entries[0].Refs) == 0 || !strings.Contains(dotState.Entries[0].Refs[0], "project:proj-1:p1-rule") {
		t.Fatalf("expected dot entry ref to project:proj-1:p1-rule, got %v", dotState.Entries[0].Refs)
	}

	// 2. Enqueue proj-2 with synonymous global rule -> L2 MinHash dedupe (>= 0.85, 0-LLM AppendRefOnly).
	_, err = client.Enqueue(hub.MemoryEnqueueRequest{
		ProjectID:      "proj-2",
		BaseDir:        proj2Dir,
		Scope:          memory.ScopeProject,
		SessionID:      "s-worker-2",
		RightLine:      10,
		TokenEstimate:  2000,
		ExpireAt:       time.Now().Add(4 * time.Minute),
		DeltaText:      "PowerShell 5.1 rejects &&",
		ReplaySnapshot: []byte(`[{"role":"user","content":"ps51"}]`),
		SourceKind:     dto.MemorySourceSession,
	})
	if err != nil {
		t.Fatalf("Enqueue proj-2: %v", err)
	}

	waitUntil(t, 5*time.Second, func() bool {
		stResp, err := client.Status(hub.MemoryStatusRequest{})
		return err == nil && stResp.Status.L2Dedupe.TotalCandidates >= 2
	}, "L2 MinHash dedupe of proj-2 promotion")

	l2State, _, err := memory.LoadWithIndex(dataRoot, memory.ScopeGlobal)
	if err != nil {
		t.Fatalf("load global memory: %v", err)
	}
	if len(l2State.Entries) != 1 {
		t.Fatalf("expected MinHash dedupe to keep 1 global entry, got %d", len(l2State.Entries))
	}
	if len(l2State.Entries[0].Refs) < 2 {
		t.Fatalf("expected merged refs from both proj-1 and proj-2, got %v", l2State.Entries[0].Refs)
	}

	// 3. Status check (global + filtered).
	stResp, err := client.Status(hub.MemoryStatusRequest{})
	if err != nil {
		t.Fatalf("Status: %v", err)
	}
	if !stResp.Status.Running || stResp.Status.DaemonPID == 0 {
		t.Fatalf("unexpected daemon status: %+v", stResp.Status)
	}
	if stResp.Status.L2Dedupe.InsertedFresh != 1 || stResp.Status.L2Dedupe.MergedRefOnly != 1 {
		t.Fatalf("expected L2Dedupe {InsertedFresh:1, MergedRefOnly:1}, got %+v", stResp.Status.L2Dedupe)
	}

	filteredSt, err := client.Status(hub.MemoryStatusRequest{Scope: memory.ScopeProject, ProjectID: "proj-1"})
	if err != nil {
		t.Fatalf("filtered Status: %v", err)
	}
	if len(filteredSt.Status.Queues) != 1 || filteredSt.Status.Queues[0].QueueKey != "project:proj-1" {
		t.Fatalf("expected only project:proj-1 queue in filtered status, got %+v", filteredSt.Status.Queues)
	}

	// 4. Pause & Resume project:proj-1.
	pauseResp, err := client.Pause(hub.MemoryPauseRequest{Scope: memory.ScopeProject, ProjectID: "proj-1", Reason: "maintenance"})
	if err != nil {
		t.Fatalf("Pause: %v", err)
	}
	if !pauseResp.Paused || pauseResp.ScopeKey != "project:proj-1" {
		t.Fatalf("unexpected pause response: %+v", pauseResp)
	}

	callsBeforePauseEnqueue := replayer.CallCount()
	enqPaused, err := client.Enqueue(hub.MemoryEnqueueRequest{
		ProjectID:      "proj-1",
		BaseDir:        proj1Dir,
		Scope:          memory.ScopeProject,
		SessionID:      "s-paused",
		RightLine:      30,
		TokenEstimate:  1000,
		ExpireAt:       time.Now().Add(4 * time.Minute),
		DeltaText:      "task queued while paused",
		ReplaySnapshot: []byte(`[{"role":"user","content":"paused"}]`),
		SourceKind:     dto.MemorySourceSession,
	})
	if err != nil {
		t.Fatalf("Enqueue while paused: %v", err)
	}
	if !enqPaused.Accepted || enqPaused.QueueDepth != 1 {
		t.Fatalf("expected queued depth=1 while paused, got %+v", enqPaused)
	}

	// Briefly sleep and assert task did NOT execute while paused.
	time.Sleep(60 * time.Millisecond)
	if replayer.CallCount() != callsBeforePauseEnqueue {
		t.Fatalf("expected no replay execution while paused, calls went from %d to %d", callsBeforePauseEnqueue, replayer.CallCount())
	}

	resumeResp, err := client.Resume(hub.MemoryPauseRequest{Scope: memory.ScopeProject, ProjectID: "proj-1"})
	if err != nil {
		t.Fatalf("Resume: %v", err)
	}
	if resumeResp.Paused || resumeResp.ScopeKey != "project:proj-1" {
		t.Fatalf("unexpected resume response: %+v", resumeResp)
	}

	waitUntil(t, 5*time.Second, func() bool {
		p1State, _, err := memory.LoadWithIndex(proj1Dir, memory.ScopeProject)
		if err != nil || len(p1State.Entries) != 2 {
			return false
		}
		reps, rErr := memory.ListReports(proj1Dir, memory.ScopeProject, 10)
		return rErr == nil && len(reps) >= 2
	}, "paused task executes after resume")

	// 5. Rollback the resumed consolidation on proj-1.
	reports, err := memory.ListReports(proj1Dir, memory.ScopeProject, 10)
	if err != nil || len(reports) < 2 {
		t.Fatalf("ListReports: err=%v count=%d", err, len(reports))
	}
	lastConsID := reports[0].ConsolidationID
	rbResp, err := client.Rollback(hub.MemoryRollbackRequest{
		Scope:           memory.ScopeProject,
		ProjectID:       "proj-1",
		BaseDir:         proj1Dir,
		ConsolidationID: lastConsID,
	})
	if err != nil {
		t.Fatalf("Rollback(%s): %v", lastConsID, err)
	}
	if rbResp.Removed != 1 || rbResp.Restored != 0 || rbResp.MarkdownBytes == 0 {
		t.Fatalf("unexpected rollback response: %+v", rbResp)
	}

	p1AfterRb, _, err := memory.LoadWithIndex(proj1Dir, memory.ScopeProject)
	if err != nil {
		t.Fatalf("load proj-1 after rollback: %v", err)
	}
	if len(p1AfterRb.Entries) != 1 || p1AfterRb.Entries[0].ID != "p1-rule" {
		t.Fatalf("expected only p1-rule after rollback, got %+v", p1AfterRb.Entries)
	}

	// 6. Graceful shutdown drains queues & closes listener cleanly.
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := app.Shutdown(shutdownCtx); err != nil {
		t.Fatalf("Shutdown: %v", err)
	}
	if err := <-serveErrCh; err != nil {
		t.Fatalf("Serve returned error after graceful shutdown: %v", err)
	}

	// Listener must be closed after shutdown.
	if _, err := Dial(addr); err == nil {
		t.Fatalf("expected Dial to fail after Shutdown")
	}
}

func TestServerDirectMethodsAndValidationErrors(t *testing.T) {
	dataRoot := t.TempDir()
	srv, err := BuildServer(Options{
		Version:  "test-direct",
		DataRoot: dataRoot,
		Replayer: &stubReplayer{
			fn: func(req consolidate.WarmReplayRequest) (consolidate.WarmReplayResponse, error) {
				return consolidate.WarmReplayResponse{Text: `{"l1_ops":[],"global_promotions":[]}`}, nil
			},
		},
	})
	if err != nil {
		t.Fatalf("BuildServer: %v", err)
	}
	srv.Start(context.Background())
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_ = srv.Shutdown(ctx)
	}()

	ctx := context.Background()

	// Missing project_id for project scope.
	if _, err := srv.Enqueue(ctx, hub.MemoryEnqueueRequest{Scope: memory.ScopeProject}); err == nil {
		t.Fatalf("expected error for project scope without project_id")
	}
	// Missing dot_id for dot scope.
	if _, err := srv.Enqueue(ctx, hub.MemoryEnqueueRequest{Scope: memory.ScopeDot}); err == nil {
		t.Fatalf("expected error for dot scope without dot_id")
	}
	// Direct global enqueue rejected.
	if _, err := srv.Enqueue(ctx, hub.MemoryEnqueueRequest{Scope: memory.ScopeGlobal}); err == nil {
		t.Fatalf("expected error for direct global scope enqueue")
	}

	// Valid dot_chat enqueue resolves DotBaseDir from dataRoot automatically.
	resp, err := srv.Enqueue(ctx, hub.MemoryEnqueueRequest{
		Scope:      memory.ScopeDot,
		DotID:      "dot-beta",
		SessionID:  "s-dot-1",
		RightLine:  5,
		DeltaText:  "User prefers concise summaries.",
		SourceKind: dto.MemorySourceDotChat,
	})
	if err != nil {
		t.Fatalf("direct Enqueue dot: %v", err)
	}
	if !resp.Accepted || resp.QueueKey != "dot:dot-beta" {
		t.Fatalf("unexpected dot enqueue response: %+v", resp)
	}

	// SelfCheck & WriteVersion smoke test.
	health := SelfCheck(Options{Version: "test-direct", DataRoot: dataRoot})
	if health.Binary != "seelex-memoryd" || !health.Ready || health.Status != "ok" {
		t.Fatalf("unexpected health: %+v", health)
	}
	var verBuf strings.Builder
	if err := WriteVersion(&verBuf, "test-direct"); err != nil {
		t.Fatalf("WriteVersion: %v", err)
	}
	if !strings.Contains(verBuf.String(), "test-direct\nproto v") {
		t.Fatalf("unexpected version output: %q", verBuf.String())
	}
}
