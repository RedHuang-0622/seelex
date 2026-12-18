package hubapp

import (
	"context"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	apphub "github.com/RedHuang-0622/seelex/application/hub"
	hubsrv "github.com/RedHuang-0622/seelex/application/hub/server"
	settingsowner "github.com/RedHuang-0622/seelex/application/hub/settings"
	"github.com/RedHuang-0622/seelex/application/hub/units/boardunit"
	"github.com/RedHuang-0622/seelex/application/hub/units/sessionunit"
	"github.com/RedHuang-0622/seelex/application/hub/units/subagentunit"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
)

// hub_roles_test.go —— hub 侧派发期角色（Agent Profile）校验面。
//
// dot.dispatch.create 一次批量派发多个 Worker，每个 Worker 带 role_id（工种 = 子代理
// 角色）。**判据只有一份**：Agent Profile 目录的 ResolveForDispatch（经
// backend/tool/registry 的 checkSubagentRole 那一族），工具路径 session_spawn 与
// hub 批量派发共用它。
//
// 2026-12-18 用户裁决：指定的 role 必须真的存在；不存在就**直接报错**，不能回退到
// general-purpose 后照常派发。本文件钉住两件事：
//   1. 判据面（hubRoleResolver）：理由必须能区分「不存在」与「存在但不可派发」，
//      且未指定 role 的缺省是通用子代理 general-purpose（"不会裸跑"路径）；
//   2. 派发面（真实判据 + 真实派发账本）：角色不成立的 Worker 不建会话、不落账，
//      并有明确报错；同批其它 Worker 照常派发。

// TestHubRoleResolverReportsFaultForUnknownRole 覆盖 hub 侧派发期角色校验面的**端口
// 契约**：存在的内置角色原样通过；未知角色与语法非法的角色都给出点名角色的理由。
//
// 端口返回的 general-purpose 只是"角色不成立"的标记值——**决定不派发的是调用点**
// （application/hub/server/dot_dispatch_rpc.go：派发前拒绝该 Worker）。
func TestHubRoleResolverReportsFaultForUnknownRole(t *testing.T) {
	resolver := newHubRoleResolver(t.TempDir())

	if effective, fault := resolver.ResolveSubagentRole("backend-coding"); fault != "" || effective != "backend-coding" {
		t.Fatalf("存在的角色必须原样通过，得 effective=%q fault=%q", effective, fault)
	}
	effective, fault := resolver.ResolveSubagentRole("no-such-role")
	if effective != "general-purpose" || !strings.Contains(fault, "no-such-role") {
		t.Fatalf("未知角色必须点名并给出理由，得 effective=%q fault=%q", effective, fault)
	}
	effective, fault = resolver.ResolveSubagentRole("../evil")
	if effective != "general-purpose" || !strings.Contains(fault, "语法非法") {
		t.Fatalf("语法非法的角色必须被语法检查拒绝，得 effective=%q fault=%q", effective, fault)
	}
}

// TestHubRoleResolverDistinguishesMissingFromNotDispatchable —— 判据的**理由**必须
// 能区分「目录里查不到」与「查到了但不可派发」：hub 的报错要把这条理由原样带给
// 调用方，调用方才知道该换角色还是该换个派发方式。
//
// 两条理由的措辞来自 agentprofile 的两条哨兵错误（profile not found /
// main profile cannot be dispatched as subagent）——判据只有一份，理由也只有一份。
func TestHubRoleResolverDistinguishesMissingFromNotDispatchable(t *testing.T) {
	resolver := newHubRoleResolver(t.TempDir())

	_, missing := resolver.ResolveSubagentRole("no-such-role")
	_, notDispatchable := resolver.ResolveSubagentRole("main-agent")
	if missing == "" || notDispatchable == "" {
		t.Fatalf("两种角色不成立都必须给出理由：missing=%q notDispatchable=%q", missing, notDispatchable)
	}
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

// TestHubRoleResolverUnspecifiedRoleUsesGeneralPurpose —— 未指定 role 的缺省是通用
// 子代理 general-purpose（"不会裸跑"：空装配的子会话没有 system prompt 与 plugins）。
// 这条缺省与工具路径 session_spawn 同源（同一份判据）。
func TestHubRoleResolverUnspecifiedRoleUsesGeneralPurpose(t *testing.T) {
	resolver := newHubRoleResolver(t.TempDir())

	effective, fault := resolver.ResolveSubagentRole("")
	if fault != "" {
		t.Fatalf("未指定 role 不是角色不成立：%q", fault)
	}
	if effective != "general-purpose" {
		t.Fatalf("未指定 role 必须回退通用子代理 general-purpose，得 %q", effective)
	}
}

// fakeDispatchWorkspaceBinder 记「会话 → 工作区」绑定：派发建档时会写这里，
// 因此它能证明"某个 Worker 到底有没有被建出会话"。
type fakeDispatchWorkspaceBinder struct {
	mu       sync.Mutex
	bindings map[string]string
}

func (b *fakeDispatchWorkspaceBinder) BindSessionWorkspace(_ context.Context, sessionID, workspaceID string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.bindings == nil {
		b.bindings = map[string]string{}
	}
	b.bindings[sessionID] = workspaceID
	return nil
}

func (b *fakeDispatchWorkspaceBinder) SessionWorkspace(_ context.Context, sessionID string) (string, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	workspaceID, ok := b.bindings[sessionID]
	return workspaceID, ok
}

// workspaces 返回已建会话绑定过的工作区集合。
func (b *fakeDispatchWorkspaceBinder) workspaces() map[string]bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	out := map[string]bool{}
	for _, workspaceID := range b.bindings {
		out[workspaceID] = true
	}
	return out
}

// fakeDispatchHostLauncher 是宿主启动器的测试桩：拉起一个"假宿主"（连回板子注册
// 自己），让 Wake 真的成功——判据要证明"同批其它 Worker 照常派发"，不能停在
// "启动器没装配"这一档。
type fakeDispatchHostLauncher struct {
	pipePath string
	hub      contracthub.HubUPID
	mu       sync.Mutex
	launched []string
}

func (l *fakeDispatchHostLauncher) Launch(_ context.Context, request apphub.LaunchRequest) error {
	l.mu.Lock()
	l.launched = append(l.launched, request.SessionID)
	l.mu.Unlock()
	go l.registerHost(request.SessionID)
	return nil
}

func (l *fakeDispatchHostLauncher) launchedSessions() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([]string(nil), l.launched...)
}

// registerHost 连回板子并注册成宿主（后台协程：失败不回传测试框架，
// 只让 Wake 超时暴露——判据仍在主协程里）。
func (l *fakeDispatchHostLauncher) registerHost(sessionID string) {
	conn, err := hubsrv.Dial(context.Background(), l.pipePath, 3*time.Second)
	if err != nil {
		return
	}
	defer conn.Close()
	writer := contracthub.NewFrameWriter(conn)
	reader := contracthub.NewFrameReader(conn)
	hello, err := contracthub.NewRequestFrame("h1", contracthub.MethodHello, map[string]any{
		"install_id": l.hub.InstallID, "expected_hub": l.hub,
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

// TestHubDispatchRejectsWorkerWithUnknownRole —— 端到端判据（真实判据 + 真实派发
// 账本 + 真实协议帧）：一批 Worker 里点名了不存在 / 不可派发的 role 的 Worker
// **不建会话、不落账**，并有明确报错（点名 Worker / role / 原因，且「不存在」与
// 「不可派发」可区分）；同批其它 Worker 照常派发；未指定 role 的 Worker 回退
// general-purpose 照常派发。
func TestHubDispatchRejectsWorkerWithUnknownRole(t *testing.T) {
	dataRoot := t.TempDir()
	board := newHubDispatchPort(dataRoot, nil)
	resolver := newHubRoleResolver(dataRoot)
	binder := &fakeDispatchWorkspaceBinder{}
	launcher := &fakeDispatchHostLauncher{}
	hubUPID := contracthub.HubUPID{
		InstallID: "seelex-hub-roles-test", PID: os.Getpid(),
		StartedAt: time.Date(2026, 12, 18, 9, 0, 0, 0, time.UTC),
		BootID:    "boot-roles-test", ProtoVersion: contracthub.ProtoVersion,
	}
	pipePath := testPipePath(t)
	listener, err := hubsrv.Listen(pipePath)
	if err != nil {
		t.Fatalf("Listen(%q): %v", pipePath, err)
	}
	server, err := hubsrv.New(hubsrv.Options{
		Hub: hubUPID, Listener: listener,
		Index: apphub.NewMemoryIndex(), Leases: apphub.NewMemoryLeases(),
		DispatchBoard:       board,
		ResolveSubagentRole: resolver.ResolveSubagentRole,
		WorkspaceBinder:     binder,
		Launcher:            launcher,
		WakeTimeout:         2 * time.Second,
		Now:                 func() time.Time { return time.Date(2026, 12, 18, 9, 0, 0, 0, time.UTC) },
		BoardPresence:       &boardunit.Presence{},
		SubagentProjection:  subagentunit.Projection{},
		SessionResidency: sessionunit.New(sessionunit.Options{
			Index: apphub.NewMemoryIndex(), Now: func() time.Time { return time.Date(2026, 12, 18, 9, 0, 0, 0, time.UTC) },
		}),
		Settings: settingsowner.New(),
	})
	if err != nil {
		t.Fatalf("hubsrv.New: %v", err)
	}
	served := make(chan error, 1)
	go func() { served <- server.Serve() }()
	t.Cleanup(func() {
		_ = server.Close()
		<-served
	})
	launcher.pipePath = pipePath
	launcher.hub = hubUPID

	conn, err := hubsrv.Dial(context.Background(), pipePath, 5*time.Second)
	if err != nil {
		t.Fatalf("Dial(%q): %v", pipePath, err)
	}
	defer conn.Close()
	writer := contracthub.NewFrameWriter(conn)
	reader := contracthub.NewFrameReader(conn)
	hello, err := contracthub.NewRequestFrame("c1", contracthub.MethodHello, map[string]any{
		"install_id": hubUPID.InstallID, "expected_hub": hubUPID,
		"driver_id": "boot-test", "kind": "tui",
	})
	if err != nil {
		t.Fatalf("构造 hello: %v", err)
	}
	if err := writer.WriteFrame(hello); err != nil {
		t.Fatalf("写 hello: %v", err)
	}
	if _, err := reader.ReadFrame(); err != nil {
		t.Fatalf("读 hello 回执: %v", err)
	}

	dispatch, err := contracthub.NewRequestFrame("c2", contracthub.MethodDotDispatchCreate,
		contracthub.DotDispatchCreateParams{
			OwnerDotID: "dot-atlas", KeySessionID: "cs-1", KeyMessageID: "m-1",
			InstructionSummary: "把导出链路提速",
			Workers: []contracthub.DotDispatchWorkerSpec{
				{RoleID: "backend-coding", TargetWorkspaceID: "ws-a", TaskPrompt: "活 A"},
				{RoleID: "no-such-role", TargetWorkspaceID: "ws-b", TaskPrompt: "活 B"},
				{RoleID: "main-agent", TargetWorkspaceID: "ws-c", TaskPrompt: "活 C"},
				{RoleID: "", TargetWorkspaceID: "ws-d", TaskPrompt: "活 D"},
			},
		})
	if err != nil {
		t.Fatalf("构造 dot.dispatch.create: %v", err)
	}
	if err := writer.WriteFrame(dispatch); err != nil {
		t.Fatalf("写 dot.dispatch.create: %v", err)
	}
	reply, err := reader.ReadFrame()
	if err != nil {
		t.Fatalf("读 dot.dispatch.create 回执: %v", err)
	}
	if !reply.Failed() {
		t.Fatalf("角色不成立的 Worker 必须直接报错（不得回退 general-purpose 照常派发）")
	}
	message := reply.Error.Message
	for _, want := range []string{"第 2 个 Worker", "no-such-role", "profile not found", "第 3 个 Worker", "main-agent", "cannot be dispatched"} {
		if !strings.Contains(message, want) {
			t.Fatalf("报错必须点名是哪个 Worker / 哪个 role / 为什么不成立（缺 %q）：%s", want, message)
		}
	}

	// 落账口径：账本里只有角色成立的 Worker（被拒的两个连行都没有）。
	records, err := board.List(context.Background(), "dot-atlas", "", false)
	if err != nil {
		t.Fatalf("读派发看板: %v", err)
	}
	if len(records) != 1 {
		t.Fatalf("派发单必须只有 1 条，实得 %d 条", len(records))
	}
	ledgered := records[0].Workers
	if len(ledgered) != 2 {
		t.Fatalf("账本里必须只有 2 个角色成立的 Worker，实得 %d 个：%+v", len(ledgered), ledgered)
	}
	if ledgered[0].RoleID != "backend-coding" || ledgered[0].TargetWorkspaceID != "ws-a" {
		t.Fatalf("成立的角色必须原样落账：%+v", ledgered[0])
	}
	if ledgered[1].RoleID != "general-purpose" || ledgered[1].TargetWorkspaceID != "ws-d" {
		t.Fatalf("未指定 role 的 Worker 必须回退 general-purpose 照常落账：%+v", ledgered[1])
	}

	// 建会话口径：被拒的两个工作区没有会话；照常派发的两个有会话、有宿主。
	built := binder.workspaces()
	if built["ws-b"] || built["ws-c"] {
		t.Fatalf("角色不成立的 Worker 不得建会话，实得绑定：%+v", built)
	}
	if !built["ws-a"] || !built["ws-d"] {
		t.Fatalf("同批其它 Worker 必须照常建会话，实得绑定：%+v", built)
	}
	if len(launcher.launchedSessions()) != 2 {
		t.Fatalf("同批其它 Worker 必须照常拉起宿主（2 个），实得 %+v", launcher.launchedSessions())
	}
}
