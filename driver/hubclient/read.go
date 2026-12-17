package hubclient

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
	protocol "github.com/RedHuang-0622/seelex/contract/protocol"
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
	reply, err := c.callWithTimeout(ctx, contracthub.MethodSessionSnapshot, params, LifecycleWakeBudget)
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

// SessionInputIndex reads the full-session user-input index (nav rail ticks).
func (c *Client) SessionInputIndex(ctx context.Context, sessionID string) (protocol.SessionInputIndex, error) {
	params := contracthub.SessionInputIndexParams{SessionID: sessionID}
	if err := params.Validate(); err != nil {
		return protocol.SessionInputIndex{}, err
	}
	reply, err := c.call(ctx, contracthub.MethodSessionInputIndex, params)
	if err != nil {
		return protocol.SessionInputIndex{}, err
	}
	var result protocol.SessionInputIndex
	if err := reply.DecodeResult(&result); err != nil {
		return protocol.SessionInputIndex{}, fmt.Errorf("session.input_index 回执无法解析: %w", err)
	}
	return result, nil
}

// Events reads a bounded durable transcript page for gap recovery.
func (c *Client) Events(
	ctx context.Context,
	sessionID string,
	afterSeq uint64,
	limit int,
	kinds []string,
) (port.EventPage, error) {
	params := contracthub.SessionEventsParams{
		SessionID: sessionID, AfterSeq: afterSeq, Limit: limit, Kinds: append([]string(nil), kinds...),
	}
	if err := params.Validate(); err != nil {
		return port.EventPage{}, err
	}
	reply, err := c.call(ctx, contracthub.MethodSessionEvents, params)
	if err != nil {
		return port.EventPage{}, err
	}
	var result contracthub.SessionEventsResult
	if err := reply.DecodeResult(&result); err != nil {
		return port.EventPage{}, fmt.Errorf("session.events 回执无法解析: %w", err)
	}
	return port.EventPage{
		SessionID: result.SessionID, Events: durableEventsOf(result.Events),
		NextAfterSeq: result.NextAfterSeq, HasMore: result.HasMore,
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

// Attach 一次原子挂接（`session.attach`，v23；v24 增 noWake）。
//
// afterSourceSeq 是驱动本地缓存的书签（0 = 无可信缓存，走整份基线）；
// knownHostEpoch 是缓存建立时的宿主期号（0 = 未知）。回执里的 Snapshot 与
// session.snapshot 同形状，Watermark/Catchup 是基线与增量的拼缝，Resync 非空
// 表示旧缓存必须整份重装。它只读、幂等：切换会话时用一次 Attach 取代
// "关旧订阅 → 拉快照 → 开新订阅"三段式里的"拉快照"段，切换空窗由订阅游标
// （FromCursor）与补读页共同闭合。
//
// noWake=true = 后台书签轮询：宿主未绑定时板子不拉起宿主进程，直接回
// HOST_UNREACHABLE（防"唤醒↔淘汰"死循环）；前台（用户回到会话）传 false。
func (c *Client) Attach(
	ctx context.Context,
	sessionID string,
	afterSourceSeq, knownHostEpoch uint64,
	limit int,
	noWake bool,
) (port.Attachment, error) {
	params := contracthub.SessionAttachParams{
		SessionID: sessionID, AfterSourceSeq: afterSourceSeq,
		KnownHostEpoch: knownHostEpoch, Limit: limit, NoWake: noWake,
	}
	if err := params.Validate(); err != nil {
		return port.Attachment{}, err
	}
	// noWake=true（后台书签轮询）时板子不拉起宿主，回执是即时的，按缺省预算即可；
	// 前台 Attach 会真的唤醒一个休眠 sessiond（板侧 waitBind 上限 20s），必须用
	// 唤醒预算——否则 15s 缺省预算必然先到点，用户看到的就是"attach 超时 15s"
	// 以及随之而来的会话列表闪烁。
	budget := c.opts.CallTimeout
	if !noWake {
		budget = LifecycleWakeBudget
	}
	reply, err := c.callWithTimeout(ctx, contracthub.MethodSessionAttach, params, budget)
	if err != nil {
		// 会话已删除：翻译成端口哨兵，驱动据此清理本地书签（派生缓存随
		// 会话退场），而不是让后台同步对着一个不存在的会话永久退避。
		if CodeOf(err) == contracthub.ErrCodeSessionNotFound {
			return port.Attachment{}, fmt.Errorf("%w: %v", port.ErrAttachSessionNotFound, err)
		}
		return port.Attachment{}, err
	}
	var result contracthub.SessionAttachResult
	if err := reply.DecodeResult(&result); err != nil {
		return port.Attachment{}, fmt.Errorf("session.attach 回执无法解析: %w", err)
	}
	attachment := port.Attachment{
		Snapshot: snapshotOf(contracthub.SessionSnapshotResult{
			SessionID:   result.SessionID,
			State:       result.State,
			Title:       result.Title,
			Rows:        result.Rows,
			Window:      result.Window,
			Interaction: result.Interaction,
			GeneratedAt: result.GeneratedAt,
			View:        result.View,
		}),
		HostEpoch: result.HostEpoch,
		Watermark: result.Watermark,
		Resync:    result.Resync,
	}
	if result.Catchup != nil {
		page := port.EventPage{
			SessionID:    result.Catchup.SessionID,
			Events:       durableEventsOf(result.Catchup.Events),
			NextAfterSeq: result.Catchup.NextAfterSeq,
			HasMore:      result.Catchup.HasMore,
		}
		attachment.Catchup = &page
		attachment.CatchupRows = rowsOfDurableEvents(page.Events)
	}
	return attachment, nil
}

// rowsOfDurableEvents 把持久事件行投影成会话行（payload 的唯一事实源形状是
// `protocol.TranscriptEvent`；解码失败的行跳过——一条坏行不许拖垮整页补读）。
// 字段与应用层 `sessionContentOf` 的投影同源：Seq→RowSeq、MessageID→RowID、
// Role/Content 直搬，不存在第二份语义。
func rowsOfDurableEvents(events []port.DurableEvent) []port.Row {
	rows := make([]port.Row, 0, len(events))
	for _, event := range events {
		var decoded protocol.TranscriptEvent
		if len(event.Payload) > 0 && json.Unmarshal(event.Payload, &decoded) != nil {
			continue
		}
		var toolCalls []port.RowToolCall
		if len(decoded.ToolCalls) > 0 {
			toolCalls = make([]port.RowToolCall, 0, len(decoded.ToolCalls))
			for _, call := range decoded.ToolCalls {
				toolCalls = append(toolCalls, port.RowToolCall{
					ID:        call.ID,
					Name:      call.Name,
					Arguments: call.Arguments,
				})
			}
		}
		rows = append(rows, port.Row{
			Seq:              decoded.Seq,
			ID:               decoded.MessageID,
			Kind:             decoded.Kind,
			Role:             decoded.Role,
			Content:          decoded.Content,
			ReasoningContent: decoded.ReasoningContent,
			ToolCalls:        toolCalls,
			ToolCallID:       decoded.ToolCallID,
			ToolName:         decoded.Name,
			At:               event.At,
		})
	}
	return rows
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
			// 十字段提案 / 执行面摘要逐字搬运（`InteractionView.proposal|execution`
			// 是原样 JSON）：漏搬一格，GUI 那张卡就变成"没有提案"的裸卡。
			Proposal:  append(result.Interaction.Proposal[:0:0], result.Interaction.Proposal...),
			Execution: append(result.Interaction.Execution[:0:0], result.Interaction.Execution...),
		}
	}
	return snapshot
}

func rowsOf(rows []contracthub.ConversationRow) []port.Row {
	out := make([]port.Row, 0, len(rows))
	for _, row := range rows {
		var toolCalls []port.RowToolCall
		if len(row.ToolCalls) > 0 {
			toolCalls = make([]port.RowToolCall, 0, len(row.ToolCalls))
			for _, call := range row.ToolCalls {
				toolCalls = append(toolCalls, port.RowToolCall{
					ID:        call.ID,
					Name:      call.Name,
					Arguments: call.Arguments,
				})
			}
		}
		out = append(out, port.Row{
			Seq:              row.RowSeq,
			ID:               row.RowID,
			Kind:             row.Kind,
			Role:             row.Role,
			Content:          row.Content,
			ReasoningContent: row.ReasoningContent,
			ToolCalls:        toolCalls,
			ToolCallID:       row.ToolCallID,
			ToolName:         row.ToolName,
			At:               row.At,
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

// durableEventsOf 是持久事件行的唯一转换点：`session.events` 与
// `session.attach` 的补读页共用同一份形状转换，不各写一份。
func durableEventsOf(rows []contracthub.SessionEventRow) []port.DurableEvent {
	events := make([]port.DurableEvent, 0, len(rows))
	for _, event := range rows {
		events = append(events, port.DurableEvent{
			SourceSeq: event.SourceSeq, Kind: event.Kind, At: event.At,
			Payload: append(json.RawMessage(nil), event.Payload...),
		})
	}
	return events
}
