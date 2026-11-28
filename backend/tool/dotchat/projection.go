package dotchat

import "strings"

// projection.go —— 共享分片的**视角重映射**（v30 S02）：群聊/传唤会话在磁盘
// 只有唯一一份分片；唤醒某 Dot 时，LLM 请求里的历史按该 Dot 视角投影——
//   - 该 Dot 自己的历史行保持 assistant（那就是它说过的话）；
//   - 其它 Dot 的一切发言折叠内部工具行后映射为 user，并带 "[发言人: X]" 标注
//     （对当前视角而言都是"别人说的话"）；
//   - 人类行本来就是 user，保留标注。
//
// 磁盘零分裂（铁律 §0.5：一条会话只存一份），视角是**投影**不是第二份存储。
//
// 生产接线：dot-sessiond 宿主在唤醒（按 @ 切换人设）时把本函数作用在共享
// 分片读面上（TranscriptReader 的行 → 引擎请求体装配）；当前 M2 交付判定核
// 与工具消费面（dot_chat_inspect 的总结读面按视角投影），引擎请求体装配的
// 重投影随同室多 Dot 人设切换的宿主运行时落地（见交付说明）。

// ProjectForDot 把共享分片行重映射成 dotID 的视角（纯函数；幂等）。
// rows 的 Sender 标注归属（适配器契约：群聊行带发送者；空 Sender = 未标注，
// 一律按"别人说的"处理，绝不冒充当前视角自己的话）。
func ProjectForDot(rows []TranscriptRow, dotID string) []TranscriptRow {
	out := make([]TranscriptRow, 0, len(rows))
	for _, row := range rows {
		if strings.EqualFold(strings.TrimSpace(row.Role), "tool") {
			continue // 内部工具行彻底折叠（S02：其它 Dot 的工具调用不进视角）
		}
		projected := row
		if isOwnRow(row, dotID) {
			projected.Role = "assistant"
		} else {
			projected.Role = "user"
			projected.Text = withSpeakerLabel(row)
		}
		out = append(out, projected)
	}
	return out
}

// isOwnRow 判定一行是否当前视角自己的话：发送者即该 Dot（Sender 词法就是
// dot_id 或其展示名的场合）或角色为 assistant 且无 Sender 标注的历史归属段。
// 空 Sender 的 assistant 行按"未标注"处理 → 视为别人（fail-closed：宁可多一层
// 发言人标注，也不让别的 Dot 的话冒充自己说的）。
func isOwnRow(row TranscriptRow, dotID string) bool {
	sender := strings.TrimSpace(row.Sender)
	if sender == "" {
		return false
	}
	return strings.EqualFold(sender, dotID)
}

// withSpeakerLabel 给别人的话加发言标注（已有标注不改写，幂等）。
func withSpeakerLabel(row TranscriptRow) string {
	text := strings.TrimSpace(row.Text)
	who := strings.TrimSpace(row.Sender)
	if who == "" {
		who = "成员"
	}
	if strings.HasPrefix(text, "[发言人: ") || strings.HasPrefix(text, "[发言人:") {
		return text
	}
	return "[发言人: " + who + "] " + text
}
