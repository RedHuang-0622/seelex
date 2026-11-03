package main

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/RedHuang-0622/seelex/internal/launcher"
)

// 这些用例钉的是"转发壳"的**进程层**性质：退出码/输出原样转发、找不到新产物时
// 大声失败（旧路径静默退出是最坏的失败形态）。纯判定（目标解析、开关解析、推断、
// 用法）的可核对性在 `internal/launcher` 的用例里——那是它们现在住的地方。

// TestForwardPassesExitCodeStreamsAndArgs 用自身当"新产物"（重启自己但带
// 助手环境变量），验证 argv / stdout / stderr / 退出码四项原样传递。
func TestForwardPassesExitCodeStreamsAndArgs(t *testing.T) {
	if os.Getenv("SEELEX_LEGACY_LAUNCHER_HELPER") == "1" {
		fmt.Fprintln(os.Stdout, "helper-stdout:"+strings.Join(os.Args[1:], ","))
		fmt.Fprintln(os.Stderr, "helper-stderr")
		os.Exit(7)
	}

	self, err := os.Executable()
	if err != nil {
		t.Fatalf("定位测试二进制: %v", err)
	}
	t.Setenv("SEELEX_LEGACY_LAUNCHER_HELPER", "1")

	var stdout, stderr bytes.Buffer
	// 复跑同一个测试二进制：参数必须是它认得的（否则它会以 2 退出，测的就不是转发了）。
	code := forward(self, []string{"-test.run=TestForwardPassesExitCodeStreamsAndArgs", "probe-arg"}, nil, &stdout, &stderr)
	if code != 7 {
		t.Fatalf("退出码应原样转发为 7，实际 %d", code)
	}
	if !strings.Contains(stdout.String(), "probe-arg") {
		t.Errorf("stdout 应原样转发，实际 %q", stdout.String())
	}
	if !strings.Contains(stderr.String(), "helper-stderr") {
		t.Errorf("stderr 应原样转发，实际 %q", stderr.String())
	}
}

// TestForwardMissingTargetIsLoud 目标不存在时必须非 0 且点名原因（不能静默退出）。
func TestForwardMissingTargetIsLoud(t *testing.T) {
	t.Parallel()

	var stdout, stderr bytes.Buffer
	code := forward(filepath.Join(t.TempDir(), "no-such-artifact"+launcher.ExeSuffix()), nil, nil, &stdout, &stderr)
	if code == 0 || code == 7 {
		t.Fatalf("目标不存在时应返回失败码，实际 %d", code)
	}
	if stderr.Len() == 0 {
		t.Error("目标不存在时应把原因写到 stderr")
	}
}
