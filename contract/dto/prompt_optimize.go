package dto

import (
	"fmt"
	"strings"
)

// prompt_optimize.go —— 提示词优化（v30 D11）的契约形状。
//
// 设计事实源：docs/arch/dots-v2-session-centric-im.md §1.6 / S17。后端 owner 在
// application/promptopt（M4 接线），前端交互是"可编辑对比预览卡 + 双向联动回填"；
// 本文件只有 wire 形状与目标词表，优化判据（prompt-optimizer 准则）不在契约层。

// PromptOptimizeTargetKind 是优化目标的词表（封闭；未知值显式拒绝）。
//
//   - dot_system：Dot 的系统提示词（dot.edit 面板；
//     优化稿回填 DotSpec.CustomPrompt）；
//   - subagent_role：子代理 Role 运维页的提示词；
//   - user_composer：主聊天输入框里用户即将发送的指令草稿。
type PromptOptimizeTargetKind string

const (
	PromptOptimizeTargetDotSystem    PromptOptimizeTargetKind = "dot_system"
	PromptOptimizeTargetSubagentRole PromptOptimizeTargetKind = "subagent_role"
	PromptOptimizeTargetUserComposer PromptOptimizeTargetKind = "user_composer"
)

// PromptOptimizeTargetKinds 返回目标词表（读面用）。
func PromptOptimizeTargetKinds() []string {
	return []string{
		string(PromptOptimizeTargetDotSystem),
		string(PromptOptimizeTargetSubagentRole),
		string(PromptOptimizeTargetUserComposer),
	}
}

// IsKnownPromptOptimizeTarget 判断目标是否在词表内。
func IsKnownPromptOptimizeTarget(kind string) bool {
	for _, known := range PromptOptimizeTargetKinds() {
		if known == kind {
			return true
		}
	}
	return false
}

// PromptOptimizeRequest 是一次提示词优化的入参。
type PromptOptimizeRequest struct {
	// TargetKind 是优化目标（词表见上）。
	TargetKind PromptOptimizeTargetKind `json:"target_kind"`
	// Draft 是待优化的提示词草稿（用户可编辑后的当前值，不是历史快照）。
	Draft string `json:"draft"`
	// ContextMeta 是与目标相关的自由上下文（如 Dot 的项目路由说明、Role 的职责
	// 名、会话话题）；键值都是展示语义，owner 按需消费，契约不解释。
	ContextMeta map[string]string `json:"context_meta,omitempty"`
}

// Validate 校验请求：目标词表必查，草稿非空。
func (r PromptOptimizeRequest) Validate() error {
	if !IsKnownPromptOptimizeTarget(string(r.TargetKind)) {
		return fmt.Errorf("dto: prompt.optimize target_kind %q 不在词表内（%s）",
			r.TargetKind, strings.Join(PromptOptimizeTargetKinds(), "/"))
	}
	if strings.TrimSpace(r.Draft) == "" {
		return fmt.Errorf("dto: prompt.optimize 缺少 draft")
	}
	return nil
}

// PromptOptimizeResult 是一次提示词优化的回执：原文 + 优化稿 + 改写理由。
// 前端对比预览卡据此渲染双栏（原文 | 优化稿），两栏都允许用户再编辑后回填。
type PromptOptimizeResult struct {
	// Original 是请求里的原文（原样回传，卡片左栏事实源）。
	Original string `json:"original"`
	// Optimized 是优化稿（卡片右栏初值；用户可继续编辑）。
	Optimized string `json:"optimized"`
	// Rationale 是改写理由（模型可读的人话；卡片折叠区展示）。
	Rationale string `json:"rationale,omitempty"`
}
