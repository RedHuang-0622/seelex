package hubclient

import (
	"context"
	"fmt"

	"github.com/RedHuang-0622/seelex/contract/dto"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
	protocol "github.com/RedHuang-0622/seelex/contract/protocol"
	"github.com/RedHuang-0622/seelex/driver/port"
)

var (
	_ port.Queue                = (*Client)(nil)
	_ port.MessageEdit          = (*Client)(nil)
	_ port.ConversationSessions = (*Client)(nil)
	_ port.HistorySearchActions = (*Client)(nil)
)

func (c *Client) ReorderQueuedInput(ctx context.Context, sessionID string, from, to int) error {
	params := contracthub.QueueReorderParams{SessionID: sessionID, From: from, To: to}
	if err := params.Validate(); err != nil {
		return err
	}
	reply, err := c.call(ctx, contracthub.MethodQueueReorder, params)
	if err != nil {
		return err
	}
	var result contracthub.QueueReorderResult
	if err := reply.DecodeResult(&result); err != nil {
		return fmt.Errorf("queue.reorder 回执解码: %w", err)
	}
	return nil
}

// QueueCommit 整批提交到就绪队列（两段队列的第二段入口）：整批保序、client_msg_id
// 幂等。板只做路由，权威追加在归属宿主的应用层。
func (c *Client) QueueCommit(
	ctx context.Context,
	sessionID string,
	items []protocol.QueueCommitItem,
) (protocol.QueueCommitReceipt, error) {
	params := contracthub.QueueCommitParams{SessionID: sessionID, Items: items}
	if err := params.Validate(); err != nil {
		return protocol.QueueCommitReceipt{}, err
	}
	reply, err := c.call(ctx, contracthub.MethodQueueCommit, params)
	if err != nil {
		return protocol.QueueCommitReceipt{}, err
	}
	var result contracthub.QueueCommitResult
	if err := reply.DecodeResult(&result); err != nil {
		return protocol.QueueCommitReceipt{}, fmt.Errorf("queue.commit 回执解码: %w", err)
	}
	return result.Receipt, nil
}

func (c *Client) RecallQueuedInput(ctx context.Context, sessionID string, index int) (string, error) {
	params := contracthub.QueueRecallParams{SessionID: sessionID, Index: index}
	if err := params.Validate(); err != nil {
		return "", err
	}
	reply, err := c.call(ctx, contracthub.MethodQueueRecall, params)
	if err != nil {
		return "", err
	}
	var result contracthub.QueueRecallResult
	if err := reply.DecodeResult(&result); err != nil {
		return "", fmt.Errorf("queue.recall 回执解码: %w", err)
	}
	return result.Text, nil
}

func (c *Client) EditUserMessageAndFork(
	ctx context.Context,
	parentID string,
	request protocol.EditUserMessageForkRequest,
) (protocol.EditUserMessageForkResult, error) {
	params := contracthub.MessageEditParams{SessionID: parentID, Request: request}
	if err := params.Validate(); err != nil {
		return protocol.EditUserMessageForkResult{}, err
	}
	reply, err := c.call(ctx, contracthub.MethodMessageEdit, params)
	if err != nil {
		return protocol.EditUserMessageForkResult{}, err
	}
	var result protocol.EditUserMessageForkResult
	if err := reply.DecodeResult(&result); err != nil {
		return protocol.EditUserMessageForkResult{}, fmt.Errorf("session.edit_and_fork 回执解码: %w", err)
	}
	return result, nil
}

func (c *Client) SearchHistoryFor(
	ctx context.Context,
	sessionID, query string,
	limit int,
) (dto.SearchResult, error) {
	params := contracthub.HistorySearchParams{SessionID: sessionID, Query: query, Limit: limit}
	if err := params.Validate(); err != nil {
		return dto.SearchResult{}, err
	}
	reply, err := c.call(ctx, contracthub.MethodHistorySearch, params)
	if err != nil {
		return dto.SearchResult{}, err
	}
	var result dto.SearchResult
	if err := reply.DecodeResult(&result); err != nil {
		return dto.SearchResult{}, fmt.Errorf("history.search 回执解码: %w", err)
	}
	return result, nil
}

func (c *Client) View(
	ctx context.Context,
	ref dto.ConversationSessionRef,
	request dto.ConversationViewRequest,
) (dto.SessionRecordPage, error) {
	params := contracthub.ConversationViewParams{Ref: ref, Request: request}
	if err := params.Validate(); err != nil {
		return dto.SessionRecordPage{}, err
	}
	reply, err := c.call(ctx, contracthub.MethodConversationView, params)
	if err != nil {
		return dto.SessionRecordPage{}, err
	}
	var result dto.SessionRecordPage
	if err := reply.DecodeResult(&result); err != nil {
		return dto.SessionRecordPage{}, fmt.Errorf("conversation.view 回执解码: %w", err)
	}
	return result, nil
}

func (c *Client) Chat(
	ctx context.Context,
	ref dto.ConversationSessionRef,
	request dto.ConversationChatRequest,
) (dto.ChatReceipt, error) {
	params := contracthub.ConversationChatParams{Ref: ref, Request: request}
	if err := params.Validate(); err != nil {
		return dto.ChatReceipt{}, err
	}
	// conversation.chat 可能触发"先唤醒 sessiond 再投递"（宿主不在时板侧走激活门）：
	// 板侧 waitBind 预算 20s > 缺省 CallTimeout 15s，按缺省走必然在唤醒完成前
	// 超时（用户对休眠会话发消息得到 HOST_UNREACHABLE）。走唤醒预算，理由与
	// session.resume / session.delete / session.archive 同一（见 LifecycleWakeBudget）。
	reply, err := c.callWithTimeout(ctx, contracthub.MethodConversationChat, params, LifecycleWakeBudget)
	if err != nil {
		return dto.ChatReceipt{}, err
	}
	var result dto.ChatReceipt
	if err := reply.DecodeResult(&result); err != nil {
		return dto.ChatReceipt{}, fmt.Errorf("conversation.chat 回执解码: %w", err)
	}
	return result, nil
}

func (c *Client) Recover(
	ctx context.Context,
	ref dto.ConversationSessionRef,
) (dto.SessionRecovery, error) {
	params := contracthub.ConversationRecoverParams{Ref: ref}
	if err := params.Validate(); err != nil {
		return dto.SessionRecovery{}, err
	}
	reply, err := c.call(ctx, contracthub.MethodConversationRecover, params)
	if err != nil {
		return dto.SessionRecovery{}, err
	}
	var result dto.SessionRecovery
	if err := reply.DecodeResult(&result); err != nil {
		return dto.SessionRecovery{}, fmt.Errorf("conversation.recover 回执解码: %w", err)
	}
	return result, nil
}
