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
	// 休眠会话删除要先唤醒 sessiond（waitBind 20s）——用唤醒预算，不用缺省 15s。
	_, err := c.callWithTimeout(ctx, contracthub.MethodSessionDelete, contracthub.SessionDeleteParams{SessionID: sessionID}, LifecycleWakeBudget)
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
