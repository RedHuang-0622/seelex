package assemble

import (
	"github.com/RedHuang-0622/seelex/backend/multiagent/teamwork"
	"github.com/RedHuang-0622/seelex/contract/dto"
)

// ProfileResolver is the narrow consumer port satisfied structurally by
// *agentprofile.Registry without adding a backend/engine/assemble -> agentprofile edge.
type ProfileResolver interface {
	ResolveForDispatch(id string) (dto.AgentProfile, error)
}

// registerUnifiedGoalSubagentTools registers the M3 canonical goal_* orchestration
// tools on Runtime. 旧 subagent_* 执行面已在 B10a 随 fork 编排删除；team_* 别名
// 早前已退役。
func (r *Runtime) registerUnifiedGoalSubagentTools() {
	r.RegisterTool(teamwork.GoalPlanToolName, teamwork.TeamPlanDescription(), teamwork.TeamPlanSchema(), r.teamPlanHandler)
	r.RegisterTool(teamwork.GoalWorkToolName, teamwork.TeamWorkDescription(), teamwork.TeamWorkSchema(), r.teamWorkHandler)
	r.RegisterTool(teamwork.GoalItemToolName, teamwork.TeamItemDescription(), teamwork.TeamItemSchema(), r.teamItemHandler)
	// goal_milestone 已迁到 backend/tool/registry（按里程碑端口的角色开关注册）：
	// 工具名只能有一个注册点，teamwork 的旧计划前置语义不再暴露。
	r.RegisterTool(teamwork.GoalJoinToolName, teamwork.TeamJoinDescription(), teamwork.TeamJoinSchema(), r.teamJoinHandler)
	r.RegisterTool(teamwork.GoalCloseToolName, teamwork.TeamCloseDescription(), teamwork.TeamCloseSchema(), r.teamCloseHandler)
}

// SetAgentProfileRegistry injects the Agent Profile resolver used at dispatch time.
func (r *Runtime) SetAgentProfileRegistry(reg ProfileResolver) {
	if r == nil {
		return
	}
	r.agentProfilesMu.Lock()
	r.agentProfiles = reg
	r.agentProfilesMu.Unlock()
}

func (r *Runtime) currentAgentProfiles() ProfileResolver {
	if r == nil {
		return nil
	}
	r.agentProfilesMu.RLock()
	reg := r.agentProfiles
	r.agentProfilesMu.RUnlock()
	return reg
}

// SetMainAgentOverlay stores the standing prompt overlay loaded from agents/main-agent/agent.md.
func (r *Runtime) SetMainAgentOverlay(overlay string) {
	if r == nil {
		return
	}
	r.agentProfilesMu.Lock()
	r.mainAgentOverlay = overlay
	r.agentProfilesMu.Unlock()
}

// MainAgentOverlay returns the standing main-agent profile overlay.
func (r *Runtime) MainAgentOverlay() string {
	if r == nil {
		return ""
	}
	r.agentProfilesMu.RLock()
	out := r.mainAgentOverlay
	r.agentProfilesMu.RUnlock()
	return out
}
