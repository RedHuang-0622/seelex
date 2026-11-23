package assemble

import (
	"context"

	"github.com/RedHuang-0622/seelex/backend/multiagent/teamwork"
	"github.com/RedHuang-0622/seelex/backend/tool/fork"
	"github.com/RedHuang-0622/seelex/contract"
	"github.com/RedHuang-0622/seelex/contract/dto"
)

// ProfileResolver is the narrow consumer port satisfied structurally by
// *agentprofile.Registry without adding a backend/engine/assemble -> agentprofile edge.
type ProfileResolver interface {
	ResolveForDispatch(id string) (dto.AgentProfile, error)
}

// registerUnifiedGoalSubagentTools registers the M3 canonical goal_* and
// subagent_* orchestration tools on Runtime (sharing the single handler table
// with deprecated team_* aliases until M8 retirement).
func (r *Runtime) registerUnifiedGoalSubagentTools() {
	r.RegisterTool(teamwork.GoalPlanToolName, teamwork.TeamPlanDescription(), teamwork.TeamPlanSchema(), r.teamPlanHandler)
	r.RegisterTool(teamwork.GoalWorkToolName, teamwork.TeamWorkDescription(), teamwork.TeamWorkSchema(), r.teamWorkHandler)
	r.RegisterTool(teamwork.GoalItemToolName, teamwork.TeamItemDescription(), teamwork.TeamItemSchema(), r.teamItemHandler)
	r.RegisterTool(teamwork.GoalMilestoneToolName, teamwork.TeamMilestoneDescription(), teamwork.TeamMilestoneSchema(), r.teamMilestoneHandler)
	r.RegisterTool(teamwork.GoalJoinToolName, teamwork.TeamJoinDescription(), teamwork.TeamJoinSchema(), r.teamJoinHandler)
	r.RegisterTool(teamwork.GoalCloseToolName, teamwork.TeamCloseDescription(), teamwork.TeamCloseSchema(), r.teamCloseHandler)
	r.RegisterTool(teamwork.SubagentDispatchToolName, teamwork.TeamDispatchDescription(), teamwork.TeamDispatchSchema(), r.teamDispatchHandler)
	r.RegisterTool(teamwork.SubagentMessageToolName, teamwork.TeamMessageDescription(), teamwork.TeamMessageSchema(), r.teamMessageHandler)
	r.RegisterTool(teamwork.SubagentContextToolName, teamwork.TeamContextDescription(), teamwork.TeamContextSchema(), r.teamworkContextHandler)
	r.RegisterTool(teamwork.SubagentItemsToolName, teamwork.TeamItemsDescription(), teamwork.TeamItemsSchema(), r.teamItemsHandler)
	r.RegisterTool(teamwork.SubagentAcceptToolName, teamwork.TeamAcceptDescription(), teamwork.TeamAcceptSchema(), r.teamAcceptHandler)
	r.RegisterTool(teamwork.SubagentFailToolName, teamwork.TeamFailDescription(), teamwork.TeamFailSchema(), r.teamFailHandler)
	r.RegisterTool(teamwork.SubagentRecoverToolName, teamwork.TeamRecoverDescription(), teamwork.TeamRecoverSchema(), r.teamRecoverHandler)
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

// SetDispatchPort injects the unified contract.DispatchPort and wires forkTool.
func (r *Runtime) SetDispatchPort(port contract.DispatchPort) {
	if r == nil {
		return
	}
	r.agentProfilesMu.Lock()
	r.dispatchPort = port
	r.agentProfilesMu.Unlock()
	if r.forkTool != nil {
		r.forkTool.SetDispatchPort(port)
	}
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

// RegisterSubagentJob exposes the Runtime's subagent job ledger for host workstream adapters.
func (r *Runtime) RegisterSubagentJob(sessionID, id, goal string, cancel context.CancelFunc) (string, error) {
	return r.subagentJobs().Add(fork.SubagentJobSpec{ID: id, Goal: goal, SessionID: sessionID}, cancel)
}

// NoteSubagentJob appends output to a subagent job handle.
func (r *Runtime) NoteSubagentJob(handle, text string) {
	r.subagentJobs().Note(handle, text)
}

// CompleteSubagentJob transitions a subagent job handle to a terminal state.
func (r *Runtime) CompleteSubagentJob(handle string, state dto.AsyncState) {
	r.subagentJobs().Complete(handle, state)
}
