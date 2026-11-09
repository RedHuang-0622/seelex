package assembly

import (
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
	return port.service.components.context.ContextUsageViewFor(sessionID)
}
