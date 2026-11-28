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

// ─────────────────────────────────────────────────────────────────────────────
// 事件级投影（v30 M2 尾巴，S02 引擎请求体装配）
//
// 为什么像 ProjectForDot 却不并（AGENTS §8.2"像却不并"条款）：两者的输入形状
// 不同、工具行语义**必然相反**——TranscriptRow 契约里工具行已被读面适配器裁剪
// （"折叠"= 丢弃）；事件流里当前视角**自己的**工具链必须原样保留（assistant 的
// tool_calls 声明与 role=tool 回执行是 provider 配对不变式，丢一边就是 400）。
// 判据本体（谁是自己 / 发言标注词表 / fail-closed 不冒充）仍只有一份：isOwnRow
// 与 withSpeakerLabel。两处消费者若判据漂移，跨实现一致性由 projection_test 的
// 同输入用例钉住。

// ToolCallRow 是事件流里一个工具调用声明（assistant 行）。
type ToolCallRow struct {
	ID        string
	Name      string
	Arguments string
}

// EventRow 是共享分片事件流的一行（store.Event 的视角无关形状；适配器负责
// 归属传播——tool 回执行没有自己的发言者，跟随最近一条 assistant 声明行）。
type EventRow struct {
	Role   string // provider 角色（user/assistant/tool/system）
	Sender string
	Text   string
	// ReasoningContent 是当前视角**自己的**思考段（原样透传；别人的行折叠时
	// 丢弃。事件行不落思考签名——与框架 eventsToMessages 的字段映射同口径）。
	ReasoningContent string
	ToolCalls        []ToolCallRow
	// ToolCallID / ToolName 只在 Role=tool 时有效（回执行的配对键与工具名）。
	ToolCallID string
	ToolName   string
}

// ProjectEventsForDot 把共享分片的完整事件流重映射成 dotID 的引擎请求视角：
//   - 自己的 assistant 行（含 tool_calls 与后续回执行）原样保留；
//   - 别人的一切发言折叠内部工具后映射为 user 并带 [发言人: X] 标注；纯工具
//     调用行（无正文）与回执行整体丢弃——工具正文绝不出现在别人的视角里；
//   - 非发言的内部材料（system）原样透传（不标注、不改角色）。
//
// 归属 fail-closed：空 Sender 的 assistant 行与归属不明的 tool 行一律按"别人
// 的"处理（宁多一层标注，不让别人的话冒充自己说的）。
func ProjectEventsForDot(events []EventRow, dotID string) []EventRow {
	out := make([]EventRow, 0, len(events))
	for _, row := range events {
		switch strings.TrimSpace(row.Role) {
		case "system":
			out = append(out, row) // 内部材料不是发言：原样透传
		case "tool":
			// 回执行跟随声明行的归属（适配器已传播）；归属不明 = 别人的 = 折叠。
			if strings.EqualFold(strings.TrimSpace(row.Sender), dotID) {
				out = append(out, row)
			}
		case "assistant":
			projected := row
			if strings.EqualFold(strings.TrimSpace(row.Sender), dotID) {
				out = append(out, projected) // 自己的：原样（含 tool_calls 与思考段）
				continue
			}
			// 别人的：折叠为一条 user 发言（工具声明/思考段丢弃；无正文的纯
			// 调用行没有"话"可标，整体丢弃）。
			if strings.TrimSpace(row.Text) == "" {
				continue
			}
			projected.Role = "user"
			projected.Text = withSpeakerLabel(TranscriptRow{Sender: row.Sender, Text: row.Text})
			projected.ToolCalls = nil
			projected.ReasoningContent = ""
			out = append(out, projected)
		default:
			// user 与其它发言角色：保留原角色并带发言标注（人类行、未来渠道行）。
			projected := row
			projected.Text = withSpeakerLabel(TranscriptRow{Sender: row.Sender, Text: row.Text})
			out = append(out, projected)
		}
	}
	return out
}
