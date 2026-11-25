package hub_test

import (
	"testing"

	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
)

func TestDerivedSessionIDVocabulary(t *testing.T) {
	cases := map[string]bool{
		"seelex-1793372056559500700-4":                         false,
		"sched_1793319600054631700_1":                          false,
		"fork_1793207483436806600_1":                           false,
		"seelex-1793291959308292600-9-team-exec-wi-wi-backend": true,
		"sched_1793319600054631700_1-exec-wi-wi-a":             true,
		"s-cbd3d3b074108b2e":                                   false,
		"s-cbd3d3b074108b2e-team-role":                         true,
		"sess-unbound-task-team-exec-wi-wi-a":                  false,
		"":                                                     false,
	}
	for sessionID, want := range cases {
		if got := contracthub.IsDerivedSessionID(sessionID); got != want {
			t.Fatalf("IsDerivedSessionID(%q) = %v, want %v", sessionID, got, want)
		}
	}
}
