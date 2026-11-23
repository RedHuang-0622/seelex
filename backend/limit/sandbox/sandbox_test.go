package sandbox

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/RedHuang-0622/seelex/contract/dto"
)

// env 判据自 gate 下沉后的回归钉（原 backend/limit/gate/sandbox_test.go 的口径）。
func TestScrubEnvironment(t *testing.T) {
	environ := []string{
		"PATH=/usr/bin",
		"OPENAI_API_KEY=sk-should-not-leak",
		"AWS_SECRET_ACCESS_KEY=should-not-leak",
		"MY_TOKEN=should-not-leak",
		"DB_PASSWORD=should-not-leak",
		"LANG=en_US.UTF-8",
	}
	scrubbed := ScrubEnvironment(environ)
	joined := strings.Join(scrubbed, "\n")
	for _, leak := range []string{"should-not-leak"} {
		if strings.Contains(joined, leak) {
			t.Fatalf("凭据变量泄漏进清洗后的环境：%s", joined)
		}
	}
	if !strings.Contains(joined, "PATH=/usr/bin") || !strings.Contains(joined, "LANG=") {
		t.Fatalf("基础变量必须透传（沙盒不是空环境）：%s", joined)
	}
}

// TestEnvironmentForAllowlist 钉住白名单模式：显式收紧时只透传列出的变量。
func TestEnvironmentForAllowlist(t *testing.T) {
	environ := []string{"PATH=/usr/bin", "HOME=/home/u", "LANG=C"}
	kept := EnvironmentForAllowlist([]string{"PATH"}, environ)
	if len(kept) != 1 || !strings.HasPrefix(kept[0], "PATH=") {
		t.Fatalf("白名单模式应只保留 PATH，实际 %v", kept)
	}
	if all := EnvironmentForAllowlist(nil, environ); len(all) != 3 {
		t.Fatalf("空白名单 = 默认契约（透传+清洗），实际 %v", all)
	}
}

// fakeProvider 是 Manager 裁决判据的测试替身：能力可编程。
type fakeProvider struct {
	name    dto.SandboxProviderName
	caps    dto.SandboxCapabilities
	probeOK bool
	started int
}

func (f *fakeProvider) Name() dto.SandboxProviderName { return f.name }

func (f *fakeProvider) Probe(_ context.Context, _ dto.SandboxSpec) (dto.SandboxCapabilities, error) {
	if !f.probeOK {
		return dto.SandboxCapabilities{}, fmt.Errorf("fake provider 不可用")
	}
	return f.caps, nil
}

func (f *fakeProvider) Start(ctx context.Context, spec dto.SandboxSpec, command dto.SandboxCommand) (Instance, error) {
	f.started++
	// 用真实命令验证 Start 路径的接线（exec echo）。
	return NewNative().Start(ctx, spec, dto.SandboxCommand{
		Path: command.Path, Args: command.Args, Dir: command.Dir,
		Stdout: command.Stdout, Stderr: command.Stderr,
	})
}

func strictSpec(mode dto.SandboxMode) dto.SandboxSpec {
	return dto.SandboxSpec{Mode: mode, WorkspaceRoot: os.TempDir(), Network: dto.NetworkAll}
}

func runCommandSpec(root string) dto.SandboxSpec {
	return dto.SandboxSpec{Mode: dto.SandboxCWDGate, WorkspaceRoot: root, Workdir: root}
}

// TestManagerStrictFailClosed 钉住聚合不变式 2：strict 下能力缺失 → 任何进程都
// 不得启动（CapabilityError，provider 没被调用过 Start）。
func TestManagerStrictFailClosed(t *testing.T) {
	fake := &fakeProvider{name: dto.SandboxProviderBwrap, probeOK: true, caps: dto.SandboxCapabilities{
		Provider: "bwrap", Isolation: "strict",
		Filesystem: false, // 缺文件边界
		Network:    true, EnvScrubbed: true,
	}}
	manager, err := NewManager(Config{Mode: "strict", Provider: "auto"}, fake)
	if err != nil {
		t.Fatal(err)
	}
	spec := strictSpec(dto.SandboxStrict)
	spec.Network = dto.NetworkNone
	_, _, err = manager.Start(context.Background(), spec, dto.SandboxCommand{
		Path: "/bin/true", Dir: spec.Workdir,
	})
	if err == nil {
		t.Fatal("strict + 能力缺失必须 fail closed，不应启动进程")
	}
	var capErr *dto.CapabilityError
	if !errors.As(err, &capErr) {
		t.Fatalf("fail closed 必须是结构化 CapabilityError，实际 %T: %v", err, err)
	}
	if fake.started != 0 {
		t.Fatal("能力缺失时 provider.Start 不得被调用")
	}
	if len(capErr.Missing) == 0 || !strings.Contains(capErr.Error(), "文件边界") {
		t.Fatalf("能力错误必须说清缺什么：%v", err)
	}
}

// TestManagerStrictSelectsCapableProvider 钉住 auto 裁决：strict 下按能力选
// provider，native（cwd_gate 形态）不冒充 strict。
func TestManagerStrictSelectsCapableProvider(t *testing.T) {
	capable := &fakeProvider{name: dto.SandboxProviderBwrap, probeOK: true, caps: dto.SandboxCapabilities{
		Provider: "bwrap", Isolation: "strict",
		Filesystem: true, Network: true, EnvScrubbed: true,
	}}
	manager, err := NewManager(Config{Mode: "strict", Provider: "auto"}, capable)
	if err != nil {
		t.Fatal(err)
	}
	spec := strictSpec(dto.SandboxStrict)
	spec.Network = dto.NetworkNone
	caps, err := manager.Probe(context.Background(), spec)
	if err != nil {
		t.Fatal(err)
	}
	if caps.Provider != "bwrap" || !caps.Filesystem {
		t.Fatalf("strict auto 应选择能力满足的 provider，实际 %+v", caps)
	}
}

// TestManagerStrictFailsWhenNothingCapable 钉住：全平台 provider 都不满足时
// strict 报能力错误（不静默退化成 native 裸跑）。
func TestManagerStrictFailsWhenNothingCapable(t *testing.T) {
	manager, err := NewManager(Config{Mode: "strict", Provider: "auto"})
	if err != nil {
		t.Fatal(err)
	}
	spec := strictSpec(dto.SandboxStrict)
	spec.Network = dto.NetworkNone
	_, _, err = manager.Start(context.Background(), spec, dto.SandboxCommand{
		Path: os.Getenv("COMSPEC"), Dir: spec.Workdir,
	})
	if !errors.As(err, new(*dto.CapabilityError)) {
		t.Fatalf("无 provider 满足 strict 时应报 CapabilityError，实际 %v", err)
	}
}

// TestManagerCWDGateUsesNative 钉住兼容档：cwd_gate 恒走 native（行为不变的
// 兼容模式），平台 provider 不参与。
func TestManagerCWDGateUsesNative(t *testing.T) {
	platform := &fakeProvider{name: dto.SandboxProviderBwrap, probeOK: true, caps: dto.SandboxCapabilities{
		Provider: "bwrap", Isolation: "strict", Filesystem: true, Network: true, EnvScrubbed: true,
	}}
	manager, err := NewManager(Config{Provider: "auto"}, platform)
	if err != nil {
		t.Fatal(err)
	}
	caps, err := manager.Probe(context.Background(), runCommandSpec(t.TempDir()))
	if err != nil {
		t.Fatal(err)
	}
	if caps.Provider != string(dto.SandboxProviderNative) || !caps.Degraded {
		t.Fatalf("cwd_gate 必须走 native 且如实报 Degraded，实际 %+v", caps)
	}
}

// TestManagerExplicitPreferenceUnknownIsError 钉住：显式偏好未登记 = 装配错误
// （fail fast，不静默替换 provider）。
func TestManagerExplicitPreferenceUnknownIsError(t *testing.T) {
	manager, err := NewManager(Config{Mode: "strict", Provider: "seatbelt"})
	if err != nil {
		t.Fatal(err)
	}
	_, err = manager.Probe(context.Background(), strictSpec(dto.SandboxStrict))
	if err == nil || !strings.Contains(err.Error(), "未登记") {
		t.Fatalf("显式偏好未登记的 provider 应报错，实际 %v", err)
	}
}

// TestManagerRejectsWorkdirMismatch 钉住：命令目录与声明工作目录不一致 → 拒绝
// （"cmd.Dir 正确"不等于沙箱，但"cmd.Dir 错了"一定不是沙箱）。
func TestManagerRejectsWorkdirMismatch(t *testing.T) {
	manager, err := NewManager(Config{})
	if err != nil {
		t.Fatal(err)
	}
	spec := runCommandSpec(t.TempDir())
	_, _, err = manager.Start(context.Background(), spec, dto.SandboxCommand{
		Path: os.Getenv("COMSPEC"), Dir: "G:/somewhere/else",
	})
	if err == nil || !strings.Contains(err.Error(), "不一致") {
		t.Fatalf("workdir 不一致应拒绝执行，实际 %v", err)
	}
}

// TestNativeStartRunsCommand 用真实命令验证 native provider 的执行链：
// 输出收集、退出码、凭据清洗同时生效。
func TestNativeStartRunsCommand(t *testing.T) {
	manager, err := NewManager(Config{})
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	var stdout, stderr bytes.Buffer
	// 命令打一条敏感环境变量的值：清洗判据不生效就会泄漏进 stdout。
	command := "echo SECRET_VALUE=$SEELEX_TEST_SECRET && echo PATH_OK=$PATH"
	if isWindows() {
		command = "echo SECRET_VALUE=%SEELEX_TEST_SECRET% && echo PATH_OK=%PATH%"
	}
	instance, caps, err := manager.Start(context.Background(), runCommandSpec(root), dto.SandboxCommand{
		Path:   shellPathForTest(),
		Args:   shellArgsForTest(command),
		Dir:    root,
		Stdout: &stdout,
		Stderr: &stderr,
	})
	if err != nil {
		t.Fatal(err)
	}
	exit, waitErr := instance.Wait()
	instance.Close()
	if waitErr != nil {
		t.Fatal(waitErr)
	}
	if exit.ExitCode != 0 || exit.TimedOut || exit.Canceled {
		t.Fatalf("命令应正常退出，实际 %+v (%v)", exit, waitErr)
	}
	out := stdout.String()
	if strings.Contains(out, "sk-should-not-leak") || strings.Contains(strings.ToUpper(out), "SECRET_LEAKED") {
		t.Fatalf("凭据泄漏进子进程环境：%s", out)
	}
	// 设置一个会被清洗的变量再跑一次，证明清洗链真实生效。
	t.Setenv("SEELEX_TEST_SECRET", "sk-should-not-leak")
	stdout.Reset()
	instance, _, err = manager.Start(context.Background(), runCommandSpec(root), dto.SandboxCommand{
		Path: shellPathForTest(), Args: shellArgsForTest(command), Dir: root,
		Stdout: &stdout, Stderr: &stderr,
	})
	if err != nil {
		t.Fatal(err)
	}
	exit, waitErr = instance.Wait()
	instance.Close()
	if waitErr != nil {
		t.Fatal(waitErr)
	}
	if strings.Contains(stdout.String(), "sk-should-not-leak") {
		t.Fatalf("清洗判据失效，敏感值进入了子进程：%s", stdout.String())
	}
	_ = caps
}

// TestPolicyHashStableAndSensitive 钉住 PolicyHash：判据字段变化 → 哈希变化；
// 归属键变化 → 哈希不变（跨会话同一安全组合同一哈希）。
func TestPolicyHashStableAndSensitive(t *testing.T) {
	base := BuildSpec(SpecParts{WorkspaceRoot: "/root", Mode: dto.SandboxStrict, Network: dto.NetworkNone})
	same := BuildSpec(SpecParts{SessionID: "A", WorkspaceRoot: "/root", Mode: dto.SandboxStrict, Network: dto.NetworkNone})
	if PolicyHash(base) != PolicyHash(same) {
		t.Fatal("归属键不参与哈希：同一安全组合跨会话哈希必须一致")
	}
	changed := base
	changed.Network = dto.NetworkAll
	if PolicyHash(base) == PolicyHash(changed) {
		t.Fatal("网络判据变化必须改变哈希")
	}
	changed = base
	changed.Mode = dto.SandboxCWDGate
	if PolicyHash(base) == PolicyHash(changed) {
		t.Fatal("档位变化必须改变哈希")
	}
}

func isWindows() bool { return os.PathSeparator == '\\' }

// shellPathForTest / shellArgsForTest 按平台给一个能跑 echo 的壳（测试内联工具，
// 不进生产判据）。
func shellPathForTest() string {
	if isWindows() {
		return `C:\Windows\System32\cmd.exe`
	}
	return "/bin/sh"
}

func shellArgsForTest(command string) []string {
	if isWindows() {
		return []string{"/d", "/s", "/c", command}
	}
	return []string{"-c", command}
}
