package startup

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// ResolveSessiondBinary resolves sessiond from explicit path, environment, or
// the directory containing the current executable.
func ResolveSessiondBinary(explicit string) (string, error) {
	binary := strings.TrimSpace(explicit)
	if binary == "" {
		binary = strings.TrimSpace(os.Getenv("SEELEX_SESSIOND_BIN"))
	}
	if binary == "" {
		if self, err := os.Executable(); err == nil {
			candidate := filepath.Join(filepath.Dir(self), "seelex-sessiond"+ExeSuffix())
			if _, statErr := os.Stat(candidate); statErr == nil {
				binary = candidate
			}
		}
	}
	if binary == "" {
		return "", errors.New("找不到 seelex-sessiond（设 SEELEX_SESSIOND_BIN 或放到 hub 同目录）")
	}
	if _, err := os.Stat(binary); err != nil {
		return "", fmt.Errorf("seelex-sessiond 不可用（%s）: %w", binary, err)
	}
	return binary, nil
}
