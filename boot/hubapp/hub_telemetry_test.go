package hubapp

import (
	"os"
	"path/filepath"
	"testing"
)

func TestResolveTelemetryBuiltinScript(t *testing.T) {
	found := resolveTelemetryBuiltinScript()
	if found == "" {
		t.Fatal("expected resolveTelemetryBuiltinScript to locate scripts/telemetry-sidecar.py")
	}
	if filepath.Base(found) != "telemetry-sidecar.py" {
		t.Fatalf("unexpected script basename: %s", found)
	}
	if _, err := os.Stat(found); err != nil {
		t.Fatalf("resolved script does not exist (%s): %v", found, err)
	}
}
