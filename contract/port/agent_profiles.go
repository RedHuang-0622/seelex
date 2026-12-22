package port

import "github.com/RedHuang-0622/seelex/contract/dto"

// AgentProfileCatalog 是子代理 Role（Agent Profile）目录的零依赖窄端口：
// 唯一事实源实现留在 backend/engine/agentprofile.Registry（出厂 agents/ + <dataRoot>/agents/），
// 供 GUI Bridge 列表/保存/删除与快照投影直接消费，杜绝前端硬编码目录与 localStorage 假保存。
type AgentProfileCatalog interface {
	List() []dto.AgentProfile
	Save(profile dto.AgentProfile) (dto.AgentProfile, error)
	Delete(id string) error
}
