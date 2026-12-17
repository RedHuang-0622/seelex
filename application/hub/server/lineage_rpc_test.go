package server

import (
	"context"
	"encoding/json"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	apphub "github.com/RedHuang-0622/seelex/application/hub"
	"github.com/RedHuang-0622/seelex/contract/dto"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
	"github.com/RedHuang-0622/seelex/store/sessionstatus"
)

// lineage_rpc_test.go —— B4 的归属判据矩阵（D8 / D21 / D27）。
//
// 判据：宿主连接只能驱动自己直接下属的会话；驱动/前端连接逐字不变；下级连接
// 不能驱动任何会话；会话列表不再剔除下级行；等待下级的上级是 pending 且不进 LRU。

func lineageHarness(t *testing.T) (*harness, *apphub.SessionGraph) {
	t.Helper()
	graph := apphub.NewSessionGraph(nil, nil)
	opts := Options{
		Index:  apphub.NewMemoryIndex(),
		Leases: apphub.NewMemoryLeases(),
		Now:    func() time.Time { return fixedNow },
		Graph:  graph,
	}
	return newHarnessWithOptions(t, opts), graph
}

// registerHost 让一条连接以 sessionID 的宿主身份注册。
func registerLineageHost(t *testing.T, h *harness, sessionID string, epoch uint64) *client {
	t.Helper()
	mustPut(t, h.index, contracthub.SessionEntry{
		SessionID: sessionID, State: contracthub.SessionStateActive,
		UpdatedAt: fixedNow, LastActiveAt: fixedNow,
	})
	c := h.dialAndHello()
	c.mustRequest(contracthub.MethodHostRegister, map[string]any{
		"upid": hostRun(sessionID, epoch, fixedNow.Add(-time.Minute)),
	})
	return c
}

func TestHostConnectionMayTurnOnOwnChild(t *testing.T) {
	h, graph := lineageHarness(t)
	graph.PutProvenance("child-1", dto.SessionProvenance{Parents: []string{"parent-1"}})
	parent := registerLineageHost(t, h, "parent-1", 1)
	registerLineageHost(t, h, "child-1", 1)

	reply := parent.request(contracthub.MethodTurnOn, map[string]any{
		"session_id": "child-1", "input": map[string]any{"text": "继续"},
	})
	if reply.Error != nil {
		t.Fatalf("上级驱动自己的下级被拒：%+v", reply.Error)
	}
}

func TestHostConnectionCannotTurnOnStranger(t *testing.T) {
	h, graph := lineageHarness(t)
	graph.PutProvenance("child-1", dto.SessionProvenance{Parents: []string{"other-parent"}})
	parent := registerLineageHost(t, h, "parent-1", 1)
	registerLineageHost(t, h, "child-1", 1)

	reply := parent.request(contracthub.MethodTurnOn, map[string]any{
		"session_id": "child-1", "input": map[string]any{"text": "继续"},
	})
	if reply.Error == nil || reply.Error.Code != contracthub.ErrCodeSessionNotFound {
		t.Fatalf("非直接下级必须回 SESSION_NOT_FOUND，实得 %+v", reply.Error)
	}
}

func TestChildConnectionCannotDriveAnySession(t *testing.T) {
	h, graph := lineageHarness(t)
	graph.PutProvenance("child-1", dto.SessionProvenance{Parents: []string{"parent-1"}})
	graph.PutProvenance("grand-1", dto.SessionProvenance{Parents: []string{"child-1"}})
	registerLineageHost(t, h, "parent-1", 1)
	// 下级连接：upid 带 parent 段，代表自己是 child-1。
	mustPut(t, h.index, contracthub.SessionEntry{
		SessionID: "child-1", State: contracthub.SessionStateActive,
		UpdatedAt: fixedNow, LastActiveAt: fixedNow, IsSubsession: true,
	})
	child := h.dialAndHello()
	child.mustRequest(contracthub.MethodHostRegister, map[string]any{
		"upid": hostRun("child-1", 1, fixedNow.Add(-time.Minute)),
		"parent": map[string]any{
			"sub_id":      "child-1",
			"parent_upid": hostRun("parent-1", 1, fixedNow.Add(-time.Minute)).Key(),
		},
	})
	registerLineageHost(t, h, "grand-1", 1)

	reply := child.request(contracthub.MethodTurnOn, map[string]any{
		"session_id": "grand-1", "input": map[string]any{"text": "跑"},
	})
	if reply.Error == nil || reply.Error.Code != contracthub.ErrCodeSessionNotFound {
		t.Fatalf("下级连接不得驱动任何会话，实得 %+v", reply.Error)
	}
}

func TestFrontendConnectionTurnOnUnchanged(t *testing.T) {
	h, _ := lineageHarness(t)
	mustPut(t, h.index, contracthub.SessionEntry{
		SessionID: "s-1", State: contracthub.SessionStateActive,
		UpdatedAt: fixedNow, LastActiveAt: fixedNow,
	})
	registerLineageHost(t, h, "s-1", 1)
	driver := h.dialAndHello()
	reply := driver.request(contracthub.MethodTurnOn, map[string]any{
		"session_id": "s-1", "input": map[string]any{"text": "你好"},
	})
	if reply.Error != nil {
		t.Fatalf("驱动连接必须不受图判据约束：%+v", reply.Error)
	}
}

func TestTurnOffUsesSameLineageJudgment(t *testing.T) {
	h, graph := lineageHarness(t)
	graph.PutProvenance("child-1", dto.SessionProvenance{Parents: []string{"other-parent"}})
	parent := registerLineageHost(t, h, "parent-1", 1)
	registerLineageHost(t, h, "child-1", 1)
	reply := parent.request(contracthub.MethodTurnOff, map[string]any{"session_id": "child-1"})
	if reply.Error == nil || reply.Error.Code != contracthub.ErrCodeSessionNotFound {
		t.Fatalf("turn.off 必须与 turn.on 同一判据，实得 %+v", reply.Error)
	}
}

func TestChildCreateRefusedForChildConnection(t *testing.T) {
	h, graph := lineageHarness(t)
	graph.PutProvenance("child-1", dto.SessionProvenance{Parents: []string{"parent-1"}})
	mustPut(t, h.index, contracthub.SessionEntry{
		SessionID: "child-1", State: contracthub.SessionStateActive,
		UpdatedAt: fixedNow, LastActiveAt: fixedNow, IsSubsession: true,
	})
	child := h.dialAndHello()
	child.mustRequest(contracthub.MethodHostRegister, map[string]any{
		"upid": hostRun("child-1", 1, fixedNow.Add(-time.Minute)),
		"parent": map[string]any{
			"sub_id":      "child-1",
			"parent_upid": hostRun("parent-1", 1, fixedNow.Add(-time.Minute)).Key(),
		},
	})

	reply := child.request(contracthub.MethodSessionCreate, map[string]any{
		"child": map[string]any{"kind": "subagent", "title": "孙"},
	})
	if reply.Error == nil {
		t.Fatal("下级连接建下级必须被嵌套闸门拒绝")
	}
}

func TestChildCreateRecordsGraphEdge(t *testing.T) {
	h, graph := lineageHarness(t)
	parent := registerLineageHost(t, h, "parent-1", 1)
	reply := parent.request(contracthub.MethodSessionCreate, map[string]any{
		"session_id": "child-x",
		"child":      map[string]any{"kind": "subagent", "title": "小工"},
	})
	if reply.Error != nil {
		t.Fatalf("建档下级失败：%+v", reply.Error)
	}
	parents := graph.ParentsOf("child-x")
	if len(parents) != 1 || parents[0] != "parent-1" {
		t.Fatalf("图里应记下 parent-1 → child-x，实得 %v", parents)
	}
	entry, err := h.index.Get(context.Background(), "child-x")
	if err != nil || !entry.IsSubsession {
		t.Fatalf("索引行必须标成下级会话：%+v %v", entry, err)
	}
}

func TestChildSpawnQuotaIsWired(t *testing.T) {
	graph := apphub.NewSessionGraph(nil, nil)
	opts := Options{
		Index:                  apphub.NewMemoryIndex(),
		Leases:                 apphub.NewMemoryLeases(),
		Now:                    func() time.Time { return fixedNow },
		Graph:                  graph,
		ChildSpawnMaxPerParent: 1,
	}
	h := newHarnessWithOptions(t, opts)
	parent := registerLineageHost(t, h, "parent-1", 1)

	first := parent.request(contracthub.MethodSessionCreate, map[string]any{
		"session_id": "child-a", "child": map[string]any{"kind": "subagent"},
	})
	if first.Error != nil {
		t.Fatalf("第一条下级应放行：%+v", first.Error)
	}
	second := parent.request(contracthub.MethodSessionCreate, map[string]any{
		"session_id": "child-b", "child": map[string]any{"kind": "subagent"},
	})
	if second.Error == nil || second.Error.Code != contracthub.ErrCodeSessionBusy {
		t.Fatalf("超出每父配额必须显式拒绝，实得 %+v", second.Error)
	}
}

func TestChildSpawnQuotaDefaultIsOpen(t *testing.T) {
	// 2026-12-17 用户口径：子代理不再有默认并发上限（Options 零值 = 不设上限）。
	// 显式配额仍由 TestChildSpawnQuotaIsWired 钉住（正整数 = 收紧）。
	h, _ := lineageHarness(t)
	parent := registerLineageHost(t, h, "parent-open", 1)
	for index := 0; index < 12; index++ {
		id := fmt.Sprintf("child-open-%d", index)
		reply := parent.request(contracthub.MethodSessionCreate, map[string]any{
			"session_id": id,
			"child":      map[string]any{"kind": "subagent"},
		})
		if reply.Error != nil {
			t.Fatalf("默认未配置上限时第 %d 个下级不应被拒：%+v", index+1, reply.Error)
		}
	}
}

func TestSessionListKeepsChildRows(t *testing.T) {
	h, graph := lineageHarness(t)
	graph.PutProvenance("child-1", dto.SessionProvenance{Parents: []string{"parent-1"}})
	mustPut(t, h.index, contracthub.SessionEntry{
		SessionID: "parent-1", State: contracthub.SessionStateActive,
		UpdatedAt: fixedNow, LastActiveAt: fixedNow, Title: "上级",
	})
	mustPut(t, h.index, contracthub.SessionEntry{
		SessionID: "child-1",
		State:     contracthub.SessionStateActive, UpdatedAt: fixedNow, LastActiveAt: fixedNow,
		IsSubsession: true, Title: "下级",
	})
	c := h.dialAndHello()
	result := decodeResult[sessionListResult](t, c.mustRequest(contracthub.MethodSessionList, map[string]any{}))
	seen := map[string]bool{}
	for _, entry := range result.Sessions {
		seen[entry.SessionID] = true
	}
	if !seen["child-1"] {
		t.Fatalf("session.list 不得剔除下级会话：%+v", result.Sessions)
	}
}

func TestParentWithRunningChildrenIsNotEvictable(t *testing.T) {
	h, graph := lineageHarness(t)
	graph.PutProvenance("child-1", dto.SessionProvenance{Parents: []string{"parent-1"}})
	graph.PutEdge(dto.SessionPointerEdge{ParentID: "parent-1", ChildID: "child-1", Active: true})
	registerLineageHost(t, h, "parent-1", 1)
	registerLineageHost(t, h, "child-1", 1)
	h.server.statusLedger = sessionstatus.NewTable("")
	h.server.statusLedger.NoteChat("child-1", true, true, "")

	candidates := h.server.candidates(context.Background())
	for _, candidate := range candidates {
		if candidate.SessionID != "parent-1" {
			continue
		}
		busy := false
		for _, reason := range candidate.Busy {
			if reason == contracthub.BusyReasonSubsessionAlive {
				busy = true
			}
		}
		if !busy {
			t.Fatalf("名下有在跑下级的会话必须不可淘汰：%+v", candidate)
		}
		return
	}
	t.Fatal("候选里没有 parent-1")
}

func TestPendingStatusIsDerivedFromGraph(t *testing.T) {
	// 名下有在跑的下级、自己没有回合 → pending；这只是状态词表里的一格，
	// 不是新的进程状态机（D27）。
	entry := contracthub.SessionEntry{SessionID: "parent-1"}
	if got := visibleStatusOf(entry, false, true); got != dto.SessionStatusPending {
		t.Fatalf("等待下级的上级应为 pending，实得 %s", got)
	}
	if got := visibleStatusOf(entry, true, true); got != dto.SessionStatusRunning {
		t.Fatalf("自己有回合时仍在跑：%s", got)
	}
	if got := visibleStatusOf(entry, false, false); got != dto.SessionStatusIdle {
		t.Fatalf("没有下级在跑时应是 idle：%s", got)
	}
	h, graph := lineageHarness(t)
	h.server.statusLedger = sessionstatus.NewTable("")
	graph.PutEdge(dto.SessionPointerEdge{ParentID: "parent-1", ChildID: "child-1", Active: true})
	h.server.statusLedger.NoteChat("child-1", true, true, "")
	if running := h.server.runningChildrenOf("parent-1"); len(running) != 1 || running[0] != "child-1" {
		t.Fatalf("runningChildrenOf 应从图索引与账本推导，实得 %v", running)
	}
}

type fakeLauncher struct {
	launches atomic.Int32
}

func (f *fakeLauncher) Launch(_ context.Context, _ apphub.LaunchRequest) error {
	f.launches.Add(1)
	return nil
}

// TestSubagentListReportsLiveAndTerminalTurnStatus（P0-1）：
// execution.subagent_list 必须返回下级真实的运行态（turn_active -> running/progressing）
// 与回合终态（completed/failed/interrupted），不再恒为 TurnUnknown。
func TestSubagentListReportsLiveAndTerminalTurnStatus(t *testing.T) {
	h, graph := lineageHarness(t)
	mustPut(t, h.index, contracthub.SessionEntry{
		SessionID: "parent-1", State: contracthub.SessionStateActive,
		UpdatedAt: fixedNow, LastActiveAt: fixedNow, Title: "父会话",
	})
	mustPut(t, h.index, contracthub.SessionEntry{
		SessionID: "child-1", State: contracthub.SessionStateActive,
		UpdatedAt: fixedNow, LastActiveAt: fixedNow, Title: "子会话", IsSubsession: true,
	})
	graph.PutEdge(dto.SessionPointerEdge{ParentID: "parent-1", ChildID: "child-1", Active: true, MilestoneID: "ms-1"})
	graph.PutProvenance("child-1", dto.SessionProvenance{Parents: []string{"parent-1"}})
	c := h.dialAndHello()

	// 1. 回合开始：即使没有 statusLedger，residency 的 turn_active 也必须让 Status=running、LastTurnStatus=progressing。
	h.server.residency.NoteTurnEvent("child-1", contracthub.HostEventTurnStarted, json.RawMessage(`{"turn_id":"t-1"}`))
	res := decodeResult[contracthub.SubagentListResult](t, c.mustRequest(contracthub.MethodExecutionSubagentList, map[string]any{
		"session_id": "parent-1",
	}))
	if len(res.Subsessions) != 1 {
		t.Fatalf("期望 1 条子会话，实得 %+v", res.Subsessions)
	}
	if res.Subsessions[0].Status != dto.SessionStatusRunning || res.Subsessions[0].LastTurnStatus != dto.TurnProgressing {
		t.Fatalf("回合进行中期望 status=running last_turn=progressing，实得 status=%s last_turn=%s",
			res.Subsessions[0].Status, res.Subsessions[0].LastTurnStatus)
	}

	// 2. 回合正常完成：Status=idle、LastTurnStatus=completed。
	h.server.residency.NoteTurnEvent("child-1", contracthub.HostEventTurnCompleted, json.RawMessage(`{"turn_id":"t-1"}`))
	res = decodeResult[contracthub.SubagentListResult](t, c.mustRequest(contracthub.MethodExecutionSubagentList, map[string]any{
		"session_id": "parent-1",
	}))
	if res.Subsessions[0].Status != dto.SessionStatusIdle || res.Subsessions[0].LastTurnStatus != dto.TurnCompleted {
		t.Fatalf("回合完成后期望 status=idle last_turn=completed，实得 status=%s last_turn=%s",
			res.Subsessions[0].Status, res.Subsessions[0].LastTurnStatus)
	}

	// 3. 回合失败：LastTurnStatus=failed。
	h.server.residency.NoteTurnEvent("child-1", contracthub.HostEventTurnStarted, json.RawMessage(`{"turn_id":"t-2"}`))
	h.server.residency.NoteTurnEvent("child-1", contracthub.HostEventTurnFailed, json.RawMessage(`{"turn_id":"t-2"}`))
	res = decodeResult[contracthub.SubagentListResult](t, c.mustRequest(contracthub.MethodExecutionSubagentList, map[string]any{
		"session_id": "parent-1",
	}))
	if res.Subsessions[0].LastTurnStatus != dto.TurnFailed {
		t.Fatalf("回合失败后期望 last_turn=failed，实得 %s", res.Subsessions[0].LastTurnStatus)
	}
}

// TestSessionArchiveAuthorizesHostAndClosesGraphWithoutWake（P0-2）：
// 1. 宿主连接归档非直接下级必须回 SESSION_NOT_FOUND；
// 2. 归档休眠下级不触发 Wake，解除父拓扑边与子溯源并释放每父配额。
func TestSessionArchiveAuthorizesHostAndClosesGraphWithoutWake(t *testing.T) {
	graph := apphub.NewSessionGraph(nil, nil)
	launcher := &fakeLauncher{}
	opts := Options{
		Index:                  apphub.NewMemoryIndex(),
		Leases:                 apphub.NewMemoryLeases(),
		Now:                    func() time.Time { return fixedNow },
		Graph:                  graph,
		Launcher:               launcher,
		ChildSpawnMaxPerParent: 1,
	}
	h := newHarnessWithOptions(t, opts)
	parent := registerLineageHost(t, h, "parent-1", 1)
	stranger := registerLineageHost(t, h, "stranger-1", 1)

	// parent-1 建档 child-1（休眠，未拉起宿主），占满配额 1。
	created := parent.request(contracthub.MethodSessionCreate, map[string]any{
		"session_id": "child-1",
		"child":      map[string]any{"kind": "subagent", "title": "子1"},
	})
	if created.Error != nil {
		t.Fatalf("建档失败：%+v", created.Error)
	}

	// 非直接上级尝试归档 → 必须回 SESSION_NOT_FOUND。
	denied := stranger.request(contracthub.MethodSessionArchive, map[string]any{
		"session_id": "child-1",
	})
	if denied.Error == nil || denied.Error.Code != contracthub.ErrCodeSessionNotFound {
		t.Fatalf("非直接上级归档必须回 SESSION_NOT_FOUND，实得 %+v", denied.Error)
	}

	// 直接上级归档休眠 child-1 → 成功、不 Wake、解除边并释放配额。
	archived := parent.request(contracthub.MethodSessionArchive, map[string]any{
		"session_id": "child-1",
	})
	if archived.Error != nil {
		t.Fatalf("直接上级归档休眠下级失败：%+v", archived.Error)
	}
	if launcher.launches.Load() != 0 {
		t.Fatalf("归档休眠会话不得触发 Wake，实测 Launch=%d", launcher.launches.Load())
	}
	if got := graph.ChildrenOf("parent-1"); len(got) != 0 {
		t.Fatalf("归档后父拓扑边应解除，实得 %+v", got)
	}
	if got := graph.ParentsOf("child-1"); len(got) != 0 {
		t.Fatalf("归档后子溯源应移除，实得 %+v", got)
	}

	// 配额已释放：parent-1 现在可以再派一个下级。
	second := parent.request(contracthub.MethodSessionCreate, map[string]any{
		"session_id": "child-2",
		"child":      map[string]any{"kind": "subagent", "title": "子2"},
	})
	if second.Error != nil {
		t.Fatalf("归档释放配额后应允许再次派发，实得 %+v", second.Error)
	}
}

// TestExplicitEvictRefusesPendingParentAndEnrichShowsSubsessionAlive（P0-3）：
// runningChildrenOf 合并 residency turn_active；evictLocked/enrich/evictableCount 统一包含 subsession_alive。
func TestExplicitEvictRefusesPendingParentAndEnrichShowsSubsessionAlive(t *testing.T) {
	h, graph := lineageHarness(t)
	graph.PutProvenance("child-1", dto.SessionProvenance{Parents: []string{"parent-1"}})
	graph.PutEdge(dto.SessionPointerEdge{ParentID: "parent-1", ChildID: "child-1", Active: true})
	registerLineageHost(t, h, "parent-1", 1)
	registerLineageHost(t, h, "child-1", 1)
	// 不装配 statusLedger，仅由 residency 收到 turn.started。
	h.server.residency.NoteTurnEvent("child-1", contracthub.HostEventTurnStarted, json.RawMessage(`{"turn_id":"t-1"}`))

	c := h.dialAndHello()
	// 1. 显式 session.evict 不得淘汰 pending 父会话。
	evictReply := c.request(contracthub.MethodSessionEvict, map[string]any{"session_id": "parent-1"})
	if evictReply.Error == nil || evictReply.Error.Code != contracthub.ErrCodeSessionBusy {
		t.Fatalf("显式 session.evict 不得淘汰 pending 父会话，实得 %+v", evictReply.Error)
	}

	// 2. session.list（经 enrich + enrichStatusFacts）必须包含 subsession_alive 与 pending。
	list := decodeResult[sessionListResult](t, c.mustRequest(contracthub.MethodSessionList, map[string]any{}))
	var foundParent *contracthub.SessionEntry
	for i := range list.Sessions {
		if list.Sessions[i].SessionID == "parent-1" {
			foundParent = &list.Sessions[i]
			break
		}
	}
	if foundParent == nil {
		t.Fatal("session.list 缺少 parent-1")
	}
	if foundParent.Status != dto.SessionStatusPending {
		t.Fatalf("parent-1 状态应为 pending，实得 %s", foundParent.Status)
	}
	hasAlive := false
	for _, r := range foundParent.BusyReasons {
		if r == contracthub.BusyReasonSubsessionAlive {
			hasAlive = true
		}
	}
	if !hasAlive {
		t.Fatalf("parent-1 的 BusyReasons 必须包含 subsession_alive，实得 %v", foundParent.BusyReasons)
	}

	// 3. board.state 的 Evictable 不得把 pending 父会话算作可淘汰。
	state := decodeResult[boardStateResult](t, c.mustRequest(contracthub.MethodBoardState, map[string]any{}))
	if state.Evictable != 0 {
		t.Fatalf("parent-1(pending) 与 child-1(turn_active) 都不可淘汰，Evictable 应为 0，实得 %d", state.Evictable)
	}
}

type fakeWorkspaceBinder struct {
	mu       sync.Mutex
	bindings map[string]string
}

func newFakeWorkspaceBinder() *fakeWorkspaceBinder {
	return &fakeWorkspaceBinder{bindings: map[string]string{}}
}

func (f *fakeWorkspaceBinder) BindSessionWorkspace(_ context.Context, sessionID, workspaceID string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if workspaceID == "" {
		delete(f.bindings, sessionID)
		return nil
	}
	f.bindings[sessionID] = workspaceID
	return nil
}

func (f *fakeWorkspaceBinder) SessionWorkspace(_ context.Context, sessionID string) (string, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	ws, ok := f.bindings[sessionID]
	return ws, ok
}

// TestChildCreateInheritsParentWorkspaceID（P1-4）：
// session.create 带 child 且 workspace_id 为空时，必须自动继承父会话的 WorkspaceID。
func TestChildCreateInheritsParentWorkspaceID(t *testing.T) {
	graph := apphub.NewSessionGraph(nil, nil)
	binder := newFakeWorkspaceBinder()
	_ = binder.BindSessionWorkspace(context.Background(), "parent-1", "ws-parent-42")
	opts := Options{
		Index:           apphub.NewMemoryIndex(),
		Leases:          apphub.NewMemoryLeases(),
		Now:             func() time.Time { return fixedNow },
		Graph:           graph,
		WorkspaceBinder: binder,
	}
	h := newHarnessWithOptions(t, opts)
	parent := registerLineageHost(t, h, "parent-1", 1)

	reply := parent.request(contracthub.MethodSessionCreate, map[string]any{
		"session_id": "child-inherit",
		"child":      map[string]any{"kind": "subagent", "title": "继承工作区"},
	})
	if reply.Error != nil {
		t.Fatalf("建档失败：%+v", reply.Error)
	}
	res := decodeResult[contracthub.SessionCreateResult](t, reply)
	if res.WorkspaceID != "ws-parent-42" {
		t.Fatalf("回执 WorkspaceID 应继承父工作区 ws-parent-42，实得 %q", res.WorkspaceID)
	}
	if got, ok := binder.SessionWorkspace(context.Background(), "child-inherit"); !ok || got != "ws-parent-42" {
		t.Fatalf("绑定表应写入 child-inherit -> ws-parent-42，实得 %q (ok=%v)", got, ok)
	}
}

// TestChildCreateConcurrentQuotaDoesNotOversell（P1-7）：
// 同一父会话并发发起多个 session.create{child} 时，父会话粒度锁必须保证总成功数不超过配额。
func TestChildCreateConcurrentQuotaDoesNotOversell(t *testing.T) {
	graph := apphub.NewSessionGraph(nil, nil)
	opts := Options{
		Index:                  apphub.NewMemoryIndex(),
		Leases:                 apphub.NewMemoryLeases(),
		Now:                    func() time.Time { return fixedNow },
		Graph:                  graph,
		ChildSpawnMaxPerParent: 2,
	}
	h := newHarnessWithOptions(t, opts)
	parent := registerLineageHost(t, h, "parent-1", 1)

	// 直接并发调用 handleSessionCreate（共享同一宿主连接身份），避免单连接串行掩盖并发竞争。
	const workers = 8
	var (
		wg        sync.WaitGroup
		succeeded atomic.Int32
		busy      atomic.Int32
	)
	parentConn, _, ok := h.server.hostConn("parent-1")
	if !ok {
		t.Fatal("parent-1 未绑定连接")
	}
	_ = parent
	start := make(chan struct{})
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			<-start
			raw, _ := json.Marshal(map[string]any{
				"session_id": "child-conc-" + string(rune('a'+idx)),
				"child":      map[string]any{"kind": "subagent"},
			})
			_, err := handleSessionCreate(context.Background(), h.server, parentConn, contracthub.Frame{
				Method: contracthub.MethodSessionCreate,
				Params: raw,
			})
			if err == nil {
				succeeded.Add(1)
			} else if err.Code == contracthub.ErrCodeSessionBusy {
				busy.Add(1)
			} else {
				t.Errorf("worker %d 收到非预期错误：%+v", idx, err)
			}
		}(i)
	}
	close(start)
	wg.Wait()
	if succeeded.Load() != 2 || busy.Load() != workers-2 {
		t.Fatalf("配额=2 并发 %d 次：期望成功 2 / 拒绝 %d，实得成功 %d / 拒绝 %d",
			workers, workers-2, succeeded.Load(), busy.Load())
	}
}

type fakeDotRegistry struct {
	apphub.DotRegistry
	bySession map[string]dto.DotView
}

func (f *fakeDotRegistry) BySession(_ context.Context, sessionID string) (dto.DotView, bool, error) {
	v, ok := f.bySession[sessionID]
	return v, ok, nil
}

type fakeDotPointers struct {
	apphub.DotSessionPointers
	allowed map[string]map[string]bool // dotID -> workerSessionID -> ok
}

func (f *fakeDotPointers) Authorize(_ context.Context, dotID, sessionID, _ string) (dto.DotPointerView, error) {
	if f.allowed[dotID][sessionID] {
		return dto.DotPointerView{SessionID: sessionID}, nil
	}
	return dto.DotPointerView{}, apphub.ErrSessionNotFound
}

// TestDotMasterConnectionMayTurnOnLedgerWorker（P1-9 / plan §4.6）：
// Dot 管家宿主连接可以驱动自己派工账本名下的 Worker，不能驱动账本之外的陌生会话。
func TestDotMasterConnectionMayTurnOnLedgerWorker(t *testing.T) {
	graph := apphub.NewSessionGraph(nil, nil)
	dots := &fakeDotRegistry{
		bySession: map[string]dto.DotView{
			"dot-master-1": {ID: "dot-alpha"},
		},
	}
	pointers := &fakeDotPointers{
		allowed: map[string]map[string]bool{
			"dot-alpha": {"worker-1": true},
		},
	}
	opts := Options{
		Index:       apphub.NewMemoryIndex(),
		Leases:      apphub.NewMemoryLeases(),
		Now:         func() time.Time { return fixedNow },
		Graph:       graph,
		Dots:        dots,
		DotPointers: pointers,
	}
	h := newHarnessWithOptions(t, opts)
	master := registerLineageHost(t, h, "dot-master-1", 1)
	registerLineageHost(t, h, "worker-1", 1)
	registerLineageHost(t, h, "stranger-worker", 1)

	okReply := master.request(contracthub.MethodTurnOn, map[string]any{
		"session_id": "worker-1",
		"input":      map[string]any{"text": "继续派工任务"},
	})
	if okReply.Error != nil {
		t.Fatalf("Dot 管家驱动账本名下 Worker 应放行，实得 %+v", okReply.Error)
	}

	deniedReply := master.request(contracthub.MethodTurnOn, map[string]any{
		"session_id": "stranger-worker",
		"input":      map[string]any{"text": "越界驱动"},
	})
	if deniedReply.Error == nil || deniedReply.Error.Code != contracthub.ErrCodeSessionNotFound {
		t.Fatalf("Dot 管家驱动非名下会话必须回 SESSION_NOT_FOUND，实得 %+v", deniedReply.Error)
	}
}

type lineageFakeDataDeleter struct {
	mu      sync.Mutex
	deleted []string
}

func (f *lineageFakeDataDeleter) DeleteSessionData(_ context.Context, sessionID string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.deleted = append(f.deleted, sessionID)
	return nil
}

// TestParentDeleteCascadesDepthFirst（P1-9 / plan §4.6）：
// 删除父会话时按图深度优先先收掉所有后代（grand-1 → child-1 → parent-1），
// 解除图边并删除全部索引行与存储数据。
func TestParentDeleteCascadesDepthFirst(t *testing.T) {
	graph := apphub.NewSessionGraph(nil, nil)
	deleter := &lineageFakeDataDeleter{}
	opts := Options{
		Index:              apphub.NewMemoryIndex(),
		Leases:             apphub.NewMemoryLeases(),
		Now:                func() time.Time { return fixedNow },
		Graph:              graph,
		SessionDataDeleter: deleter,
	}
	h := newHarnessWithOptions(t, opts)
	for _, id := range []string{"parent-1", "child-1", "grand-1"} {
		mustPut(t, h.index, contracthub.SessionEntry{
			SessionID:    id,
			State:        contracthub.SessionStateDormant,
			UpdatedAt:    fixedNow,
			LastActiveAt: fixedNow,
			IsSubsession: id != "parent-1",
		})
	}
	graph.PutEdge(dto.SessionPointerEdge{ParentID: "parent-1", ChildID: "child-1", Active: true})
	graph.PutProvenance("child-1", dto.SessionProvenance{Parents: []string{"parent-1"}})
	graph.PutEdge(dto.SessionPointerEdge{ParentID: "child-1", ChildID: "grand-1", Active: true})
	graph.PutProvenance("grand-1", dto.SessionProvenance{Parents: []string{"child-1"}})

	c := h.dialAndHello()
	reply := c.request(contracthub.MethodSessionDelete, map[string]any{"session_id": "parent-1"})
	if reply.Error != nil {
		t.Fatalf("删除父会话失败：%+v", reply.Error)
	}
	// 验证深度优先顺序：grand-1 先于 child-1 先于 parent-1。
	wantOrder := []string{"grand-1", "child-1", "parent-1"}
	if len(deleter.deleted) != len(wantOrder) {
		t.Fatalf("级联删除顺序 = %v，want %v", deleter.deleted, wantOrder)
	}
	for i, want := range wantOrder {
		if deleter.deleted[i] != want {
			t.Fatalf("级联删除第 %d 位 = %q，want %q（全序 %v）", i, deleter.deleted[i], want, deleter.deleted)
		}
	}
	for _, id := range wantOrder {
		if _, err := h.index.Get(context.Background(), id); err == nil {
			t.Fatalf("级联删除后索引行 %q 仍存在", id)
		}
	}
	if len(graph.ChildrenOf("parent-1")) != 0 || len(graph.ChildrenOf("child-1")) != 0 {
		t.Fatalf("级联删除后图边应全部解除")
	}
}

type staticStoreScanner struct {
	sessions []apphub.StoreSession
}

func (s *staticStoreScanner) ScanSessions(_ context.Context) (apphub.StoreScan, error) {
	return apphub.StoreScan{Sessions: append([]apphub.StoreSession(nil), s.sessions...)}, nil
}

// TestSubsessionAliveSurvivesReindex（P0-3 & P1-9 / plan §4.6）：
// hub 重启经 Reindex 重建图索引后，若下级仍有活跃回合（或重启恢复的活跃工作），
// 上级必须恢复 pending 与 subsession_alive，且显式 session.evict 与 LRU 均不得淘汰它。
func TestSubsessionAliveSurvivesReindex(t *testing.T) {
	index := apphub.NewMemoryIndex()
	graph := apphub.NewSessionGraph(nil, nil)
	scanner := &staticStoreScanner{
		sessions: []apphub.StoreSession{
			{
				SessionID: "parent-1",
				Title:     "父会话",
				UpdatedAt: fixedNow,
				Topology: dto.SessionTopologyView{
					Edges: []dto.SessionPointerEdge{
						{PointerID: "ptr-1", ParentID: "parent-1", ChildID: "child-1", Active: true},
					},
				},
			},
			{
				SessionID:    "child-1",
				Title:        "子会话",
				UpdatedAt:    fixedNow,
				IsSubsession: true,
				Parents:      []string{"parent-1"},
			},
		},
	}
	report, err := apphub.Reindex(context.Background(), apphub.ReindexOptions{
		Scanner: scanner,
		Index:   index,
		Graph:   graph,
		Now:     func() time.Time { return fixedNow },
	})
	if err != nil || report.GraphEdges != 1 {
		t.Fatalf("Reindex 失败：err=%v report=%+v", err, report)
	}

	opts := Options{
		Index:  index,
		Leases: apphub.NewMemoryLeases(),
		Now:    func() time.Time { return fixedNow },
		Graph:  graph,
	}
	h := newHarnessWithOptions(t, opts)
	// 模拟重启后父子宿主重新注册，且子会话仍在跑回合。
	registerLineageHost(t, h, "parent-1", 2)
	registerLineageHost(t, h, "child-1", 2)
	h.server.residency.NoteTurnEvent("child-1", contracthub.HostEventTurnStarted, json.RawMessage(`{"turn_id":"t-after-restart"}`))

	c := h.dialAndHello()
	// 1. session.list 中 parent-1 必须是 pending 且带 subsession_alive。
	list := decodeResult[sessionListResult](t, c.mustRequest(contracthub.MethodSessionList, map[string]any{}))
	var parentEntry *contracthub.SessionEntry
	for i := range list.Sessions {
		if list.Sessions[i].SessionID == "parent-1" {
			parentEntry = &list.Sessions[i]
			break
		}
	}
	if parentEntry == nil || parentEntry.Status != dto.SessionStatusPending {
		t.Fatalf("Reindex 后 parent-1 应恢复 pending，实得 %+v", parentEntry)
	}
	hasAlive := false
	for _, r := range parentEntry.BusyReasons {
		if r == contracthub.BusyReasonSubsessionAlive {
			hasAlive = true
		}
	}
	if !hasAlive {
		t.Fatalf("Reindex 后 parent-1 必须带 subsession_alive，实得 %v", parentEntry.BusyReasons)
	}

	// 2. 显式 session.evict 不得淘汰 parent-1。
	evictReply := c.request(contracthub.MethodSessionEvict, map[string]any{"session_id": "parent-1"})
	if evictReply.Error == nil || evictReply.Error.Code != contracthub.ErrCodeSessionBusy {
		t.Fatalf("Reindex 后显式淘汰 pending 父会话必须被拒（SESSION_BUSY），实得 %+v", evictReply.Error)
	}
}

type blockingWakeLauncher struct {
	started chan struct{}
	release chan struct{}
}

func (b *blockingWakeLauncher) Launch(ctx context.Context, _ apphub.LaunchRequest) error {
	close(b.started)
	select {
	case <-b.release:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func TestHostConnectionTurnOnWakeDoesNotStarveOtherHostFrames(t *testing.T) {
	graph := apphub.NewSessionGraph(nil, nil)
	launcher := &blockingWakeLauncher{
		started: make(chan struct{}),
		release: make(chan struct{}),
	}
	var releaseOnce sync.Once
	release := func() { releaseOnce.Do(func() { close(launcher.release) }) }
	t.Cleanup(release)

	opts := Options{
		Index:       apphub.NewMemoryIndex(),
		Leases:      apphub.NewMemoryLeases(),
		Push:        apphub.NewFanout(apphub.FanoutOptions{}),
		Now:         func() time.Time { return fixedNow },
		Graph:       graph,
		Launcher:    launcher,
		WakeTimeout: 3 * time.Second,
	}
	h := newHarnessWithOptions(t, opts)
	parent := registerLineageHost(t, h, "parent-1", 1)
	mustPut(t, h.index, contracthub.SessionEntry{
		SessionID: "child-dormant", State: contracthub.SessionStateDormant,
		UpdatedAt: fixedNow, LastActiveAt: fixedNow, IsSubsession: true,
	})
	graph.PutEdge(dto.SessionPointerEdge{ParentID: "parent-1", ChildID: "child-dormant", Active: true})
	graph.PutProvenance("child-dormant", dto.SessionProvenance{Parents: []string{"parent-1"}})

	turnFrame, err := contracthub.NewRequestFrame("turn-wake-1", contracthub.MethodTurnOn, map[string]any{
		"session_id": "child-dormant",
		"input":      map[string]any{"text": "wake"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := parent.writer.WriteFrame(turnFrame); err != nil {
		t.Fatal(err)
	}
	select {
	case <-launcher.started:
	case <-time.After(2 * time.Second):
		t.Fatal("Wake did not invoke launcher in time")
	}

	// While turn.on's Wake is blocked, send host.event.publish on the SAME parent connection.
	// It must receive its reply quickly without waiting for Wake/waitBind to finish.
	pubReplyCh := make(chan contracthub.Frame, 1)
	go func() {
		pubReplyCh <- parent.request(contracthub.MethodHostEventPublish, contracthub.HostEventPublishParams{
			UPID: hostRun("parent-1", 1, fixedNow.Add(-time.Minute)),
			Events: []contracthub.HostLiveEvent{{
				Kind: contracthub.HostEventNotice,
				At:   fixedNow,
			}},
		})
	}()
	select {
	case pubReply := <-pubReplyCh:
		if pubReply.Error != nil {
			t.Fatalf("host.event.publish failed while turn.on waking child: %+v", pubReply.Error)
		}
	case <-time.After(800 * time.Millisecond):
		release()
		t.Fatal("host.event.publish starved on parent connection while turn.on was waking child")
	}
	release()
	// Drain turn-wake-1 reply so connection closes cleanly.
	_, _ = parent.reader.ReadFrame()
}

// TestSessionArchiveRemovesSubsessionProjectionRow 防止归档/job_close 后父会话的
// entry.Subsessions 残留空壳幽灵行（会继续出现在 execution.subagent_list）。
func TestSessionArchiveRemovesSubsessionProjectionRow(t *testing.T) {
	h, graph := lineageHarness(t)
	parent := registerLineageHost(t, h, "parent-1", 1)

	created := parent.request(contracthub.MethodSessionCreate, map[string]any{
		"session_id": "child-1",
		"child":      map[string]any{"kind": "subagent", "title": "子1"},
	})
	if created.Error != nil {
		t.Fatalf("建档失败：%+v", created.Error)
	}

	// 模拟子宿主注册时带 parent block：这会向 parent-1 写入 entry.Subsessions 投影行。
	child := h.dialAndHello()
	child.mustRequest(contracthub.MethodHostRegister, map[string]any{
		"upid": hostRun("child-1", 1, fixedNow.Add(-time.Minute)),
		"parent": map[string]any{
			"sub_id":      "child-1",
			"parent_upid": hostRun("parent-1", 1, fixedNow.Add(-time.Minute)).Key(),
		},
	})
	// 响应 hub 转发给 child-1 的 session.archive 请求，模拟真实下级宿主在线归档回执。
	doneServe := make(chan struct{})
	defer close(doneServe)
	go func() {
		for {
			select {
			case <-doneServe:
				return
			default:
			}
			f, err := child.next(3 * time.Second)
			if err != nil {
				return
			}
			if f.IsRequest() {
				reply, _ := contracthub.NewResultFrame(f.ID, map[string]any{"archived": true})
				_ = child.writer.WriteFrame(reply)
			}
		}
	}()

	// 归档 child-1（模拟 job_close）。
	archived := parent.request(contracthub.MethodSessionArchive, map[string]any{
		"session_id": "child-1",
	})
	if archived.Error != nil {
		t.Fatalf("归档下级失败：%+v", archived.Error)
	}
	if got := graph.ChildrenOf("parent-1"); len(got) != 0 {
		t.Fatalf("归档后图边应为空，实得 %+v", got)
	}

	// 前端读取 execution.subagent_list，不得残留 child-1 的幽灵行。
	front := h.dialAndHello()
	listReply := front.mustRequest(contracthub.MethodExecutionSubagentList, map[string]any{
		"session_id": "parent-1",
	})
	var listed contracthub.SubagentListResult
	if err := json.Unmarshal(listReply.Result, &listed); err != nil {
		t.Fatalf("decode SubagentListResult: %v", err)
	}
	if len(listed.Subsessions) != 0 {
		t.Fatalf("归档后 execution.subagent_list 不得残留幽灵行，实得 %+v", listed.Subsessions)
	}
}
