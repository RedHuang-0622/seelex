package test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io/fs"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/RedHuang-0622/seelex/boot/dotsessiondapp"
	"github.com/RedHuang-0622/seelex/boot/hubapp"
	"github.com/RedHuang-0622/seelex/boot/memorydapp"
	"github.com/RedHuang-0622/seelex/boot/sessiondapp"
	"github.com/RedHuang-0622/seelex/contract/dto"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
	"github.com/RedHuang-0622/seelex/kernel/memory/consolidate"
	storedot "github.com/RedHuang-0622/seelex/store/dot"
	storememory "github.com/RedHuang-0622/seelex/store/memory"
	"github.com/RedHuang-0622/seelex/store/pointer"
)

// e2eTCPMemoryBackend bridges HubMemoryRouter to a real loopback TCP seelex-memoryd.
type e2eTCPMemoryBackend struct {
	client *memorydapp.Client
}

func (b *e2eTCPMemoryBackend) Enqueue(_ context.Context, req contracthub.MemoryEnqueueRequest) (contracthub.MemoryEnqueueResponse, error) {
	return b.client.Enqueue(req)
}

func (b *e2eTCPMemoryBackend) Status(_ context.Context, req contracthub.MemoryStatusRequest) (contracthub.MemoryStatusResponse, error) {
	return b.client.Status(req)
}

func (b *e2eTCPMemoryBackend) Rollback(_ context.Context, req contracthub.MemoryRollbackRequest) (contracthub.MemoryRollbackResponse, error) {
	return b.client.Rollback(req)
}

func (b *e2eTCPMemoryBackend) Pause(_ context.Context, req contracthub.MemoryPauseRequest) (contracthub.MemoryPauseResponse, error) {
	return b.client.Pause(req)
}

func (b *e2eTCPMemoryBackend) Resume(_ context.Context, req contracthub.MemoryPauseRequest) (contracthub.MemoryPauseResponse, error) {
	return b.client.Resume(req)
}

// e2ePointerJurisdiction implements consolidate.JurisdictionChecker backed by store/dot.PointerStore.
type e2ePointerJurisdiction struct {
	dataRoot string
	pointers *storedot.PointerStore
}

func (j *e2ePointerJurisdiction) AuthorizeWorkerForDot(_ context.Context, dotID, projectID, workerSessionID string) error {
	ptr, ok, err := j.pointers.FindBySession(j.dataRoot, workerSessionID)
	if err != nil || !ok {
		return consolidate.ErrNotInJurisdiction
	}
	if projectID != "" && ptr.WorkspaceID != "" && ptr.WorkspaceID != projectID {
		return consolidate.ErrNotInJurisdiction
	}
	if ptr.Owner == dotID || len(ptr.Grants[dotID]) > 0 {
		return nil
	}
	return consolidate.ErrNotInJurisdiction
}

func (j *e2ePointerJurisdiction) AuthorizedDotsForWorker(_ context.Context, _ string, workerSessionID string) ([]consolidate.DotTarget, error) {
	dotIDs := hubapp.AuthorizedDotsForWorker(j.dataRoot, workerSessionID)
	out := make([]consolidate.DotTarget, 0, len(dotIDs))
	for _, did := range dotIDs {
		out = append(out, consolidate.DotTarget{
			DotID:   did,
			BaseDir: storememory.DotBaseDir(j.dataRoot, did),
		})
	}
	return out, nil
}

// e2eImmutableSnapshotProvider returns a read-only ReplayHistory snapshot and tracks its prefix_key.
type e2eImmutableSnapshotProvider struct {
	mu      sync.Mutex
	payload []byte
	tokens  int
}

func newE2ESnapshotProvider(payload string, tokens int) *e2eImmutableSnapshotProvider {
	return &e2eImmutableSnapshotProvider{
		payload: []byte(payload),
		tokens:  tokens,
	}
}

func (p *e2eImmutableSnapshotProvider) PrefixKey() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	sum := sha256.Sum256(p.payload)
	return hex.EncodeToString(sum[:])
}

func (p *e2eImmutableSnapshotProvider) SnapshotReplayHistory(_ context.Context, _ string) (sessiondapp.ReplaySnapshot, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	cp := make([]byte, len(p.payload))
	copy(cp, p.payload)
	return sessiondapp.ReplaySnapshot{
		Data:          cp,
		TokenEstimate: p.tokens,
	}, nil
}

type e2eWarmReplayer struct {
	mu    sync.Mutex
	calls []consolidate.WarmReplayRequest
	fn    func(req consolidate.WarmReplayRequest) (consolidate.WarmReplayResponse, error)
}

func (r *e2eWarmReplayer) Replay(_ context.Context, req consolidate.WarmReplayRequest) (consolidate.WarmReplayResponse, error) {
	r.mu.Lock()
	r.calls = append(r.calls, req)
	fn := r.fn
	r.mu.Unlock()
	return fn(req)
}

func (r *e2eWarmReplayer) Calls() []consolidate.WarmReplayRequest {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]consolidate.WarmReplayRequest, len(r.calls))
	copy(out, r.calls)
	return out
}

func waitForCondition(t *testing.T, timeout time.Duration, cond func() bool, desc string) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(15 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for: %s", desc)
}

func mustMarshalPlan(t *testing.T, plan consolidate.ExtractionPlan) string {
	t.Helper()
	raw, err := json.Marshal(plan)
	if err != nil {
		t.Fatalf("marshal plan: %v", err)
	}
	return string(raw)
}

// TestMemoryConsolidationEndToEndPipeline verifies the full M0-M5 architecture over real loopback TCP:
//
//	sessiondapp.MemoryConsolidationBridge / dotsessiondapp.DotMemoryConsolidationBridge
//	  -> hubapp.HubMemoryRouter (store/dot jurisdiction & redline enforcement)
//	  -> memorydapp.Server (real loopback TCP JSONL RPC, EDFxcm queue, L2 FIFO MinHash, Dot dual-source)
//	  -> store/memory (OS file lock, 2-adic index, Stern-Brocot order_key, semilattice cursors, rollback).
func TestMemoryConsolidationEndToEndPipeline(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	dataRoot := t.TempDir()
	projEcomDir := t.TempDir()
	projOpsDir := t.TempDir()
	dotOwnerID := "dot-owner"
	dotOwnerBase := storememory.DotBaseDir(dataRoot, dotOwnerID)

	// Register worker ownership in real store/dot PointerStore.
	pointers := storedot.NewPointerStore()
	if _, _, err := pointers.Register(dataRoot, "sess-ecom", "proj-ecom", dotOwnerID); err != nil {
		t.Fatalf("register pointer: %v", err)
	}

	jurisdiction := &e2ePointerJurisdiction{
		dataRoot: dataRoot,
		pointers: pointers,
	}

	var managedWorkerReceivedSnapshot bool
	var muFlags sync.Mutex

	replayer := &e2eWarmReplayer{
		fn: func(req consolidate.WarmReplayRequest) (consolidate.WarmReplayResponse, error) {
			switch {
			// Phase 1: E-commerce initial warm-cache L1 commit + L2 promotion + Dot fan-out.
			case req.Scope == storememory.ScopeProject && req.ProjectID == "proj-ecom" && strings.Contains(req.DeltaText, "phase1-init"):
				plan := consolidate.ExtractionPlan{
					L1Ops: []consolidate.CRUDOp{
						{
							Action:     consolidate.OpAdd,
							ID:         "m-001",
							Kind:       storememory.KindDecision,
							Confidence: storememory.ConfidenceObserved,
							Salience:   0.95,
							Title:      "电商系统初始化与时间格式",
							Body:       "初始化电商系统，采用 Go 微服务架构；订单时间字段使用 string 存储。",
							Tags:       []string{"ecommerce", "time"},
							LineFrom:   1,
							LineTo:     20,
							Evidence:   []storememory.Evidence{{SessionID: "sess-ecom", FromTurn: 1, ToTurn: 20, Quote: "初始化电商系统，时间用 string"}},
						},
						{
							Action:     consolidate.OpAdd,
							ID:         "m-002",
							Kind:       storememory.KindDecision,
							Confidence: storememory.ConfidenceObserved,
							Salience:   0.9,
							Title:      "库存扣减幂等键",
							Body:       "库存服务采用 order_id + sku_id 作为幂等键。",
							Tags:       []string{"ecommerce", "inventory"},
							LineFrom:   21,
							LineTo:     40,
							Evidence:   []storememory.Evidence{{SessionID: "sess-ecom", FromTurn: 21, ToTurn: 40, Quote: "order_id + sku_id"}},
						},
					},
					GlobalPromotions: []consolidate.PromotionCandidate{
						{
							ID:         "global-ps51-rule",
							Kind:       storememory.KindGotcha,
							Confidence: storememory.ConfidenceObserved,
							Title:      "Windows PowerShell 5.1 does not support double ampersand chaining",
							Body:       "Windows PowerShell 5.1 rejects double ampersand command chaining use semicolon and check LASTEXITCODE",
							Tags:       []string{"powershell", "windows"},
							Evidence:   []storememory.Evidence{{SessionID: "sess-ecom", FromTurn: 1, ToTurn: 20, Quote: "PowerShell 5.1 no &&"}},
						},
					},
				}
				return consolidate.WarmReplayResponse{
					Text:         mustMarshalPlan(t, plan),
					InputTokens:  1200,
					OutputTokens: 180,
					WarmCacheHit: len(req.ReplaySnapshot) > 0,
				}, nil

			// Phase 2: Project 2 promotes a synonymous global fact -> L2 MinHash 0-LLM dedupe.
			case req.Scope == storememory.ScopeProject && req.ProjectID == "proj-ops":
				plan := consolidate.ExtractionPlan{
					L1Ops: []consolidate.CRUDOp{
						{
							Action:     consolidate.OpAdd,
							ID:         "ops-shell-note",
							Kind:       storememory.KindFact,
							Confidence: storememory.ConfidenceObserved,
							Salience:   0.85,
							Title:      "Ops scripts use PowerShell 5.1",
							Body:       "CI helper scripts execute on Windows PowerShell 5.1.",
							LineFrom:   1,
							LineTo:     10,
							Evidence:   []storememory.Evidence{{SessionID: "sess-ops", FromTurn: 1, ToTurn: 10, Quote: "PowerShell 5.1"}},
						},
					},
					GlobalPromotions: []consolidate.PromotionCandidate{
						{
							ID:         "global-ps51-rule-synonym",
							Kind:       storememory.KindGotcha,
							Confidence: storememory.ConfidenceObserved,
							Title:      "Windows PowerShell 5.1 does not support double ampersand chaining",
							Body:       "Windows PowerShell 5.1 rejects double ampersand command chaining use semicolon and check LASTEXITCODE",
							Tags:       []string{"powershell", "windows"},
							Evidence:   []storememory.Evidence{{SessionID: "sess-ops", FromTurn: 1, ToTurn: 10, Quote: "PowerShell 5.1 no &&"}},
						},
					},
				}
				return consolidate.WarmReplayResponse{
					Text:         mustMarshalPlan(t, plan),
					InputTokens:  800,
					OutputTokens: 120,
					WarmCacheHit: len(req.ReplaySnapshot) > 0,
				}, nil

			// Phase 3: E-commerce 41..60 surgical partial conflict revision of m-001 [1..20].
			case req.Scope == storememory.ScopeProject && req.ProjectID == "proj-ecom" && strings.Contains(req.DeltaText, "phase3-timestamp"):
				plan := consolidate.ExtractionPlan{
					L1Ops: []consolidate.CRUDOp{
						{
							Action:     consolidate.OpAdd,
							ID:         "m-003",
							Kind:       storememory.KindDecision,
							Confidence: storememory.ConfidenceObserved,
							Salience:   0.95,
							Title:      "订单时间改为 Unix timestamp",
							Body:       "2026-12-25: 订单时间字段统一改为 int64 Unix timestamp。",
							Tags:       []string{"ecommerce", "time"},
							LineFrom:   41,
							LineTo:     60,
							Evidence:   []storememory.Evidence{{SessionID: "sess-ecom", FromTurn: 41, ToTurn: 60, Quote: "时间改为 Unix timestamp"}},
						},
						{
							Action:         consolidate.OpRevise,
							ID:             "m-001",
							Kind:           storememory.KindDecision,
							Confidence:     storememory.ConfidenceObserved,
							Salience:       0.95,
							Title:          "电商系统初始化与时间格式",
							Body:           "初始化电商系统，采用 Go 微服务架构；订单时间字段已修订为 int64 Unix timestamp（见 m-003）。",
							Tags:           []string{"ecommerce", "time"},
							RevisedBy:      "m-003",
							RevisionReason: "2026-12-25 架构决议将订单时间从 string 切换为 Unix timestamp",
							Evidence:       []storememory.Evidence{{SessionID: "sess-ecom", FromTurn: 41, ToTurn: 60, Quote: "时间改为 Unix timestamp"}},
						},
					},
				}
				return consolidate.WarmReplayResponse{
					Text:         mustMarshalPlan(t, plan),
					InputTokens:  1500,
					OutputTokens: 200,
					WarmCacheHit: len(req.ReplaySnapshot) > 0,
				}, nil

			// Dot managed_worker consolidation (parallel fan-out from L1).
			case req.Scope == storememory.ScopeDot && req.SourceKind == dto.MemorySourceManagedWorker:
				if len(req.ReplaySnapshot) > 0 {
					muFlags.Lock()
					managedWorkerReceivedSnapshot = true
					muFlags.Unlock()
				}
				plan := consolidate.ExtractionPlan{
					L1Ops: []consolidate.CRUDOp{
						{
							Action:     consolidate.OpAdd,
							ID:         "dot-ecom-milestone",
							Kind:       storememory.KindFact,
							Confidence: storememory.ConfidenceObserved,
							Salience:   0.9,
							Title:      "电商项目初始化进展",
							Body:       "Worker sess-ecom 已完成电商系统初始化与库存幂等设计。",
							Refs:       []string{"project:proj-ecom:m-001"},
							Evidence:   []storememory.Evidence{{SessionID: "sess-ecom", FromTurn: 1, ToTurn: 40, Quote: "电商系统初始化"}},
						},
					},
				}
				return consolidate.WarmReplayResponse{
					Text:         mustMarshalPlan(t, plan),
					InputTokens:  300,
					OutputTokens: 90,
				}, nil

			// Dot direct chat consolidation (dot_chat).
			case req.Scope == storememory.ScopeDot && req.SourceKind == dto.MemorySourceDotChat:
				plan := consolidate.ExtractionPlan{
					L1Ops: []consolidate.CRUDOp{
						{
							Action:     consolidate.OpAdd,
							ID:         "dot-owner-pref",
							Kind:       storememory.KindPreference,
							Confidence: storememory.ConfidenceObserved,
							Salience:   0.9,
							Title:      "老板偏好每周五汇总电商风险",
							Body:       "每周五下午 5 点向老板汇报电商项目里程碑与风险清单。",
							Evidence:   []storememory.Evidence{{SessionID: "dot-chat-1", FromTurn: 1, ToTurn: 4, Quote: "每周五汇报"}},
						},
					},
				}
				return consolidate.WarmReplayResponse{
					Text:         mustMarshalPlan(t, plan),
					InputTokens:  400,
					OutputTokens: 80,
					WarmCacheHit: len(req.ReplaySnapshot) > 0,
				}, nil

			default:
				return consolidate.WarmReplayResponse{Text: `{"l1_ops":[],"global_promotions":[]}`}, nil
			}
		},
	}

	// Start standalone seelex-memoryd over real loopback TCP.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen loopback tcp: %v", err)
	}
	upperNotifier := &consolidate.StoreUpperRefNotifier{
		GlobalBaseDir: dataRoot,
		DotTargets:    []consolidate.DotTarget{{DotID: dotOwnerID, BaseDir: dotOwnerBase}},
	}
	memApp, err := memorydapp.Run(memorydapp.Options{
		Version:          "e2e-v2",
		DataRoot:         dataRoot,
		Replayer:         replayer,
		Jurisdiction:     jurisdiction,
		UpperRefNotifier: upperNotifier,
		Listener:         ln,
	})
	if err != nil {
		t.Fatalf("memorydapp.Run: %v", err)
	}
	serveErr := make(chan error, 1)
	go func() {
		serveErr <- memApp.Serve()
	}()
	t.Cleanup(func() {
		_ = memApp.Shutdown(context.Background())
		<-serveErr
	})

	rpcClient, err := memorydapp.Dial(ln.Addr().String())
	if err != nil {
		t.Fatalf("memorydapp.Dial: %v", err)
	}
	t.Cleanup(func() { _ = rpcClient.Close() })

	hubRouter := hubapp.NewHubMemoryRouter(hubapp.HubMemoryRouterOptions{
		DataRoot: dataRoot,
		Backend:  &e2eTCPMemoryBackend{client: rpcClient},
	})

	// -------------------------------------------------------------------------
	// 1. Warm-cache enqueue (short cooldown in E2E) & L1 commit + zero prefix_key mutation
	// -------------------------------------------------------------------------
	snapProvider := newE2ESnapshotProvider(`[{"role":"system","content":"stable-prefix"},{"role":"user","content":"init ecommerce"}]`, 4096)
	prefixBefore := snapProvider.PrefixKey()

	bridgeCfg := dto.DefaultMemoryConsolidationConfig()
	bridgeCfg.IdleCooldown = 250 * time.Millisecond
	bridgeCfg.CacheTTL = 5 * time.Minute

	sessionBridge := sessiondapp.NewMemoryConsolidationBridge(hubRouter, snapProvider, sessiondapp.MemoryConsolidationBridgeConfig{
		Config: bridgeCfg,
	})
	t.Cleanup(sessionBridge.Stop)

	// Trigger turn completion; send composer activity halfway to verify timer reset without premature commit.
	sessionBridge.OnTurnCompleted("sess-ecom", "proj-ecom", projEcomDir, 40, "phase1-init: 初始化电商系统，时间用 string")
	time.Sleep(100 * time.Millisecond)
	if _, ok := sessionBridge.OnComposerActivity("sess-ecom"); !ok {
		t.Fatal("expected OnComposerActivity to reset pending idle timer")
	}

	// Wait for warm-cache L1 commit + parallel L2 & Dot fan-out.
	waitForCondition(t, 5*time.Second, func() bool {
		st, _, err := storememory.LoadWithIndex(projEcomDir, storememory.ScopeProject)
		if err != nil || len(st.Entries) < 2 {
			return false
		}
		l2St, _, err := storememory.LoadWithIndex(dataRoot, storememory.ScopeGlobal)
		if err != nil || len(l2St.Entries) < 1 {
			return false
		}
		dotSt, _, err := storememory.LoadWithIndex(dotOwnerBase, storememory.ScopeDot)
		return err == nil && len(dotSt.Entries) >= 1
	}, "phase 1 L1 commit + parallel L2 and Dot fan-out")

	if err := memApp.Server().DrainL2(ctx); err != nil {
		t.Fatalf("DrainL2 after phase 1: %v", err)
	}

	// Prefix key invariant: ReplayHistory snapshot must be untouched.
	if prefixAfter := snapProvider.PrefixKey(); prefixAfter != prefixBefore {
		t.Fatalf("prefix_key mutated! before=%s after=%s", prefixBefore, prefixAfter)
	}

	// Verify semilattice left_cursors advanced to 40 for sess-ecom.
	scopeState, err := storememory.LoadScopeState(projEcomDir, storememory.ScopeProject)
	if err != nil {
		t.Fatalf("LoadScopeState: %v", err)
	}
	if got := scopeState.LeftCursors["sess-ecom"]; got != 40 {
		t.Fatalf("left_cursors[sess-ecom] = %d, want 40", got)
	}

	// Verify managed_worker fan-out never received worker raw ReplaySnapshot.
	muFlags.Lock()
	leakedSnap := managedWorkerReceivedSnapshot
	muFlags.Unlock()
	if leakedSnap {
		t.Fatal("redline violation: managed_worker received worker ReplaySnapshot")
	}

	// -------------------------------------------------------------------------
	// 2. Instant L1 -> L2 promotion + MinHash 0-LLM synonym deduplication
	// -------------------------------------------------------------------------
	opsSnap := newE2ESnapshotProvider(`[{"role":"system","content":"ops-prefix"}]`, 1024)
	opsBridge := sessiondapp.NewMemoryConsolidationBridge(hubRouter, opsSnap, sessiondapp.MemoryConsolidationBridgeConfig{
		Config: bridgeCfg,
	})
	t.Cleanup(opsBridge.Stop)

	statusBeforePhase2, err := hubRouter.Status(ctx, contracthub.MemoryStatusRequest{})
	if err != nil {
		t.Fatalf("hubRouter.Status before phase 2: %v", err)
	}
	opsBridge.OnTurnCompleted("sess-ops", "proj-ops", projOpsDir, 10, "PowerShell 5.1 no &&")
	waitForCondition(t, 5*time.Second, func() bool {
		st, _, err := storememory.LoadWithIndex(projOpsDir, storememory.ScopeProject)
		if err != nil || len(st.Entries) < 1 {
			return false
		}
		stResp, statusErr := hubRouter.Status(ctx, contracthub.MemoryStatusRequest{})
		return statusErr == nil && stResp.Status.L2Dedupe.TotalCandidates > statusBeforePhase2.Status.L2Dedupe.TotalCandidates
	}, "proj-ops L1 commit + async L1->L2 fan-out")
	if err := memApp.Server().DrainL2(ctx); err != nil {
		t.Fatalf("DrainL2 after phase 2: %v", err)
	}

	l2State, _, err := storememory.LoadWithIndex(dataRoot, storememory.ScopeGlobal)
	if err != nil {
		t.Fatalf("LoadWithIndex L2: %v", err)
	}
	if len(l2State.Entries) != 1 {
		t.Fatalf("expected L2 MinHash dedupe to keep 1 entry, got %d: %+v", len(l2State.Entries), l2State.Entries)
	}
	statusResp, err := hubRouter.Status(ctx, contracthub.MemoryStatusRequest{})
	if err != nil {
		t.Fatalf("hubRouter.Status: %v", err)
	}
	if statusResp.Status.L2Dedupe.MergedRefOnly < 1 {
		t.Fatalf("expected L2Dedupe.MergedRefOnly >= 1, got %+v", statusResp.Status.L2Dedupe)
	}

	// -------------------------------------------------------------------------
	// 3. E-commerce 1..20 / 21..40 / 41..60 surgical partial conflict rewrite
	//    + upper refs dirtying + byte-exact memory.rollback
	// -------------------------------------------------------------------------
	// Seed an L2 entry referencing project:proj-ecom:m-001 so we observe both L2 & Dot refs dirtying.
	if _, _, err := storememory.ApplyBatchWithCursors(ctx, dataRoot, storememory.ScopeGlobal, []storememory.Change{{
		Scope:      storememory.ScopeGlobal,
		ID:         "global-ecom-time-ref",
		Action:     storememory.ActionAdd,
		Title:      "订单时间参考",
		Body:       "参考电商项目 m-001 的 string 时间规范。",
		Kind:       storememory.KindFact,
		Confidence: storememory.ConfidenceObserved,
		Refs:       []string{"project:proj-ecom:m-001"},
	}}, nil); err != nil {
		t.Fatalf("seed L2 ref entry: %v", err)
	}

	mdBeforeRevise, err := os.ReadFile(storememory.MarkdownPath(projEcomDir, storememory.ScopeProject))
	if err != nil {
		t.Fatalf("read pre-revision MEMORY.md: %v", err)
	}

	sessionBridge.OnTurnCompleted("sess-ecom", "proj-ecom", projEcomDir, 60, "phase3-timestamp: 订单时间改为 Unix timestamp")
	waitForCondition(t, 5*time.Second, func() bool {
		st, _, err := storememory.LoadWithIndex(projEcomDir, storememory.ScopeProject)
		if err != nil {
			return false
		}
		var hasM003, m001Revised bool
		for _, e := range st.Entries {
			if e.ID == "m-003" && e.ConsolidationID != "" {
				hasM003 = true
			}
			if e.ID == "m-001" && e.Revision >= 1 && e.RevisedBy == "m-003" && strings.Contains(e.Body, "Unix timestamp") {
				m001Revised = true
			}
		}
		return hasM003 && m001Revised
	}, "phase 3 surgical partial conflict rewrite (m-003 + m-001 revise)")

	ecomAfterRevise, _, err := storememory.LoadWithIndex(projEcomDir, storememory.ScopeProject)
	if err != nil {
		t.Fatalf("LoadWithIndex after revise: %v", err)
	}
	var m001, m003 storememory.Entry
	for _, e := range ecomAfterRevise.Entries {
		switch e.ID {
		case "m-001":
			m001 = e
		case "m-003":
			m003 = e
		}
	}
	if m001.LineFrom != 1 || m001.LineTo != 20 {
		t.Fatalf("m-001 range drifted: got [%d..%d], want [1..20]", m001.LineFrom, m001.LineTo)
	}
	if !strings.Contains(m001.Body, "初始化电商系统") || !strings.Contains(m001.Body, "Unix timestamp") {
		t.Fatalf("m-001 surgical rewrite body unexpected: %q", m001.Body)
	}
	if m001.Revision < 1 || m001.RevisedBy != "m-003" {
		t.Fatalf("m-001 revision metadata unexpected: rev=%d revised_by=%q", m001.Revision, m001.RevisedBy)
	}
	if m003.ConsolidationID == "" {
		t.Fatal("m-003 missing ConsolidationID for rollback")
	}

	// Verify upper refs dirtying on BOTH L2 Global and Dot (wait deterministically for post-commit upper notification).
	waitForCondition(t, 5*time.Second, func() bool {
		l2AfterRevise, _, err := storememory.LoadWithIndex(dataRoot, storememory.ScopeGlobal)
		if err != nil {
			return false
		}
		l2Dirty := false
		for _, e := range l2AfterRevise.Entries {
			if e.ID == "global-ecom-time-ref" && e.NeedsRecheck {
				l2Dirty = true
				break
			}
		}
		if !l2Dirty {
			return false
		}
		dotAfterRevise, _, err := storememory.LoadWithIndex(dotOwnerBase, storememory.ScopeDot)
		if err != nil {
			return false
		}
		for _, e := range dotAfterRevise.Entries {
			if e.ID == "dot-ecom-milestone" && e.NeedsRecheck {
				return true
			}
		}
		return false
	}, "phase 3 upper refs dirtying on both L2 Global and Dot")

	// Rollback via Hub -> memoryd loopback TCP RPC and assert byte-exact MEMORY.md restoration!
	rbResp, err := hubRouter.Rollback(ctx, contracthub.MemoryRollbackRequest{
		Scope:           storememory.ScopeProject,
		BaseDir:         projEcomDir,
		ConsolidationID: m003.ConsolidationID,
	})
	if err != nil {
		t.Fatalf("hubRouter.Rollback: %v", err)
	}
	if rbResp.ConsolidationID != m003.ConsolidationID {
		t.Fatalf("rollback response consolidation_id = %q, want %q", rbResp.ConsolidationID, m003.ConsolidationID)
	}
	mdAfterRollback, err := os.ReadFile(storememory.MarkdownPath(projEcomDir, storememory.ScopeProject))
	if err != nil {
		t.Fatalf("read post-rollback MEMORY.md: %v", err)
	}
	if !bytes.Equal(mdAfterRollback, mdBeforeRevise) {
		t.Fatalf("MEMORY.md after rollback is NOT byte-exact!\ngot:\n%s\nwant:\n%s", string(mdAfterRollback), string(mdBeforeRevise))
	}

	// -------------------------------------------------------------------------
	// 4. Dot dual-source consolidation + not_in_jurisdiction + zero reverse leak
	// -------------------------------------------------------------------------
	// 4a. Unauthorized Dot rejected by Hub with not_in_jurisdiction.
	_, err = hubRouter.Enqueue(ctx, contracthub.MemoryEnqueueRequest{
		Scope:      storememory.ScopeDot,
		DotID:      "dot-intruder",
		SourceKind: dto.MemorySourceManagedWorker,
		WorkerDeliveries: []contracthub.MemoryWorkerDelivery{
			{ProjectID: "proj-ecom", SessionID: "sess-ecom", LineFrom: 1, LineTo: 20, Summary: "stolen"},
		},
	})
	if err == nil || pointer.JurisdictionCodeOf(err) != pointer.RefusalNotInJurisdiction {
		t.Fatalf("expected not_in_jurisdiction for dot-intruder, got: %v", err)
	}

	// 4b. Zero reverse leak: dot_chat -> global and managed_worker -> project must be rejected.
	_, err = hubRouter.Enqueue(ctx, contracthub.MemoryEnqueueRequest{
		Scope:      storememory.ScopeGlobal,
		SourceKind: dto.MemorySourceDotChat,
		SessionID:  "dot-chat-1",
	})
	if err == nil || pointer.JurisdictionCodeOf(err) != pointer.RefusalNotInJurisdiction {
		t.Fatalf("expected not_in_jurisdiction for dot_chat -> global reverse leak, got: %v", err)
	}
	_, err = hubRouter.Enqueue(ctx, contracthub.MemoryEnqueueRequest{
		Scope:      storememory.ScopeProject,
		ProjectID:  "proj-ecom",
		BaseDir:    projEcomDir,
		SourceKind: dto.MemorySourceManagedWorker,
		SessionID:  "sess-ecom",
	})
	if err == nil || pointer.JurisdictionCodeOf(err) != pointer.RefusalNotInJurisdiction {
		t.Fatalf("expected not_in_jurisdiction for managed_worker -> project reverse leak, got: %v", err)
	}

	// 4c. Authorized Dot direct chat (dot_chat) via DotMemoryConsolidationBridge -> Hub -> memoryd.
	dotSnap := newE2ESnapshotProvider(`[{"role":"user","content":"每周五汇报电商风险"}]`, 512)
	dotBridge, err := dotsessiondapp.NewDotMemoryConsolidationBridge(hubRouter, dotSnap, dotsessiondapp.DotMemoryConsolidationBridgeConfig{
		DotID:        dotOwnerID,
		DataRoot:     dataRoot,
		Config:       bridgeCfg,
		Jurisdiction: jurisdiction,
	})
	if err != nil {
		t.Fatalf("NewDotMemoryConsolidationBridge: %v", err)
	}
	t.Cleanup(dotBridge.Stop)

	dotBridge.OnDotChatTurnCompleted("dot-chat-1", 4, "每周五汇报电商风险")
	waitForCondition(t, 5*time.Second, func() bool {
		st, _, err := storememory.LoadWithIndex(dotOwnerBase, storememory.ScopeDot)
		if err != nil {
			return false
		}
		var hasWorker, hasChat bool
		for _, e := range st.Entries {
			if e.ID == "dot-ecom-milestone" {
				hasWorker = true
			}
			if e.ID == "dot-owner-pref" {
				hasChat = true
			}
		}
		return hasWorker && hasChat
	}, "Dot dual-source (managed_worker + dot_chat) consolidation")

	// Verify Dot chat preference did NOT leak into L1 or L2.
	l2Final, _, err := storememory.LoadWithIndex(dataRoot, storememory.ScopeGlobal)
	if err != nil {
		t.Fatalf("LoadWithIndex L2 final: %v", err)
	}
	for _, e := range l2Final.Entries {
		if e.ID == "dot-owner-pref" {
			t.Fatalf("redline violation: Dot memory leaked into L2 global: %+v", e)
		}
	}
	l1Final, _, err := storememory.LoadWithIndex(projEcomDir, storememory.ScopeProject)
	if err != nil {
		t.Fatalf("LoadWithIndex L1 final: %v", err)
	}
	for _, e := range l1Final.Entries {
		if e.ID == "dot-owner-pref" {
			t.Fatalf("redline violation: Dot memory leaked into L1 project: %+v", e)
		}
	}
}

// TestLegacyDreamPackagesRemovedAndZeroReferences enforces D8:
// legacy Dream packages and wiring files are deleted and have
// zero imports or references across all .go files in the repository.
func TestLegacyDreamPackagesRemovedAndZeroReferences(t *testing.T) {
	cwd, err := os.Getwd()
	if err != nil {
		t.Fatalf("getwd: %v", err)
	}
	repoRoot := ""
	for dir := cwd; ; dir = filepath.Dir(dir) {
		if _, statErr := os.Stat(filepath.Join(dir, "go.mod")); statErr == nil {
			repoRoot = dir
			break
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			break
		}
	}
	if repoRoot == "" {
		t.Fatalf("could not locate go.mod upwards from %s", cwd)
	}

	// 1. Legacy packages and wiring files must no longer exist.
	retiredPaths := []string{
		filepath.Join("kernel", "dream"),
		filepath.Join("store", "dream"),
		filepath.Join("boot", "sessiondapp", "dream_wiring.go"),
		filepath.Join("boot", "dotsessiondapp", "dot_dream.go"),
		filepath.Join("boot", "dotsessiondapp", "dot_dream_test.go"),
		filepath.Join("contract", "dto", "dream.go"),
		filepath.Join("kernel", "prompt", "assets", "assets", "dream", "extract.md"),
		filepath.Join("test", "dream_e2e_test.go"),
	}
	for _, rel := range retiredPaths {
		full := filepath.Join(repoRoot, rel)
		if _, err := os.Stat(full); !os.IsNotExist(err) {
			t.Errorf("retired legacy Dream path still exists: %s (stat err=%v)", rel, err)
		}
	}

	// 2. Walk every .go file in the repo and assert 0 references to legacy Dream packages.
	forbidden := []string{
		"kernel/" + "dream",
		"store/" + "dream",
	}
	skipDirs := map[string]bool{
		".git":         true,
		"node_modules": true,
		"dist":         true,
		"vendor":       true,
		".seelex":      true,
	}

	var hits []string
	err = filepath.WalkDir(repoRoot, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() {
			name := d.Name()
			if skipDirs[name] || (strings.HasPrefix(name, ".") && path != repoRoot) {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(d.Name(), ".go") {
			return nil
		}
		raw, readErr := os.ReadFile(path)
		if readErr != nil {
			return readErr
		}
		text := string(raw)
		for _, needle := range forbidden {
			if strings.Contains(text, needle) {
				rel, _ := filepath.Rel(repoRoot, path)
				hits = append(hits, fmt.Sprintf("%s contains %q", filepath.ToSlash(rel), needle))
			}
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walk repo: %v", err)
	}
	if len(hits) > 0 {
		t.Fatalf("D8 violation: found legacy Dream package references in .go files:\n%s", strings.Join(hits, "\n"))
	}
}
