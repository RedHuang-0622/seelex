package node

import (
	"context"

	"github.com/RedHuang-0622/Seele/seelectx"

	seelexctx "github.com/RedHuang-0622/seelex/backend/engine/context/seelectx"
	"github.com/RedHuang-0622/seelex/contract/dto"
	"github.com/RedHuang-0622/seelex/internal/model"
)

// Assembler 返回节点子代理会话的 RequestAssembler：把 AgentNode 注入 ctx 的
// 节点级 PromptBlocks 合并进每次请求（保序：静态块在前，节点块在后，再跟
// working history），并继承主代理的稳定上下文块（project/stack/memory；
// 缓存前缀友好），委托默认装配器完成拼接。
func (c *Coordinator) Assembler() seelectx.RequestAssembler {
	return ScopeAssembler{Coordinator: c}
}

// ScopeAssembler 是 Coordinator 的请求装配器实现（见 Coordinator.Assembler）。
// Coordinator 为 nil 时退化为默认装配行为（继承块/记忆块/markStarted 均跳过）。
type ScopeAssembler struct {
	Coordinator *Coordinator
}

// Assemble 实现 seelectx.RequestAssembler。
func (a ScopeAssembler) Assemble(ctx context.Context, request seelectx.AssemblyRequest) (seelectx.AssembledRequest, error) {
	if a.Coordinator != nil {
		if scope, ok := dto.SceneScopeFromContext(ctx); ok && scope.SceneID != "" && scope.Role == model.RoleSubAgent {
			a.Coordinator.MarkStarted(scope.SceneID)
			// 每次装配上报工作历史条数：这是投影能拿到"运行中消息数"的唯一
			// 无锁来源（读子会话 History 会等整段流式结束）。
			a.Coordinator.NoteProgress(scope.SceneID, len(request.WorkingHistory))
		}
	}
	nodeBlocks := NodePromptBlocksFromContext(ctx)
	// 装配顺序（前缀稳定优先）：system（含静态 node-charter-system）→ 继承稳定块
	// （project/skill/compact）→ 会话其余块 → 节点动态块（node-charter/skills）
	// → memory → working history → 继承尾部块（plan/task）。
	systemBlocks, rest := splitSystemBlocks(request.Blocks)
	nodeSystemBlocks, nodeRest := splitNodeSystemBlocks(nodeBlocks)
	merged := make([]seelectx.PromptBlock, 0, len(request.Blocks)+len(nodeBlocks)+3)
	merged = append(merged, systemBlocks...)
	merged = append(merged, nodeSystemBlocks...)
	if a.Coordinator != nil {
		merged = append(merged, a.Coordinator.inheritedBlocks()...)
	}
	merged = append(merged, rest...)
	merged = append(merged, nodeRest...)
	if a.Coordinator != nil && a.Coordinator.deps.RelatedMemory != nil {
		if memory := a.Coordinator.deps.RelatedMemory(ctx, seelexctx.LastUserQuery(request.WorkingHistory)); len(memory) > 0 {
			merged = append(merged, memory...)
		}
	}
	request.Blocks = merged
	// wire 出口的 tool 配对协议规整：本装配器直接委托 DefaultRequestAssembler
	// （不经 seelexctx 的装配器），WorkingHistory 就是节点框架会话里的历史——
	// 控制器投影刻意保留窗口内的非单元消息（孤儿 tool 行），出口不规整就会把
	// 它原样发到 provider（2026-09-20 现场：goalplan-1 节点会话 HTTP 400
	// "Messages with role 'tool' must be a response to a preceding message with
	// 'tool_calls'"）。合法历史逐字不变。
	request.WorkingHistory = seelexctx.SanitizeProviderToolProtocol(request.WorkingHistory)
	if a.Coordinator != nil {
		for _, block := range a.Coordinator.inheritedTailBlocks() {
			request.WorkingHistory = append(request.WorkingHistory, block.Messages...)
		}
	}
	return seelectx.DefaultRequestAssembler{}.Assemble(ctx, request)
}

// splitSystemBlocks 把 system 块拆到最前（provider/缓存前缀约定），其余
// 保持原序；无 system 块时两部分均为空/原序。
func splitSystemBlocks(blocks []seelectx.PromptBlock) (systemBlocks, rest []seelectx.PromptBlock) {
	for _, block := range blocks {
		if block.Name == "system" {
			systemBlocks = append(systemBlocks, block)
		} else {
			rest = append(rest, block)
		}
	}
	return systemBlocks, rest
}

// splitNodeSystemBlocks 把静态子代理系统章程（node-charter-system）拆到
// system 段，使同批并行子代理的 system 前缀逐字节一致。
func splitNodeSystemBlocks(blocks []seelectx.PromptBlock) (systemBlocks, rest []seelectx.PromptBlock) {
	for _, block := range blocks {
		if block.Name == "node-charter-system" {
			systemBlocks = append(systemBlocks, block)
		} else {
			rest = append(rest, block)
		}
	}
	return systemBlocks, rest
}
