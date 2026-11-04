package sessionunit

import (
	"encoding/json"
	"fmt"
	"time"

	apphub "github.com/RedHuang-0622/seelex/application/hub"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
)

// RecoveryPlan contains the interrupted-turn facts that must be appended after
// a writer takeover.
type RecoveryPlan = apphub.RecoveryPlan

// PlanTakeoverRecovery selects unfinished turns owned by an older epoch and
// builds the canonical interrupted events. It performs no IO.
func PlanTakeoverRecovery(
	events []contracthub.JournalEvent,
	previous contracthub.Lease,
	granted contracthub.Lease,
	now time.Time,
) (RecoveryPlan, error) {
	open := contracthub.OpenTurns(events)
	orphans := make([]contracthub.OpenTurn, 0, len(open))
	for _, turn := range open {
		if turn.Epoch == 0 || turn.Epoch < granted.Epoch {
			orphans = append(orphans, turn)
		}
	}
	plan := RecoveryPlan{
		Events:      make([]contracthub.HostEvent, 0, len(orphans)),
		Interrupted: make([]string, 0, len(orphans)),
	}
	for _, turn := range orphans {
		payload, err := json.Marshal(contracthub.TurnInterruptedPayload{
			TurnID:           turn.TurnID,
			Epoch:            turn.Epoch,
			Reason:           contracthub.TurnInterruptedReasonHostCrashed,
			PreviousEpoch:    previous.Epoch,
			RecoveredByEpoch: granted.Epoch,
			RecoveredAt:      now.UTC(),
		})
		if err != nil {
			return RecoveryPlan{}, fmt.Errorf("encode interrupted payload: %w", err)
		}
		plan.Events = append(plan.Events, contracthub.HostEvent{
			Kind:    contracthub.HostEventTurnInterrupted,
			At:      now.UTC(),
			Payload: payload,
		})
		plan.Interrupted = append(plan.Interrupted, turn.TurnID)
	}
	return plan, nil
}

// PlanTakeoverRecovery exposes the pure plan through the residency port.
func (r *Residency) PlanTakeoverRecovery(
	events []contracthub.JournalEvent,
	previous contracthub.Lease,
	granted contracthub.Lease,
	now time.Time,
) (apphub.RecoveryPlan, error) {
	return PlanTakeoverRecovery(events, previous, granted, now)
}
