package hubclient

import (
	"context"
	"fmt"

	"github.com/RedHuang-0622/seelex/contract/dto"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
	"github.com/RedHuang-0622/seelex/driver/port"
)

// promptopt.go —— `prompt.optimize`（v30 M4/D11）的驱动侧实现：形状只在
// contract/hub 一份，本文件只做"发帧 → 解回执"。

var _ port.PromptOptimizer = (*Client)(nil)

// OptimizePrompt 实现 port.PromptOptimizer：经板 host.invoke 隧道到活宿主改写。
func (c *Client) OptimizePrompt(ctx context.Context, sessionID string, request dto.PromptOptimizeRequest) (dto.PromptOptimizeResult, error) {
	reply, err := c.call(ctx, contracthub.MethodPromptOptimize, contracthub.PromptOptimizeParams{
		PromptOptimizeRequest: request,
		SessionID:             sessionID,
	})
	if err != nil {
		return dto.PromptOptimizeResult{}, err
	}
	var result contracthub.PromptOptimizeResult
	if err := reply.DecodeResult(&result); err != nil {
		return dto.PromptOptimizeResult{}, fmt.Errorf("prompt.optimize 回执无法解析: %w", err)
	}
	return dto.PromptOptimizeResult{Original: result.Original, Optimized: result.Optimized, Rationale: result.Rationale}, nil
}
