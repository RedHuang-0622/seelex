package dotsessiondapp

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	toolmemory "github.com/RedHuang-0622/seelex/backend/tool/memory"
	"github.com/RedHuang-0622/seelex/boot/sessiondapp"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
)

// sessiond_dot_dispatch_test.go —— 任务派发四工具的工具面判据（v30 M3）：
//   - 注册面：四工具进管家白名单（物理拔手后仍可见；D8 门禁钉住）；
//   - dot_task_board：mark_read 透传（S13 的消费面）；
//   - dot_dispatch_workers：K 锚点 = ctx 渠道上下文的聊天会话 + 本回合提交身份
//     （人类指令消息的真实锚——工具层不空编锚点）；
//   - dot_cancel_dispatch / dot_resume_worker：必填校验 + 锚点缺位诚实拒绝；
//   - 上行链缺席（无板可连）：显式报错优于静默。

// dispatchCaptureLink 是捕获 RPC 的测试上行链（callOverride 缝）。
type dispatchCaptureLink struct {
	link    *stewardBoardLink
	methods []string
	bodies  []string
}

func newDispatchCaptureLink() *dispatchCaptureLink {
	capture := &dispatchCaptureLink{}
	capture.link = &stewardBoardLink{
		callOverride: func(method string, params any) (string, error) {
			capture.methods = append(capture.methods, method)
			raw, _ := json.Marshal(params)
			capture.bodies = append(capture.bodies, string(raw))
			return `{"captured":true}`, nil
		},
	}
	return capture
}

func TestDotDispatchToolsRegisteredAndWhitelisted(t *testing.T) {
	runtime := newStubRuntime()
	registerDotDispatchTools(runtime, newDispatchCaptureLink().link)
	for _, name := range []string{"dot_task_board", "dot_dispatch_workers", "dot_cancel_dispatch", "dot_resume_worker"} {
		if _, ok := runtime.tools[name]; !ok {
			t.Fatalf("工具 %q 必须注册", name)
		}
		if _, ok := sessiondapp.DotStewardToolWhitelist()[name]; !ok {
			t.Fatalf("工具 %q 必须进管家白名单（物理拔手后仍可见）", name)
		}
	}
}

func TestDotTaskBoardPassthroughMarkRead(t *testing.T) {
	capture := newDispatchCaptureLink()
	runtime := newStubRuntime()
	registerDotTaskBoardTool(runtime, capture.link)

	ctx := contracthub.WithTurnDotContext(context.Background(), &contracthub.DotTurnContext{DotID: "dot-1"})
	ctx = toolmemory.WithDotConversation(ctx, "dot-1")
	if _, err := callToolCtx(t, runtime, ctx, "dot_task_board", `{"mark_read":true}`); err != nil {
		t.Fatalf("dot_task_board: %v", err)
	}
	if len(capture.methods) != 1 || capture.methods[0] != contracthub.MethodDotDispatchList {
		t.Fatalf("必须调 dot.dispatch.list: %v", capture.methods)
	}
	var params contracthub.DotDispatchListParams
	if err := json.Unmarshal([]byte(capture.bodies[0]), &params); err != nil {
		t.Fatalf("解码: %v", err)
	}
	if params.DotID != "dot-1" || !params.MarkRead || params.TargetDotID != "" {
		t.Fatalf("读面参数: %+v", params)
	}
}

func TestDotDispatchWorkersAnchorsKeyFromContext(t *testing.T) {
	capture := newDispatchCaptureLink()
	runtime := newStubRuntime()
	registerDotDispatchWorkersTool(runtime, capture.link)

	// 有锚：聊天会话 + 本回合提交身份（人类指令消息）。
	ctx := contracthub.WithTurnDotContext(context.Background(), &contracthub.DotTurnContext{
		DotID: "dot-1", ChatSessionID: "cs-group",
	})
	ctx = toolmemory.WithDotConversation(ctx, "dot-1")
	ctx = sessiondapp.WithTurnClientMsgIDs(ctx, "cm-instruction-7")
	body := `{"instruction_summary":"把导出提速","workers":[{"role_id":"backend","target_workspace_id":"proj-a","task_prompt":"改结算域"}]}`
	if _, err := callToolCtx(t, runtime, ctx, "dot_dispatch_workers", body); err != nil {
		t.Fatalf("dot_dispatch_workers: %v", err)
	}
	var params contracthub.DotDispatchCreateParams
	if err := json.Unmarshal([]byte(capture.bodies[0]), &params); err != nil {
		t.Fatalf("解码: %v", err)
	}
	if params.OwnerDotID != "dot-1" || params.KeySessionID != "cs-group" || params.KeyMessageID != "cm-instruction-7" {
		t.Fatalf("K 锚点必须来自渠道上下文 + 提交身份: %+v", params)
	}
	if len(params.Workers) != 1 || params.Workers[0].TargetWorkspaceID != "proj-a" {
		t.Fatalf("worker 规格: %+v", params.Workers)
	}

	// 无锚（有 Dot 身份但不在聊天会话回合）：诚实拒绝，不空编锚点。
	noRoom := toolmemory.WithDotConversation(context.Background(), "dot-1")
	if _, err := callToolCtx(t, runtime, noRoom, "dot_dispatch_workers", body); err == nil ||
		!strings.Contains(err.Error(), "锚点") {
		t.Fatalf("锚点缺位必须显式拒绝: %v", err)
	}
	// 空 worker 表拒绝。
	if _, err := callToolCtx(t, runtime, ctx, "dot_dispatch_workers", `{"workers":[]}`); err == nil {
		t.Fatal("空 worker 表必须拒绝")
	}
}

// TestDotDispatchWorkersCarryKeyAnchor —— 派工请求带 K 锚点与 worker 规格。
//
// v34 删了自报的 `owner_session_id`：Worker 与 Dot master 的关系落在板侧派工账本，
// 管家不再自报父会话；这里顺带钉住线上请求里不再有这个键。
func TestDotDispatchWorkersCarryKeyAnchor(t *testing.T) {
	capture := newDispatchCaptureLink()
	runtime := newStubRuntime()
	registerDotDispatchWorkersTool(runtime, capture.link)
	body := `{"workers":[{"target_workspace_id":"proj-a","task_prompt":"改结算域"}]}`

	ctx := contracthub.WithTurnDotContext(context.Background(), &contracthub.DotTurnContext{
		DotID: "dot-1", ChatSessionID: "cs-group",
	})
	ctx = toolmemory.WithDotConversation(ctx, "dot-1")
	ctx = sessiondapp.WithTurnClientMsgIDs(ctx, "cm-2")
	if _, err := callToolCtx(t, runtime, ctx, "dot_dispatch_workers", body); err != nil {
		t.Fatalf("dot_dispatch_workers: %v", err)
	}
	var params contracthub.DotDispatchCreateParams
	if err := json.Unmarshal([]byte(capture.bodies[0]), &params); err != nil {
		t.Fatalf("解码: %v", err)
	}
	if params.KeySessionID != "cs-group" || params.KeyMessageID != "cm-2" || params.OwnerDotID != "dot-1" {
		t.Fatalf("K 锚点不对：%+v", params)
	}
	if len(params.Workers) != 1 || params.Workers[0].TargetWorkspaceID != "proj-a" {
		t.Fatalf("worker 规格不对：%+v", params.Workers)
	}
	if strings.Contains(capture.bodies[0], `"owner_session_id"`) {
		t.Fatalf("v33 的 owner_session_id 仍在派工请求里：%s", capture.bodies[0])
	}
}

// TestDotDispatchWorkersToolAcceptsPluginParam 钉住工具入参增量：workers[] 每项可带
// 可选 plugin；显式值原样上行，空/全空白按共享 helper 归一为 default。
func TestDotDispatchWorkersToolAcceptsPluginParam(t *testing.T) {
	capture := newDispatchCaptureLink()
	runtime := newStubRuntime()
	registerDotDispatchWorkersTool(runtime, capture.link)
	ctx := contracthub.WithTurnDotContext(context.Background(), &contracthub.DotTurnContext{
		DotID: "dot-1", ChatSessionID: "cs-group",
	})
	ctx = toolmemory.WithDotConversation(ctx, "dot-1")
	ctx = sessiondapp.WithTurnClientMsgIDs(ctx, "cm-plugin")
	body := `{"instruction_summary":"按插件派活","workers":[` +
		`{"role_id":"backend-coding","target_workspace_id":"proj-a","task_prompt":"A活","plugin":"software-engineering"},` +
		`{"role_id":"backend-coding","target_workspace_id":"proj-b","task_prompt":"B活"},` +
		`{"role_id":"backend-coding","target_workspace_id":"proj-c","task_prompt":"C活","plugin":"   "}]}`
	if _, err := callToolCtx(t, runtime, ctx, "dot_dispatch_workers", body); err != nil {
		t.Fatalf("dot_dispatch_workers: %v", err)
	}
	if len(capture.methods) != 1 || capture.methods[0] != contracthub.MethodDotDispatchCreate {
		t.Fatalf("应调用 dot.dispatch.create：%v", capture.methods)
	}
	var params contracthub.DotDispatchCreateParams
	if err := json.Unmarshal([]byte(capture.bodies[0]), &params); err != nil {
		t.Fatalf("解码: %v", err)
	}
	if len(params.Workers) != 3 {
		t.Fatalf("workers 数量 = %d：%+v", len(params.Workers), params.Workers)
	}
	want := []string{"software-engineering", "default", "default"}
	for i, plugin := range want {
		if params.Workers[i].Plugin != plugin {
			t.Fatalf("第 %d 个 Worker plugin = %q，want %q", i+1, params.Workers[i].Plugin, plugin)
		}
	}
}

// TestDotDispatchWorkersErrorMentionsAvailablePlugins 钉住工具层不维护第二份插件
// 名单：hub 返回的未知插件错误（含可用插件列表与重派提示）原样转发给 Dot。
func TestDotDispatchWorkersErrorMentionsAvailablePlugins(t *testing.T) {
	hubErr := errors.New(`dot.dispatch.create: 第 1 个 Worker（目标工作区 proj-a，plugin="ghost"）插件不成立：` +
		`plugin "ghost" 未安装；可用插件: default, software-engineering；请用已安装插件重派`)
	capture := &dispatchCaptureLink{}
	capture.link = &stewardBoardLink{callOverride: func(_ string, _ any) (string, error) {
		return "", hubErr
	}}
	runtime := newStubRuntime()
	registerDotDispatchWorkersTool(runtime, capture.link)
	ctx := contracthub.WithTurnDotContext(context.Background(), &contracthub.DotTurnContext{
		DotID: "dot-1", ChatSessionID: "cs-group",
	})
	ctx = toolmemory.WithDotConversation(ctx, "dot-1")
	ctx = sessiondapp.WithTurnClientMsgIDs(ctx, "cm-ghost")
	body := `{"workers":[{"role_id":"backend-coding","target_workspace_id":"proj-a","task_prompt":"A活","plugin":"ghost"}]}`
	_, err := callToolCtx(t, runtime, ctx, "dot_dispatch_workers", body)
	if err == nil {
		t.Fatal("hub 拒绝未知插件时必须把错误转发给 Dot")
	}
	for _, want := range []string{"第 1 个 Worker", "proj-a", "ghost", "default", "software-engineering", "重派"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("转发错误缺 %q：%v", want, err)
		}
	}
}

// TestDotDispatchWorkersRoleFallbackReportedWithWorkerName 覆盖批量 Worker 的派发期
// 角色校验：某 Worker 的 role 不存在时板侧回退 general-purpose 并照常派发（回执里
// role_id 与请求值不同），工具层把异常拿回管家并点名是哪一个 Worker 缺对应角色；
// 同批其它 Worker 不受影响（全部 Worker 原样上行，板侧逐条校验）。
func TestDotDispatchWorkersRoleFallbackReportedWithWorkerName(t *testing.T) {
	reply := `{"record":{"dispatch_id":"dsp-9","instruction_summary":"派活","workers":[` +
		`{"worker_session_id":"w-bad","role_id":"general-purpose","target_workspace_id":"proj-a","status":"running"},` +
		`{"worker_session_id":"w-ok","role_id":"backend-coding","target_workspace_id":"proj-b","status":"running"}]}}`
	capture := &dispatchCaptureLink{}
	var bodies []string
	capture.link = &stewardBoardLink{callOverride: func(method string, params any) (string, error) {
		capture.methods = append(capture.methods, method)
		raw, _ := json.Marshal(params)
		bodies = append(bodies, string(raw))
		return reply, nil
	}}
	runtime := newStubRuntime()
	registerDotDispatchWorkersTool(runtime, capture.link)
	ctx := contracthub.WithTurnDotContext(context.Background(), &contracthub.DotTurnContext{
		DotID: "dot-1", ChatSessionID: "cs-group",
	})
	ctx = toolmemory.WithDotConversation(ctx, "dot-1")
	ctx = sessiondapp.WithTurnClientMsgIDs(ctx, "cm-9")
	body := `{"instruction_summary":"派活","workers":[` +
		`{"role_id":"no-such-role","target_workspace_id":"proj-a","task_prompt":"A活"},` +
		`{"role_id":"backend-coding","target_workspace_id":"proj-b","task_prompt":"B活"}]}`

	_, err := callToolCtx(t, runtime, ctx, "dot_dispatch_workers", body)
	if err == nil {
		t.Fatal("role 不存在的 Worker 必须返回异常")
	}
	for _, want := range []string{"第 1 个 Worker", "proj-a", "w-bad", "no-such-role", "general-purpose", "dsp-9"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("异常必须点名缺失角色的 Worker 并带上回执（缺 %q）: %v", want, err)
		}
	}
	if strings.Contains(err.Error(), "第 2 个 Worker") {
		t.Fatalf("合法角色（第 2 个 Worker）不得被异常点名: %v", err)
	}
	var params contracthub.DotDispatchCreateParams
	if err := json.Unmarshal([]byte(bodies[0]), &params); err != nil {
		t.Fatalf("解码: %v", err)
	}
	if len(params.Workers) != 2 || params.Workers[0].RoleID != "no-such-role" || params.Workers[1].RoleID != "backend-coding" {
		t.Fatalf("两个 Worker 必须都原样上行（由板侧逐条校验并回退）: %+v", params.Workers)
	}
}

// TestDotDispatchWorkersAllRolesPresentReturnsReceipt：角色全合法（回执里的 role_id
// 与请求一致）时原样交回回执，不报异常。
func TestDotDispatchWorkersAllRolesPresentReturnsReceipt(t *testing.T) {
	reply := `{"record":{"dispatch_id":"dsp-10","workers":[` +
		`{"worker_session_id":"w-ok","role_id":"backend-coding","target_workspace_id":"proj-b","status":"running"}]}}`
	capture := &dispatchCaptureLink{}
	capture.link = &stewardBoardLink{callOverride: func(method string, params any) (string, error) {
		capture.methods = append(capture.methods, method)
		raw, _ := json.Marshal(params)
		capture.bodies = append(capture.bodies, string(raw))
		return reply, nil
	}}
	runtime := newStubRuntime()
	registerDotDispatchWorkersTool(runtime, capture.link)
	ctx := contracthub.WithTurnDotContext(context.Background(), &contracthub.DotTurnContext{
		DotID: "dot-1", ChatSessionID: "cs-group",
	})
	ctx = toolmemory.WithDotConversation(ctx, "dot-1")
	ctx = sessiondapp.WithTurnClientMsgIDs(ctx, "cm-10")
	body := `{"workers":[{"role_id":"backend-coding","target_workspace_id":"proj-b","task_prompt":"B活"}]}`

	out, err := callToolCtx(t, runtime, ctx, "dot_dispatch_workers", body)
	if err != nil {
		t.Fatalf("角色全合法不得报异常: %v", err)
	}
	if !strings.Contains(out, "dsp-10") {
		t.Fatalf("合法派发必须原样交回回执: %q", out)
	}
}

func TestDotCancelAndResumeValidateParams(t *testing.T) {
	capture := newDispatchCaptureLink()
	runtime := newStubRuntime()
	registerDotCancelDispatchTool(runtime, capture.link)
	registerDotResumeWorkerTool(runtime, capture.link)

	ctx := contracthub.WithTurnDotContext(context.Background(), &contracthub.DotTurnContext{DotID: "dot-1"})
	ctx = toolmemory.WithDotConversation(ctx, "dot-1")

	if _, err := callToolCtx(t, runtime, ctx, "dot_cancel_dispatch", `{"dispatch_id":"dsp-1"}`); err != nil {
		t.Fatalf("cancel: %v", err)
	}
	var cancel contracthub.DotCancelDispatchParams
	if err := json.Unmarshal([]byte(capture.bodies[0]), &cancel); err != nil {
		t.Fatalf("解码: %v", err)
	}
	if cancel.ActorDotID != "dot-1" || cancel.DispatchID != "dsp-1" {
		t.Fatalf("刹停参数: %+v", cancel)
	}

	if _, err := callToolCtx(t, runtime, ctx, "dot_resume_worker", `{"worker_session_id":"w-9","consent_message_id":"m-human","mandate_upgrade":"放开写盘"}`); err != nil {
		t.Fatalf("resume: %v", err)
	}
	var resume contracthub.DotResumeWorkerParams
	if err := json.Unmarshal([]byte(capture.bodies[1]), &resume); err != nil {
		t.Fatalf("解码: %v", err)
	}
	if resume.ActorDotID != "dot-1" || resume.WorkerSessionID != "w-9" || resume.ConsentMessageID != "m-human" {
		t.Fatalf("续跑参数: %+v", resume)
	}

	// 必填校验：缺锚点的续跑必须拒绝（板侧还会做存在性+人类性实证）。
	if _, err := callToolCtx(t, runtime, ctx, "dot_resume_worker", `{"worker_session_id":"w-9"}`); err == nil {
		t.Fatal("缺 consent_message_id 必须拒绝")
	}
	if _, err := callToolCtx(t, runtime, ctx, "dot_cancel_dispatch", `{}`); err == nil {
		t.Fatal("缺 dispatch_id 必须拒绝")
	}
}

func TestDotDispatchToolsHonestWithoutUplink(t *testing.T) {
	runtime := newStubRuntime()
	registerDotDispatchTools(runtime, nil) // 无板可连
	ctx := contracthub.WithTurnDotContext(context.Background(), &contracthub.DotTurnContext{DotID: "dot-1"})
	ctx = toolmemory.WithDotConversation(ctx, "dot-1")
	for name, args := range map[string]string{"dot_task_board": `{}`, "dot_cancel_dispatch": `{"dispatch_id":"dsp-x"}`} {
		if _, err := callToolCtx(t, runtime, ctx, name, args); err == nil ||
			!strings.Contains(err.Error(), "上行通道未装配") {
			t.Fatalf("%s 无上行链必须诚实报错: %v", name, err)
		}
	}
}
