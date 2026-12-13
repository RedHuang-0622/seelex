package subagentunit

import contracthub "github.com/RedHuang-0622/seelex/contract/hub"

// Projection is the concrete application/hub.SubagentProjection.
type Projection struct{}

func (Projection) List(rows []contracthub.SubsessionSummary) []contracthub.SubsessionSummary {
	return ListProjection(rows)
}
