package server

import (
	"context"
	"reflect"
	"strings"
	"testing"
	"time"

	apphub "github.com/RedHuang-0622/seelex/application/hub"
	"github.com/RedHuang-0622/seelex/contract/dto"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
)

// TestSubagentListMergesGraphChildren 是 B6-2 的红转绿判据：图索引里的在册子会话
// 必须出现在 execution.subagent_list 的回执里（B8 代理树与作业表的数据源），且与
// 索引投影里的同一行按会话身份合并成一条——不是两条。
func TestSubagentListMergesGraphChildren(t *testing.T) {
	h, graph := lineageHarness(t)
	graph.PutEdge(dto.SessionPointerEdge{
		ParentID: "parent-1", ChildID: "child-1", MilestoneID: "ms-render", Active: true,
	})
	mustPut(t, h.index, contracthub.SessionEntry{
		SessionID: "parent-1", State: contracthub.SessionStateActive,
		Title: "上级", UpdatedAt: fixedNow, LastActiveAt: fixedNow,
		// 索引投影里已有同一子会话的一行（旧形状没有里程碑）：合并后只留一条。
		Subsessions: []contracthub.SubsessionSummary{{
			SubsessionIdentity: contracthub.SubsessionIdentity{SubID: "child-1"},
			SessionID:          "child-1",
		}},
	})
	mustPut(t, h.index, contracthub.SessionEntry{
		SessionID: "child-1", State: contracthub.SessionStateActive,
		Title: "渲染实现", UpdatedAt: fixedNow, LastActiveAt: fixedNow,
	})
	c := h.dialAndHello()
	reply := c.mustRequest(contracthub.MethodExecutionSubagentList,
		map[string]any{"session_id": "parent-1"})
	result := decodeResult[contracthub.SubagentListResult](t, reply)
	if len(result.Subsessions) != 1 {
		t.Fatalf("subsessions=%d want 1（图与投影同一条必须合并）：%s", len(result.Subsessions), mustJSON(result))
	}
	child := result.Subsessions[0]
	if child.SessionID != "child-1" || child.SubID != "child-1" {
		t.Fatalf("身份段 = %+v，期望 child-1", child)
	}
	if child.MilestoneID != "ms-render" {
		t.Fatalf("MilestoneID = %q，期望取图里的 ms-render", child.MilestoneID)
	}
	if child.Title != "渲染实现" {
		t.Fatalf("Title = %q，期望索引行里的标题", child.Title)
	}
}

// TestSubagentListCarriesRoleFromGraphLaunch 钉住 role（Agent Profile id）从图索引的
// Launch 读回来：索引投影是内存态（`eviction.go`），「刚派发还没注册」与「hub 重启
// /reindex 之后」这两个窗口里投影行的 role 必空，而派发时 `session.create{child}`
// 已经把 profile 写进 provenance（methods.go）——那一格就是 hub 侧唯一的权威来源。
// 丢了它，右栏信息卡的「角色」永远是一片空白。
func TestSubagentListCarriesRoleFromGraphLaunch(t *testing.T) {
	h, graph := lineageHarness(t)
	graph.PutProvenance("child-1", dto.SessionProvenance{
		Parents: []string{"parent-1"},
		Launch:  &dto.SessionLaunch{Profile: "backend-coding"},
	})
	mustPut(t, h.index, contracthub.SessionEntry{
		SessionID: "parent-1", State: contracthub.SessionStateActive,
		Title: "上级", UpdatedAt: fixedNow, LastActiveAt: fixedNow,
	})
	c := h.dialAndHello()
	reply := c.mustRequest(contracthub.MethodExecutionSubagentList, map[string]any{"session_id": "parent-1"})
	result := decodeResult[contracthub.SubagentListResult](t, reply)
	if len(result.Subsessions) != 1 {
		t.Fatalf("subsessions=%d want 1：%s", len(result.Subsessions), mustJSON(result))
	}
	if got := result.Subsessions[0].Role; got != "backend-coding" {
		t.Fatalf("Role = %q，期望 backend-coding（图里 Launch.Profile 是 role 的权威来源）", got)
	}
}

// TestSubagentListKeepsIndexRoleWhenLaunchEmpty 钉住「非空才覆盖」：索引投影那一行
// 已经带 role 时，图里的空 Launch（老档案 / 没记 profile 的边）不得把它抹成空。
func TestSubagentListKeepsIndexRoleWhenLaunchEmpty(t *testing.T) {
	h, graph := lineageHarness(t)
	graph.PutEdge(dto.SessionPointerEdge{
		ParentID: "parent-1", ChildID: "child-1", MilestoneID: "ms-render", Active: true,
	})
	// 空 Launch：档案里没有 profile。
	graph.PutProvenance("child-1", dto.SessionProvenance{Parents: []string{"parent-1"}})
	mustPut(t, h.index, contracthub.SessionEntry{
		SessionID: "parent-1", State: contracthub.SessionStateActive,
		Title: "上级", UpdatedAt: fixedNow, LastActiveAt: fixedNow,
		Subsessions: []contracthub.SubsessionSummary{{
			SubsessionIdentity: contracthub.SubsessionIdentity{SubID: "child-1", Role: "backend-coding"},
			SessionID:          "child-1",
		}},
	})
	c := h.dialAndHello()
	reply := c.mustRequest(contracthub.MethodExecutionSubagentList, map[string]any{"session_id": "parent-1"})
	result := decodeResult[contracthub.SubagentListResult](t, reply)
	if len(result.Subsessions) != 1 {
		t.Fatalf("subsessions=%d want 1：%s", len(result.Subsessions), mustJSON(result))
	}
	if got := result.Subsessions[0].Role; got != "backend-coding" {
		t.Fatalf("Role = %q，期望保留索引行里的 backend-coding（非空才覆盖）", got)
	}
}

type milestoneFakeTopology struct {
	milestones []dto.SessionMilestone
}

func (f milestoneFakeTopology) ListTopo(context.Context, string) ([]dto.SessionPointerEdge, error) {
	return nil, nil
}

func (f milestoneFakeTopology) ReadProvenance(context.Context, string) (dto.SessionProvenance, error) {
	return dto.SessionProvenance{}, nil
}

func (f milestoneFakeTopology) WriteTopo(context.Context, string, dto.SessionTopologyChange) error {
	return nil
}

func (f milestoneFakeTopology) RemoveParent(context.Context, string, string) error {
	return nil
}

func (f milestoneFakeTopology) ListMilestones(context.Context, string) ([]dto.SessionMilestone, error) {
	return f.milestones, nil
}

func TestSubagentListIncludesTopologyMilestones(t *testing.T) {
	graph := apphub.NewSessionGraph(milestoneFakeTopology{
		milestones: []dto.SessionMilestone{
			{ID: "m-research", Title: "调研阶段", DependsOn: []string{"m-init"}, Status: "running"},
		},
	}, nil)
	h := newHarnessWithOptions(t, Options{
		Index:  apphub.NewMemoryIndex(),
		Leases: apphub.NewMemoryLeases(),
		Now:    func() time.Time { return fixedNow },
		Graph:  graph,
	})
	mustPut(t, h.index, contracthub.SessionEntry{
		SessionID: "parent-ms", State: contracthub.SessionStateActive,
		Title: "上级", UpdatedAt: fixedNow, LastActiveAt: fixedNow,
	})
	c := h.dialAndHello()
	reply := c.mustRequest(contracthub.MethodExecutionSubagentList, map[string]any{"session_id": "parent-ms"})
	result := decodeResult[contracthub.SubagentListResult](t, reply)
	if len(result.Milestones) != 1 || result.Milestones[0].ID != "m-research" || result.Milestones[0].Title != "调研阶段" {
		t.Fatalf("Milestones = %+v, want m-research(调研阶段)", result.Milestones)
	}
	if len(result.Milestones[0].DependsOn) != 1 || result.Milestones[0].DependsOn[0] != "m-init" {
		t.Fatalf("DependsOn = %+v, want [m-init]", result.Milestones[0].DependsOn)
	}
}

// 本文件是 `execution.subagent_list`（wi-m3-list）的四条判据 + 一条参数判据。
//
// 判据全部打在**真管道的帧**上（harness 的 client），不是打在 Go 方法调用上：
// 这条读面的形状（空列表是 `[]` 不是 `null`、错误码、幂等）都是线上协议事实。

// TestSubagentListReturnsProjectionIdentityAndProgress —— 判据 ①：
// 有子会话的会话 → 逐格身份 + `seq`/`state`，且与 board.state 的 `sessions[].subsessions`
// **同源同形**（同一份索引投影、同一个 `SubsessionSummary` 类型、序列化后逐字相同）。
func TestSubagentListReturnsProjectionIdentityAndProgress(t *testing.T) {
	h := newHarness(t)
	mustPut(t, h.index, contracthub.SessionEntry{
		SessionID:       "session-parent",
		State:           contracthub.SessionStateActive,
		Title:           "带子代理的会话",
		UpdatedAt:       fixedNow,
		LastActiveAt:    fixedNow.Add(-time.Hour),
		SubsessionCount: 2,
		Subsessions: []contracthub.SubsessionSummary{
			{
				SubsessionIdentity: contracthub.SubsessionIdentity{
					SubID: "arch-1", PID: 4242, Epoch: 3, Role: "architect",
					Kind: contracthub.SubsessionKindSubagent, WorkItemID: "wi-m3-list",
				},
				State:     contracthub.SubsessionStateRunning,
				Seq:       7,
				UpdatedAt: atPtr(fixedNow.Add(-time.Minute)),
			},
			{
				SubsessionIdentity: contracthub.SubsessionIdentity{
					SubID: "arch-2", Role: "reviewer", Kind: contracthub.SubsessionKindTeammate,
				},
				// 尚未上报 state / seq：空 = 还没有进度，合法。
			},
		},
	})
	c := h.dialAndHello()
	reply := c.mustRequest(contracthub.MethodExecutionSubagentList,
		map[string]any{"session_id": "session-parent"})
	result := decodeResult[contracthub.SubagentListResult](t, reply)
	if result.SessionID != "session-parent" {
		t.Fatalf("session_id=%q want session-parent", result.SessionID)
	}
	if len(result.Subsessions) != 2 {
		t.Fatalf("subsessions=%d want 2: %s", len(result.Subsessions), mustJSON(result))
	}
	first := result.Subsessions[0]
	if first.SubID != "arch-1" || first.PID != 4242 || first.Epoch != 3 ||
		first.Role != "architect" || first.Kind != contracthub.SubsessionKindSubagent ||
		first.WorkItemID != "wi-m3-list" {
		t.Errorf("subsessions[0] 身份段逐格不符: %+v", first)
	}
	if first.State != contracthub.SubsessionStateRunning || first.Seq != 7 {
		t.Errorf("subsessions[0] 进度段: state=%q seq=%d want running/7", first.State, first.Seq)
	}
	if second := result.Subsessions[1]; second.SubID != "arch-2" || second.Seq != 0 || second.State != "" {
		t.Errorf("subsessions[1]=%+v want arch-2 + 空进度", second)
	}
	// 同源同形：board.state 从同一条索引行带出来的 subsessions 必须逐字相同。
	board := decodeResult[boardStateResult](t, c.mustRequest(contracthub.MethodBoardState, map[string]any{}))
	if len(board.Sessions) != 1 {
		t.Fatalf("board.state sessions=%d want 1", len(board.Sessions))
	}
	if got, want := mustJSON(result.Subsessions), mustJSON(board.Sessions[0].Subsessions); got != want {
		t.Errorf("execution.subagent_list 与 board.state 不同源同形:\n list=%s\n board=%s", got, want)
	}
	t.Logf("execution.subagent_list -> %s", string(reply.Result))
}

// TestSubagentListEmptyIsArrayNotNull —— 判据 ②：没有子进程 → 回 `[]`，不是 `null`。
//
// 断言打在**原始 JSON** 上：解成 Go 值之后 nil 与空切片长得一样，
// 只有原始字节能证明驱动不必多写一个 `null` 分支。
func TestSubagentListEmptyIsArrayNotNull(t *testing.T) {
	h := newHarness(t)
	mustPut(t, h.index, contracthub.SessionEntry{
		SessionID: "session-idle", State: contracthub.SessionStateIdle,
		UpdatedAt: fixedNow, LastActiveAt: fixedNow,
	})
	c := h.dialAndHello()
	reply := c.mustRequest(contracthub.MethodExecutionSubagentList,
		map[string]any{"session_id": "session-idle"})
	if raw := string(reply.Result); !strings.Contains(raw, `"subsessions":[]`) {
		t.Fatalf(`空列表必须回 "subsessions":[]，实得: %s`, raw)
	}
	result := decodeResult[contracthub.SubagentListResult](t, reply)
	if result.Subsessions == nil {
		t.Fatalf("subsessions 是 nil 切片（JSON null）；契约要求非 nil")
	}
	if len(result.Subsessions) != 0 {
		t.Fatalf("subsessions=%d want 0", len(result.Subsessions))
	}
	t.Logf("空列表回执: %s", string(reply.Result))
}

// TestSubagentListUnknownSessionIsSessionNotFound —— 判据 ③：
// 不存在的会话 → `SESSION_NOT_FOUND`（13 个协议码里挑一个，不加第 14 个）。
func TestSubagentListUnknownSessionIsSessionNotFound(t *testing.T) {
	h := newHarness(t)
	c := h.dialAndHello()
	reply := c.request(contracthub.MethodExecutionSubagentList, map[string]any{"session_id": "session-ghost"})
	expectCode(t, reply, contracthub.ErrCodeSessionNotFound)
	if reply.Error.Remedy == "" {
		t.Errorf("SESSION_NOT_FOUND 必须带 remedy（告诉驱动下一步怎么查）")
	}
	if !contracthub.IsKnownErrorCode(reply.Error.Code) {
		t.Errorf("错误码 %q 不在 13 个协议码里", reply.Error.Code)
	}
	t.Logf("不存在的会话 -> %s / remedy=%s", reply.Error.Message, reply.Error.Remedy)
}

// TestSubagentListIsPureReadIdempotent —— 判据 ④：
// 连调两次结果**逐字相同**，且索引行（含 `last_active_at` / `subsession_count` /
// `last_seq` / `subsessions`）一格都没被改动。
func TestSubagentListIsPureReadIdempotent(t *testing.T) {
	h := newHarness(t)
	entry := contracthub.SessionEntry{
		SessionID:       "session-parent",
		State:           contracthub.SessionStateActive,
		UpdatedAt:       fixedNow,
		LastActiveAt:    fixedNow.Add(-2 * time.Hour),
		LastSeq:         19,
		SubsessionCount: 1,
		Subsessions: []contracthub.SubsessionSummary{{
			SubsessionIdentity: contracthub.SubsessionIdentity{SubID: "arch-1", PID: 99, Kind: contracthub.SubsessionKindSubagent},
			State:              contracthub.SubsessionStateRunning,
			Seq:                4,
			UpdatedAt:          atPtr(fixedNow.Add(-time.Hour)),
		}},
	}
	mustPut(t, h.index, entry)
	before, err := h.index.Get(context.Background(), entry.SessionID)
	if err != nil {
		t.Fatalf("Get before: %v", err)
	}
	c := h.dialAndHello()
	first := c.mustRequest(contracthub.MethodExecutionSubagentList, map[string]any{"session_id": entry.SessionID})
	second := c.mustRequest(contracthub.MethodExecutionSubagentList, map[string]any{"session_id": entry.SessionID})
	if string(first.Result) != string(second.Result) {
		t.Fatalf("两次回执不逐字相同:\n 1st=%s\n 2nd=%s", string(first.Result), string(second.Result))
	}
	after, err := h.index.Get(context.Background(), entry.SessionID)
	if err != nil {
		t.Fatalf("Get after: %v", err)
	}
	if !reflect.DeepEqual(before, after) {
		t.Fatalf("读面改动了索引行:\n before=%s\n after =%s", mustJSON(before), mustJSON(after))
	}
	if !after.LastActiveAt.Equal(entry.LastActiveAt) {
		t.Errorf("last_active_at 被读了就更新（%s -> %s）：空闲会话会永远淘汰不掉",
			entry.LastActiveAt, after.LastActiveAt)
	}
	if after.SubsessionCount != entry.SubsessionCount {
		t.Errorf("subsession_count=%d want %d（读面不斥计数器）", after.SubsessionCount, entry.SubsessionCount)
	}
	t.Logf("两次回执逐字相同: %s", string(first.Result))
}

// TestSubagentListRejectsBlankSessionID —— 参数判据：空 session_id 是本地 BAD_FRAME
// （契约里这条读面没有"全部会话"的语义，板子不替驱动猜）。
func TestSubagentListRejectsBlankSessionID(t *testing.T) {
	h := newHarness(t)
	c := h.dialAndHello()
	reply := c.request(contracthub.MethodExecutionSubagentList, map[string]any{"session_id": "   "})
	expectCode(t, reply, LocalCodeBadFrame)
	t.Logf("空 session_id -> %s（%s）", reply.Error.Code, reply.Error.Message)
}
