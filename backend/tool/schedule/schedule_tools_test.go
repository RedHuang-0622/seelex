package schedule

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/RedHuang-0622/seelex/contract/dto"
)

// schedule_tools_test.go — 定时任务运维工具面的形状验收：注册（两把、顺序、
// 名字）、只读/写入动作的入参口径、错误语义，以及"工具只做投影与转发"这条
// 边界（写操作一律落到 Port 的既有方法上，不在工具层重算任何排期语义）。

type registrarProbe struct {
	names       []string
	descs       map[string]string
	schemas     map[string]map[string]interface{}
	handlers    map[string]func(context.Context, string) (string, error)
	description string
}

func (probe *registrarProbe) RegisterTool(
	name, description string,
	schema map[string]interface{},
	handler func(context.Context, string) (string, error),
) {
	probe.names = append(probe.names, name)
	if probe.descs == nil {
		probe.descs = map[string]string{}
		probe.schemas = map[string]map[string]interface{}{}
		probe.handlers = map[string]func(context.Context, string) (string, error){}
	}
	probe.descs[name] = description
	probe.schemas[name] = schema
	probe.handlers[name] = handler
}

// fakePort 是 Port 的录制桩：读面返回固定快照，写面记录被调用的方法与入参。
type fakePort struct {
	tasks    []dto.ScheduledTaskStatus
	commands []dto.ScheduledCommandInfo

	created []dto.ScheduledTaskSpec
	updated []struct {
		id   string
		spec dto.ScheduledTaskSpec
	}
	cancelled []string
	runNow    []string
	writeErr  error
}

func (port *fakePort) ScheduledTasksSnapshot() []dto.ScheduledTaskStatus {
	return append([]dto.ScheduledTaskStatus(nil), port.tasks...)
}

func (port *fakePort) ScheduledCommands() []dto.ScheduledCommandInfo {
	return append([]dto.ScheduledCommandInfo(nil), port.commands...)
}

func (port *fakePort) ScheduleTask(_ context.Context, spec dto.ScheduledTaskSpec) (*dto.ScheduledTaskStatus, error) {
	if port.writeErr != nil {
		return nil, port.writeErr
	}
	port.created = append(port.created, spec)
	status := dto.ScheduledTaskStatus{ID: "created", Name: spec.Name, Kind: string(spec.Kind), Enabled: spec.Enabled}
	return &status, nil
}

func (port *fakePort) UpdateScheduledTask(_ context.Context, id string, spec dto.ScheduledTaskSpec) (*dto.ScheduledTaskStatus, error) {
	if port.writeErr != nil {
		return nil, port.writeErr
	}
	port.updated = append(port.updated, struct {
		id   string
		spec dto.ScheduledTaskSpec
	}{id: id, spec: spec})
	status := dto.ScheduledTaskStatus{ID: id, Name: spec.Name, Kind: string(spec.Kind), Enabled: spec.Enabled}
	return &status, nil
}

func (port *fakePort) CancelScheduledTask(id string) error {
	if port.writeErr != nil {
		return port.writeErr
	}
	port.cancelled = append(port.cancelled, id)
	return nil
}

func (port *fakePort) RunScheduledTaskNow(id string) error {
	if port.writeErr != nil {
		return port.writeErr
	}
	port.runNow = append(port.runNow, id)
	return nil
}

func newToolSet(t *testing.T, port Port) (*registrarProbe, map[string]func(context.Context, string) (string, error)) {
	t.Helper()
	registrar := &registrarProbe{}
	RegisterScheduledTaskTools(registrar, port)
	return registrar, registrar.handlers
}

func callTool(t *testing.T, handler func(context.Context, string) (string, error), args map[string]interface{}) map[string]interface{} {
	t.Helper()
	encoded, err := json.Marshal(args)
	if err != nil {
		t.Fatalf("encode args: %v", err)
	}
	out, err := handler(context.Background(), string(encoded))
	if err != nil {
		t.Fatalf("tool call failed: %v", err)
	}
	var payload map[string]interface{}
	if err := json.Unmarshal([]byte(out), &payload); err != nil {
		t.Fatalf("tool result is not JSON (%q): %v", out, err)
	}
	return payload
}

func sampleTasks() []dto.ScheduledTaskStatus {
	return []dto.ScheduledTaskStatus{
		{
			ID: "sched_a", Name: "每日站会", Kind: string(dto.ScheduledTaskPrompt),
			PeriodUnit: string(dto.PeriodDay), PeriodValue: 1, StartClock: "09:00",
			Prompt: "总结昨天的改动", Enabled: true, NextRunAt: time.Date(2026, 11, 22, 9, 0, 0, 0, time.Local),
			LastRunAt: time.Date(2026, 11, 21, 9, 0, 0, 0, time.Local), LastStatus: dto.ScheduleRunOK,
			LastResult: "已新建会话 s-1 发起", RunCount: 3, LastSessionID: "s-1",
			PermissionProfile: string(dto.PermissionProfileFull),
			SessionMode:       string(dto.ScheduledSessionModeContinue), TargetSessionID: "sess-task",
			LogTail: []string{"[09:00:00] 运行开始", "[09:00:01] 运行完成"},
		},
		{
			ID: "sched_b", Name: "抓职位", Kind: string(dto.ScheduledTaskCommand),
			IntervalSec: 3600, Command: "auto_get_jobs", Enabled: false,
			RunCount: 0,
		},
	}
}

func TestRegisterScheduledTaskToolsRegistersTwoInOrder(t *testing.T) {
	port := &fakePort{}
	registrar, _ := newToolSet(t, port)
	want := []string{ToolBoard, ToolManage}
	if len(registrar.names) != len(want) {
		t.Fatalf("注册了 %d 把工具，want %d: %v", len(registrar.names), len(want), registrar.names)
	}
	for index, name := range want {
		if registrar.names[index] != name {
			t.Fatalf("第 %d 把 = %q, want %q（顺序是对外行为）", index, registrar.names[index], name)
		}
		if strings.TrimSpace(registrar.descs[name]) == "" {
			t.Fatalf("%s 没有描述", name)
		}
		if registrar.schemas[name] == nil || registrar.handlers[name] == nil {
			t.Fatalf("%s 缺 schema 或 handler", name)
		}
	}
}

func TestBoardListProjectsAllTasksWithOwnershipAndPeriod(t *testing.T) {
	port := &fakePort{
		tasks:    sampleTasks(),
		commands: []dto.ScheduledCommandInfo{{Key: "auto_get_jobs", Label: "BOSS直聘自动投简历"}},
	}
	_, handlers := newToolSet(t, port)

	payload := callTool(t, handlers[ToolBoard], map[string]interface{}{"action": "list"})
	if got := payload["count"].(float64); got != 2 {
		t.Fatalf("count = %v, want 2（全局看板 = 全部任务）", got)
	}
	tasks, ok := payload["tasks"].([]interface{})
	if !ok || len(tasks) != 2 {
		t.Fatalf("tasks = %#v，want 2 条", payload["tasks"])
	}
	first := tasks[0].(map[string]interface{})
	if first["id"] != "sched_a" || first["name"] != "每日站会" {
		t.Fatalf("第一条任务投影不对: %#v", first)
	}
	if first["schedule"] != "每天 09:00" {
		t.Fatalf("周期描述 = %v, want 每天 09:00", first["schedule"])
	}
	if first["last_status"] != dto.ScheduleRunOK.String() || first["run_count"].(float64) != 3 {
		t.Fatalf("上次运行结果/次数投影不对: %#v", first)
	}
	if _, ok := first["next_run_at"]; !ok {
		t.Fatalf("缺 next_run_at: %#v", first)
	}
	owner, ok := first["owner"].(map[string]interface{})
	if !ok {
		t.Fatalf("缺 owner（归属投影）: %#v", first)
	}
	if owner["last_session_id"] != "s-1" || owner["permission_profile"] != string(dto.PermissionProfileFull) {
		t.Fatalf("owner 投影不对: %#v", owner)
	}
	if owner["session_mode"] != string(dto.ScheduledSessionModeContinue) || owner["target_session_id"] != "sess-task" {
		t.Fatalf("owner 缺会话落点模式投影: %#v", owner)
	}
	if _, ok := owner["session_id"]; ok {
		t.Fatalf("未绑定会话时不应出现 session_id: %#v", owner)
	}
	second := tasks[1].(map[string]interface{})
	if second["schedule"] != "固定间隔 1h0m0s" {
		t.Fatalf("固定间隔描述 = %v", second["schedule"])
	}
	if second["enabled"] != false {
		t.Fatalf("停用态没投影出来: %#v", second)
	}
	commands, ok := payload["commands"].([]interface{})
	if !ok || len(commands) != 1 {
		t.Fatalf("commands（白名单键）没进看板: %#v", payload["commands"])
	}
	if commands[0].(map[string]interface{})["key"] != "auto_get_jobs" {
		t.Fatalf("白名单键投影不对: %#v", commands[0])
	}
}

func TestBoardHistoryReturnsBoundedRunLog(t *testing.T) {
	port := &fakePort{tasks: sampleTasks()}
	_, handlers := newToolSet(t, port)

	payload := callTool(t, handlers[ToolBoard], map[string]interface{}{
		"action": "history", "id": "sched_a", "limit": 1,
	})
	if payload["task_id"] != "sched_a" {
		t.Fatalf("history 缺 task_id: %#v", payload)
	}
	log, ok := payload["recent_log"].([]interface{})
	if !ok || len(log) != 1 {
		t.Fatalf("recent_log 应被 limit 截到 1 条: %#v", payload["recent_log"])
	}
	if log[0] != "[09:00:01] 运行完成" {
		t.Fatalf("limit 应保留**最近**的条目（尾部），got %v", log[0])
	}
	last, ok := payload["last_run"].(map[string]interface{})
	if !ok || last["status"] != dto.ScheduleRunOK.String() {
		t.Fatalf("last_run 投影不对: %#v", payload["last_run"])
	}
	if _, err := handlers[ToolBoard](context.Background(), `{"action":"history"}`); err == nil {
		t.Fatal("history 缺 id 必须显式报错")
	}
	if _, err := handlers[ToolBoard](context.Background(), `{"action":"history","id":"nope"}`); err == nil {
		t.Fatal("history 未知 id 必须显式报错（不返回空历史）")
	}
}

func TestBoardRejectsUnknownActionAndBadJSON(t *testing.T) {
	_, handlers := newToolSet(t, &fakePort{})
	if _, err := handlers[ToolBoard](context.Background(), `{"action":"drop_all"}`); err == nil ||
		!strings.Contains(err.Error(), "action") {
		t.Fatalf("未知 action 必须显式报错并点名 action: %v", err)
	}
	if _, err := handlers[ToolBoard](context.Background(), `{`); err == nil {
		t.Fatal("坏 JSON 必须显式报错")
	}
}

func TestManageCreateForwardsSpec(t *testing.T) {
	port := &fakePort{}
	_, handlers := newToolSet(t, port)

	payload := callTool(t, handlers[ToolManage], map[string]interface{}{
		"action": "create", "name": "每天早上跑一次", "kind": "prompt",
		"prompt": "整理今天的待办", "period_unit": "day", "period_value": 1,
		"start_clock": "08:30", "workspace_id": "ws-1", "permission_profile": "full",
		"plugins": []string{"dev"}, "reasoning_effort": "high", "loop_limit": 64,
	})
	if payload["action"] != "create" {
		t.Fatalf("回执缺 action: %#v", payload)
	}
	if len(port.created) != 1 {
		t.Fatalf("create 没走到 Port.ScheduleTask: %#v", port)
	}
	spec := port.created[0]
	if spec.Name != "每天早上跑一次" || spec.Kind != dto.ScheduledTaskPrompt ||
		spec.PeriodUnit != dto.PeriodDay || spec.PeriodValue != 1 || spec.StartClock != "08:30" {
		t.Fatalf("周期定义映射不对: %#v", spec)
	}
	if !spec.Enabled {
		t.Fatal("create 省略 enabled 时应默认启用（建一个不跑的任务是陷阱）")
	}
	if spec.WorkspaceID != "ws-1" || spec.PermissionProfile != string(dto.PermissionProfileFull) ||
		len(spec.Plugins) != 1 || spec.ReasoningEffort != "high" || spec.LoopLimit != 64 {
		t.Fatalf("装配字段映射不对: %#v", spec)
	}
	if !spec.RunAt.IsZero() {
		t.Fatalf("周期任务的 RunAt 必须是零值: %#v", spec.RunAt)
	}
}

func TestManageCreateOneShotParsesRunAt(t *testing.T) {
	port := &fakePort{}
	_, handlers := newToolSet(t, port)
	at := time.Now().Add(2 * time.Hour).UTC().Truncate(time.Second)

	callTool(t, handlers[ToolManage], map[string]interface{}{
		"action": "create", "name": "一次性", "kind": "prompt", "prompt": "跑一次",
		"run_at": at.Format(time.RFC3339),
	})
	if len(port.created) != 1 || !port.created[0].RunAt.Equal(at) {
		t.Fatalf("run_at 没映射成 RunAt: %#v", port.created)
	}
}

func TestManageCreateForwardsDefinitionAsGiven(t *testing.T) {
	port := &fakePort{}
	_, handlers := newToolSet(t, port)
	// kind 的合法性（含"空 = 未知类型"）由调度器的 normalizeSpec 判定——本包不写
	// 第二份判据；这里只钉"工具把入参原样映射成定义、不替模型猜类型"。
	callTool(t, handlers[ToolManage], map[string]interface{}{
		"action": "create", "name": "只有提示词", "prompt": "跑一次",
	})
	if len(port.created) != 1 {
		t.Fatalf("create 没走到 Port.ScheduleTask: %#v", port)
	}
	if port.created[0].Kind != "" {
		t.Fatalf("缺 kind 时不应被猜成任何类型: %#v", port.created[0])
	}
	if _, err := handlers[ToolManage](context.Background(),
		`{"action":"create","name":"x","kind":"prompt","prompt":"p","run_at":"tomorrow"}`); err == nil {
		t.Fatal("run_at 不是 RFC3339 必须显式报错")
	}
}

func TestManageUpdatePreservesEnabledWhenOmitted(t *testing.T) {
	port := &fakePort{tasks: sampleTasks()}
	_, handlers := newToolSet(t, port)

	callTool(t, handlers[ToolManage], map[string]interface{}{
		"action": "update", "id": "sched_a", "name": "改过的名字", "kind": "prompt",
		"prompt": "新提示词", "period_unit": "hour", "period_value": 2,
	})
	if len(port.updated) != 1 {
		t.Fatalf("update 没走到 Port.UpdateScheduledTask: %#v", port)
	}
	updated := port.updated[0]
	if updated.id != "sched_a" || updated.spec.Name != "改过的名字" {
		t.Fatalf("update 转发不对: %#v", updated)
	}
	if !updated.spec.Enabled {
		t.Fatal("update 省略 enabled 时应保留当前启用态（不静默停用）")
	}
}

func TestManageEnableDisableRebuildsFullDefinition(t *testing.T) {
	port := &fakePort{tasks: sampleTasks()}
	_, handlers := newToolSet(t, port)

	callTool(t, handlers[ToolManage], map[string]interface{}{"action": "disable", "id": "sched_a"})
	if len(port.updated) != 1 {
		t.Fatalf("disable 没走到 UpdateScheduledTask: %#v", port)
	}
	spec := port.updated[0].spec
	if spec.Enabled {
		t.Fatal("disable 必须把 Enabled 置 false")
	}
	// 整体替换语义：其余定义必须从快照原样带回来，否则一次停用就把任务定义洗掉。
	if spec.Name != "每日站会" || spec.PeriodUnit != dto.PeriodDay || spec.StartClock != "09:00" ||
		spec.Prompt != "总结昨天的改动" || spec.PermissionProfile != string(dto.PermissionProfileFull) {
		t.Fatalf("disable 没带全既有定义: %#v", spec)
	}
	if spec.SessionMode != string(dto.ScheduledSessionModeContinue) || spec.TargetSessionID != "sess-task" {
		t.Fatalf("disable 没带回落点模式/目标会话: %#v", spec)
	}
	if !spec.RunAt.IsZero() {
		t.Fatalf("周期任务的快照 RunAt（=下次运行）不能被当成一次性 RunAt: %#v", spec.RunAt)
	}

	callTool(t, handlers[ToolManage], map[string]interface{}{"action": "enable", "id": "sched_a"})
	if len(port.updated) != 2 || !port.updated[1].spec.Enabled {
		t.Fatalf("enable 没把 Enabled 置 true: %#v", port.updated)
	}
}

func TestManageEnableDisableRejectsOneShot(t *testing.T) {
	oneShot := dto.ScheduledTaskStatus{
		ID: "sched_once", Name: "一次性", Kind: string(dto.ScheduledTaskPrompt),
		Prompt: "跑一次", OneShot: true, Enabled: true, RunAt: time.Now().Add(time.Hour),
	}
	port := &fakePort{tasks: []dto.ScheduledTaskStatus{oneShot}}
	_, handlers := newToolSet(t, port)
	for _, action := range []string{"enable", "disable"} {
		if _, err := handlers[ToolManage](context.Background(),
			`{"action":"`+action+`","id":"sched_once"}`); err == nil {
			t.Fatalf("%s 对一次性任务必须显式拒绝（创建即启用、执行后自动停用）", action)
		}
	}
	if len(port.updated) != 0 {
		t.Fatalf("拒绝后不应落任何写: %#v", port.updated)
	}
}

func TestManageDeleteAndRunNowRouteToPort(t *testing.T) {
	port := &fakePort{tasks: sampleTasks()}
	_, handlers := newToolSet(t, port)

	callTool(t, handlers[ToolManage], map[string]interface{}{"action": "delete", "id": "sched_b"})
	if len(port.cancelled) != 1 || port.cancelled[0] != "sched_b" {
		t.Fatalf("delete 没走到 CancelScheduledTask: %#v", port.cancelled)
	}

	payload := callTool(t, handlers[ToolManage], map[string]interface{}{"action": "run_now", "id": "sched_a"})
	if len(port.runNow) != 1 || port.runNow[0] != "sched_a" {
		t.Fatalf("run_now 没走到 RunScheduledTaskNow: %#v", port.runNow)
	}
	if payload["queued"] != true {
		t.Fatalf("run_now 回执应说明已排入执行（异步）: %#v", payload)
	}
}

func TestManageCreateForwardsSessionMode(t *testing.T) {
	port := &fakePort{}
	_, handlers := newToolSet(t, port)

	callTool(t, handlers[ToolManage], map[string]interface{}{
		"action": "create", "name": "继续任务会话", "kind": "prompt", "prompt": "接着做",
		"period_unit": "hour", "period_value": 1,
		"session_mode": "continue_task", "target_session_id": "sess-task",
	})
	if len(port.created) != 1 {
		t.Fatalf("create 没走到 Port.ScheduleTask: %#v", port)
	}
	spec := port.created[0]
	if spec.SessionMode != string(dto.ScheduledSessionModeContinue) || spec.TargetSessionID != "sess-task" {
		t.Fatalf("session_mode / target_session_id 没透传: %#v", spec)
	}
}

func TestManageUpdatePreservesSessionTargetWhenOmitted(t *testing.T) {
	port := &fakePort{tasks: sampleTasks()}
	_, handlers := newToolSet(t, port)

	callTool(t, handlers[ToolManage], map[string]interface{}{
		"action": "update", "id": "sched_a", "name": "改过的名字", "kind": "prompt",
		"prompt": "新提示词", "period_unit": "day", "period_value": 1, "start_clock": "08:00",
	})
	if len(port.updated) != 1 {
		t.Fatalf("update 没走到 Port.UpdateScheduledTask: %#v", port)
	}
	spec := port.updated[0].spec
	// 落点模式与目标会话是"没说就别改"的那一类：照抄零值会把 continue_task 的
	// 目标洗掉，随后 normalizeSpec 就会拒绝这份定义。
	if spec.SessionMode != string(dto.ScheduledSessionModeContinue) || spec.TargetSessionID != "sess-task" {
		t.Fatalf("update 省略 session_mode 时应保留当前落点: %#v", spec)
	}
}

func TestManageRequiresIDAndRejectsUnknownAction(t *testing.T) {
	_, handlers := newToolSet(t, &fakePort{})
	for _, action := range []string{"update", "enable", "disable", "delete", "run_now"} {
		if _, err := handlers[ToolManage](context.Background(), `{"action":"`+action+`"}`); err == nil {
			t.Fatalf("%s 缺 id 必须显式报错", action)
		}
	}
	if _, err := handlers[ToolManage](context.Background(), `{"action":"drop_all"}`); err == nil {
		t.Fatal("未知 action 必须显式报错")
	}
}

func TestManagePropagatesPortError(t *testing.T) {
	port := &fakePort{writeErr: errStub("落盘失败")}
	_, handlers := newToolSet(t, port)
	if _, err := handlers[ToolManage](context.Background(),
		`{"action":"delete","id":"sched_a"}`); err == nil ||
		!strings.Contains(err.Error(), "落盘失败") {
		t.Fatalf("Port 错误必须原样上抛: %v", err)
	}
}

type errStub string

func (e errStub) Error() string { return string(e) }

// TestManageCreateAcceptsLegacyPermissionTier：旧档位入参仍可读（legacy: 仅读时映射）。
//
// 形状映射只做"新键优先、旧键兜底"：值原样放进 spec，真正的折算由调度器
// normalizeSpec 经 policy.ResolveProfileValue 完成（本包不写第二份映射表）。
func TestManageCreateAcceptsLegacyPermissionTier(t *testing.T) {
	port := &fakePort{}
	_, handlers := newToolSet(t, port)

	callTool(t, handlers[ToolManage], map[string]interface{}{
		"action": "create", "name": "旧档位任务", "kind": "prompt",
		"prompt": "整理待办", "period_unit": "day", "period_value": 1,
		"permission_tier": "edit",
	})
	if len(port.created) != 1 {
		t.Fatalf("create 没走到 Port.ScheduleTask: %#v", port)
	}
	spec := port.created[0]
	if spec.PermissionProfile != dto.PermissionTierEdit {
		t.Fatalf("旧档位入参没有兜进 PermissionProfile：%#v", spec)
	}
	if spec.PermissionTier != "" {
		t.Fatalf("新写入不得产生 PermissionTier：%#v", spec)
	}
}
