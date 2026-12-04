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
//
// 预算是 ModelCallBudget（不是缺省 15s）：这条 RPC 的实质是等一次**模型改写**，
// 宿主可能还要先被唤醒。用缺省预算在 15s 就放弃，会把"模型还在写"报成
// "prompt.optimize 等回执超时"——那不是性能问题，是分类错了。
func (c *Client) OptimizePrompt(ctx context.Context, sessionID string, request dto.PromptOptimizeRequest) (dto.PromptOptimizeResult, error) {
	reply, err := c.callWithTimeout(ctx, contracthub.MethodPromptOptimize, contracthub.PromptOptimizeParams{
		PromptOptimizeRequest: request,
		SessionID:             sessionID,
	}, ModelCallBudget)
	if err != nil {
		return dto.PromptOptimizeResult{}, err
	}
	var result contracthub.PromptOptimizeResult
	if err := reply.DecodeResult(&result); err != nil {
		return dto.PromptOptimizeResult{}, fmt.Errorf("prompt.optimize 回执无法解析: %w", err)
	}
	return dto.PromptOptimizeResult{Original: result.Original, Optimized: result.Optimized, Rationale: result.Rationale}, nil
}
