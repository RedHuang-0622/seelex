//go:build windows

package winhide

import (
	"os/exec"
	"syscall"
	"testing"
)

func TestApplySetsHiddenConsoleFlags(t *testing.T) {
	cmd := exec.Command("unused.exe")

	Apply(cmd)

	if cmd.SysProcAttr == nil {
		t.Fatal("Apply 没有创建 SysProcAttr")
	}
	if !cmd.SysProcAttr.HideWindow {
		t.Error("HideWindow=false，子进程仍可能显示窗口")
	}
	if cmd.SysProcAttr.CreationFlags&CreateNoWindow == 0 {
		t.Errorf("CreationFlags=%#x，缺 CREATE_NO_WINDOW", cmd.SysProcAttr.CreationFlags)
	}
}

func TestApplyPreservesExistingCreationFlags(t *testing.T) {
	const existing = syscall.CREATE_NEW_PROCESS_GROUP
	cmd := exec.Command("unused.exe")
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: existing}

	Apply(cmd)

	if cmd.SysProcAttr.CreationFlags&existing == 0 {
		t.Errorf("CreationFlags=%#x 抹掉了调用方已有的 %#x", cmd.SysProcAttr.CreationFlags, existing)
	}
	if cmd.SysProcAttr.CreationFlags&CreateNoWindow == 0 {
		t.Errorf("CreationFlags=%#x 缺 CREATE_NO_WINDOW", cmd.SysProcAttr.CreationFlags)
	}
}

func TestApplyNilIsNoop(t *testing.T) {
	Apply(nil)
}
