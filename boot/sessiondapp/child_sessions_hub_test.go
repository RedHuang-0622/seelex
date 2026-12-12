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
