package dotsessiondapp

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/RedHuang-0622/seelex/backend/tool/dotchat"
	"github.com/RedHuang-0622/seelex/boot/sessiondapp"
	"github.com/RedHuang-0622/seelex/contract/dto"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
)

// sessiond_dot_dispatch.go —— Dot 管家的**任务派发工具面**（v30 M3，裁决
// 8/11/13/14；docs/arch/dots-v2-session-centric-im.md §1.4 伪代码 5/5b/5c/6）：
//
//	dot_task_board        读自己的任务 KV 看板（S13/S14：交付消费 + unread→read）
//	dot_dispatch_workers  把一条聊天指令派发为复数 Worker 任务会话（派发即订阅）
//	dot_cancel_dispatch   级联刹停自己的派发单（S22）
//	dot_resume_worker     携真实人类确认锚点提权续跑（S23/裁决 14）
//
// 通道纪律与 dot_summon 同一口径：全部经 **stewardBoardLink**（独立 hubclient，
// Kind=dot-steward）→ 板 dot.dispatch.* RPC；管家不直接跨进程写其它会话磁盘。
// K 锚点 = 本回合所属聊天会话（ctx 渠道上下文）+ 本回合的提交身份
//（TurnClientMsgIDsFromContext——人类那条指令消息的真实锚）。

// registerDotDispatchTools 注册派发四工具（共享上行链；链不可用时工具仍注册但
// 显式失败——诚实报错优于缺工具）。
func registerDotDispatchTools(runtime dotToolRegister, link *stewardBoardLink) {
	registerDotTaskBoardTool(runtime, link)
	registerDotDispatchWorkersTool(runtime, link)
	registerDotCancelDispatchTool(runtime, link)
	registerDotResumeWorkerTool(runtime, link)
}

// ── dot_task_board ───────────────────────────────────────────────────────────

type boardParams struct {
	MarkRead bool `json:"mark_read"`
}

func registerDotTaskBoardTool(runtime dotToolRegister, link *stewardBoardLink) {
	runtime.RegisterTool(
		"dot_task_board",
		"读取你自己的任务 KV 看板：每条派发单的 K（指令摘要）→ []Worker（工种/目标项目/"+
			"状态/交付读态）。同一个你在任何窗口直读的都是这份看板（换窗口不失忆）；"+
			"其它 Dot 的看板物理不可见——想知道对方在做什么，@ 对方或 dot_summon 询问。"+
			"Worker 完工/撞权限墙后交付置 unread；向用户汇报完（或确认查阅）后带 mark_read=true 再读，"+
			"交付即转 read。",
		map[string]interface{}{
			"type": "object",
			"properties": map[string]interface{}{
				"mark_read": map[string]interface{}{"type": "boolean", "description": "true = 消费本次读到的未读交付（unread→read）；确认汇报完再置"},
			},
		},
		func(ctx context.Context, argsJSON string) (string, error) {
			dotID, err := dotchat.DotIDFromCtxForTools(ctx)
			if err != nil {
				return "", err
			}
			var input boardParams
			if len(strings.TrimSpace(argsJSON)) > 0 {
				if err := json.Unmarshal([]byte(argsJSON), &input); err != nil {
					return "", fmt.Errorf("dot_task_board 参数解析失败: %w", err)
				}
			}
			if link == nil {
				return "", fmt.Errorf("dot_task_board: 上行通道未装配（本进程无板子可连）")
			}
			return link.call(ctx, contracthub.MethodDotDispatchList, contracthub.DotDispatchListParams{
				DotID: dotID, MarkRead: input.MarkRead,
			})
		})
}

// ── dot_dispatch_workers ─────────────────────────────────────────────────────

type dispatchWorkerSpec struct {
	RoleID            string `json:"role_id"`
	Plugin            string `json:"plugin,omitempty"`
	TargetWorkspaceID string `json:"target_workspace_id"`
	TaskPrompt        string `json:"task_prompt"`
}

type dispatchWorkersParams struct {
	InstructionSummary string               `json:"instruction_summary"`
	Workers            []dispatchWorkerSpec `json:"workers"`
}

func registerDotDispatchWorkersTool(runtime dotToolRegister, link *stewardBoardLink) {
	runtime.RegisterTool(
		"dot_dispatch_workers",
		"把当前这条用户指令派发为一到多个 Worker 任务会话（每个 Worker 挂载一个目标项目，"+
			"看代码/改代码的执行体；你只管路由与汇报）。派发即订阅：Worker 完工/失败/撞权限墙时，"+
			"看板自动置 unread 并广播前端。task_prompt 必须自含该 Worker 的活（目标、边界、完成判据），"+
			"不要依赖其它 Worker 的中间产物；范围不清时先 dot_roster 查名录、在群里和同事商定边界。"+
			"每个 worker 可给可选 plugin（该 Worker 的当前激活插件名；省略/空=default）；"+
			"需要按任务选择插件时先调用 plugins_list 查看已安装插件及描述；"+
			"插件名不存在会在派发前报错且该 Worker 不建会话/不落账（错误里给出可用插件），"+
			"请按错误里的可用插件列表重派该 Worker。",
		map[string]interface{}{
			"type": "object",
			"properties": map[string]interface{}{
				"instruction_summary": map[string]interface{}{"type": "string", "description": "本条指令的人话摘要（看板展示）"},
				"workers": map[string]interface{}{
					"type": "array",
					"items": map[string]interface{}{
						"type": "object",
						"properties": map[string]interface{}{
							"role_id":             map[string]interface{}{"type": "string", "description": "工种（backend/frontend/test 等）"},
							"plugin":              map[string]interface{}{"type": "string", "description": "该 Worker 的当前激活插件名；省略/空=default；可先 plugins_list 查看已装插件；未知插件会在派发前报错并提示重派"},
							"target_workspace_id": map[string]interface{}{"type": "string", "description": "该 Worker 挂载的项目工作区"},
							"task_prompt":         map[string]interface{}{"type": "string", "description": "该 Worker 的任务首回合（自含目标/边界/完成判据）"},
						},
						"required": []string{"target_workspace_id", "task_prompt"},
					},
				},
			},
			"required": []string{"workers"},
		},
		func(ctx context.Context, argsJSON string) (string, error) {
			dotID, err := dotchat.DotIDFromCtxForTools(ctx)
			if err != nil {
				return "", err
			}
			var input dispatchWorkersParams
			if err := json.Unmarshal([]byte(argsJSON), &input); err != nil {
				return "", fmt.Errorf("dot_dispatch_workers 参数解析失败: %w", err)
			}
			if len(input.Workers) == 0 {
				return "", fmt.Errorf("dot_dispatch_workers 至少派发一个 worker")
			}
			keySession, keyMessage := dispatchKeyAnchorFromContext(ctx)
			if keySession == "" || keyMessage == "" {
				return "", fmt.Errorf("dot_dispatch_workers 无法定位指令锚点（本回合不在聊天会话里或没有提交身份）；" +
					"派发必须在人类指令的聊天回合内进行")
			}
			// Worker 与 Dot master 的关系落在板侧派工账本；v33 的自报 `owner_session_id`
			// 已随契约 v34 删除，这里不再算、不再发父会话。
			specs := make([]contracthub.DotDispatchWorkerSpec, 0, len(input.Workers))
			for _, worker := range input.Workers {
				specs = append(specs, contracthub.DotDispatchWorkerSpec{
					RoleID:            worker.RoleID,
					Plugin:            dto.EffectiveWorkerPlugin(worker.Plugin),
					TargetWorkspaceID: worker.TargetWorkspaceID,
					TaskPrompt:        worker.TaskPrompt,
				})
			}
			if link == nil {
				return "", fmt.Errorf("dot_dispatch_workers: 上行通道未装配（本进程无板子可连）")
			}
			raw, err := link.call(ctx, contracthub.MethodDotDispatchCreate, contracthub.DotDispatchCreateParams{
				OwnerDotID:         dotID,
				KeySessionID:       keySession,
				KeyMessageID:       keyMessage,
				InstructionSummary: input.InstructionSummary,
				Workers:            specs,
			})
			if err != nil {
				return "", err
			}
			return dotDispatchWorkersReply(raw, specs)
		})
}

// dotDispatchWorkersReply 把 hub 的派发回执交回管家。
//
// hub 现在在**派发前**逐条校验 Worker 的 role_id（工种 = 子代理角色）：不存在 /
// 语法非法 / 不可派发的 Worker 被剔除——不建会话、不落账，并随回执给出逐项报错；
// 同批其它 Worker 照常派发。因此回执里的 Workers 可能**少于**请求数，这时
// **不能按位对齐**（否则会把有效 Worker 与错误请求配对），本函数不再重复解释。
func dotDispatchWorkersReply(raw string, requested []contracthub.DotDispatchWorkerSpec) (string, error) {
	var created contracthub.DotDispatchCreateResult
	if err := json.Unmarshal([]byte(raw), &created); err != nil {
		// 回执解不开不是"角色缺位"：原样交回，不编造异常。
		return raw, nil
	}
	// 回执 Worker 数与请求数不等 = hub 剔除了角色不成立的 Worker 并已逐项报错：
	// 这里不做按位对齐，直接把回执原样交回。
	if len(created.Record.Workers) != len(requested) {
		return raw, nil
	}
	faults := make([]string, 0)
	for i, spec := range requested {
		if i >= len(created.Record.Workers) {
			break
		}
		worker := created.Record.Workers[i]
		want := strings.TrimSpace(spec.RoleID)
		got := strings.TrimSpace(worker.RoleID)
		if want == "" || got == want {
			continue
		}
		faults = append(faults, fmt.Sprintf(
			"第 %d 个 Worker（项目工作区 %s，会话 %s）的 role %q 未按请求生效（实际 %q）",
			i+1, strings.TrimSpace(spec.TargetWorkspaceID), worker.WorkerSessionID, want, got))
	}
	if len(faults) == 0 {
		return raw, nil
	}
	suffix := ""
	if dispatchID := strings.TrimSpace(created.Record.DispatchID); dispatchID != "" {
		suffix = "；派发单 " + dispatchID + " 已落账（同批其它 Worker 不受影响，可用 dot_task_board 查看）"
	}
	return "", fmt.Errorf("dot_dispatch_workers: %s%s", strings.Join(faults, "；"), suffix)
}

// dispatchKeyAnchorFromContext 读派发单的 K 锚点：聊天会话（渠道上下文）+ 本回合
// 提交身份（人类那条指令消息）。缺席 = 不在可派发的聊天回合里。
func dispatchKeyAnchorFromContext(ctx context.Context) (sessionID, messageID string) {
	sessionID = dotRelayRoomFromContext(ctx)
	if ids := sessiondapp.TurnClientMsgIDsFromContext(ctx); len(ids) > 0 {
		messageID = strings.TrimSpace(ids[0])
	}
	return sessionID, messageID
}

// ── dot_cancel_dispatch ──────────────────────────────────────────────────────

type cancelDispatchParams struct {
	DispatchID string `json:"dispatch_id"`
}

func registerDotCancelDispatchTool(runtime dotToolRegister, link *stewardBoardLink) {
	runtime.RegisterTool(
		"dot_cancel_dispatch",
		"级联刹停你自己的一张派发单（用户中途喊停/改需求时用）：经板子对单内全部在途 "+
			"Worker 下发中断、回收未合并 worktree，看板置 cancelled+read 不再误发完工通知。"+
			"只能刹停你自己派发的单；已全部终态的单是幂等 no-op。",
		map[string]interface{}{
			"type": "object",
			"properties": map[string]interface{}{
				"dispatch_id": map[string]interface{}{"type": "string", "description": "要刹停的派发单号（dot_task_board 里读到的 dispatch_id）"},
			},
			"required": []string{"dispatch_id"},
		},
		func(ctx context.Context, argsJSON string) (string, error) {
			dotID, err := dotchat.DotIDFromCtxForTools(ctx)
			if err != nil {
				return "", err
			}
			var input cancelDispatchParams
			if err := json.Unmarshal([]byte(argsJSON), &input); err != nil {
				return "", fmt.Errorf("dot_cancel_dispatch 参数解析失败: %w", err)
			}
			if strings.TrimSpace(input.DispatchID) == "" {
				return "", fmt.Errorf("dot_cancel_dispatch 需要 dispatch_id")
			}
			if link == nil {
				return "", fmt.Errorf("dot_cancel_dispatch: 上行通道未装配（本进程无板子可连）")
			}
			return link.call(ctx, contracthub.MethodDotCancelDispatch, contracthub.DotCancelDispatchParams{
				ActorDotID: dotID, DispatchID: input.DispatchID,
			})
		})
}

// ── dot_resume_worker ────────────────────────────────────────────────────────

type resumeWorkerParams struct {
	WorkerSessionID  string `json:"worker_session_id"`
	ConsentMessageID string `json:"consent_message_id"`
	MandateUpgrade   string `json:"mandate_upgrade"`
}

func registerDotResumeWorkerTool(runtime dotToolRegister, link *stewardBoardLink) {
	runtime.RegisterTool(
		"dot_resume_worker",
		"携人类同意锚点续跑一个撞权限墙（blocked_permission）的 Worker：用户在聊天里回复"+
			"同意后，把那条人类消息的 message id 作为 consent_message_id 传入——板子会校验它"+
			"确实是指令会话里的人类消息（你自己编的 id 或模型消息都不算数）。 "+
			"mandate_upgrade 用一句话写清这次放开的是什么（会随续跑回合交给 Worker）。",
		map[string]interface{}{
			"type": "object",
			"properties": map[string]interface{}{
				"worker_session_id":  map[string]interface{}{"type": "string", "description": "撞墙的 Worker 会话号（看板里 status=blocked_permission 的那行）"},
				"consent_message_id": map[string]interface{}{"type": "string", "description": "用户同意回复的真实 message id（必须是指令会话里的人类消息）"},
				"mandate_upgrade":    map[string]interface{}{"type": "string", "description": "本次提权的一句话事实（如：放开平台域的写盘权限）"},
			},
			"required": []string{"worker_session_id", "consent_message_id"},
		},
		func(ctx context.Context, argsJSON string) (string, error) {
			dotID, err := dotchat.DotIDFromCtxForTools(ctx)
			if err != nil {
				return "", err
			}
			var input resumeWorkerParams
			if err := json.Unmarshal([]byte(argsJSON), &input); err != nil {
				return "", fmt.Errorf("dot_resume_worker 参数解析失败: %w", err)
			}
			if strings.TrimSpace(input.WorkerSessionID) == "" || strings.TrimSpace(input.ConsentMessageID) == "" {
				return "", fmt.Errorf("dot_resume_worker 需要 worker_session_id 与 consent_message_id")
			}
			if link == nil {
				return "", fmt.Errorf("dot_resume_worker: 上行通道未装配（本进程无板子可连）")
			}
			// B7：与 job_send 共用 sendDispatchWorkerCommand（唯一实现）。带同意锚点时
			// 它直接走 dot.resume.worker，锚点的人类性/存在性仍由板侧唯一判据校验。
			if _, err := sendDispatchWorkerCommand(ctx, link, dotID,
				input.WorkerSessionID, "", input.ConsentMessageID, input.MandateUpgrade); err != nil {
				return "", fmt.Errorf("dot_resume_worker: %w", err)
			}
			return encodeDotToolReply(dotToolReply{
				Status: "resumed",
				Detail: fmt.Sprintf("Worker %s 已带人类同意锚点续跑", strings.TrimSpace(input.WorkerSessionID)),
			})
		})
}
