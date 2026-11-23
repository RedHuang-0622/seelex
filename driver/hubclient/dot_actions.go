package hubclient

import (
	"context"

	"github.com/RedHuang-0622/seelex/contract/dto"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
	"github.com/RedHuang-0622/seelex/driver/port"
)

// dot_actions.go —— `dot.edit`（v26）的驱动侧实现：op 词表在 contract/hub/dot.go，
// 本文件只做"发帧 → 解回执"。

var _ port.DotActions = (*Client)(nil)

func (c *Client) dotEdit(ctx context.Context, params contracthub.DotEditParams) (dto.DotView, error) {
	reply, err := c.call(ctx, contracthub.MethodDotEdit, params)
	if err != nil {
		return dto.DotView{}, err
	}
	var result contracthub.DotEditResult
	if err := reply.DecodeResult(&result); err != nil {
		return dto.DotView{}, err
	}
	return result.Dot, nil
}

func (c *Client) DotCreate(ctx context.Context, spec dto.DotSpec, projectID string) (dto.DotView, error) {
	return c.dotEdit(ctx, contracthub.DotEditParams{
		Op: contracthub.DotOpCreate, ProjectID: projectID, Spec: &spec,
	})
}

func (c *Client) DotDelete(ctx context.Context, id string) (dto.DotView, error) {
	return c.dotEdit(ctx, contracthub.DotEditParams{Op: contracthub.DotOpDelete, ID: id})
}

func (c *Client) DotBindChannel(ctx context.Context, id string, channel dto.DotChannel) (dto.DotView, error) {
	return c.dotEdit(ctx, contracthub.DotEditParams{
		Op: contracthub.DotOpBind, ID: id, Channel: &channel,
	})
}

func (c *Client) DotUnbindChannel(ctx context.Context, id string) (dto.DotView, error) {
	return c.dotEdit(ctx, contracthub.DotEditParams{Op: contracthub.DotOpUnbind, ID: id})
}

func (c *Client) DotStart(ctx context.Context, id string) (dto.DotView, error) {
	return c.dotEdit(ctx, contracthub.DotEditParams{Op: contracthub.DotOpStart, ID: id})
}

func (c *Client) DotStop(ctx context.Context, id string) (dto.DotView, error) {
	return c.dotEdit(ctx, contracthub.DotEditParams{Op: contracthub.DotOpStop, ID: id})
}
