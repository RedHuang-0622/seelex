package startup

import "path/filepath"

// ExeSuffix returns the executable suffix for the current platform.
func ExeSuffix() string {
	if filepath.Separator == '\\' {
		return ".exe"
	}
	return ""
}
