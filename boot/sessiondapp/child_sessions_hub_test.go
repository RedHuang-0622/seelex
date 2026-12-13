package sessiondapp

// child_sessions_hub_test.go —— B6-2 hub 适配器的红/绿判据（plan §4.8 先红后绿 1–8）。
//
// 判据全部打在端口方法上，用假客户端与真拓扑表存储（t.TempDir）：
//   - Spawn 先 session.create 后 turn.on，child 段带装配读数；
//   - Send 只发 turn.on（不在上级进程里多跑一轮）；
//   - Output 以轮询读到终态即返回；
//   - Close 走 session.archive；
//   - Milestones.Ready 读真拓扑表，未完成的依赖被填进 DependsOn。

import (
	"context"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	toolreg "github.com/RedHuang-0622/seelex/backend/tool/registry"
	"github.com/RedHuang-0622/seelex/contract/dto"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
	"github.com/RedHuang-0622/seelex/store/sessiontopology"
)

// fakeHubCaller 是作业端口到 hub 的假连接：按方法记录调用与透传参数。
type fakeHubCaller struct {
	calls        []string
	createParams contracthub.SessionCreateParams
	turnOn       []contracthub.TurnOnParams
	turnOff      []contracthub.TurnOffParams
	archived     []contracthub.SessionArchiveParams
	// listQueue 按调用次序返回列表回执；用完后重复最后一份。
	listQueue [][]contracthub.SubsessionSummary
	listCalls int
	// snapshotRows 按 sessionID 返回 session.snapshot 的会话行。
	snapshotRows  map[string][]contracthub.ConversationRow
	snapshotCalls []contracthub.SessionSnapshotParams
}

func (f *fakeHubCaller) Call(method string, params, out any) error {
	f.calls = append(f.calls, method)
	switch method {
	case contracthub.MethodSessionCreate:
		p := params.(contracthub.SessionCreateParams)
		f.createParams = p
		result := out.(*contracthub.SessionCreateResult)
		result.Session = contracthub.SessionEntry{SessionID: "child-1", Title: p.Title}
		result.Created = true
	case contracthub.MethodTurnOn:
		f.turnOn = append(f.turnOn, params.(contracthub.TurnOnParams))
	case contracthub.MethodTurnOff:
		f.turnOff = append(f.turnOff, params.(contracthub.TurnOffParams))
	case contracthub.MethodSessionArchive:
		f.archived = append(f.archived, params.(contracthub.SessionArchiveParams))
	case contracthub.MethodSessionSnapshot:
		p := params.(contracthub.SessionSnapshotParams)
		f.snapshotCalls = append(f.snapshotCalls, p)
		result := out.(*contracthub.SessionSnapshotResult)
		result.SessionID = p.SessionID
		if f.snapshotRows != nil {
			result.Rows = f.snapshotRows[p.SessionID]
		}
	case contracthub.MethodExecutionSubagentList:
		p := params.(contracthub.SubagentListParams)
		rows := []contracthub.SubsessionSummary{}
		if len(f.listQueue) > 0 {
			index := f.listCalls
			if index >= len(f.listQueue) {
				index = len(f.listQueue) - 1
			}
			rows = f.listQueue[index]
		}
		f.listCalls++
		result := out.(*contracthub.SubagentListResult)
		result.SessionID = p.SessionID
		result.Subsessions = rows
	}
	return nil
}

func newTestChildHub() (*childSessionHub, *fakeHubCaller) {
	hub := newChildSessionHub("parent-1")
	hub.pollEvery = time.Millisecond
	caller := &fakeHubCaller{}
	hub.BindHub(caller)
	return hub, caller
}

func childRow(sessionID string, turn dto.TurnStatus, status dto.SessionStatus) contracthub.SubsessionSummary {
	return contracthub.SubsessionSummary{
		SubsessionIdentity: contracthub.SubsessionIdentity{
			SubID: sessionID, Kind: contracthub.SubsessionKindSubagent,
		},
		SessionID:      sessionID,
		Title:          "子会话 " + sessionID,
		Status:         status,
		LastTurnStatus: turn,
	}
}

// 判据 1：Spawn 先建档、后投递；child 段带 title/profile/tools_policy/milestone。
func TestChildHubSpawnCreatesThenTurnsOn(t *testing.T) {
	hub, caller := newTestChildHub()
	created, err := hub.Spawn(context.Background(), toolreg.SpawnRequest{
		Title: "调研模块 A", Input: "开始调研", Profile: "researcher",
		ToolsPolicy: "read-only", MilestoneID: "m-research",
	})
	if err != nil {
		t.Fatalf("Spawn: %v", err)
	}
	want := []string{contracthub.MethodSessionCreate, contracthub.MethodTurnOn}
	if !reflect.DeepEqual(caller.calls, want) {
		t.Fatalf("调用顺序 = %v，期望 %v", caller.calls, want)
	}
	child := caller.createParams.Child
	if child == nil {
		t.Fatal("session.create 必须带 child 段")
	}
	if child.Title != "调研模块 A" || child.Profile != "researcher" ||
		child.ToolsPolicy != "read-only" || child.MilestoneID != "m-research" ||
		child.Kind != contracthub.SubsessionKindSubagent {
		t.Fatalf("child 段 = %+v", child)
	}
	if len(caller.turnOn) != 1 || caller.turnOn[0].SessionID != "child-1" ||
		caller.turnOn[0].Input.Text != "开始调研" {
		t.Fatalf("turn.on = %+v", caller.turnOn)
	}
	if created.SessionID != "child-1" || created.MilestoneID != "m-research" {
		t.Fatalf("回执 = %+v", created)
	}
}

// 判据 2：Send 只发 turn.on——下级回合由它自己的宿主跑，上级不代跑。
func TestChildHubSendOnlyTurnsOn(t *testing.T) {
	hub, caller := newTestChildHub()
	if err := hub.Send(context.Background(), "child-1", "继续"); err != nil {
		t.Fatalf("Send: %v", err)
	}
	if !reflect.DeepEqual(caller.calls, []string{contracthub.MethodTurnOn}) {
		t.Fatalf("调用 = %v，期望只有 turn.on", caller.calls)
	}
	if len(caller.turnOn) != 1 || caller.turnOn[0].SessionID != "child-1" ||
		caller.turnOn[0].Input.Text != "继续" {
		t.Fatalf("turn.on = %+v", caller.turnOn)
	}
}

// 判据 3：Output 轮询到终态即返回（running → completed）。
func TestChildHubOutputPollsUntilTerminal(t *testing.T) {
	hub, caller := newTestChildHub()
	caller.listQueue = [][]contracthub.SubsessionSummary{
		{childRow("child-1", dto.TurnProgressing, dto.SessionStatusRunning)},
		{childRow("child-1", dto.TurnCompleted, dto.SessionStatusIdle)},
	}
	got, err := hub.Output(context.Background(), "child-1", 200*time.Millisecond)
	if err != nil {
		t.Fatalf("Output: %v", err)
	}
	if got.State != dto.TurnCompleted.String() {
		t.Fatalf("Output.State = %q，期望 %q", got.State, dto.TurnCompleted.String())
	}
	if caller.listCalls < 2 {
		t.Fatalf("应在终态前轮询多轮，实得 %d 次", caller.listCalls)
	}
}

// 判据 4：Close 走 session.archive（归档不删正文）。
func TestChildHubCloseArchives(t *testing.T) {
	hub, caller := newTestChildHub()
	if err := hub.Close(context.Background(), "child-1"); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if !reflect.DeepEqual(caller.calls, []string{contracthub.MethodSessionArchive}) {
		t.Fatalf("调用 = %v，期望只有 session.archive", caller.calls)
	}
	if len(caller.archived) != 1 || caller.archived[0].SessionID != "child-1" {
		t.Fatalf("archive = %+v", caller.archived)
	}
}

// 判据 5：Milestones.Ready 从真拓扑表读，未完成的依赖被填进 DependsOn。
func TestChildMilestonesReadyReadsTopology(t *testing.T) {
	store, err := InitStore(filepath.Join(t.TempDir(), "sessions"))
	if err != nil {
		t.Fatalf("InitStore: %v", err)
	}
	defer func() { _ = store.Close() }()
	topology := sessiontopology.New(store.Stores.Layout, nil)
	if err := topology.UpdateIn("proj-1", "parent-1", func(t *sessiontopology.Topology) (bool, error) {
		t.Milestones = []dto.SessionMilestone{
			{ID: "m-base", Title: "骨架", Status: "done"},
			{ID: "m-impl", Title: "实现", DependsOn: []string{"m-base"}, Status: "pending"},
			{ID: "m-ship", Title: "发布", DependsOn: []string{"m-base", "m-impl"}},
		}
		return true, nil
	}); err != nil {
		t.Fatalf("UpdateIn: %v", err)
	}
	hub := newChildSessionHub("parent-1")
	hub.BindTopology(topology, "proj-1", "parent-1")
	milestones := newChildMilestonesHub(hub)

	ready, ok, err := milestones.Ready(context.Background(), "m-impl")
	if err != nil || !ok {
		t.Fatalf("Ready(m-impl) = %+v ok=%v err=%v，依赖已完成应就绪", ready, ok, err)
	}
	blocked, ok, err := milestones.Ready(context.Background(), "发布")
	if err != nil {
		t.Fatalf("Ready(发布): %v", err)
	}
	if ok {
		t.Fatalf("Ready(发布) 必须未就绪：%+v", blocked)
	}
	if blocked.ID != "m-ship" || !reflect.DeepEqual(blocked.DependsOn, []string{"m-impl"}) {
		t.Fatalf("未完成依赖应被填入 DependsOn：%+v", blocked.DependsOn)
	}
	unknown, ok, err := milestones.Ready(context.Background(), "新里程碑")
	if err != nil || !ok || unknown.Title != "新里程碑" {
		t.Fatalf("未知里程碑按新建处理：%+v ok=%v err=%v", unknown, ok, err)
	}
}

// 红测（P0-1 sessiondapp 侧）：Status == idle（LastTurnStatus 为 unknown/idle）时 Output 不得
// 恒等满 wait，且终态/非空时通过 session.snapshot 提取最近一条非空 assistant 回复填入 Reply。
func TestChildHubOutputReturnsOnIdleAndExtractsSnapshotReply(t *testing.T) {
	hub, caller := newTestChildHub()
	hub.pollEvery = 5 * time.Millisecond
	caller.listQueue = [][]contracthub.SubsessionSummary{
		{childRow("child-1", dto.TurnUnknown, dto.SessionStatusIdle)},
	}
	caller.snapshotRows = map[string][]contracthub.ConversationRow{
		"child-1": {
			{Role: "user", Content: "请总结"},
			{Role: "assistant", Content: "第一版草稿"},
			{Role: "assistant", Content: "最终结论：已完成分析"},
			{Role: "assistant", Content: "   "},
			{Role: "user", Content: "收到"},
		},
	}

	start := time.Now()
	got, err := hub.Output(context.Background(), "child-1", 500*time.Millisecond)
	elapsed := time.Since(start)
	if err != nil {
		t.Fatalf("Output: %v", err)
	}
	if elapsed >= 250*time.Millisecond {
		t.Fatalf("Status==idle 时 Output 不得恒等满 wait（实际耗时 %v，listCalls=%d）", elapsed, caller.listCalls)
	}
	if got.Reply != "最终结论：已完成分析" {
		t.Fatalf("Output.Reply = %q，期望提取最近一条非空 assistant 正文", got.Reply)
	}
	if len(caller.snapshotCalls) != 1 || caller.snapshotCalls[0].SessionID != "child-1" {
		t.Fatalf("应调用一次 session.snapshot，实得 %+v", caller.snapshotCalls)
	}
}

// 红测（P1-4）：Spawn 建档请求必须带上父会话的 WorkspaceID（若已绑定）。
func TestChildHubSpawnCarriesParentWorkspaceID(t *testing.T) {
	store, err := InitStore(filepath.Join(t.TempDir(), "sessions"))
	if err != nil {
		t.Fatalf("InitStore: %v", err)
	}
	defer func() { _ = store.Close() }()
	topology := sessiontopology.New(store.Stores.Layout, nil)

	hub, caller := newTestChildHub()
	hub.BindTopology(topology, "ws-parent-1", "parent-1")
	if _, err := hub.Spawn(context.Background(), toolreg.SpawnRequest{
		Title: "子任务", Input: "开始执行",
	}); err != nil {
		t.Fatalf("Spawn: %v", err)
	}
	if caller.createParams.WorkspaceID != "ws-parent-1" {
		t.Fatalf("SessionCreateParams.WorkspaceID = %q，期望 %q", caller.createParams.WorkspaceID, "ws-parent-1")
	}
}

// 红测（P1-5 里程碑自动新建）：Ready 遇到不存在的里程碑时，必须自动调用 UpsertMilestoneIn
// 新建里程碑并返回真实 MilestoneID，避免后续 AppendPointerIn 因悬空引用失败。
func TestChildMilestonesReadyAutoCreatesMissingMilestone(t *testing.T) {
	store, err := InitStore(filepath.Join(t.TempDir(), "sessions"))
	if err != nil {
		t.Fatalf("InitStore: %v", err)
	}
	defer func() { _ = store.Close() }()
	topology := sessiontopology.New(store.Stores.Layout, nil)

	hub := newChildSessionHub("parent-1")
	hub.BindTopology(topology, "proj-1", "parent-1")
	milestones := newChildMilestonesHub(hub)

	got, ok, err := milestones.Ready(context.Background(), "自动新建阶段")
	if err != nil || !ok {
		t.Fatalf("Ready(自动新建阶段) = %+v ok=%v err=%v", got, ok, err)
	}
	if got.ID == "" {
		t.Fatalf("自动新建的里程碑必须返回真实 MilestoneID，实得空 ID：%+v", got)
	}
	topo, err := topology.ReadIn("proj-1", "parent-1")
	if err != nil {
		t.Fatalf("ReadIn: %v", err)
	}
	if len(topo.Milestones) != 1 || topo.Milestones[0].ID != got.ID || topo.Milestones[0].Title != "自动新建阶段" {
		t.Fatalf("拓扑表应已持久化新建里程碑，实得 %+v", topo.Milestones)
	}
	if err := topology.AppendPointerIn("proj-1", "parent-1", "child-new", got.ID); err != nil {
		t.Fatalf("携带新建 MilestoneID 追加指针不得报悬空引用: %v", err)
	}
}

// 红测（P1-5 拓扑对账）：ReconcileChildSessions 在向 hub 发现结果对账时，若父拓扑表缺少某
// 子会话指针行，必须补写回父拓扑表（已存在不重复、已归档不补写）。
func TestChildSessionReconcileBackfillsMissingTopologyPointers(t *testing.T) {
	store, err := InitStore(filepath.Join(t.TempDir(), "sessions"))
	if err != nil {
		t.Fatalf("InitStore: %v", err)
	}
	defer func() { _ = store.Close() }()
	topology := sessiontopology.New(store.Stores.Layout, nil)
	if err := topology.AppendPointerIn("proj-1", "parent-1", "child-existing", ""); err != nil {
		t.Fatalf("AppendPointerIn: %v", err)
	}

	hub, caller := newTestChildHub()
	hub.BindTopology(topology, "proj-1", "parent-1")
	caller.listQueue = [][]contracthub.SubsessionSummary{{
		childRow("child-existing", dto.TurnProgressing, dto.SessionStatusRunning),
		{
			SubsessionIdentity: contracthub.SubsessionIdentity{
				SubID: "child-missing", Kind: contracthub.SubsessionKindSubagent,
			},
			SessionID:      "child-missing",
			Title:          "缺失指针的子会话",
			Status:         dto.SessionStatusIdle,
			LastTurnStatus: dto.TurnCompleted,
			MilestoneID:    "m-backfill",
		},
		childRow("child-archived", dto.TurnCompleted, dto.SessionStatusArchived),
	}}

	router := toolreg.NewRouter(toolreg.Deps{
		ChildSessions:             hub,
		AsyncExecEnabled:          true,
		RegisterChildSessionTools: true,
	})
	defer router.CloseAsync()

	if err := router.ReconcileChildSessions(context.Background()); err != nil {
		t.Fatalf("ReconcileChildSessions: %v", err)
	}

	topo, err := topology.ReadIn("proj-1", "parent-1")
	if err != nil {
		t.Fatalf("ReadIn: %v", err)
	}
	byChild := map[string]sessiontopology.Row{}
	for _, row := range topo.Rows {
		byChild[row.SessionID] = row
	}
	if _, ok := byChild["child-existing"]; !ok {
		t.Fatalf("已有指针行不应丢失: %+v", topo.Rows)
	}
	missingRow, ok := byChild["child-missing"]
	if !ok {
		t.Fatalf("父拓扑表缺失的 child-missing 必须被补写回拓扑表，实得 %+v", topo.Rows)
	}
	if missingRow.MilestoneID != "m-backfill" {
		t.Fatalf("补写指针应保留 MilestoneID=m-backfill，实得 %+v", missingRow)
	}
	if _, ok := byChild["child-archived"]; ok {
		t.Fatalf("已归档子会话不应补写为在册指针: %+v", topo.Rows)
	}
	if len(topo.Rows) != 2 {
		t.Fatalf("拓扑表行数 = %d，期望 2（existing + missing）", len(topo.Rows))
	}
}
