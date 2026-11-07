package hubapp

import (
	"fmt"
	"os"

	storeroot "github.com/RedHuang-0622/seelex/store/root"
)

// killFrontendProcess terminates one frontend PID after the hub has revoked its
// connection. Missing processes are already closed (idempotent).
func killFrontendProcess(pid int) error {
	if pid <= 0 {
		return fmt.Errorf("hub: invalid frontend pid %d", pid)
	}
	if pid == os.Getpid() {
		return fmt.Errorf("hub: refusing to kill its own pid %d", pid)
	}
	if !storeroot.ProcessAlive(pid) {
		return nil
	}
	process, err := os.FindProcess(pid)
	if err != nil {
		return fmt.Errorf("hub: find frontend pid %d: %w", pid, err)
	}
	if err := process.Kill(); err != nil {
		return fmt.Errorf("hub: kill frontend pid %d: %w", pid, err)
	}
	return nil
}
