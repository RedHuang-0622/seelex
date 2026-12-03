package main

import (
	"bytes"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"time"
)

// omeditRunning reports whether an OMEdit process exists. We need it to tell
// "not started" (we may launch it) from "started without the MCP section"
// (only a restart can fix it).
func omeditRunning() bool {
	var cmd *exec.Cmd
	if runtime.GOOS == "windows" {
		cmd = exec.Command("tasklist", "/FI", "IMAGENAME eq OMEdit.exe", "/NH")
	} else {
		cmd = exec.Command("pgrep", "-f", "OMEdit")
	}
	out, err := cmd.Output()
	if err != nil {
		return false
	}
	if runtime.GOOS == "windows" {
		return bytes.Contains(bytes.ToLower(out), []byte("omedit.exe"))
	}
	return len(bytes.TrimSpace(out)) > 0
}

// launchOMEdit starts the GUI detached so it outlives this bridge process.
func launchOMEdit(cfg Config) error {
	args := []string{}
	if strings.TrimSpace(cfg.LaunchModel) != "" {
		args = append(args, cfg.LaunchModel)
	}
	cmd := exec.Command(cfg.OMeditExe, args...)
	if cfg.InstallPath != "" {
		cmd.Dir = cfg.InstallPath
	}
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("launch %s: %w", cfg.OMeditExe, err)
	}
	_ = cmd.Process.Release()
	return nil
}

// waitReady polls the MCP endpoint until it answers or the deadline passes.
func waitReady(port int, timeout time.Duration) error {
	url := mcpURL(port)
	deadline := time.Now().Add(timeout)
	payload := []byte(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-11-25","capabilities":{},"clientInfo":{"name":"seelex-mbd-bridge","version":"1"}}}`)
	client := &http.Client{Timeout: 2 * time.Second}
	var lastErr error
	for time.Now().Before(deadline) {
		resp, err := client.Post(url, "application/json", bytes.NewReader(payload))
		if err == nil {
			_, _ = io.Copy(io.Discard, resp.Body)
			resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				return nil
			}
			lastErr = fmt.Errorf("HTTP %d from %s", resp.StatusCode, url)
		} else {
			lastErr = err
		}
		time.Sleep(250 * time.Millisecond)
	}
	if lastErr == nil {
		lastErr = fmt.Errorf("timeout")
	}
	return fmt.Errorf("OMEdit MCP not ready at %s within %s: %v", url, timeout, lastErr)
}

// ensureReady makes the MCP endpoint usable: fix the ini, start the GUI when
// needed, then wait. Failing here must be loud, never a silent no-op.
//
// Readiness is decided by the port, not by process presence: Windows keeps
// dead "OMEdit.exe" entries alive in tasklist, so a name match would refuse to
// launch when launching is exactly what is needed.
func ensureReady(cfg Config, timeout time.Duration) error {
	iniPath, changed, err := ensureMCPSectionFile(cfg.MCPPort)
	if err != nil {
		return fmt.Errorf("enable OMEdit MCP in %s: %w", iniPath, err)
	}
	if changed {
		fmt.Fprintf(os.Stderr, "[mbd-bridge] enabled modelContextProtocol in %s\n", iniPath)
	}

	// An instance that is already healthy is the common case; do not disturb it.
	if err := waitReady(cfg.MCPPort, 3*time.Second); err == nil {
		return nil
	}

	if omeditRunning() {
		fmt.Fprintf(os.Stderr,
			"[mbd-bridge] a running OMEdit answers nothing on %s; starting a second "+
				"instance that reads the updated omedit.ini (close the old window)\n",
			mcpURL(cfg.MCPPort))
	} else {
		fmt.Fprintf(os.Stderr, "[mbd-bridge] launching OMEdit\n")
	}
	if err := launchOMEdit(cfg); err != nil {
		return err
	}
	if err := waitReady(cfg.MCPPort, timeout); err != nil {
		return fmt.Errorf("%w\nhint: check that [%s] in %s has enabled=true and port=%d",
			err, iniSection, iniPath, cfg.MCPPort)
	}
	return nil
}
