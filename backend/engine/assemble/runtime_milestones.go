package assemble

import (
	"context"
	"strings"

	"github.com/RedHuang-0622/seelex/contract/dto"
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
