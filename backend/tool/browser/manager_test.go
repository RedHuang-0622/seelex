package browser

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestBuildLaunchArgsAvoidsAutomationFlagAndUsesIsolatedProfile(t *testing.T) {
	profile := filepath.Join(t.TempDir(), "browser-profile", "default")
	args := BuildLaunchArgs(profile, false)
	joined := strings.Join(args, " ")

	if strings.Contains(joined, "--enable-automation") {
		t.Fatalf("launch args must not contain --enable-automation: %v", args)
	}
	if !strings.Contains(joined, "--disable-blink-features=AutomationControlled") {
		t.Fatalf("expected AutomationControlled disabled in launch args: %v", args)
	}
	if !strings.Contains(joined, "--user-data-dir="+profile) {
		t.Fatalf("expected isolated --user-data-dir=%s in launch args: %v", profile, args)
	}
}
