package server

import (
	"context"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	apphub "github.com/RedHuang-0622/seelex/application/hub"
	"github.com/RedHuang-0622/seelex/contract/dto"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
)

// dot_dispatch_role_test.go —— dot.dispatch.create 的**派发期角色判据**判据。
//
// 2026-12-18 用户裁决：子代理派发时指定的 role 必须真的存在；不存在就直接报错，
// 不能回退到 general-purpose 后照常派发。工具路径（session_spawn）已按这条口径
// 落地，hub 批量派发路径（dot.dispatch.create）本文件把它对齐过来：
//
//   - 角色不成立 → **派发前**拒绝该 Worker：不建会话、不落账，并给出点名到
//     「哪个 Worker / 哪个 role / 为什么不成立」的明确报错；
//   - 同批其它 Worker 照常派发（一个失败不阻断整批）；
//   - 未指定 role 的 Worker 回退通用子代理 general-purpose 照常派发
//     （有意保留的"不会裸跑"路径：判据里空串 = 没指定角色）。
//
// 判据本身只有一份：注入的 ResolveSubagentRole 端口（组合根把它接到 Agent Profile
// 目录 + backend/tool/registry 的 checkSubagentRole）。本包不自建角色名单或词表，
// 只断言**策略**（不成立 → 拒绝并派发前拦下）。

// dispatchRoleResolverForTest 是派发期角色校验面的测试桩：语义与生产一致
// （角色成立 → 原样通过；未指定 → 通用子代理；不成立 → 给出点名角色的理由），
// 但不复刻 Agent Profile 目录（目录那一份在 boot/hubapp/hub_roles_test.go 里打）。
func dispatchRoleResolverForTest(roleID string) (string, string) {
	switch roleID {
	case "backend-coding":
		return roleID, ""
	case "":
		return "general-purpose", ""
	case "main-agent":
		return "general-purpose", `角色 "main-agent" 不存在或不可派发：agentprofile: main profile cannot be dispatched as subagent: "main-agent"`
	default:
		return "general-purpose", `角色 "` + roleID + `" 不存在或不可派发：agentprofile: profile not found: "` + roleID + `"`
	}
}

// TestPlanDispatchWorkersRejectsUnknownRoleButKeepsBatch —— 策略层判据：
// 点名了不存在的 role 的 Worker 落进拒绝名单（不派会话号）；同批其它 Worker
// 照常拿到派发计划；未指定 role 的 Worker 回退 general-purpose。
func TestPlanDispatchWorkersRejectsUnknownRoleButKeepsBatch(t *testing.T) {
	workers := []contracthub.DotDispatchWorkerSpec{
		{RoleID: "backend-coding", TargetWorkspaceID: "ws-a", TaskPrompt: "活 A"},
		{RoleID: "no-such-role", TargetWorkspaceID: "ws-b", TaskPrompt: "活 B"},
		{RoleID: "", TargetWorkspaceID: "ws-c", TaskPrompt: "活 C"},
	}
	plans, rejections, err := planDispatchWorkers(workers, dispatchRoleResolverForTest, nil)
	if err != nil {
		t.Fatalf("planDispatchWorkers: %v", err)
	}
	if len(plans) != 2 {
		t.Fatalf("同批其它 Worker 必须照常派发（2 个），实得 %d 个：%+v", len(plans), plans)
	}
	if plans[0].Spec.RoleID != "backend-coding" || plans[0].Spec.TargetWorkspaceID != "ws-a" {
		t.Fatalf("成立的角色必须原样派发：%+v", plans[0])
	}
	if plans[1].Spec.RoleID != "general-purpose" || plans[1].Spec.TargetWorkspaceID != "ws-c" {
		t.Fatalf("未指定 role 必须回退 general-purpose 照常派发：%+v", plans[1])
	}
	if plans[0].SessionID == "" || plans[1].SessionID == "" || plans[0].SessionID == plans[1].SessionID {
		t.Fatalf("照常派发的 Worker 必须各自拿到会话号：%+v", plans)
	}
	if len(rejections) != 1 {
		t.Fatalf("角色不成立的 Worker 必须落进拒绝名单，实得 %d 个：%+v", len(rejections), rejections)
	}
	rejected := rejections[0]
	if rejected.Index != 1 || rejected.RoleID != "no-such-role" || rejected.TargetWorkspaceID != "ws-b" {
		t.Fatalf("拒绝名单必须点名是哪个 Worker / 哪个 role：%+v", rejected)
	}
	if !strings.Contains(rejected.Reason, "no-such-role") || !strings.Contains(rejected.Reason, "profile not found") {
		t.Fatalf("拒绝理由必须原样带出判据的说法（角色不存在）：%+v", rejected.Reason)
	}
}

// TestPlanDispatchWorkersDistinguishesMissingFromNotDispatchable —— 判据的**理由**
// 必须能区分「不存在」与「存在但不可派发」：两种 Worker 的拒绝理由不同，
// 调用方据此知道该换角色还是该换个派发方式。
func TestPlanDispatchWorkersDistinguishesMissingFromNotDispatchable(t *testing.T) {
	workers := []contracthub.DotDispatchWorkerSpec{
		{RoleID: "no-such-role", TargetWorkspaceID: "ws-a", TaskPrompt: "活 A"},
		{RoleID: "main-agent", TargetWorkspaceID: "ws-b", TaskPrompt: "活 B"},
	}
	_, rejections, err := planDispatchWorkers(workers, dispatchRoleResolverForTest, nil)
	if err != nil {
		t.Fatalf("planDispatchWorkers: %v", err)
	}
	if len(rejections) != 2 {
		t.Fatalf("两个角色都不成立，必须都被拒绝：%+v", rejections)
	}
	missing, notDispatchable := rejections[0].Reason, rejections[1].Reason
	if missing == notDispatchable {
		t.Fatalf("「不存在」与「不可派发」的理由必须可区分，实得同一句：%s", missing)
	}
	if !strings.Contains(missing, "profile not found") {
		t.Fatalf("不存在的角色理由必须说清是查不到：%s", missing)
	}
	if !strings.Contains(notDispatchable, "cannot be dispatched") {
		t.Fatalf("不可派发的角色理由必须说清是派发不了：%s", notDispatchable)
	}
}

// TestPlanDispatchWorkersWithoutResolverKeepsRequest —— 校验面未装配（nil）时
// 没有角色目录可比对：如实按请求原样落账，既不编造角色也不误拒。
func TestPlanDispatchWorkersWithoutResolverKeepsRequest(t *testing.T) {
	workers := []contracthub.DotDispatchWorkerSpec{
		{RoleID: "backend-coding", TargetWorkspaceID: "ws-a", TaskPrompt: "活 A"},
	}
	plans, rejections, err := planDispatchWorkers(workers, nil, nil)
	if err != nil {
		t.Fatalf("planDispatchWorkers: %v", err)
	}
	if len(rejections) != 0 || len(plans) != 1 {
		t.Fatalf("未装配校验面时不得拒绝任何 Worker：%+v / %+v", plans, rejections)
	}
	if plans[0].Spec.RoleID != "backend-coding" {
		t.Fatalf("未装配校验面时必须原样落账：%+v", plans[0])
	}
}

// fakeDispatchBoard 是派发账本板侧端口的测试桩：只记 Create 收到的规格与派号，
// 并把它投影成看板行（账本口径：落账的 Worker 就是收到的 Worker）。
type fakeDispatchBoard struct {
	mu         sync.Mutex
	inputs     []apphub.DispatchCreateInput
	dispatchID string
	view       dto.TaskDispatchKVView
}

func (b *fakeDispatchBoard) Create(_ context.Context, input apphub.DispatchCreateInput) (dto.TaskDispatchKVView, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.inputs = append(b.inputs, input)
	view := dto.TaskDispatchKVView{
		DispatchID: b.dispatchID, OwnerDotID: input.OwnerDotID,
		KeySessionID: input.KeySessionID, KeyMessageID: input.KeyMessageID,
		InstructionSummary: input.InstructionSummary,
	}
	for i, spec := range input.Workers {
		view.Workers = append(view.Workers, dto.WorkerAssignmentView{
			WorkerSessionID: input.WorkerSessionIDs[i], RoleID: spec.RoleID,
			Plugin: spec.Plugin, TargetWorkspaceID: spec.TargetWorkspaceID, Status: "running",
		})
	}
	b.view = view
	return view, nil
}

func (b *fakeDispatchBoard) List(_ context.Context, _, _ string, _ bool) ([]dto.TaskDispatchKVView, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return []dto.TaskDispatchKVView{b.view}, nil
}

func (b *fakeDispatchBoard) BeginCancel(context.Context, string, string) ([]dto.WorkerAssignmentView, bool, error) {
	return nil, false, nil
}

func (b *fakeDispatchBoard) Resume(context.Context, string, string, string, string) (dto.TaskDispatchKVView, error) {
	return dto.TaskDispatchKVView{}, nil
}

func (b *fakeDispatchBoard) DiscardWorkerWorktree(context.Context, string) error { return nil }

func (b *fakeDispatchBoard) MarkSpawnFailed(context.Context, string, string, string, string) error {
	return nil
}

func (b *fakeDispatchBoard) WorkerBindingOf(_ context.Context, workerSessionID string) (string, string, bool, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, worker := range b.view.Workers {
		if worker.WorkerSessionID == workerSessionID {
			return worker.RoleID, worker.Plugin, true, nil
		}
	}
	return "", "", false, nil
}

// fakeDispatchBinder 记「会话 → 工作区」绑定：派发建档时会写这里，
// 因此它能证明"某个 Worker 到底有没有被建出会话"。
type fakeDispatchBinder struct {
	mu       sync.Mutex
	bindings map[string]string
}

func (b *fakeDispatchBinder) BindSessionWorkspace(_ context.Context, sessionID, workspaceID string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.bindings == nil {
		b.bindings = map[string]string{}
	}
	b.bindings[sessionID] = workspaceID
	return nil
}

func (b *fakeDispatchBinder) SessionWorkspace(_ context.Context, sessionID string) (string, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	workspaceID, ok := b.bindings[sessionID]
	return workspaceID, ok
}

// workspaces 返回已建会话绑定过的工作区集合（判据：某个工作区有没有被建出会话）。
func (b *fakeDispatchBinder) workspaces() map[string]bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	out := map[string]bool{}
	for _, workspaceID := range b.bindings {
		out[workspaceID] = true
	}
	return out
}

// dispatchHostLauncher 是宿主启动器的测试桩：拉起一个"假宿主"（连回板子注册自己），
// 让 Wake 真的成功——判据要证明"同批其它 Worker 照常派发"，不能停在"没装启动器"。
type dispatchHostLauncher struct {
	pipePath string
	mu       sync.Mutex
	launched []string
	requests []apphub.LaunchRequest
}

func (l *dispatchHostLauncher) Launch(_ context.Context, request apphub.LaunchRequest) error {
	l.mu.Lock()
	l.launched = append(l.launched, request.SessionID)
	l.requests = append(l.requests, request)
	l.mu.Unlock()
	go l.registerHost(request.SessionID)
	return nil
}

func (l *dispatchHostLauncher) launchedSessions() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([]string(nil), l.launched...)
}

func (l *dispatchHostLauncher) launchedRequests() []apphub.LaunchRequest {
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([]apphub.LaunchRequest(nil), l.requests...)
}

// registerHost 连回板子并注册成宿主（后台协程：失败不回传测试框架，
// 只让 Wake 超时暴露——判据仍在主协程里）。
func (l *dispatchHostLauncher) registerHost(sessionID string) {
	conn, err := Dial(context.Background(), l.pipePath, 3*time.Second)
	if err != nil {
		return
	}
	defer conn.Close()
	writer := contracthub.NewFrameWriter(conn)
	reader := contracthub.NewFrameReader(conn)
	hello, err := contracthub.NewRequestFrame("h1", contracthub.MethodHello, map[string]any{
		"install_id": testInstallID, "expected_hub": testHubUPID(),
		"driver_id": "boot-test", "kind": "sessiond",
	})
	if err != nil {
		return
	}
	if err := writer.WriteFrame(hello); err != nil {
		return
	}
	if _, err := reader.ReadFrame(); err != nil {
		return
	}
	upid := contracthub.UPID{SessionID: sessionID, PID: os.Getpid(), StartedAt: time.Now().UTC()}
	register, err := contracthub.NewRequestFrame("h2", contracthub.MethodHostRegister, map[string]any{"upid": upid})
	if err != nil {
		return
	}
	if err := writer.WriteFrame(register); err != nil {
		return
	}
	for {
		if _, err := reader.ReadFrame(); err != nil {
			return
		}
	}
}

// TestDotDispatchCreateRejectsInvalidRoleWorkerWithoutBlockingBatch —— 端到端判据
// （打在协议帧上）：一批 Worker 里有两个角色不成立 → 这两个不建会话、不落账，
// 并有明确报错（点名 Worker / role / 原因，且「不存在」与「不可派发」可区分）；
// 同批另外两个 Worker 照常派发（建会话 + 落账 + 拉宿主）。
func TestDotDispatchCreateRejectsInvalidRoleWorkerWithoutBlockingBatch(t *testing.T) {
	board := &fakeDispatchBoard{dispatchID: "dsp-test-1"}
	binder := &fakeDispatchBinder{}
	launcher := &dispatchHostLauncher{}
	index := apphub.NewMemoryIndex()
	h := newHarnessWithOptions(t, Options{
		Index: index, Leases: apphub.NewMemoryLeases(),
		DispatchBoard:       board,
		WorkspaceBinder:     binder,
		Launcher:            launcher,
		ResolveSubagentRole: dispatchRoleResolverForTest,
		WakeTimeout:         2 * time.Second,
		Now:                 func() time.Time { return fixedNow },
	})
	launcher.pipePath = h.path
	c := h.dialAndHello()

	reply := c.request(contracthub.MethodDotDispatchCreate, contracthub.DotDispatchCreateParams{
		OwnerDotID: "dot-atlas", KeySessionID: "cs-1", KeyMessageID: "m-1",
		InstructionSummary: "把导出链路提速",
		Workers: []contracthub.DotDispatchWorkerSpec{
			{RoleID: "backend-coding", TargetWorkspaceID: "ws-a", TaskPrompt: "活 A"},
			{RoleID: "no-such-role", TargetWorkspaceID: "ws-b", TaskPrompt: "活 B"},
			{RoleID: "main-agent", TargetWorkspaceID: "ws-c", TaskPrompt: "活 C"},
			{RoleID: "", TargetWorkspaceID: "ws-d", TaskPrompt: "活 D"},
		},
	})
	if !reply.Failed() {
		t.Fatalf("角色不成立的 Worker 必须直接报错（不得回退 general-purpose 照常派发）：%+v", reply.Result)
	}
	message := reply.Error.Message
	for _, want := range []string{"第 2 个 Worker", "no-such-role", "profile not found", "第 3 个 Worker", "main-agent", "cannot be dispatched"} {
		if !strings.Contains(message, want) {
			t.Fatalf("报错必须点名是哪个 Worker / 哪个 role / 为什么不成立（缺 %q）：%s", want, message)
		}
	}

	// 落账口径：只有角色成立的 Worker 进账本（被拒的两个连行都没有）。
	board.mu.Lock()
	inputs := append([]apphub.DispatchCreateInput(nil), board.inputs...)
	board.mu.Unlock()
	if len(inputs) != 1 {
		t.Fatalf("角色不成立的 Worker 不得落账（只该有 1 次建账），实得 %d 次", len(inputs))
	}
	ledgered := inputs[0]
	if len(ledgered.Workers) != 2 {
		t.Fatalf("账本里必须只有 2 个角色成立的 Worker，实得 %d 个：%+v", len(ledgered.Workers), ledgered.Workers)
	}
	if ledgered.Workers[0].RoleID != "backend-coding" || ledgered.Workers[0].TargetWorkspaceID != "ws-a" {
		t.Fatalf("成立的角色必须原样落账：%+v", ledgered.Workers[0])
	}
	if ledgered.Workers[1].RoleID != "general-purpose" || ledgered.Workers[1].TargetWorkspaceID != "ws-d" {
		t.Fatalf("未指定 role 的 Worker 必须回退 general-purpose 照常落账：%+v", ledgered.Workers[1])
	}

	// 建会话口径：被拒的两个工作区没有会话；照常派发的两个有会话、有宿主。
	built := binder.workspaces()
	if built["ws-b"] || built["ws-c"] {
		t.Fatalf("角色不成立的 Worker 不得建会话，实得绑定：%+v", built)
	}
	if !built["ws-a"] || !built["ws-d"] {
		t.Fatalf("同批其它 Worker 必须照常建会话，实得绑定：%+v", built)
	}
	launched := launcher.launchedSessions()
	if len(launched) != 2 {
		t.Fatalf("同批其它 Worker 必须照常拉起宿主（2 个），实得 %d 个：%+v", len(launched), launched)
	}
}

// TestWakePassesWorkerRoleFromDispatchLedger 钉住 Wake 对 Worker 会话的反查透传：
// 拉起请求必须携带派工账本里的生效 role_id（backend-coding / general-purpose），
// 且 Worker 仍是顶层请求（IsSubsession=false）。
func TestWakePassesWorkerRoleFromDispatchLedger(t *testing.T) {
	board := &fakeDispatchBoard{dispatchID: "dsp-test-role"}
	binder := &fakeDispatchBinder{}
	launcher := &dispatchHostLauncher{}
	index := apphub.NewMemoryIndex()
	h := newHarnessWithOptions(t, Options{
		Index: index, Leases: apphub.NewMemoryLeases(),
		DispatchBoard:       board,
		WorkspaceBinder:     binder,
		Launcher:            launcher,
		ResolveSubagentRole: dispatchRoleResolverForTest,
		WakeTimeout:         2 * time.Second,
		Now:                 func() time.Time { return fixedNow },
	})
	launcher.pipePath = h.path
	c := h.dialAndHello()
	reply := c.request(contracthub.MethodDotDispatchCreate, contracthub.DotDispatchCreateParams{
		OwnerDotID: "dot-atlas", KeySessionID: "cs-role", KeyMessageID: "m-role",
		InstructionSummary: "派发两个不同角色",
		Workers: []contracthub.DotDispatchWorkerSpec{
			{RoleID: "backend-coding", TargetWorkspaceID: "ws-a", TaskPrompt: "活 A"},
			{RoleID: "", TargetWorkspaceID: "ws-b", TaskPrompt: "活 B"},
		},
	})
	if reply.Failed() {
		t.Fatalf("dot.dispatch.create 失败：%+v", reply.Error)
	}
	board.mu.Lock()
	input := board.inputs[0]
	board.mu.Unlock()
	wantRoles := map[string]string{}
	for i, spec := range input.Workers {
		wantRoles[input.WorkerSessionIDs[i]] = spec.RoleID
	}
	requests := launcher.launchedRequests()
	if len(requests) != 2 {
		t.Fatalf("应拉起 2 个 Worker，实得 %d 个：%+v", len(requests), requests)
	}
	for _, request := range requests {
		if request.IsSubsession {
			t.Fatalf("Worker 必须是顶层启动请求，实得 IsSubsession=true：%+v", request)
		}
		want, ok := wantRoles[request.SessionID]
		if !ok {
			t.Fatalf("拉起请求含未知会话 %q：%+v", request.SessionID, request)
		}
		if request.WorkerRole != want {
			t.Fatalf("session=%s WorkerRole=%q，want %q（账本生效角色未透传到 LaunchRequest）",
				request.SessionID, request.WorkerRole, want)
		}
	}
}
