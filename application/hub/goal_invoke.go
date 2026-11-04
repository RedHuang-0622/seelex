package hub

import contracthub "github.com/RedHuang-0622/seelex/contract/hub"

// Sessiond invocation names for the two goal pull-channel writes.
const (
	UnitMethodGoalPause    = "goal.pause"
	UnitMethodGoalContinue = "goal.continue"
)

// GoalControlParams and result are shared verbatim by the board route and host
// execution side.
type GoalControlParams = contracthub.GoalControlParams
type GoalControlResult = contracthub.GoalControlResult
