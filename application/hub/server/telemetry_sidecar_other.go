//go:build !windows

package server

import "os/exec"

func configureTelemetryCmd(cmd *exec.Cmd) {
	_ = cmd
}

func killTelemetryProcessTree(cmd *exec.Cmd) error {
	if cmd == nil || cmd.Process == nil {
		return nil
	}
	return cmd.Process.Kill()
}
