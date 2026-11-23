package dto

import "strings"

// DotConversationSessionID 返回 Dot 对话的稳定会话 ID（`s-<dot_id>`）。
//
// 一个 Dot 只有一条对话（`dots/<dot_id>/dots_message/`），启停之间必须是**同一个**会话 ID：
// 会话引擎的 guide.json 绑定会话 ID，换 ID 会覆盖 guide、割裂历史。所以它是 Dot ID 的确定性
// 函数，不新增持久字段（docs/arch/dots-storage-jurisdiction.md §2.4）。
func DotConversationSessionID(dotID string) string {
	return "s-" + strings.TrimSpace(dotID)
}
