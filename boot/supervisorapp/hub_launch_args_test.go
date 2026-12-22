package supervisorapp

import (
	"slices"
	"testing"
)

func TestHubLaunchArgsForwardsPluginsDir(t *testing.T) {
	s, err := NewSupervisor(SupervisorOptions{
		StateDir:   t.TempDir(),
		StorePath:  "sessions-root",
		PipePath:   `\\.\pipe\test-hub`,
		PluginsDir: `C:\plugins\one,C:\plugins\two`,
	})
	if err != nil {
		t.Fatalf("NewSupervisor: %v", err)
	}
	args := s.hubLaunchArgs()
	want := `--plugins-dir=C:\plugins\one,C:\plugins\two`
	if !slices.Contains(args, want) {
		t.Fatalf("hubLaunchArgs() = %v, want %q", args, want)
	}
}
