package hub

import (
	"fmt"
	"strings"

	"github.com/RedHuang-0622/seelex/contract/dto"
)

// dot_dispatch.go —— 任务派发 KV 账本的契约形状（v30 M3，裁决 8/11/13/14，
// docs/arch/dots-v2-session-centric-im.md §1.4 伪代码 5/5b/5c/6）。
//
// 从 dot.go 按职责面拆出（BM001：dot.go 超 500 行预算）：派发/刹停/续跑三方法
// 的参数回执 + 两个 M3 拒绝码。方法常量在 methods.go；看板读面（dot.dispatch.list）
// 的形状仍在 dot.go。

// DotDispatchWorkerSpec 是派发单里的一个 Worker 规格（v30 M3，D7/S13）。
type DotDispatchWorkerSpec struct {
	// RoleID 是工种（backend/frontend/test 等）——工种归 Worker，Dot 是管家。
	RoleID string `json:"role_id,omitempty"`
	// TargetWorkspaceID 是 Worker 挂载看/改代码的项目工作区。
	TargetWorkspaceID string `json:"target_workspace_id"`
	// TaskPrompt 是投给 Worker 任务会话的第一回合（该 Worker 的活，自含）。
	TaskPrompt string `json:"task_prompt"`
}

func (spec DotDispatchWorkerSpec) Validate() error {
	if strings.TrimSpace(spec.TargetWorkspaceID) == "" {
		return fmt.Errorf("hub: worker 规格缺 target_workspace_id")
	}
	if strings.TrimSpace(spec.TaskPrompt) == "" {
		return fmt.Errorf("hub: worker 规格缺 task_prompt")
	}
	return nil
}

// DotDispatchCreateParams 是 dot.dispatch.create 的参数（v30 M3，S13）：
// 管家把一条聊天指令锚点（K）派发为复数 Worker 任务会话——板侧落盘派发即订阅
// 账本并逐个 spawn Worker（hub 是唯一派发咽喉，管家不私拉会话）。
type DotDispatchCreateParams struct {
	OwnerDotID string `json:"owner_dot_id"`
	// K 锚定指令来源（聊天会话 + 指令消息；完工通知按它回投）。
	KeySessionID string `json:"key_session_id"`
	KeyMessageID string `json:"key_message_id"`
	KeyEventSeq  uint64 `json:"key_event_seq,omitempty"`
	// InstructionSummary 是 K 指令的人话摘要（看板展示；原文留在聊天会话）。
	InstructionSummary string                  `json:"instruction_summary,omitempty"`
	Workers            []DotDispatchWorkerSpec `json:"workers"`
	// OwnerSessionID 是派活管家**本回合所在的会话 id**（v33 新增，可选）：板子把
	// 每个 Worker 的 `parent_session_id` 写成它——从属关系因此覆盖 Dot master →
	// Worker 这一层。空 = 旧调用方；板子回退用 KeySessionID 并在日志写明。
	OwnerSessionID string `json:"owner_session_id,omitempty"`
}

func (p DotDispatchCreateParams) Validate() error {
	if strings.TrimSpace(p.OwnerDotID) == "" {
		return fmt.Errorf("hub: dot.dispatch.create 需要 owner_dot_id")
	}
	if strings.TrimSpace(p.KeySessionID) == "" || strings.TrimSpace(p.KeyMessageID) == "" {
		return fmt.Errorf("hub: dot.dispatch.create 需要 key_session_id 与 key_message_id（K 锚点）")
	}
	if len(p.Workers) == 0 {
		return fmt.Errorf("hub: dot.dispatch.create 必须至少派发一个 Worker")
	}
	for i, spec := range p.Workers {
		if err := spec.Validate(); err != nil {
			return fmt.Errorf("hub: worker[%d]: %w", i, err)
		}
	}
	return nil
}

// DotDispatchCreateResult 是 dot.dispatch.create 的回执（含派发号；看板据此订阅）。
type DotDispatchCreateResult struct {
	Record dto.TaskDispatchKVView `json:"record"`
}

// DotCancelDispatchParams 是 dot.cancel.dispatch 的参数（v30 M3，裁决 13/S22）：
// 派活管家本人经板级联刹停——在途 seelex-sessiond 下发中断、回收未合并
// worktree、看板置 cancelled + read。
type DotCancelDispatchParams struct {
	// ActorDotID 必须是派活管家本人（他 Dot 刹停别人的单 = not_in_jurisdiction）。
	ActorDotID string `json:"actor_dot_id"`
	DispatchID string `json:"dispatch_id"`
}

func (p DotCancelDispatchParams) Validate() error {
	if strings.TrimSpace(p.ActorDotID) == "" || strings.TrimSpace(p.DispatchID) == "" {
		return fmt.Errorf("hub: dot.cancel.dispatch 需要 actor_dot_id 与 dispatch_id")
	}
	return nil
}

// DotCancelDispatchResult 是 dot.cancel.dispatch 的回执。
type DotCancelDispatchResult struct {
	// Interrupted 是已下发中断的 Worker 会话号（在途者）。
	Interrupted []string `json:"interrupted,omitempty"`
	// Discarded 是已回收的未合并 worktree 路径。
	Discarded []string `json:"discarded,omitempty"`
	// AlreadyFinished 表示单内已无在途 Worker（幂等面）。
	AlreadyFinished bool `json:"already_finished,omitempty"`
}

// DotResumeWorkerParams 是 dot.resume.worker 的参数（v30 M3，裁决 14/S23）：
// Worker 撞权限墙后，管家携真实人类确认锚点提权续跑——锚点必须经
// VerifyHumanMessageExists 校验是该任务 K 会话里的人类消息（防模型自批）。
type DotResumeWorkerParams struct {
	// ActorDotID 必须是派活管家本人。
	ActorDotID      string `json:"actor_dot_id"`
	WorkerSessionID string `json:"worker_session_id"`
	// ConsentMessageID 是人类同意回复的消息锚（K 会话内；缺失/非人类 = 拒绝）。
	ConsentMessageID string `json:"consent_message_id"`
	// MandateUpgrade 是本次提权的人话事实（进看板 Detail 与续跑回合首行；
	// 权限语义归执行面路由组，板侧不解析）。
	MandateUpgrade string `json:"mandate_upgrade,omitempty"`
}

func (p DotResumeWorkerParams) Validate() error {
	if strings.TrimSpace(p.ActorDotID) == "" || strings.TrimSpace(p.WorkerSessionID) == "" ||
		strings.TrimSpace(p.ConsentMessageID) == "" {
		return fmt.Errorf("hub: dot.resume.worker 需要 actor_dot_id、worker_session_id 与 consent_message_id")
	}
	return nil
}

// DotResumeWorkerResult 是 dot.resume.worker 的回执。
type DotResumeWorkerResult struct {
	Resumed bool `json:"resumed"`
}

// DotChatListParams 是 dot.chat.list 的参数：某 Dot 的全部聊天窗口（私聊/群聊/传唤）。
type DotChatListParams struct {
	DotID string `json:"dot_id"`
}

func (p DotChatListParams) Validate() error {
	if strings.TrimSpace(p.DotID) == "" {
		return fmt.Errorf("hub: dot.chat.list 需要 dot_id")
	}
	return nil
}

// DotChatListResult 是 dot.chat.list 的回执（空表不是错误）。
type DotChatListResult struct {
	Sessions []dto.ChatSessionView `json:"sessions"`
}

// DotChatCreateParams 是 dot.chat.create 的参数。
//
//   - direct：OwnerDotID 必填（另一端是用户）；
//   - group：OwnerDotID 必填，MemberDotIDs 是首批在册成员（顺序 = 加入顺序，
//     顺位继承 S25 依赖它）；CoordinatorDotID 可选（唯一领导 Dot）。
type DotChatCreateParams struct {
	OwnerDotID       string          `json:"owner_dot_id"`
	Kind             dto.DotChatKind `json:"kind"`
	Title            string          `json:"title,omitempty"`
	CoordinatorDotID string          `json:"coordinator_dot_id,omitempty"`
	MemberDotIDs     []string        `json:"member_dot_ids,omitempty"`
}

func (p DotChatCreateParams) Validate() error {
	if strings.TrimSpace(p.OwnerDotID) == "" {
		return fmt.Errorf("hub: dot.chat.create 需要 owner_dot_id")
	}
	if !dto.IsKnownDotChatKind(string(p.Kind)) {
		return fmt.Errorf("hub: dot.chat.create kind %q 不在词表内（%s）",
			p.Kind, strings.Join(dto.DotChatKinds(), "/"))
	}
	if p.Kind == dto.DotChatKindGroup && p.CoordinatorDotID != "" && !containsID(p.MemberDotIDs, p.CoordinatorDotID) {
		return fmt.Errorf("hub: dot.chat.create 的 coordinator_dot_id 必须同时在 member_dot_ids 里（领导也是群成员）")
	}
	return nil
}

func containsID(ids []string, id string) bool {
	for _, item := range ids {
		if strings.TrimSpace(item) == strings.TrimSpace(id) {
			return true
		}
	}
	return false
}

// DotChatCreateResult 是 dot.chat.create 的回执。
type DotChatCreateResult struct {
	Session dto.ChatSessionView `json:"session"`
}

// DotChatInviteParams 是 dot.chat.invite 的参数：把一个 Dot 拉进群聊（owner/协调者
// 执行；被邀请 Dot 的所有权行由 M1 的所有权包登记）。
type DotChatInviteParams struct {
	SessionID string `json:"session_id"`
	DotID     string `json:"dot_id"`
	// ActorDotID 是执行邀请的 Dot（管辖权判据的执行主体）。
	ActorDotID string `json:"actor_dot_id"`
	// Role 是受邀者在群里的角色（owner|coordinator|member；缺省 member）。
	Role string `json:"role,omitempty"`
}

func (p DotChatInviteParams) Validate() error {
	if strings.TrimSpace(p.SessionID) == "" {
		return fmt.Errorf("hub: dot.chat.invite 需要 session_id")
	}
	if strings.TrimSpace(p.DotID) == "" {
		return fmt.Errorf("hub: dot.chat.invite 需要 dot_id")
	}
	if strings.TrimSpace(p.ActorDotID) == "" {
		return fmt.Errorf("hub: dot.chat.invite 需要 actor_dot_id")
	}
	return nil
}

// DotChatSummonParams 是 dot.chat.summon 的参数：Dot 传唤另一 Dot 发起 dot_a2a
// 会话（S08；跨会话操作一律经 Hub 路由，不直接写对方会话磁盘）。
type DotChatSummonParams struct {
	// CallerDotID 是发起传唤的 Dot。
	CallerDotID string `json:"caller_dot_id"`
	// TargetDotID 是被传唤的 Dot。
	TargetDotID string `json:"target_dot_id"`
	// OpeningLine 是传唤时的开场白（进入新会话的第一条消息；可空）。
	OpeningLine string `json:"opening_line,omitempty"`
}

func (p DotChatSummonParams) Validate() error {
	if strings.TrimSpace(p.CallerDotID) == "" {
		return fmt.Errorf("hub: dot.chat.summon 需要 caller_dot_id")
	}
	if strings.TrimSpace(p.TargetDotID) == "" {
		return fmt.Errorf("hub: dot.chat.summon 需要 target_dot_id")
	}
	if strings.TrimSpace(p.CallerDotID) == strings.TrimSpace(p.TargetDotID) {
		return fmt.Errorf("hub: dot.chat.summon 不能传唤自己")
	}
	return nil
}

// DotChatSummonResult 是 dot.chat.summon 的回执：新建（或复用既有）的 a2a 会话。
type DotChatSummonResult struct {
	Session dto.ChatSessionView `json:"session"`
}

// DotChatLeaveParams 是 dot.chat.leave 的参数：成员 Dot 退群（owner 退群触发
// 顺位继承 S25；唯一成员退群时会话转 orphan 只读归档）。
type DotChatLeaveParams struct {
	SessionID string `json:"session_id"`
	DotID     string `json:"dot_id"`
}

func (p DotChatLeaveParams) Validate() error {
	if strings.TrimSpace(p.SessionID) == "" {
		return fmt.Errorf("hub: dot.chat.leave 需要 session_id")
	}
	if strings.TrimSpace(p.DotID) == "" {
		return fmt.Errorf("hub: dot.chat.leave 需要 dot_id")
	}
	return nil
}

// DotChatDeleteParams 是 dot.chat.delete 的参数：删除会话（owner 专属；
// member 结构性拒绝 guest_cannot_delete，S03）。
type DotChatDeleteParams struct {
	SessionID string `json:"session_id"`
	// ActorDotID 是执行删除的 Dot（判据：必须 == OwnerDotID）。
	ActorDotID string `json:"actor_dot_id"`
}

func (p DotChatDeleteParams) Validate() error {
	if strings.TrimSpace(p.SessionID) == "" {
		return fmt.Errorf("hub: dot.chat.delete 需要 session_id")
	}
	if strings.TrimSpace(p.ActorDotID) == "" {
		return fmt.Errorf("hub: dot.chat.delete 需要 actor_dot_id")
	}
	return nil
}

// DotChatSessionResult 是 invite/leave/delete 共用的回执：操作后的会话投影
// （delete 时 Session 零值 + Deleted=true）。
type DotChatSessionResult struct {
	Session dto.ChatSessionView `json:"session"`
	Deleted bool                `json:"deleted,omitempty"`
}
