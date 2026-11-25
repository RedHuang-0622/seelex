package sandbox

// native_assembly_test.go —— 钉住「进程树装配只有一份，且两条链同源」。
//
// 2026-11-20 沙箱改造：进程树装配（NewProcessTree → CommandContext → winhide →
// Dir → ConfigureHiddenCommand → ConfigureProcessTree → Cancel = tree.Terminate() →
// WaitDelay）从 backend/tool/registry 的 newProcessTreeCommand 下沉到本包
// nativeProvider.Start，成为**唯一生产点**——同步链（bash）与后台链（bash_bg）
// 都经 ExecutionGateway 走到这里，装配不再可能分家。
//
// 超时与取消策略仍然有意不并（原 registry 测试的口径原样保留）：后台链用
// `context.WithTimeout(context.WithoutCancel(ctx), asyncHardCap)`（受理回执一返回，
// 本次调用 ctx 就失效），同步链用工具自己的预算 ctx。所以这里钉的是**装配行为**：
// 启动成功、进程组位生效（可整树终止）、退化判据诚实。

import (
	"context"
	"runtime"
	"testing"
	"time"

	security "github.com/RedHuang-0622/seelex/backend/limit/gate"
	"github.com/RedHuang-0622/seelex/contract/dto"
)

func longSleepCommandForTest() string {
	if runtime.GOOS == "windows" {
		return "ping -n 30 127.0.0.1 >nul"
	}
	return "sleep 30"
}

// TestNativeAssemblyStartsAndTerminatesTree 用真实命令验证装配行为：
// 启动成功 → Stop 整树终止 → Wait 收敛 → 退化判据诚实（正常机器 Job 建得出来，
// Degraded 必须报 false；报 true = "终止只及直接子进程"，不得瞒）。
func TestNativeAssemblyStartsAndTerminatesTree(t *testing.T) {
	if runtime.GOOS == "windows" && security.FileExists(`C:\Windows\System32\cmd.exe`) == false {
		t.Skip("无 cmd.exe 的环境跑不了真实命令")
	}
	provider := NewNative()
	root := t.TempDir()
	spec := dto.SandboxSpec{Mode: dto.SandboxCWDGate, WorkspaceRoot: root, Workdir: root}

	// 同步链形状：ctx 带预算。
	syncCtx, syncCancel := context.WithCancel(context.Background())
	defer syncCancel()
	syncProc, err := provider.Start(syncCtx, spec, dto.SandboxCommand{
		Path: shellPathForTest(), Args: shellArgsForTest(longSleepCommandForTest()), Dir: root,
	})
	if err != nil {
		t.Fatal(err)
	}
	// 后台链形状：各起各的执行体，不共用一棵树。
	bgCtx, bgCancel := context.WithCancel(context.Background())
	defer bgCancel()
	bgProc, err := provider.Start(bgCtx, spec, dto.SandboxCommand{
		Path: shellPathForTest(), Args: shellArgsForTest(longSleepCommandForTest()), Dir: root,
	})
	if err != nil {
		t.Fatal(err)
	}

	// 两条链各自持有自己的执行体（共用一个 = 把另一条链的进程也杀了）。
	if syncProc == bgProc {
		t.Fatal("两条链必须各自持有自己的执行体")
	}

	// 正常机器上 Job / 进程组建得出来：不得报退化（报了 = "整树终止"的主张不成立）。
	if syncProc.Degraded() || bgProc.Degraded() {
		t.Fatal("本机进程树装配不应退化（Job 建不出来才会退化）")
	}

	// 整树终止：Stop 后 Wait 必须在预算内收敛（只杀直接子进程的话，
	// exec.CommandContext 的默认取消 + WaitDelay 兜底也能收敛，但孙进程会漏——
	// 那条行为由 gate 包自己的用例钉，这里钉"装配后的终止可用"）。
	done := make(chan struct{})
	go func() {
		_, _ = bgProc.Wait()
		close(done)
	}()
	time.Sleep(200 * time.Millisecond)
	if err := bgProc.Stop(); err != nil {
		t.Fatalf("整树终止失败: %v", err)
	}
	select {
	case <-done:
	case <-time.After(15 * time.Second):
		t.Fatal("Stop 后执行体未在预算内收敛")
	}
	bgProc.Close()
	syncProc.Stop()
	syncProc.Close()
}

// TestNativeAssemblyCancelSignalsWholeTree 钉住 ctx 取消 = 整组终止：
// 取消后 Wait 快速收敛（而不是等 sleep 自然结束）。
func TestNativeAssemblyCancelSignalsWholeTree(t *testing.T) {
	if runtime.GOOS == "windows" && security.FileExists(`C:\Windows\System32\cmd.exe`) == false {
		t.Skip("无 cmd.exe 的环境跑不了真实命令")
	}
	provider := NewNative()
	root := t.TempDir()
	spec := dto.SandboxSpec{Mode: dto.SandboxCWDGate, WorkspaceRoot: root, Workdir: root}
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	proc, err := provider.Start(ctx, spec, dto.SandboxCommand{
		Path: shellPathForTest(), Args: shellArgsForTest(longSleepCommandForTest()), Dir: root,
	})
	if err != nil {
		t.Fatal(err)
	}
	started := time.Now()
	exit, err := proc.Wait()
	proc.Close()
	if err != nil {
		t.Fatal(err)
	}
	if !exit.TimedOut {
		t.Fatalf("预算耗尽必须标 TimedOut，实际 %+v", exit)
	}
	if elapsed := time.Since(started); elapsed > 10*time.Second {
		t.Fatalf("ctx 取消后 %v 才收敛——整组终止没有生效", elapsed)
	}
}

// TestNativeShellFactAlignment 钉住 Args[0] 与起命令位对齐（历史平台缝）：
// 装配产物不能让"执行层用的壳"与"模型以为的壳"在 argv[0] 上分家。native provider
// 从 SandboxCommand.Path/Args 原样装配，对齐是 exec 内部解析后的行为——用真实
// 启动 + 退出码 0 证明命令跑的是给定的那个可执行文件。
func TestNativeShellFactAlignment(t *testing.T) {
	provider := NewNative()
	root := t.TempDir()
	spec := dto.SandboxSpec{Mode: dto.SandboxCWDGate, WorkspaceRoot: root, Workdir: root}
	proc, err := provider.Start(context.Background(), spec, dto.SandboxCommand{
		Path: shellPathForTest(), Args: shellArgsForTest("echo aligned"), Dir: root,
	})
	if err != nil {
		t.Fatal(err)
	}
	exit, err := proc.Wait()
	proc.Close()
	if err != nil {
		t.Fatal(err)
	}
	if exit.ExitCode != 0 {
		t.Fatalf("echo aligned 应退出 0，实际 %d", exit.ExitCode)
	}
}
