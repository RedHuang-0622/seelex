package session

// turn_rows.go — 宿主直跑回合的会话行语义（wi-m5-session-rows）。
//
// 生态位：会话行（`metadata/message.json` 指向的 message 事件行）有两类生产者——
//   - 应用层回合提交（`TurnStoreCommitApplication` → `CommitWriter.WriteMessages`），
//     GUI/TUI 那条路，行来自内核 transcript，自带 seq；
//   - **宿主直跑的回合**（`EngineTurnRunner` → `EnginePort.ChatStreamFor`）。它不走应用层，
//     回合结束后唯一的持久化是引擎的 `DurableHistory.Save`，而 v8 布局的 `WriteCommit`
//     只认 `Commit.Events`（整段替换式 provider 历史已退役）——于是行一行没写，只顺手
//     发布了一张空 head（W7 现场：`total_rows:0`、`updated_at` 恰等于 turn.completed）。
//
// 本文件只负责**行语义**（角色/类别/消息定位键/token 记账/提交凭据），落在领域包里；
// seq 续号与发布仍在根适配层（`store/turn_rows.go`，薄转发）。这就是 M10 ratchet 说的
// "新能力由领域包拥有实现、根包只留薄转发"。

import (
	"fmt"
	"strings"
	"time"

	protocol "github.com/RedHuang-0622/seelex/contract/protocol"
)

// TurnConversation 是"宿主跑完的一个回合"要落进 message 通道的那几行。
type TurnConversation struct {
	SessionID string
	// TurnID 是这一轮的回合号（宿主时间线里那个 turn_id），同时充当提交凭据与行的 task_id。
	TurnID string
	Input  string
	Reply  string
	// ClientMsgIDs 是促成这一轮的前端提交身份（幂等键）：只落在用户行上，
	// 快照/冷恢复据此按身份认领前端乐观行（M1）。缺席 = 旧调用方，不空编。
	ClientMsgIDs []string
	// ReplyKnown=false 表示这一轮没有拿到答复（失败/中断）：只落用户那一行，
	// 免得"用户说了话"这件事跟着失败一起消失。
	ReplyKnown bool
	// StartedAt / FinishedAt 为零值时取落盘时刻。
	StartedAt  time.Time
	FinishedAt time.Time
}

// Validate 拒绝"两头都空"的回合：那正是 W7 那张空表的形状，让它变成显式失败。
func (turn TurnConversation) Validate() error {
	if strings.TrimSpace(turn.SessionID) == "" {
		return fmt.Errorf("session storage: turn rows need a session ID")
	}
	if strings.TrimSpace(turn.TurnID) == "" {
		return fmt.Errorf("session storage: turn rows need a turn ID")
	}
	if strings.TrimSpace(turn.Input) == "" && !turn.ReplyKnown {
		return fmt.Errorf("session storage: turn rows need input or a known reply")
	}
	return nil
}

// CommitID 是回合行提交的确定性凭据：同一回合重复投递幂等。
// 只落用户行的形态单独一个凭据，免得"失败先落了一行、后来成功又落两行"变成
// 三行（那是同一轮的两份事实，不是追加）。
func (turn TurnConversation) CommitID() string {
	if turn.ReplyKnown {
		return "turn-" + turn.TurnID
	}
	return "turn-" + turn.TurnID + "-input"
}

// Rows 把回合投影成事件行（seq 由提交路径按发布点续号，这里一律留 0）。
func (turn TurnConversation) Rows() []protocol.TranscriptEvent {
	inputAt := turn.StartedAt
	if inputAt.IsZero() {
		inputAt = time.Now().UTC()
	}
	rows := []protocol.TranscriptEvent{turnRow(turn, "user", turn.Input, inputAt, "#input")}
	if turn.ReplyKnown {
		replyAt := turn.FinishedAt
		if replyAt.IsZero() {
			replyAt = time.Now().UTC()
		}
		rows = append(rows, turnRow(turn, "assistant", turn.Reply, replyAt, "#reply"))
	}
	return rows
}

// turnRow 造一行会话行：类别/角色归属/消息定位键都按既有协议口径填。
//
// MessageID 用 `<turn_id>#input|#reply`：event-to-message 索引要一个稳定定位键，
// 而宿主这条路没有内核的消息 ID 可继承。
func turnRow(turn TurnConversation, role, content string, at time.Time, suffix string) protocol.TranscriptEvent {
	roleName := "user"
	if role == "assistant" {
		roleName = "main"
	}
	row := protocol.TranscriptEvent{
		TaskID:        turn.TurnID,
		MessageID:     turn.TurnID + suffix,
		Role:          role,
		Content:       content,
		RoleName:      roleName,
		RoleSessionID: turn.SessionID,
		CreatedAt:     at.UTC(),
	}
	// 提交身份只随用户行落盘：助手行没有提交身份，空编反而制造假身份。
	if role == "user" {
		row.ClientMsgIDs = append([]string(nil), turn.ClientMsgIDs...)
	}
	row.Kind = EventKindOf(row)
	row.TokenCount = ProjectedRowTokens(content)
	return row
}

// ProjectedRowTokens 与框架侧的 `EstimateMessageTokens` 同口径（正文 3 字节/token +
// 每行 10 的结构开销）。少了这一格，尾窗选择（`selectEventTailWindow`）会把整段历史
// 当成免费，token 预算永远不触发——行落盘了，上下文窗口却失控。
func ProjectedRowTokens(content string) int {
	return 10 + (len(content)+2)/3
}
