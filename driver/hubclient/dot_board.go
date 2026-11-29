package hubclient

import (
	"context"
	"fmt"

	"github.com/RedHuang-0622/seelex/contract/dto"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
	"github.com/RedHuang-0622/seelex/driver/port"
)

// dot_board.go —— `dot.dispatch.list` 与 `dot.chat.list`（v30 M4/S19）的驱动侧实现：
// 形状只在 contract/hub 一份，本文件只做"发帧 → 解回执"。

var (
	_ port.DotTaskBoard    = (*Client)(nil)
	_ port.DotChatSessions = (*Client)(nil)
)

// ListDotDispatches 实现 port.DotTaskBoard。
func (c *Client) ListDotDispatches(ctx context.Context, dotID string, markRead bool) ([]dto.TaskDispatchKVView, error) {
	reply, err := c.call(ctx, contracthub.MethodDotDispatchList, contracthub.DotDispatchListParams{
		DotID: dotID, MarkRead: markRead,
	})
	if err != nil {
		return nil, err
	}
	var listed contracthub.DotDispatchListResult
	if err := reply.DecodeResult(&listed); err != nil {
		return nil, fmt.Errorf("dot.dispatch.list 回执无法解析: %w", err)
	}
	if listed.Records == nil {
		listed.Records = []dto.TaskDispatchKVView{}
	}
	return listed.Records, nil
}

// ListDotChatSessions 实现 port.DotChatSessions。
func (c *Client) ListDotChatSessions(ctx context.Context, dotID string) ([]dto.ChatSessionView, error) {
	reply, err := c.call(ctx, contracthub.MethodDotChatList, contracthub.DotChatListParams{DotID: dotID})
	if err != nil {
		return nil, err
	}
	var listed contracthub.DotChatListResult
	if err := reply.DecodeResult(&listed); err != nil {
		return nil, fmt.Errorf("dot.chat.list 回执无法解析: %w", err)
	}
	if listed.Sessions == nil {
		listed.Sessions = []dto.ChatSessionView{}
	}
	return listed.Sessions, nil
}
