package hubclient

import (
	"context"
	"fmt"

	"github.com/RedHuang-0622/seelex/contract/dto"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
	"github.com/RedHuang-0622/seelex/driver/port"
)

// dots.go —— `dot.list`（v26）的驱动侧实现：形状只在 contract/hub/dot.go 一份，
// 本文件只做"发帧 → 解回执"。

var (
	_ port.Dots        = (*Client)(nil)
	_ port.DotPointers = (*Client)(nil)
)

// ListDotCatalog 透传完整 dot.list 回执（含 InstalledPlugins）。
func (c *Client) ListDotCatalog(ctx context.Context) (contracthub.DotListResult, error) {
	reply, err := c.call(ctx, contracthub.MethodDotList, contracthub.DotListParams{})
	if err != nil {
		return contracthub.DotListResult{}, err
	}
	var listed contracthub.DotListResult
	if err := reply.DecodeResult(&listed); err != nil {
		return contracthub.DotListResult{}, fmt.Errorf("dot.list 回执无法解析: %w", err)
	}
	if listed.Dots == nil {
		listed.Dots = []dto.DotView{}
	}
	return listed, nil
}

// ListDots 实现 port.Dots：返回全部 Dot 投影与板侧 bound 上限读数。
func (c *Client) ListDots(ctx context.Context) ([]dto.DotView, int, error) {
	listed, err := c.ListDotCatalog(ctx)
	if err != nil {
		return nil, 0, err
	}
	return listed.Dots, listed.PinnedLimit, nil
}

// DotUpdate 实现 port.DotActions：dot.edit update（干净编辑，不动渠道/master）。
func (c *Client) DotUpdate(ctx context.Context, id string, spec dto.DotSpec) (dto.DotView, error) {
	reply, err := c.call(ctx, contracthub.MethodDotEdit, contracthub.DotEditParams{
		Op: contracthub.DotOpUpdate, ID: id, Spec: &spec,
	})
	if err != nil {
		return dto.DotView{}, err
	}
	var res contracthub.DotEditResult
	if err := reply.DecodeResult(&res); err != nil {
		return dto.DotView{}, fmt.Errorf("dot.edit update 回执无法解析: %w", err)
	}
	return res.Dot, nil
}

// ListDotPointers 实现 port.DotPointers：返回 dotID 拥有或被分享的任务会话指针列表（v29）。
func (c *Client) ListDotPointers(ctx context.Context, dotID string) ([]dto.DotPointerView, error) {
	reply, err := c.call(ctx, contracthub.MethodDotSessionList, contracthub.DotSessionListParams{DotID: dotID})
	if err != nil {
		return nil, err
	}
	var listed contracthub.DotSessionListResult
	if err := reply.DecodeResult(&listed); err != nil {
		return nil, fmt.Errorf("dot.session.list 回执无法解析: %w", err)
	}
	if listed.Pointers == nil {
		listed.Pointers = []dto.DotPointerView{}
	}
	return listed.Pointers, nil
}

func (c *Client) dotSessionOp(ctx context.Context, method, dotID, sessionID string) (dto.DotPointerView, error) {
	reply, err := c.call(ctx, method, contracthub.DotSessionOpParams{DotID: dotID, SessionID: sessionID})
	if err != nil {
		return dto.DotPointerView{}, err
	}
	var res contracthub.DotSessionOpResult
	if err := reply.DecodeResult(&res); err != nil {
		return dto.DotPointerView{}, err
	}
	return res.Pointer, nil
}

func (c *Client) DotSessionContinue(ctx context.Context, dotID, sessionID string) (dto.DotPointerView, error) {
	return c.dotSessionOp(ctx, contracthub.MethodDotSessionContinue, dotID, sessionID)
}

func (c *Client) DotSessionEnd(ctx context.Context, dotID, sessionID string) (dto.DotPointerView, error) {
	return c.dotSessionOp(ctx, contracthub.MethodDotSessionEnd, dotID, sessionID)
}

func (c *Client) DotSessionDelete(ctx context.Context, dotID, sessionID string) (dto.DotPointerView, error) {
	return c.dotSessionOp(ctx, contracthub.MethodDotSessionDelete, dotID, sessionID)
}

func (c *Client) DotShare(ctx context.Context, dotID, sessionID, guestDotID string, grants []string) (dto.DotPointerView, error) {
	reply, err := c.call(ctx, contracthub.MethodDotShare, contracthub.DotShareParams{
		DotID: dotID, SessionID: sessionID, GuestDotID: guestDotID, Grants: grants,
	})
	if err != nil {
		return dto.DotPointerView{}, err
	}
	var res contracthub.DotShareResult
	if err := reply.DecodeResult(&res); err != nil {
		return dto.DotPointerView{}, err
	}
	return res.Pointer, nil
}

func (c *Client) DotRevoke(ctx context.Context, dotID, sessionID, guestDotID string) (dto.DotPointerView, error) {
	reply, err := c.call(ctx, contracthub.MethodDotRevoke, contracthub.DotRevokeParams{
		DotID: dotID, SessionID: sessionID, GuestDotID: guestDotID,
	})
	if err != nil {
		return dto.DotPointerView{}, err
	}
	var res contracthub.DotShareResult
	if err := reply.DecodeResult(&res); err != nil {
		return dto.DotPointerView{}, err
	}
	return res.Pointer, nil
}
