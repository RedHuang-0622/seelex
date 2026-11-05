package sessiondapp

import (
	"testing"
	"time"

	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
)

func TestHostResolveReachesApprovalBroker(t *testing.T) {
	upid := contracthub.UPID{
		SessionID: "session-resolve",
		Epoch:     1,
		PID:       42,
		StartedAt: time.Date(2026, 11, 5, 0, 0, 0, 0, time.UTC),
	}
	var gotDecision, gotOption string
	host := &SessiondHost{
		upid: upid,
		opts: HostOptions{
			SessionID: upid.SessionID,
			ResolveApproval: func(decisionID, optionID string) error {
				gotDecision, gotOption = decisionID, optionID
				return nil
			},
		},
	}
	frame, err := contracthub.NewRequestFrame("resolve-1", contracthub.MethodHostResolve, contracthub.HostResolveParams{
		UPID: upid, DecisionID: "decision-1", OptionID: "allow", ClientMsgID: "click-1",
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := host.handleInbound(frame); err != nil {
		t.Fatalf("handleInbound: %v", err)
	}
	if gotDecision != "decision-1" || gotOption != "allow" {
		t.Fatalf("approval resolve = (%q, %q)", gotDecision, gotOption)
	}
}
