package hubclient

import (
	"context"
	"errors"
	"fmt"
	"time"

	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
	"github.com/RedHuang-0622/seelex/driver/port"
)

// 本文件是只读面（`session.snapshot` / `session.history` / `interaction.answer`）
// 的客户端实现。三个方法都**只读**或**只路由**：客户端不缓存会话内容，也不
// 自己维护待决项表——两份待决表一定会漂，第二份迟早会给出"已经同意过"的错觉。
//
// 形状转换（`contract/hub` → `driver/port`）一律在本文件做，端口包不认识线上
// 类型：这样端口能只 import 标准库，判据见 `test/driver_imports_test.go`。

// Snapshot 读会话的当前一屏（`session.snapshot`）。
//
// limit<=0 = 用板子的窗口大小；回执里的 Window.WindowSize 是这块板的事实口径
// （来自 `limits.history_window`），驱动不要在本地写死 200。
func (c *Client) Snapshot(ctx context.Context, sessionID string, limit int) (port.Snapshot, error) {
	params := contracthub.SessionSnapshotParams{SessionID: sessionID, Limit: limit}
	if err := params.Validate(); err != nil {
		// 本地就能判死的参数不发给板子：发出去只会换来一条 BAD_FRAME，
		// 让"驱动写错了"看起来像"板子坏了"。
		return port.Snapshot{}, err
	}
	reply, err := c.call(ctx, contracthub.MethodSessionSnapshot, params)
	if err != nil {
		return port.Snapshot{}, err
	}
	var result contracthub.SessionSnapshotResult
	if err := reply.DecodeResult(&result); err != nil {
		return port.Snapshot{}, fmt.Errorf("session.snapshot 回执无法解析: %w", err)
	}
	return snapshotOf(result), nil
}

// History 向前翻一页（`session.history`）。
//
// beforeSeq **含接缝行**：返回页的最后一行就是上一页的第一行。驱动翻页时把
// 当前页第一行的 Seq 当 beforeSeq 传回来即可，相邻页必然重叠——这是协议保证，
// 不是"通常能对上"。beforeSeq=0 表示读最新一页。
func (c *Client) History(ctx context.Context, sessionID string, beforeSeq uint64, limit int) (port.HistoryPage, error) {
	params := contracthub.SessionHistoryParams{SessionID: sessionID, BeforeSeq: beforeSeq, Limit: limit}
	if err := params.Validate(); err != nil {
		return port.HistoryPage{}, err
	}
	reply, err := c.call(ctx, contracthub.MethodSessionHistory, params)
	if err != nil {
		return port.HistoryPage{}, err
	}
	var result contracthub.SessionHistoryResult
	if err := reply.DecodeResult(&result); err != nil {
		return port.HistoryPage{}, fmt.Errorf("session.history 回执无法解析: %w", err)
	}
	return port.HistoryPage{
		SessionID: result.SessionID,
		Rows:      rowsOf(result.Rows),
		Window:    windowOf(result.Window),
	}, nil
}

// AnswerInteraction 裁决一条待决项（`interaction.answer`）。
//
// 回执只表示板子受理并转给了宿主（与 `turn.on` 同一取向，D16）：待决项真的消失
// 的证据是随后的推送，不是这条 accepted。
func (c *Client) AnswerInteraction(ctx context.Context, request port.AnswerRequest) (port.AnswerReceipt, error) {
	params := contracthub.InteractionAnswerParams{
		SessionID:     request.SessionID,
		InteractionID: request.InteractionID,
		OptionID:      request.OptionID,
		ClientMsgID:   request.ClientMsgID,
	}
	if err := params.Validate(); err != nil {
		return port.AnswerReceipt{}, err
	}
	reply, err := c.call(ctx, contracthub.MethodInteractionAnswer, params)
	if err != nil {
		return port.AnswerReceipt{}, err
	}
	var result contracthub.InteractionAnswerResult
	if err := reply.DecodeResult(&result); err != nil {
		return port.AnswerReceipt{}, fmt.Errorf("interaction.answer 回执无法解析: %w", err)
	}
	return port.AnswerReceipt{
		Accepted:      result.Accepted,
		InteractionID: result.InteractionID,
		OptionID:      result.OptionID,
		Seq:           result.Seq,
	}, nil
}

// CodeOf 取一条错误的线上错误码；不是协议错误时返回空串。
//
// 驱动需要按码分支（`SESSION_NOT_FOUND` 要重读列表、`HOST_UNREACHABLE` 要等宿主
// 重连、`VERSION_UNSUPPORTED` 要换二进制），靠消息文本分支一定会被措辞漂移打穿。
func CodeOf(err error) string {
	var protocol *contracthub.ProtocolError
	if errors.As(err, &protocol) && protocol != nil {
		return protocol.Code
	}
	return ""
}

func snapshotOf(result contracthub.SessionSnapshotResult) port.Snapshot {
	snapshot := port.Snapshot{
		SessionID:   result.SessionID,
		State:       string(result.State),
		Title:       result.Title,
		Rows:        rowsOf(result.Rows),
		Window:      windowOf(result.Window),
		GeneratedAt: result.GeneratedAt,
		View:        append(result.View[:0:0], result.View...),
	}
	if result.Interaction != nil {
		options := make([]port.InteractionOption, 0, len(result.Interaction.Options))
		for _, option := range result.Interaction.Options {
			options = append(options, port.InteractionOption{ID: option.ID, Label: option.Label})
		}
		snapshot.Interaction = &port.Interaction{
			ID:       result.Interaction.ID,
			Question: result.Interaction.Question,
			Options:  options,
			Risk:     result.Interaction.Risk,
			ToolName: result.Interaction.ToolName,
			Preview:  result.Interaction.Preview,
			Timeout:  time.Duration(result.Interaction.TimeoutMS) * time.Millisecond,
		}
	}
	return snapshot
}

func rowsOf(rows []contracthub.ConversationRow) []port.Row {
	out := make([]port.Row, 0, len(rows))
	for _, row := range rows {
		out = append(out, port.Row{
			Seq:     row.RowSeq,
			ID:      row.RowID,
			Role:    row.Role,
			Content: row.Content,
			At:      row.At,
		})
	}
	return out
}

func windowOf(window contracthub.ReadWindow) port.Window {
	return port.Window{
		Limit:         window.Limit,
		WindowSize:    window.WindowSize,
		HasMore:       window.HasMore,
		SeamFound:     window.SeamFound,
		NextBeforeSeq: window.NextBeforeSeq,
	}
}
