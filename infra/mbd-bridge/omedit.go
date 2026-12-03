package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// iniSection is the block OMEdit reads to start its MCP server.
const iniSection = "modelContextProtocol"

// omeditIniCandidates lists config locations in priority order. OMEdit writes
// the first one it finds; on Windows it is %APPDATA%\openmodelica\omedit.ini.
func omeditIniCandidates() []string {
	var out []string
	if dir, err := os.UserConfigDir(); err == nil {
		out = append(out, filepath.Join(dir, "openmodelica", "omedit.ini"))
	}
	if home, err := os.UserHomeDir(); err == nil {
		out = append(out, filepath.Join(home, ".config", "openmodelica", "omedit.ini"))
	}
	return dedupe(out)
}

// ensureMCPSection makes `[modelContextProtocol]` present and correct.
// It returns whether anything changed. Everything outside the section is
// preserved byte for byte: this file is shared with the GUI's own settings.
func ensureMCPSection(content string, port int) (string, bool) {
	want := map[string]string{
		"enabled":          "true",
		"enableAdminTools": "true",
		"hostAddress":      "localhost",
		"port":             fmt.Sprintf("%d", port),
	}
	lines := strings.Split(content, "\n")

	start := -1
	for i, line := range lines {
		if strings.EqualFold(strings.TrimSpace(line), "["+iniSection+"]") {
			start = i
			break
		}
	}

	if start < 0 {
		var b strings.Builder
		b.WriteString(content)
		if content != "" && !strings.HasSuffix(content, "\n") {
			b.WriteString("\n")
		}
		b.WriteString("\n[" + iniSection + "]\n")
		b.WriteString("enableAdminTools=true\nenabled=true\nhostAddress=localhost\n")
		fmt.Fprintf(&b, "port=%d\n", port)
		return b.String(), true
	}

	end := len(lines)
	for i := start + 1; i < len(lines); i++ {
		if strings.HasPrefix(strings.TrimSpace(lines[i]), "[") {
			end = i
			break
		}
	}

	changed := false
	seen := map[string]bool{}
	for i := start + 1; i < end; i++ {
		line := lines[i]
		key, _, ok := strings.Cut(strings.TrimSpace(line), "=")
		if !ok {
			continue
		}
		key = strings.TrimSpace(key)
		wantValue, wanted := want[key]
		if !wanted {
			continue
		}
		seen[key] = true
		current := strings.TrimSpace(strings.SplitN(strings.TrimSpace(line), "=", 2)[1])
		if current != wantValue {
			lines[i] = key + "=" + wantValue
			changed = true
		}
	}

	var missing []string
	for key, value := range want {
		if !seen[key] {
			missing = append(missing, key+"="+value)
			changed = true
		}
	}
	if len(missing) > 0 {
		sortStrings(missing)
		updated := make([]string, 0, len(lines)+len(missing))
		updated = append(updated, lines[:end]...)
		updated = append(updated, missing...)
		updated = append(updated, lines[end:]...)
		lines = updated
	}
	return strings.Join(lines, "\n"), changed
}

func sortStrings(values []string) {
	for i := 1; i < len(values); i++ {
		for j := i; j > 0 && values[j] < values[j-1]; j-- {
			values[j], values[j-1] = values[j-1], values[j]
		}
	}
}

// ensureMCPSectionFile applies ensureMCPSection to the first existing ini,
// falling back to the platform's primary location when none exists yet.
func ensureMCPSectionFile(port int) (path string, changed bool, err error) {
	return ensureMCPSectionFileIn(omeditIniCandidates(), port)
}

// ensureMCPSectionFileIn is the testable form: candidates are injected so the
// platform lookup (os.UserConfigDir) never decides where tests write.
func ensureMCPSectionFileIn(candidates []string, port int) (path string, changed bool, err error) {
	if len(candidates) == 0 {
		return "", false, fmt.Errorf("cannot determine OMEdit config directory")
	}
	path = candidates[0]
	for _, candidate := range candidates {
		if _, statErr := os.Stat(candidate); statErr == nil {
			path = candidate
			break
		}
	}
	raw, readErr := os.ReadFile(path)
	if readErr != nil && !os.IsNotExist(readErr) {
		return "", false, readErr
	}
	updated, changed := ensureMCPSection(string(raw), port)
	if !changed {
		return path, false, nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return "", false, err
	}
	if err := os.WriteFile(path, []byte(updated), 0o644); err != nil {
		return "", false, err
	}
	return path, true, nil
}

func mcpURL(port int) string {
	return fmt.Sprintf("http://127.0.0.1:%d/mcp", port)
}
