package assemble

import (
	"context"
	"strings"

	"github.com/RedHuang-0622/seelex/contract/dto"
	contractport "github.com/RedHuang-0622/seelex/contract/port"
	"github.com/RedHuang-0622/seelex/kernel/board"
)

var _ board.MilestoneSource = (*Runtime)(nil)

// SessionMilestonesFor 实现 board.MilestoneSource：从下级会话里程碑端口读取拓扑表里的里程碑。
func (r *Runtime) SessionMilestonesFor(sessionID string) ([]dto.SessionMilestone, bool) {
	if r == nil || r.childMilestones == nil || strings.TrimSpace(sessionID) == "" {
		return nil, false
	}
	list, err := r.childMilestones.List(context.Background())
	if err != nil || len(list) == 0 {
		return nil, false
	}
	out := make([]dto.SessionMilestone, len(list))
	for i, m := range list {
		out[i] = dto.SessionMilestone{
			ID:        m.ID,
			Title:     m.Title,
			DependsOn: append([]string(nil), m.DependsOn...),
			Status:    m.Status,
		}
	}
	return out, true
}

type topologyPorts struct {
	topologyRouter   contractport.TopologyRouter
	topologyLogs     contractport.TopologyLogReader
	topologySelfNode func(context.Context) dto.TopologyNode
}

// SetTopologyPorts 注入泛化通信拓扑与按行日志拉取窄端口（须在 RegisterBuiltins 之前调用）。
func (r *Runtime) SetTopologyPorts(router contractport.TopologyRouter, logs contractport.TopologyLogReader, selfNode func(context.Context) dto.TopologyNode) {
	if r == nil {
		return
	}
	r.topologyRouter = router
	r.topologyLogs = logs
	r.topologySelfNode = selfNode
}
