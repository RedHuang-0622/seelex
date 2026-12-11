package dotsessiondapp

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	toolmemory "github.com/RedHuang-0622/seelex/backend/tool/memory"
	"github.com/RedHuang-0622/seelex/boot/sessiondapp"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
	coretask "github.com/RedHuang-0622/seelex/kernel/task"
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

// TestDotDispatchWorkersCarryOwnerSession —— Worker 的所属对象来自本回合会话 id；
// ctx 里没有时回退 K 锚点（指令聊天会话），不空编父会话。
func TestDotDispatchWorkersCarryOwnerSession(t *testing.T) {
	capture := newDispatchCaptureLink()
	runtime := newStubRuntime()
	registerDotDispatchWorkersTool(runtime, capture.link)
	body := `{"workers":[{"target_workspace_id":"proj-a","task_prompt":"改结算域"}]}`

	ctx := contracthub.WithTurnDotContext(context.Background(), &contracthub.DotTurnContext{
		DotID: "dot-1", ChatSessionID: "cs-group",
	})
	ctx = toolmemory.WithDotConversation(ctx, "dot-1")
	ctx = sessiondapp.WithTurnClientMsgIDs(ctx, "cm-1")
	ctx = coretask.WithSessionID(ctx, "dot-master-session")
	if _, err := callToolCtx(t, runtime, ctx, "dot_dispatch_workers", body); err != nil {
		t.Fatalf("dot_dispatch_workers: %v", err)
	}
	var withOwner contracthub.DotDispatchCreateParams
	if err := json.Unmarshal([]byte(capture.bodies[0]), &withOwner); err != nil {
		t.Fatalf("解码: %v", err)
	}
	if withOwner.OwnerSessionID != "dot-master-session" {
		t.Fatalf("OwnerSessionID = %q，期望 ctx 里的 dot-master-session", withOwner.OwnerSessionID)
	}

	fallback := contracthub.WithTurnDotContext(context.Background(), &contracthub.DotTurnContext{
		DotID: "dot-1", ChatSessionID: "cs-group",
	})
	fallback = toolmemory.WithDotConversation(fallback, "dot-1")
	fallback = sessiondapp.WithTurnClientMsgIDs(fallback, "cm-2")
	if _, err := callToolCtx(t, runtime, fallback, "dot_dispatch_workers", body); err != nil {
		t.Fatalf("dot_dispatch_workers（无 ctx 会话 id）: %v", err)
	}
	var withoutOwner contracthub.DotDispatchCreateParams
	if err := json.Unmarshal([]byte(capture.bodies[1]), &withoutOwner); err != nil {
		t.Fatalf("解码: %v", err)
	}
	if withoutOwner.OwnerSessionID != "cs-group" {
		t.Fatalf("ctx 无会话 id 时应回退 K 锚点 cs-group，实得 %q", withoutOwner.OwnerSessionID)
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
