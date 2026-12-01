package port

import (
	"context"

	"github.com/RedHuang-0622/seelex/contract/dto"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
)

// dot_board.go —— Dot 面板的两条数据与干预面（v30 M4/S19 + Batch 2）：
//
//   - DotTaskBoard：该 Dot 的 `K → []Workers` 任务 KV 看板与派发干预（板
//     dot.dispatch.list / dot.cancel.dispatch / dot.resume.worker）；
//   - DotChatSessions：该 Dot 的聊天窗口列表与成员写路径（板
//     dot.chat.{list,create,invite,leave,delete}）。
//
// 管辖权与不变式全部由板侧持有——GUI 只渲染与转发，不重算。
type DotTaskBoard interface {
	// ListDotDispatches 读该 Dot 的任务看板；markRead 时 unread → read（用户点阅即消费）。
	ListDotDispatches(ctx context.Context, dotID string, markRead bool) ([]dto.TaskDispatchKVView, error)
	// CancelDotDispatch 级联刹停在途派发单（中断 Worker、回收未合并 worktree、置 cancelled+read）。
	CancelDotDispatch(ctx context.Context, actorDotID, dispatchID string) (contracthub.DotCancelDispatchResult, error)
	// ResumeDotWorker 携真实人类确认锚点提权续跑撞权限墙的 Worker。
	ResumeDotWorker(ctx context.Context, actorDotID, workerSessionID, consentMessageID, mandateUpgrade string) (contracthub.DotResumeWorkerResult, error)
}

// DotChatSessions 读写某 Dot 的聊天窗口（私聊/群聊/传唤）。
type DotChatSessions interface {
	ListDotChatSessions(ctx context.Context, dotID string) ([]dto.ChatSessionView, error)
	CreateDotChat(ctx context.Context, ownerDotID, kind, title, coordinatorDotID string, memberDotIDs []string) (dto.ChatSessionView, error)
	InviteDotChat(ctx context.Context, sessionID, actorDotID, dotID, role string) (dto.ChatSessionView, error)
	LeaveDotChat(ctx context.Context, sessionID, dotID string) (dto.ChatSessionView, error)
	DeleteDotChat(ctx context.Context, sessionID, actorDotID string) error
}
