package server

import (
	"strings"
	"testing"
	"time"

	apphub "github.com/RedHuang-0622/seelex/application/hub"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
)

// fakeWorkerPluginCatalog 是派发期插件目录窄端口的测试桩（唯一判据在 hubapp 生产实现里）。
type fakeWorkerPluginCatalog struct {
	names []string
	err   error
}

func (f fakeWorkerPluginCatalog) InstalledWorkerPlugins() ([]string, error) {
	return append([]string(nil), f.names...), f.err
}

// TestPlanDispatchWorkersResolvesPluginDefaultAndExplicit 钉住派发期插件解析：
// 显式 -> trim 后原样生效；空/全空白 -> default；计划里的生效值写进 Spec.Plugin。
func TestPlanDispatchWorkersResolvesPluginDefaultAndExplicit(t *testing.T) {
	workers := []contracthub.DotDispatchWorkerSpec{
		{RoleID: "backend-coding", TargetWorkspaceID: "ws-a", TaskPrompt: "活 A", Plugin: "software-engineering"},
		{RoleID: "backend-coding", TargetWorkspaceID: "ws-b", TaskPrompt: "活 B"},
		{RoleID: "", TargetWorkspaceID: "ws-c", TaskPrompt: "活 C", Plugin: "   "},
		{RoleID: "backend-coding", TargetWorkspaceID: "ws-d", TaskPrompt: "活 D", Plugin: " software-engineering "},
	}
	plans, rejections, err := planDispatchWorkers(workers, dispatchRoleResolverForTest,
		fakeWorkerPluginCatalog{names: []string{"default", "software-engineering"}})
	if err != nil {
		t.Fatalf("planDispatchWorkers: %v", err)
	}
	if len(rejections) != 0 {
		t.Fatalf("合法插件不得被拒：%+v", rejections)
	}
	if len(plans) != 4 {
		t.Fatalf("plans=%d, want 4", len(plans))
	}
	want := []string{"software-engineering", "default", "default", "software-engineering"}
	for i, plan := range plans {
		if plan.Spec.Plugin != want[i] {
			t.Fatalf("第 %d 个 Worker 生效 plugin = %q，want %q", i+1, plan.Spec.Plugin, want[i])
		}
	}
	if plans[2].Spec.RoleID != "general-purpose" {
		t.Fatalf("未指定 role 的回退语义不应改变：%+v", plans[2].Spec)
	}
}

// TestPlanDispatchWorkersRejectsUnknownPluginButKeepsBatch 钉住派发前拒绝策略：
// 未知插件（严格按已装名比较，不做模糊回退）只拒绝该 Worker（不派会话号），
// 同批合法 Worker 照常拿到计划；拒绝理由点名 worker/工作区/plugin/可用插件并提示重派。
func TestPlanDispatchWorkersRejectsUnknownPluginButKeepsBatch(t *testing.T) {
	workers := []contracthub.DotDispatchWorkerSpec{
		{RoleID: "backend-coding", TargetWorkspaceID: "ws-a", TaskPrompt: "活 A", Plugin: "software-engineering"},
		{RoleID: "backend-coding", TargetWorkspaceID: "ws-b", TaskPrompt: "活 B", Plugin: "ghost"},
		{RoleID: "", TargetWorkspaceID: "ws-c", TaskPrompt: "活 C", Plugin: "Software-Engineering"},
	}
	plans, rejections, err := planDispatchWorkers(workers, dispatchRoleResolverForTest,
		fakeWorkerPluginCatalog{names: []string{"default", "software-engineering"}})
	if err != nil {
		t.Fatalf("planDispatchWorkers: %v", err)
	}
	if len(plans) != 1 {
		t.Fatalf("只有第 1 个 Worker 合法，应 plan 1 个，实得 %d：%+v", len(plans), plans)
	}
	if plans[0].SessionID == "" || plans[0].Spec.Plugin != "software-engineering" {
		t.Fatalf("合法 Worker 计划不对：%+v", plans[0])
	}
	if len(rejections) != 2 {
		t.Fatalf("两个未知插件（含大小写不符）都必须被拒，实得 %d：%+v", len(rejections), rejections)
	}
	unknown := rejections[0]
	if unknown.Index != 1 || unknown.TargetWorkspaceID != "ws-b" || unknown.Plugin != "ghost" {
		t.Fatalf("拒绝项必须点名 worker 序号/工作区/plugin：%+v", unknown)
	}
	for _, want := range []string{"ghost", "default", "software-engineering", "重派"} {
		if !strings.Contains(unknown.Reason, want) {
			t.Fatalf("未知插件理由缺 %q：%s", want, unknown.Reason)
		}
	}
	if rejections[1].Plugin != "Software-Engineering" {
		t.Fatalf("大小写不符也应原样点名拒绝：%+v", rejections[1])
	}
}

// TestDotDispatchCreateRejectsUnknownPluginWithoutBlockingBatch：协议帧端到端判据：
// 未知插件的 Worker 不建会话、不落账、不拉起，同批合法 Worker 照常派发；
// 报错包含 worker 序号、工作区、plugin、可用插件列表与重派提示。
func TestDotDispatchCreateRejectsUnknownPluginWithoutBlockingBatch(t *testing.T) {
	board := &fakeDispatchBoard{dispatchID: "dsp-test-plugin"}
	binder := &fakeDispatchBinder{}
	launcher := &dispatchHostLauncher{}
	index := apphub.NewMemoryIndex()
	h := newHarnessWithOptions(t, Options{
		Index: index, Leases: apphub.NewMemoryLeases(),
		DispatchBoard:       board,
		WorkspaceBinder:     binder,
		Launcher:            launcher,
		ResolveSubagentRole: dispatchRoleResolverForTest,
		WorkerPlugins:       fakeWorkerPluginCatalog{names: []string{"default", "software-engineering"}},
		WakeTimeout:         2 * time.Second,
		Now:                 func() time.Time { return fixedNow },
	})
	launcher.pipePath = h.path
	c := h.dialAndHello()

	reply := c.request(contracthub.MethodDotDispatchCreate, contracthub.DotDispatchCreateParams{
		OwnerDotID: "dot-atlas", KeySessionID: "cs-plugin", KeyMessageID: "m-plugin",
		InstructionSummary: "混合插件批量派发",
		Workers: []contracthub.DotDispatchWorkerSpec{
			{RoleID: "backend-coding", TargetWorkspaceID: "ws-ok", TaskPrompt: "活 A", Plugin: "software-engineering"},
			{RoleID: "backend-coding", TargetWorkspaceID: "ws-bad", TaskPrompt: "活 B", Plugin: "ghost"},
			{RoleID: "backend-coding", TargetWorkspaceID: "ws-default", TaskPrompt: "活 C"},
		},
	})
	if !reply.Failed() {
		t.Fatalf("含未知插件的批量派发必须显式报错：%+v", reply.Result)
	}
	message := reply.Error.Message
	for _, want := range []string{"第 2 个 Worker", "ws-bad", "ghost", "default", "software-engineering", "重派"} {
		if !strings.Contains(message, want) {
			t.Fatalf("报错缺 %q：%s", want, message)
		}
	}

	board.mu.Lock()
	inputs := append([]apphub.DispatchCreateInput(nil), board.inputs...)
	board.mu.Unlock()
	if len(inputs) != 1 {
		t.Fatalf("应只落账 1 次（被拒 Worker 不落账），实得 %d", len(inputs))
	}
	ledgered := inputs[0]
	if len(ledgered.Workers) != 2 {
		t.Fatalf("账本只应有 2 个合法 Worker：%+v", ledgered.Workers)
	}
	if ledgered.Workers[0].Plugin != "software-engineering" || ledgered.Workers[0].TargetWorkspaceID != "ws-ok" {
		t.Fatalf("显式插件 Worker 落账不对：%+v", ledgered.Workers[0])
	}
	if ledgered.Workers[1].Plugin != "default" || ledgered.Workers[1].TargetWorkspaceID != "ws-default" {
		t.Fatalf("空插件 Worker 必须落账为 default：%+v", ledgered.Workers[1])
	}

	built := binder.workspaces()
	if built["ws-bad"] {
		t.Fatalf("未知插件 Worker 不得建会话：%+v", built)
	}
	if !built["ws-ok"] || !built["ws-default"] {
		t.Fatalf("同批合法 Worker 必须照常建会话：%+v", built)
	}
	launched := launcher.launchedSessions()
	if len(launched) != 2 {
		t.Fatalf("同批合法 Worker 必须照常拉起宿主（2 个），实得 %d：%+v", len(launched), launched)
	}
}

// TestDotDispatchCreateAllUnknownPluginsNoLedger：整批全非法时不落账、不建会话、不拉起。
func TestDotDispatchCreateAllUnknownPluginsNoLedger(t *testing.T) {
	board := &fakeDispatchBoard{dispatchID: "dsp-test-plugin-all-bad"}
	binder := &fakeDispatchBinder{}
	launcher := &dispatchHostLauncher{}
	h := newHarnessWithOptions(t, Options{
		Index: apphub.NewMemoryIndex(), Leases: apphub.NewMemoryLeases(),
		DispatchBoard:       board,
		WorkspaceBinder:     binder,
		Launcher:            launcher,
		ResolveSubagentRole: dispatchRoleResolverForTest,
		WorkerPlugins:       fakeWorkerPluginCatalog{names: []string{"default"}},
		WakeTimeout:         2 * time.Second,
		Now:                 func() time.Time { return fixedNow },
	})
	launcher.pipePath = h.path
	c := h.dialAndHello()

	reply := c.request(contracthub.MethodDotDispatchCreate, contracthub.DotDispatchCreateParams{
		OwnerDotID: "dot-atlas", KeySessionID: "cs-bad", KeyMessageID: "m-bad",
		Workers: []contracthub.DotDispatchWorkerSpec{
			{RoleID: "backend-coding", TargetWorkspaceID: "ws-bad-1", TaskPrompt: "活 A", Plugin: "ghost-a"},
			{RoleID: "backend-coding", TargetWorkspaceID: "ws-bad-2", TaskPrompt: "活 B", Plugin: "ghost-b"},
		},
	})
	if !reply.Failed() {
		t.Fatalf("整批非法必须报错：%+v", reply.Result)
	}
	for _, want := range []string{"第 1 个 Worker", "第 2 个 Worker", "ghost-a", "ghost-b", "未创建任何会话", "未落账"} {
		if !strings.Contains(reply.Error.Message, want) {
			t.Fatalf("整批非法报错缺 %q：%s", want, reply.Error.Message)
		}
	}
	board.mu.Lock()
	inputs := len(board.inputs)
	board.mu.Unlock()
	if inputs != 0 {
		t.Fatalf("整批非法不得落账，实得 %d 次", inputs)
	}
	if len(binder.workspaces()) != 0 {
		t.Fatalf("整批非法不得建会话：%+v", binder.workspaces())
	}
	if len(launcher.launchedSessions()) != 0 {
		t.Fatalf("整批非法不得拉起宿主：%+v", launcher.launchedSessions())
	}
}

// TestWakePassesWorkerPluginFromDispatchLedger 钉住 Wake 反查透传：拉起请求必须携带
// 账本里的生效 role 与 plugin（空输入已落帐为 default），Worker 仍是顶层请求。
func TestWakePassesWorkerPluginFromDispatchLedger(t *testing.T) {
	board := &fakeDispatchBoard{dispatchID: "dsp-test-plugin-wake"}
	binder := &fakeDispatchBinder{}
	launcher := &dispatchHostLauncher{}
	h := newHarnessWithOptions(t, Options{
		Index: apphub.NewMemoryIndex(), Leases: apphub.NewMemoryLeases(),
		DispatchBoard:       board,
		WorkspaceBinder:     binder,
		Launcher:            launcher,
		ResolveSubagentRole: dispatchRoleResolverForTest,
		WorkerPlugins:       fakeWorkerPluginCatalog{names: []string{"default", "software-engineering"}},
		WakeTimeout:         2 * time.Second,
		Now:                 func() time.Time { return fixedNow },
	})
	launcher.pipePath = h.path
	c := h.dialAndHello()
	reply := c.request(contracthub.MethodDotDispatchCreate, contracthub.DotDispatchCreateParams{
		OwnerDotID: "dot-atlas", KeySessionID: "cs-plugin-wake", KeyMessageID: "m-plugin-wake",
		InstructionSummary: "派发不同插件",
		Workers: []contracthub.DotDispatchWorkerSpec{
			{RoleID: "backend-coding", TargetWorkspaceID: "ws-a", TaskPrompt: "活 A", Plugin: "software-engineering"},
			{RoleID: "", TargetWorkspaceID: "ws-b", TaskPrompt: "活 B"},
		},
	})
	if reply.Failed() {
		t.Fatalf("dot.dispatch.create 失败：%+v", reply.Error)
	}
	board.mu.Lock()
	input := board.inputs[0]
	board.mu.Unlock()
	want := map[string]struct{ role, plugin string }{}
	for i, spec := range input.Workers {
		want[input.WorkerSessionIDs[i]] = struct{ role, plugin string }{spec.RoleID, spec.Plugin}
	}
	requests := launcher.launchedRequests()
	if len(requests) != 2 {
		t.Fatalf("应拉起 2 个 Worker，实得 %d：%+v", len(requests), requests)
	}
	for _, request := range requests {
		if request.IsSubsession {
			t.Fatalf("Worker 必须是顶层启动请求：%+v", request)
		}
		expected, ok := want[request.SessionID]
		if !ok {
			t.Fatalf("拉起请求含未知会话 %q", request.SessionID)
		}
		if request.WorkerRole != expected.role {
			t.Fatalf("session=%s WorkerRole=%q，want %q", request.SessionID, request.WorkerRole, expected.role)
		}
		if request.WorkerPlugin != expected.plugin {
			t.Fatalf("session=%s WorkerPlugin=%q，want %q（账本生效插件未透传到 LaunchRequest）",
				request.SessionID, request.WorkerPlugin, expected.plugin)
		}
	}
}
