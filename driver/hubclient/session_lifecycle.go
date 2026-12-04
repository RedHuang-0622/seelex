package hubclient

import (
	"context"

	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
	protocol "github.com/RedHuang-0622/seelex/contract/protocol"
	"github.com/RedHuang-0622/seelex/driver/port"
)

var (
	_ port.SessionForker     = (*Client)(nil)
	_ port.SessionDeleter    = (*Client)(nil)
	_ port.SessionArchiver   = (*Client)(nil)
	_ port.SessionMetaWriter = (*Client)(nil)
)

func (c *Client) ForkLatest(ctx context.Context, parentID string) (string, error) {
	reply, err := c.call(ctx, contracthub.MethodSessionFork, contracthub.SessionForkParams{ParentSessionID: parentID})
	if err != nil {
		return "", err
	}
	result, err := decodeResult[contracthub.SessionForkResult](reply, "session.fork")
	return result.ChildSessionID, err
}

func (c *Client) Delete(ctx context.Context, sessionID string) error {
	// 删除是 hub 侧管理操作（休眠会话不唤醒 sessiond），走缺省超时。
	_, err := c.call(ctx, contracthub.MethodSessionDelete, contracthub.SessionDeleteParams{SessionID: sessionID})
	return err
}

func (c *Client) Archive(ctx context.Context, sessionID string) error {
	_, err := c.callWithTimeout(ctx, contracthub.MethodSessionArchive, contracthub.SessionArchiveParams{SessionID: sessionID}, LifecycleWakeBudget)
	return err
}

func (c *Client) SetSessionMeta(ctx context.Context, sessionID string, meta protocol.SessionMeta) error {
	_, err := c.call(ctx, contracthub.MethodSessionMeta, contracthub.SessionMetaParams{SessionID: sessionID, Meta: meta})
	return err
}
