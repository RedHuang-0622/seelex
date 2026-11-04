package hub_test

import (
	"testing"
	"time"

	"github.com/RedHuang-0622/seelex/contract/hub"
)

func TestLeaseTimingContract(t *testing.T) {
	if hub.LeaseTTL != 30*time.Second {
		t.Fatalf("LeaseTTL = %s, want 30s", hub.LeaseTTL)
	}
	if hub.HeartbeatInterval != hub.LeaseTTL/3 {
		t.Fatalf("HeartbeatInterval = %s, want LeaseTTL/3 = %s",
			hub.HeartbeatInterval, hub.LeaseTTL/3)
	}
}
