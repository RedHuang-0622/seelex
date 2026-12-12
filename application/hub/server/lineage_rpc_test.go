package server

import (
	"context"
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
