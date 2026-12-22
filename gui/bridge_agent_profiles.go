package gui

import (
	"errors"
	"strings"

	"github.com/RedHuang-0622/seelex/contract/dto"
)

// bridge_agent_profiles.go —— 子代理 Role（Agent Profile）单一事实源的 Bridge / WebHost RPC 透出层。
// 自动经 collectBridgeRPCMethods 暴露为 /api/bridge/AgentProfileList、AgentProfileSave、AgentProfileDelete，
// 真实读写 backend/engine/agentprofile.Registry（出厂 agents/ + <dataRoot>/agents/<id>/agent.md），
// 彻底取代前端硬编码目录与 localStorage 假保存。

func (bridge *Bridge) loadAgentProfiles() []dto.AgentProfile {
	if bridge == nil || bridge.deps.AgentProfiles == nil {
		return nil
	}
	return bridge.deps.AgentProfiles.List()
}

// AgentProfileList 返回当前全部子代理 Role（出厂 + 用户自建，按 ID 升序）。
func (bridge *Bridge) AgentProfileList() ([]dto.AgentProfile, error) {
	if bridge == nil || bridge.deps.AgentProfiles == nil {
		return nil, errors.New("gui: agent profile catalog is not wired")
	}
	return bridge.deps.AgentProfiles.List(), nil
}

// AgentProfileSave 新增或更新用户子代理 Role，真实落盘到 <dataRoot>/agents/<id>/agent.md。
func (bridge *Bridge) AgentProfileSave(profile dto.AgentProfile) (dto.AgentProfile, error) {
	if bridge == nil || bridge.deps.AgentProfiles == nil {
		return dto.AgentProfile{}, errors.New("gui: agent profile catalog is not wired")
	}
	if strings.TrimSpace(profile.ID) == "" {
		return dto.AgentProfile{}, errors.New("gui: agent profile id is required")
	}
	return bridge.deps.AgentProfiles.Save(profile)
}

// AgentProfileDelete 删除指定用户自建 Role（出厂内置 Role 不可删除）。
func (bridge *Bridge) AgentProfileDelete(id string) error {
	if bridge == nil || bridge.deps.AgentProfiles == nil {
		return errors.New("gui: agent profile catalog is not wired")
	}
	trimmed := strings.TrimSpace(id)
	if trimmed == "" {
		return errors.New("gui: agent profile id is required")
	}
	return bridge.deps.AgentProfiles.Delete(trimmed)
}
