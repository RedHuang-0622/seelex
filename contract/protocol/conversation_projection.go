package model

import (
	"strconv"
	"strings"

	"github.com/RedHuang-0622/seelex/contract/dto"
)

// ConversationProjectionPolicy 是 transcript 行投影为可见消息时允许变化的
// 策略；持久事实、字段映射与工具展开只由 ProjectConversationEvents 决定。
type ConversationProjectionPolicy struct {
	// IncludeSystem 保留 role=system 行。默认 false；系统行只用于审计与装配。
	IncludeSystem bool
	// IncludeRoleTL 保留 role_name=tl 的行。默认 false；TL 是评审角色，
	// 不属于主对话席位。
	IncludeRoleTL bool
	// IsInternal 标记 provider-only/internal 正文。为 nil 时不过滤。
	IsInternal func(content string) bool
}

// ProjectConversationEvents 是 TranscriptEvent 到可见 Message 的唯一投影。
//
// 输入必须是同一条 message 分片事实流；输出逐行保序。一个 assistant 事件中的
// 正文/推理先投影为一条消息，再为每个 tool call 投影一条 tool 消息。tool
// 输出行投影为 tool_result。ID、EventSeq、kind、群聊归属和路由字段全部随行
// 保留，避免冷恢复、fork 与实时视图出现三套规则。
//
// 归属：投影只依赖契约类型（TranscriptEvent/Message/dto.ToolEventStatus），
// 因此唯一实现住在契约层；`kernel/session` 保留同名兼容转发，GUI 等前端直接
// 消费本函数，不再为一次投影把整个会话运行时编译进前端闭包。
func ProjectConversationEvents(events []TranscriptEvent, policy ConversationProjectionPolicy) []Message {
	// 工具结果配对预扫：transcript 里一条 tool_call 的终局只有"后面的
	// tool_output 行到了/没到"两种。没有结果行的调用（回合被杀、结果行丢失）
	// 在历史上是"状态未知"，投成 success 是在撒谎——轨迹页/对话页会把它当
	// 已完成（2026-11-12 事故：被中断回合的调用在历史里谎报成功）。这里按
	// tool_call_id 配一次（与前端 pendingByID 同一键），只认显式结果行。
	var answered map[string]bool
	for _, event := range events {
		if event.ToolCallID == "" {
			continue
		}
		if event.Role == "tool" || event.Role == "tool_result" ||
			event.Kind == TranscriptEventKindToolOutput {
			if answered == nil {
				answered = make(map[string]bool)
			}
			answered[event.ToolCallID] = true
		}
	}
	messages := make([]Message, 0, len(events))
	for _, event := range events {
		if event.Role == "system" && !policy.IncludeSystem {
			continue
		}
		if policy.IsInternal != nil && policy.IsInternal(event.Content) {
			continue
		}
		if event.RoleName == RoleNameTL && !policy.IncludeRoleTL {
			continue
		}
		msgID := formatMessageID(event.Seq)
		message := Message{
			ID: msgID, Role: event.Role,
			Content: event.Content, ReasoningContent: event.ReasoningContent,
			EventSeq: event.Seq, Kind: messageKindForEvent(event), CreatedAt: event.CreatedAt,
			RoleName: event.RoleName, RoleSessionID: event.RoleSessionID,
			RoundID: event.RoundID, UnitSeq: event.UnitSeq,
			ConfigRole: event.ConfigRole, ConfigModel: event.ConfigModel, ConfigProvider: event.ConfigProvider,
			// 图片与文档是这条行的一部分：随行复制，前端据此在用户消息上/下面画出文档卡与缩略图。
			// 冷恢复走的就是这条投影——不复制的话，实时行有附件、重启或快照刷新后没附件。
			Images:    event.Images,
			Documents: event.Documents,
			// 提交身份是这条用户行的一部分：随行复制，快照/冷恢复的权威行据此
			// 按身份认领前端乐观行——不复制的话，实时行有身份、冷恢复没身份（M1）。
			ClientMsgIDs: event.ClientMsgIDs,
			// 回合身份是这条用户行的另一份随行事实（M2 单一身份源）：快照权威行
			// 据此被前端认出"就是本轮那一行"，不再按正文兜底（正文兜底会被回合
			// 基线排除，"快照先行 + 无 client_msg_ids"窗口里就是双渲染）。旧数据
			// TaskID 为空时字段缺席，前端退回既有识别链。
			TurnID: event.TaskID,
		}
		switch event.Role {
		case "assistant":
			if len(event.ToolCalls) > 0 {
				if strings.TrimSpace(event.Content) != "" || strings.TrimSpace(event.ReasoningContent) != "" {
					messages = append(messages, Message{
						ID: msgID, Role: "assistant",
						Content: event.Content, ReasoningContent: event.ReasoningContent,
						EventSeq: event.Seq, Kind: TranscriptEventKindLLM, CreatedAt: event.CreatedAt,
						RoleName: event.RoleName, RoleSessionID: event.RoleSessionID,
						RoundID: event.RoundID, UnitSeq: event.UnitSeq,
						ConfigRole: event.ConfigRole, ConfigModel: event.ConfigModel, ConfigProvider: event.ConfigProvider,
					})
				}
				for callIndex, call := range event.ToolCalls {
					messages = append(messages, Message{
						ID: formatToolCallMessageID(event.Seq, callIndex), Role: "tool",
						EventSeq: event.Seq, Kind: TranscriptEventKindToolCall, CreatedAt: event.CreatedAt,
						Tool: &ToolCall{
							ID: call.ID, Name: call.Name, Arguments: call.Arguments,
							Status: toolCallHistoryStatus(call.ID, answered),
						},
						RoleName: event.RoleName, RoleSessionID: event.RoleSessionID,
						RoundID: event.RoundID, UnitSeq: event.UnitSeq,
					})
				}
				continue
			}
		case "tool":
			message.Role = "tool_result"
			message.Kind = TranscriptEventKindToolOutput
			message.Tool = &ToolCall{
				ID: event.ToolCallID, Name: event.Name, Result: event.Content, Status: dto.ToolEventSuccess,
			}
		}
		messages = append(messages, message)
	}
	return messages
}

// toolCallHistoryStatus 是"历史里一条 tool_call 没有结果行时是什么状态"的唯一
// 判据：配到结果行 = success（错误语义由结果行携带）；没配到 = unknown。空 id
// 的旧数据无法可靠配对，维持既有的 success 兜底（与投影前的行为一致）。
func toolCallHistoryStatus(callID string, answered map[string]bool) dto.ToolEventStatus {
	if callID != "" && !answered[callID] {
		return dto.ToolEventUnknown
	}
	return dto.ToolEventSuccess
}

// messageKindForEvent 把事件类别映射为可见消息的多线谱类别；旧数据 Kind
// 为空时按 Role/ToolCalls 回退，保证迁移前数据上的轨迹分类稳定。
func messageKindForEvent(event TranscriptEvent) string {
	if event.Kind != "" {
		return event.Kind
	}
	if event.Role == "assistant" && len(event.ToolCalls) > 0 {
		return TranscriptEventKindToolCall
	}
	switch event.Role {
	case "user":
		return TranscriptEventKindUserInput
	case "assistant":
		return TranscriptEventKindLLM
	case "tool", "tool_result":
		return TranscriptEventKindToolOutput
	case "system":
		return TranscriptEventKindSystem
	case "error":
		return TranscriptEventKindError
	default:
		return TranscriptEventKindNotice
	}
}

func formatMessageID(seq uint64) string {
	var buf [32]byte
	b := append(buf[:0], "message-"...)
	b = strconv.AppendUint(b, seq, 10)
	return string(b)
}

func formatToolCallMessageID(seq uint64, callIndex int) string {
	var buf [48]byte
	b := append(buf[:0], "message-"...)
	b = strconv.AppendUint(b, seq, 10)
	b = append(b, '-')
	b = strconv.AppendInt(b, int64(callIndex), 10)
	return string(b)
}
