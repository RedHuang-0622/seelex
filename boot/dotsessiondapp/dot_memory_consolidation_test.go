package dotsessiondapp

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/RedHuang-0622/seelex/boot/sessiondapp"
	"github.com/RedHuang-0622/seelex/contract/dto"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
	"github.com/RedHuang-0622/seelex/kernel/memory/consolidate"
	storedot "github.com/RedHuang-0622/seelex/store/dot"
	storememory "github.com/RedHuang-0622/seelex/store/memory"
)

type stubDotMemoryEnqueuer struct {
	mu       sync.Mutex
	requests []contracthub.MemoryEnqueueRequest
	ch       chan contracthub.MemoryEnqueueRequest
}

func newStubDotMemoryEnqueuer() *stubDotMemoryEnqueuer {
	return &stubDotMemoryEnqueuer{
		ch: make(chan contracthub.MemoryEnqueueRequest, 16),
	}
}

func (s *stubDotMemoryEnqueuer) Enqueue(_ context.Context, req contracthub.MemoryEnqueueRequest) (contracthub.MemoryEnqueueResponse, error) {
	s.mu.Lock()
	s.requests = append(s.requests, req)
	s.mu.Unlock()
	select {
	case s.ch <- req:
	default:
	}
	return contracthub.MemoryEnqueueResponse{
		Accepted: true,
		QueueKey: "dot:" + req.DotID,
	}, nil
}

type stubDotReplayProvider struct {
	mu          sync.Mutex
	requestedID []string
	data        []byte
	tokens      int
}

func (s *stubDotReplayProvider) SnapshotReplayHistory(_ context.Context, sessionID string) (sessiondapp.ReplaySnapshot, error) {
	s.mu.Lock()
	s.requestedID = append(s.requestedID, sessionID)
	s.mu.Unlock()
	return sessiondapp.ReplaySnapshot{
		Data:          s.data,
		TokenEstimate: s.tokens,
	}, nil
}

type stubDotJurisdiction struct {
	allowed map[string]bool // "dotID|projectID|workerSessionID"
}

func (s *stubDotJurisdiction) AuthorizeWorkerForDot(_ context.Context, dotID, projectID, workerSessionID string) error {
	if s.allowed[dotID+"|"+projectID+"|"+workerSessionID] {
		return nil
	}
	return consolidate.ErrNotInJurisdiction
}

func (s *stubDotJurisdiction) AuthorizedDotsForWorker(_ context.Context, _, _ string) ([]consolidate.DotTarget, error) {
	return nil, nil
}

type stubDispatchLedgerSource struct {
	records []dto.TaskDispatchKVView
}

func (s *stubDispatchLedgerSource) DispatchRecords(_ context.Context) ([]dto.TaskDispatchKVView, error) {
	return s.records, nil
}

type fixedDotClock struct {
	now time.Time
}

func (c fixedDotClock) Now() time.Time { return c.now }

func TestDotMemoryConsolidationBridgeDualSourceEnqueue(t *testing.T) {
	dataRoot := t.TempDir()
	enqueuer := newStubDotMemoryEnqueuer()
	dotChatReplay := []byte(`{"prefix_key":"pk-dot-chat-1","messages":["user: prioritize auth"]}`)
	replayProvider := &stubDotReplayProvider{
		data:   dotChatReplay,
		tokens: 9200,
	}
	ledger := &stubDispatchLedgerSource{
		records: []dto.TaskDispatchKVView{{
			DispatchID:         "disp-1",
			OwnerDotID:         "dot-steward",
			InstructionSummary: "Implement OAuth2 token refresh",
			Workers: []dto.WorkerAssignmentView{{
				WorkerSessionID:   "worker-auth-1",
				RoleID:            "backend",
				TargetWorkspaceID: "ws-auth",
				Status:            storedot.WorkerDone,
			}},
		}},
	}
	jurisdiction := &stubDotJurisdiction{
		allowed: map[string]bool{
			"dot-steward|ws-auth|worker-auth-1": true,
		},
	}

	turnEnd := time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)
	cfg := dto.DefaultMemoryConsolidationConfig()
	cfg.IdleCooldown = 30 * time.Millisecond
	cfg.CacheTTL = 5 * time.Minute

	bridge, err := NewDotMemoryConsolidationBridge(enqueuer, replayProvider, DotMemoryConsolidationBridgeConfig{
		DotID:        "dot-steward",
		DataRoot:     dataRoot,
		Config:       cfg,
		Clock:        fixedDotClock{now: turnEnd},
		Jurisdiction: jurisdiction,
		Ledger:       ledger,
	})
	if err != nil {
		t.Fatalf("NewDotMemoryConsolidationBridge: %v", err)
	}
	defer bridge.Stop()

	// Source 1 (dot_chat): 3m 空闲热缓存投递，携带紧迫 TTL。
	next := bridge.OnDotChatTurnCompleted("dot-conv-1", 18, "user: prioritize auth milestone")
	if next.IsZero() {
		t.Fatal("expected non-zero NextDotChatConsolidationAt")
	}

	var dotChatReq contracthub.MemoryEnqueueRequest
	select {
	case dotChatReq = <-enqueuer.ch:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for dot_chat enqueue")
	}

	if dotChatReq.Scope != storememory.ScopeDot || dotChatReq.DotID != "dot-steward" {
		t.Fatalf("unexpected dot_chat scope/dot_id: %+v", dotChatReq)
	}
	if dotChatReq.BaseDir != storememory.DotBaseDir(dataRoot, "dot-steward") {
		t.Fatalf("unexpected dot_chat base_dir: %q", dotChatReq.BaseDir)
	}
	if dotChatReq.SourceKind != dto.MemorySourceDotChat {
		t.Fatalf("expected source_kind=%q, got %q", dto.MemorySourceDotChat, dotChatReq.SourceKind)
	}
	if !dotChatReq.ExpireAt.Equal(turnEnd.Add(5 * time.Minute)) {
		t.Fatalf("expected urgent TTL ExpireAt=%v, got %v", turnEnd.Add(5*time.Minute), dotChatReq.ExpireAt)
	}
	if string(dotChatReq.ReplaySnapshot) != string(dotChatReplay) || dotChatReq.TokenEstimate != 9200 {
		t.Fatalf("unexpected dot_chat replay snapshot/tokens: len=%d tokens=%d", len(dotChatReq.ReplaySnapshot), dotChatReq.TokenEstimate)
	}

	// Source 2 (managed_worker): 从派工账本 + Worker L1 增量投递，绝不读取 Worker 原始对话。
	resp, err := bridge.EnqueueLedgerWorkerDelivery(
		context.Background(),
		"worker-auth-1",
		10, 25,
		"L1 delta: switched session token expiry to 30m",
		[]string{"auth-token-ttl"},
	)
	if err != nil {
		t.Fatalf("EnqueueLedgerWorkerDelivery: %v", err)
	}
	if !resp.Accepted || resp.QueueKey != "dot:dot-steward" {
		t.Fatalf("unexpected managed_worker enqueue response: %+v", resp)
	}

	var workerReq contracthub.MemoryEnqueueRequest
	select {
	case workerReq = <-enqueuer.ch:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for managed_worker enqueue")
	}

	if workerReq.Scope != storememory.ScopeDot || workerReq.DotID != "dot-steward" {
		t.Fatalf("unexpected managed_worker scope/dot_id: %+v", workerReq)
	}
	if workerReq.SourceKind != dto.MemorySourceManagedWorker {
		t.Fatalf("expected source_kind=%q, got %q", dto.MemorySourceManagedWorker, workerReq.SourceKind)
	}
	// 硬红线：绝不携带 Worker 原始对话快照，且不设紧迫 TTL（让位给 dot_chat）。
	if len(workerReq.ReplaySnapshot) != 0 {
		t.Fatalf("managed_worker MUST NOT include ReplaySnapshot, got %d bytes", len(workerReq.ReplaySnapshot))
	}
	if workerReq.DeltaText != "" {
		t.Fatalf("managed_worker MUST NOT include raw DeltaText, got %q", workerReq.DeltaText)
	}
	if !workerReq.ExpireAt.IsZero() {
		t.Fatalf("managed_worker MUST NOT carry urgent ExpireAt, got %v", workerReq.ExpireAt)
	}
	if len(workerReq.WorkerDeliveries) != 1 {
		t.Fatalf("expected 1 worker delivery, got %d", len(workerReq.WorkerDeliveries))
	}
	del := workerReq.WorkerDeliveries[0]
	if del.ProjectID != "ws-auth" || del.SessionID != "worker-auth-1" || del.LineFrom != 10 || del.LineTo != 25 {
		t.Fatalf("unexpected worker delivery metadata: %+v", del)
	}
	if !strings.Contains(del.Summary, "Implement OAuth2 token refresh") || !strings.Contains(del.Summary, "30m") {
		t.Fatalf("expected delivery summary to combine dispatch & L1 delta, got %q", del.Summary)
	}
	if len(del.EntryIDs) != 1 || del.EntryIDs[0] != "auth-token-ttl" {
		t.Fatalf("unexpected entry_ids: %v", del.EntryIDs)
	}

	// 验证 ReplaySnapshotProvider 只被 dot_chat 调用过，从未被用来读取 Worker 会话。
	replayProvider.mu.Lock()
	requested := append([]string(nil), replayProvider.requestedID...)
	replayProvider.mu.Unlock()
	for _, sid := range requested {
		if sid == "worker-auth-1" {
			t.Fatalf("strict no-raw-transcript violated: SnapshotReplayHistory called for worker %q", sid)
		}
	}
}

func TestDotMemoryConsolidationBridgeEnforcesJurisdiction(t *testing.T) {
	enqueuer := newStubDotMemoryEnqueuer()
	ledger := &stubDispatchLedgerSource{
		records: []dto.TaskDispatchKVView{
			{
				DispatchID:         "disp-owned",
				OwnerDotID:         "dot-alpha",
				InstructionSummary: "Owned task",
				Workers: []dto.WorkerAssignmentView{{
					WorkerSessionID:   "w-owned",
					TargetWorkspaceID: "ws-1",
					Status:            storedot.WorkerDone,
				}},
			},
			{
				DispatchID:         "disp-other-dot",
				OwnerDotID:         "dot-beta",
				InstructionSummary: "Other dot task",
				Workers: []dto.WorkerAssignmentView{{
					WorkerSessionID:   "w-foreign",
					TargetWorkspaceID: "ws-2",
					Status:            storedot.WorkerDone,
				}},
			},
		},
	}
	jurisdiction := &stubDotJurisdiction{
		allowed: map[string]bool{
			"dot-alpha|ws-1|w-owned": true,
		},
	}

	bridge, err := NewDotMemoryConsolidationBridge(enqueuer, nil, DotMemoryConsolidationBridgeConfig{
		DotID:        "dot-alpha",
		DataRoot:     t.TempDir(),
		Jurisdiction: jurisdiction,
		Ledger:       ledger,
	})
	if err != nil {
		t.Fatalf("NewDotMemoryConsolidationBridge: %v", err)
	}
	defer bridge.Stop()

	// 1. 他 Dot 管辖的 Worker 必须被拒绝（ErrNotInJurisdiction）。
	_, err = bridge.EnqueueManagedWorkerDeliveries(context.Background(), []contracthub.MemoryWorkerDelivery{{
		ProjectID: "ws-2",
		SessionID: "w-foreign",
		Summary:   "secret from another dot",
	}})
	if !errors.Is(err, consolidate.ErrNotInJurisdiction) {
		t.Fatalf("expected ErrNotInJurisdiction for foreign dot worker, got %v", err)
	}

	// 2. 不在派工账本里的未知 Worker 必须被拒绝。
	_, err = bridge.EnqueueManagedWorkerDeliveries(context.Background(), []contracthub.MemoryWorkerDelivery{{
		ProjectID: "ws-1",
		SessionID: "w-untracked",
		Summary:   "untracked worker",
	}})
	if !errors.Is(err, consolidate.ErrNotInJurisdiction) {
		t.Fatalf("expected ErrNotInJurisdiction for untracked worker, got %v", err)
	}

	// 3. 工作区不匹配的伪造 project_id 必须被拒绝。
	_, err = bridge.EnqueueManagedWorkerDeliveries(context.Background(), []contracthub.MemoryWorkerDelivery{{
		ProjectID: "ws-forged",
		SessionID: "w-owned",
		Summary:   "forged workspace",
	}})
	if !errors.Is(err, consolidate.ErrNotInJurisdiction) {
		t.Fatalf("expected ErrNotInJurisdiction for mismatched workspace, got %v", err)
	}

	// 4. 既未配置 JurisdictionChecker 也未配置 Ledger 时，默认 fail-closed 拒绝。
	unconfiguredBridge, err := NewDotMemoryConsolidationBridge(enqueuer, nil, DotMemoryConsolidationBridgeConfig{
		DotID:    "dot-alpha",
		DataRoot: t.TempDir(),
	})
	if err != nil {
		t.Fatalf("NewDotMemoryConsolidationBridge: %v", err)
	}
	defer unconfiguredBridge.Stop()
	_, err = unconfiguredBridge.EnqueueManagedWorkerDeliveries(context.Background(), []contracthub.MemoryWorkerDelivery{{
		ProjectID: "ws-1",
		SessionID: "w-owned",
		Summary:   "no checker",
	}})
	if !errors.Is(err, consolidate.ErrNotInJurisdiction) {
		t.Fatalf("expected fail-closed ErrNotInJurisdiction when unconfigured, got %v", err)
	}

	// 5. 所有被拒请求均不得进入 enqueuer。
	enqueuer.mu.Lock()
	gotEnqueued := len(enqueuer.requests)
	enqueuer.mu.Unlock()
	if gotEnqueued != 0 {
		t.Fatalf("expected 0 enqueued requests after rejections, got %d", gotEnqueued)
	}
}

func TestDotMemoryConsolidationBridgeDotChatActivityAndCancel(t *testing.T) {
	enqueuer := newStubDotMemoryEnqueuer()
	cfg := dto.DefaultMemoryConsolidationConfig()
	cfg.IdleCooldown = 70 * time.Millisecond

	bridge, err := NewDotMemoryConsolidationBridge(enqueuer, nil, DotMemoryConsolidationBridgeConfig{
		DotID:    "dot-chat-only",
		DataRoot: t.TempDir(),
		Config:   cfg,
	})
	if err != nil {
		t.Fatalf("NewDotMemoryConsolidationBridge: %v", err)
	}
	defer bridge.Stop()

	bridge.OnDotChatTurnCompleted("dot-s1", 5, "delta")
	time.Sleep(35 * time.Millisecond)
	if _, ok := bridge.OnDotChatComposerActivity("dot-s1"); !ok {
		t.Fatal("expected OnDotChatComposerActivity to reset pending timer")
	}
	if !bridge.OnDotChatTurnStarted("dot-s1") {
		t.Fatal("expected OnDotChatTurnStarted to cancel pending timer")
	}
	if bridge.PendingDotChatCount() != 0 {
		t.Fatalf("expected PendingDotChatCount=0, got %d", bridge.PendingDotChatCount())
	}
	time.Sleep(100 * time.Millisecond)
	enqueuer.mu.Lock()
	got := len(enqueuer.requests)
	enqueuer.mu.Unlock()
	if got != 0 {
		t.Fatalf("expected 0 enqueues after cancel, got %d", got)
	}
}
