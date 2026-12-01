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
	return resolveSiblingBinary(explicit, "SEELEX_SESSIOND_BIN", "seelex-sessiond")
}

// ResolveDotSessiondBinary resolves seelex-dot-sessiond from explicit path,
// SEELEX_DOT_SESSIOND_BIN, or the directory containing the current executable.
func ResolveDotSessiondBinary(explicit string) (string, error) {
	return resolveSiblingBinary(explicit, "SEELEX_DOT_SESSIOND_BIN", "seelex-dot-sessiond")
}

// resolveSiblingBinary is the single binary-discovery implementation shared by
// seelex-sessiond and seelex-dot-sessiond.
func resolveSiblingBinary(explicit, envKey, binName string) (string, error) {
	binary := strings.TrimSpace(explicit)
	if binary == "" && envKey != "" {
		binary = strings.TrimSpace(os.Getenv(envKey))
	}
	if binary == "" {
		if self, err := os.Executable(); err == nil {
			candidate := filepath.Join(filepath.Dir(self), binName+ExeSuffix())
			if _, statErr := os.Stat(candidate); statErr == nil {
				binary = candidate
			}
		}
	}
	if binary == "" {
		return "", errors.New("找不到 " + binName + "（设 " + envKey + " 或放到 hub 同目录）")
	}
	if _, err := os.Stat(binary); err != nil {
		return "", fmt.Errorf("%s 不可用（%s）: %w", binName, binary, err)
	}
	return binary, nil
}
