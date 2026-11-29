package gui

import (
	"github.com/RedHuang-0622/seelex/contract/dto"
)

// bridge_prompt.go —— 提示词优化卡的 Wails 桥（v30 M4/D11）。
//
// 桥的原则（bridge_dots.go 同款）：只做参数归一 + deps 转发，不持状态、不写业务
// 判定。优化判据在 application/promptopt（宿主进程执行）；三处入口（Dot 提示词、
// Role 运维页、Composer 输入框）共用本方法，前端弹"可编辑对比预览卡"双向联动回填。

// OptimizePrompt 把一份提示词草稿交给活宿主改写（sessionID 承载 QuickChat）。
// 返回 Original/Optimized/Rationale；≤2 返回值满足 Wails 约束（JS 侧 null 即错误）。
func (bridge *Bridge) OptimizePrompt(sessionID, targetKind, draft string, contextMeta map[string]string) (dto.PromptOptimizeResult, error) {
	request := dto.PromptOptimizeRequest{
		TargetKind:  dto.PromptOptimizeTargetKind(targetKind),
		Draft:       draft,
		ContextMeta: contextMeta,
	}
	return bridge.deps.PromptOptimizer.OptimizePrompt(bridge.requestContext(), sessionID, request)
}
