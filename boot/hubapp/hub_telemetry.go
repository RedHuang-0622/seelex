package hubapp

import (
	"os"
	"path/filepath"
	"strings"
)

// resolveTelemetryBuiltinScript locates scripts/telemetry-sidecar.py for Hub's
// out-of-process telemetry sidecar. Resolution order:
//  1. SEELEX_TELEMETRY_SCRIPT environment override
//  2. Next to the running executable (<exeDir>/scripts/telemetry-sidecar.py or <exeDir>/telemetry-sidecar.py)
//  3. Walking up from executable dir and current working directory (handles dist/ and dev checkouts)
func resolveTelemetryBuiltinScript() string {
	if env := strings.TrimSpace(os.Getenv("SEELEX_TELEMETRY_SCRIPT")); env != "" {
		if info, err := os.Stat(env); err == nil && !info.IsDir() {
			return env
		}
	}
	var roots []string
	if exe, err := os.Executable(); err == nil && exe != "" {
		roots = append(roots, filepath.Dir(exe))
	}
	if cwd, err := os.Getwd(); err == nil && cwd != "" {
		roots = append(roots, cwd)
	}
	for _, root := range roots {
		if found := searchTelemetryScriptUpward(root, 6); found != "" {
			return found
		}
	}
	return ""
}

func searchTelemetryScriptUpward(startDir string, maxLevels int) string {
	dir := filepath.Clean(startDir)
	for i := 0; i <= maxLevels; i++ {
		for _, rel := range []string{
			filepath.Join("scripts", "telemetry-sidecar.py"),
			"telemetry-sidecar.py",
		} {
			candidate := filepath.Join(dir, rel)
			if info, err := os.Stat(candidate); err == nil && !info.IsDir() {
				return candidate
			}
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			break
		}
		dir = parent
	}
	return ""
}
