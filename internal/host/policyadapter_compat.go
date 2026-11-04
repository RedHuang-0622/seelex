package host

import (
	applicationadmin "github.com/RedHuang-0622/seelex/application/admin"
	applicationpolicy "github.com/RedHuang-0622/seelex/application/policy"
	applicationsession "github.com/RedHuang-0622/seelex/application/session"
	"github.com/RedHuang-0622/seelex/contract"
	"github.com/RedHuang-0622/seelex/internal/host/policyadapter"
)

func NewAccountWindowPolicy() applicationadmin.AccountWindowPolicy {
	return policyadapter.NewAccountWindowPolicy()
}

func NewResidencyPort() applicationsession.ResidencyPort {
	return policyadapter.NewResidencyPort()
}

func NewRoleSessionsFactory() func(contract.SessionPort) contract.RoleSessionsPort {
	return policyadapter.NewRoleSessionsFactory()
}

func NewSkillActivationPort() applicationpolicy.SkillActivationPort {
	return policyadapter.NewSkillActivationPort()
}
