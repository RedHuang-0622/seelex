package port

import (
	"context"

	"github.com/RedHuang-0622/seelex/contract/dto"
)

// promptopt.go —— 提示词优化面（v30 M4/D11）：GUI 桥经板 prompt.optimize RPC
// 隧道到活宿主（application/promptopt 判据在宿主进程执行）。sessionID 是承载
// QuickChat 的会话（Dot 提示词 = 该 Dot 的 master 会话；Composer/Role = 当前
// 工程会话）。
type PromptOptimizer interface {
	OptimizePrompt(ctx context.Context, sessionID string, request dto.PromptOptimizeRequest) (dto.PromptOptimizeResult, error)
}
