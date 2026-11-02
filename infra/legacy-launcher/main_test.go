package main

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// 这些用例钉的是"转发壳"的三条性质：目标解析、退出码/输出原样转发、
// 找不到新产物时**大声失败**（旧路径静默退出是最坏的失败形态）。

func TestFindRepoRootFromLegacyPaths(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "dist", "bin"), 0o755); err != nil {
		t.Fatalf("准备 dist/bin: %v", err)
	}
	for _, dir := range []string{filepath.Join("dist", "dev"), filepath.Join("dist", "seelex-gui-dev")} {
		legacyDir := filepath.Join(root, dir)
		if err := os.MkdirAll(legacyDir, 0o755); err != nil {
			t.Fatalf("准备 %s: %v", dir, err)
		}
		got, err := findRepoRoot(legacyDir)
		if err != nil {
			t.Fatalf("%s 找不到 dist/bin: %v", dir, err)
		}
		if got != root {
			t.Errorf("%s 的仓库根应为 %s，实际 %s", dir, root, got)
		}
	}

	// 仓库外：必须报错而不是猜一个路径。
	if _, err := findRepoRoot(t.TempDir()); err == nil {
		t.Error("没有 dist/bin 的目录应报错")
	}
}

func TestResolveTargetAndInference(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	binDir := filepath.Join(root, "dist", "bin")
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		t.Fatalf("准备 dist/bin: %v", err)
	}
	for _, name := range []string{"seelex_tui", "seelex_gui"} {
		if err := os.WriteFile(filepath.Join(binDir, name+exeSuffix()), []byte("x"), 0o755); err != nil {
			t.Fatalf("准备 %s: %v", name, err)
		}
	}

	cases := []struct {
		rel  string
		name string // ldflags 注入的 targetName
		want string
	}{
		{filepath.Join("dist", "dev", "seelex.exe"), "seelex_tui", filepath.Join(binDir, "seelex_tui"+exeSuffix())},
		{filepath.Join("dist", "seelex-gui-dev", "seelex-gui.exe"), "seelex_gui", filepath.Join(binDir, "seelex_gui"+exeSuffix())},
		// ldflags 缺席 = 按路径推断（手工复制的启动器也不至于失效）。
		{filepath.Join("dist", "dev", "seelex.exe"), "", filepath.Join(binDir, "seelex_tui"+exeSuffix())},
		{filepath.Join("dist", "seelex-gui-dev", "seelex-gui.exe"), "", filepath.Join(binDir, "seelex_gui"+exeSuffix())},
	}
	for _, c := range cases {
		got, err := resolveTarget(filepath.Join(root, c.rel), c.name)
		if err != nil {
			t.Errorf("resolveTarget(%s, %q) 报错: %v", c.rel, c.name, err)
			continue
		}
		if got != c.want {
			t.Errorf("resolveTarget(%s, %q) = %s，期望 %s", c.rel, c.name, got, c.want)
		}
	}

	// 目标缺失：错误里必须点名缺的那条路径。
	if _, err := resolveTarget(filepath.Join(root, "dist", "dev", "seelex.exe"), "seelex-hub"); err == nil ||
		!strings.Contains(err.Error(), "seelex-hub") {
		t.Errorf("目标缺失时应点名 seelex-hub，实际 err=%v", err)
	}
}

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
		t.Fatalf("取自身路径: %v", err)
	}
	t.Setenv("SEELEX_LEGACY_LAUNCHER_HELPER", "1")

	var stdout, stderr bytes.Buffer
	code := forward(self, []string{"-test.run=TestForwardPassesExitCodeStreamsAndArgs", "probe-arg"}, nil, &stdout, &stderr)

	if code != 7 {
		t.Fatalf("退出码应原样转发（7），实际 %d；stderr=%s", code, stderr.String())
	}
	if !strings.Contains(stdout.String(), "probe-arg") {
		t.Errorf("参数应原样转发，stdout=%q", stdout.String())
	}
	if !strings.Contains(stderr.String(), "helper-stderr") {
		t.Errorf("stderr 应原样转发，实际 %q", stderr.String())
	}
}

// TestForwardMissingTargetIsLoud 目标不存在时必须非 0 且点名原因（不能静默退出）。
func TestForwardMissingTargetIsLoud(t *testing.T) {
	t.Parallel()

	var stdout, stderr bytes.Buffer
	code := forward(filepath.Join(t.TempDir(), "no-such-artifact"+exeSuffix()), nil, nil, &stdout, &stderr)
	if code == 0 || code == 7 {
		t.Fatalf("目标不存在时应返回失败码，实际 %d", code)
	}
	if stderr.Len() == 0 {
		t.Error("目标不存在时应把原因写到 stderr")
	}
}

// TestParseLauncherFlags 锁住启动器自己的开关语义：--gui/--tui 显式选目标，
// --help 只打印不启动，其余参数一律原样透传（壳不许吞掉目标程序的 flag）。
func TestParseLauncherFlags(t *testing.T) {
	cases := []struct {
		name       string
		args       []string
		wantChoice string
		wantRest   []string
		wantHelp   bool
	}{
		{"无开关时原样透传", []string{"--model", "x"}, "", []string{"--model", "x"}, false},
		{"--gui 选 GUI", []string{"--gui"}, choiceGUI, nil, false},
		{"--tui 大小写不敏感且保留其余参数", []string{"--TUI", "--verbose"}, choiceTUI, []string{"--verbose"}, false},
		{"同时给两个时后者胜", []string{"--gui", "--tui"}, choiceTUI, nil, false},
		{"--help 吞掉一切且不启动", []string{"--help", "--gui"}, "", nil, true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			gotChoice, gotRest, gotHelp := parseLauncherFlags(tc.args)
			if gotChoice != tc.wantChoice {
				t.Fatalf("choice = %q, 期望 %q", gotChoice, tc.wantChoice)
			}
			if gotHelp != tc.wantHelp {
				t.Fatalf("help = %v, 期望 %v", gotHelp, tc.wantHelp)
			}
			if len(gotRest) != len(tc.wantRest) {
				t.Fatalf("rest = %v, 期望 %v", gotRest, tc.wantRest)
			}
			for i := range gotRest {
				if gotRest[i] != tc.wantRest[i] {
					t.Fatalf("rest[%d] = %q, 期望 %q", i, gotRest[i], tc.wantRest[i])
				}
			}
		})
	}
}
