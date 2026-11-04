package host

import (
	applicationgoal "github.com/RedHuang-0622/seelex/application/goal"
	"github.com/RedHuang-0622/seelex/contract"
	"github.com/RedHuang-0622/seelex/internal/host/executionadapter"
)

type AccountRegistrar = executionadapter.AccountRegistrar
type AccountAdmin = executionadapter.AccountAdmin

func NewGoalCoordinator(runtime contract.RuntimePort) *applicationgoal.Coordinator {
	return executionadapter.NewGoalCoordinator(runtime)
}
