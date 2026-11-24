package assembly

import (
	"context"

	conversationcontext "github.com/RedHuang-0622/seelex/application/conversation/context"
	"github.com/RedHuang-0622/seelex/contract/dto"
)

// contextUsageViewPort 把 context 域协调器的上下文分段占用读面折成 viewstate
// 的窄端口（owner 是 kernel/context，见 usage_view.go；本类型只做延迟转发，
// 不缓存、不加工）。服务构造顺序 view 先于 context，端口取值延迟到投影收集
// 时——与 goalGovernanceViewPort / teamworkBoardViewPort 同一姿势。
type contextUsageViewPort struct {
	service *Service
}

func (port contextUsageViewPort) ContextUsageViewFor(sessionID string) *dto.ContextUsageView {
	if port.service == nil || port.service.components.context == nil {
		return nil
	}
	if view := port.service.components.context.ContextUsageViewFor(sessionID); view != nil {
		return view
	}
	port.service.ViewMu.RLock()
	loaded := port.service.sessionLoaded(sessionID)
	var systemPrompt string
	if loaded && port.service.components.prompts != nil {
		systemPrompt = port.service.components.prompts.SystemPromptForActiveTaskLockedFor(sessionID)
	}
	port.service.ViewMu.RUnlock()
	if !loaded || port.service.Deps.Runtime == nil {
		return nil
	}
	return conversationcontext.ComputeContextUsageView(conversationcontext.UsageFallbackInput{
		SessionID: sessionID, SystemPrompt: systemPrompt,
		Tools: port.service.Deps.Runtime.VisibleTools(context.Background()), History: port.service.engineHistoryFor(sessionID),
		Runtime: port.service.Deps.Runtime, Tasks: port.service.components.tasks, BoardReader: port.service.components.workTableRuntime,
	})
}

// CompactionLatencyStats 把被动压缩（自动路径）的兑换时延聚合读面折成
// viewstate 的窄端口（owner 是 kernel/context，见 compaction_state.go；
// 进程级样本环，跨会话聚合——本类型只做延迟转发，不缓存、不加工）。
func (port contextUsageViewPort) CompactionLatencyStats() dto.CompactionLatencyStats {
	if port.service == nil || port.service.components.context == nil {
		return dto.CompactionLatencyStats{}
	}
	return port.service.components.context.CompactionLatencyStats()
}
