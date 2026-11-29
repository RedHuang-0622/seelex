package port

import (
	"context"

	"github.com/RedHuang-0622/seelex/contract/dto"
)

// dot_board.go —— Dot 面板的两条只读数据面（v30 M4/S19 补全）：
//
//   - DotTaskBoard：该 Dot 的 `K → []Workers` 任务 KV 看板（板 dot.dispatch.list；
//     同 Dot 跨窗口共享直读，跨 Dot 由板侧结构性拒绝 cannot_read_other_dot_tasks）；
//   - DotChatSessions：该 Dot 的聊天窗口列表（板 dot.chat.list；群头栏的驻群成员
//     与窗口切换的数据源）。
//
// 两者都只读、都由板侧判据拥有管辖权——GUI 只渲染，不重算。
type DotTaskBoard interface {
	// ListDotDispatches 读该 Dot 的任务看板；markRead 时 unread → read（用户点阅即消费）。
	ListDotDispatches(ctx context.Context, dotID string, markRead bool) ([]dto.TaskDispatchKVView, error)
}

// DotChatSessions 读某 Dot 的聊天窗口（私聊/群聊/传唤）。
type DotChatSessions interface {
	ListDotChatSessions(ctx context.Context, dotID string) ([]dto.ChatSessionView, error)
}
