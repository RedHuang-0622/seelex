package hubwire

import (
	"crypto/sha256"
	"encoding/hex"
	"path/filepath"
	"runtime"
	"strings"
)

// InstallID derives the stable hub installation identity from stateDir.
//
// Absolute expansion must happen before case normalization: otherwise a relative
// state-dir keeps the process working directory's original case and derives a
// different identity from an absolute connection path on Windows.
func InstallID(stateDir string) string {
	normalized := filepath.Clean(stateDir)
	if absolute, err := filepath.Abs(normalized); err == nil {
		normalized = absolute
	}
	if runtime.GOOS == "windows" {
		normalized = strings.ToLower(normalized)
	}
	sum := sha256.Sum256([]byte(normalized))
	return "seelex-" + hex.EncodeToString(sum[:8])
}
