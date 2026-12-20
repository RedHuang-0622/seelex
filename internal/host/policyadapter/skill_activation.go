package policyadapter

import (
	"errors"
	"fmt"
	"strings"

	applicationpolicy "github.com/RedHuang-0622/seelex/application/policy"
	"github.com/RedHuang-0622/seelex/backend/engine/skill"
	"github.com/RedHuang-0622/seelex/contract"
	"github.com/RedHuang-0622/seelex/middle/protocol/model"
)

type skillActivationPort struct{}

var _ applicationpolicy.SkillActivationPort = skillActivationPort{}

// NewSkillActivationPort exposes the Engine skill activator through the
// application-owned policy port.
func NewSkillActivationPort() applicationpolicy.SkillActivationPort {
	return skillActivationPort{}
}

func (skillActivationPort) Activate(
	name string,
	skills contract.SkillPort,
	apply func(model.SkillInfo),
) (model.SkillInfo, error) {
	return skill.NewActivator(skill.ActivateDeps{Skills: skills, Apply: apply}).Activate(name)
}

// skillScopePort 是 SkillPort 的可选窄扩展（由 host.SkillPort 结构满足）：
// 按角色装配的插件集合查一个技能（与角色目录共用 skill.Registry.GetForAssembly，
// 懒正文由 GetForAssembly 补全）。不放进 contract.SkillPort 本体，避免所有只读
// 消费方被迫实现角色范围面。
type skillScopePort interface {
	GetSkillForPlugins(plugins []string, name string) (model.SkillInfo, bool)
}

// scopedSkillLookup 把角色范围读口适配成 Activator 的 SkillLookup；判据仍在
// skill.Activator，本适配只转发 scoped Get。
type scopedSkillLookup struct {
	skills  skillScopePort
	plugins []string
}

func (lookup scopedSkillLookup) Get(name string) (model.SkillInfo, bool) {
	return lookup.skills.GetSkillForPlugins(lookup.plugins, name)
}

func (port skillActivationPort) ActivateScoped(
	name string,
	skills contract.SkillPort,
	plugins []string,
	apply func(model.SkillInfo),
) (model.SkillInfo, error) {
	if len(plugins) == 0 {
		return port.Activate(name, skills, apply)
	}
	scoped, ok := skills.(skillScopePort)
	if !ok {
		return model.SkillInfo{}, errors.New("skill plugin scope is not assembled")
	}
	scope := fmt.Sprintf("role plugin assembly [%s]", strings.Join(plugins, ", "))
	return skill.NewActivator(skill.ActivateDeps{
		Skills: scopedSkillLookup{skills: scoped, plugins: plugins},
		Apply:  apply,
		Scope:  scope,
	}).Activate(name)
}
