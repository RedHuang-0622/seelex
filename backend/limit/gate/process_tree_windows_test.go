//go:build windows

package security

import (
	"os/exec"
	"testing"

	"github.com/RedHuang-0622/seelex/internal/winhide"
)

// 生产顺序就是 scopedBash / startAsync 的顺序（winhide.Apply 后 ConfigureHiddenCommand）。
// 旧形状：后两者各自整体重写 SysProcAttr，把 CREATE_NO_WINDOW 抹掉——本用例钉这个。
func TestSysProcAttrWritersMerge(t *testing.T) {
	cmd := exec.Command("cmd.exe", "/c", "exit", "0")
	winhide.Apply(cmd)
	ConfigureHiddenCommand(cmd)

	attr := cmd.SysProcAttr
	if attr == nil || !attr.HideWindow {
		t.Fatal("HideWindow 必须保留")
	}
	if attr.CreationFlags&winhide.CreateNoWindow == 0 {
		t.Fatalf("CREATE_NO_WINDOW 被覆盖丢失: CreationFlags=%#x", attr.CreationFlags)
	}
}

func TestProcessTreeFlagsSurviveRepeatedConfigure(t *testing.T) {
	cmd := exec.Command("cmd.exe", "/c", "exit", "0")
	ConfigureProcessTree(cmd)
	ConfigureProcessTree(cmd)
	ConfigureHiddenCommand(cmd)
	winhide.Apply(cmd)
	ConfigureHiddenCommand(cmd)

	attr := cmd.SysProcAttr
	if attr == nil || !attr.HideWindow {
		t.Fatal("HideWindow 必须保留")
	}
	if attr.CreationFlags&createNewProcessGroup == 0 {
		t.Fatalf("CREATE_NEW_PROCESS_GROUP 被覆盖丢失: CreationFlags=%#x", attr.CreationFlags)
	}
	if attr.CreationFlags&winhide.CreateNoWindow == 0 {
		t.Fatalf("CREATE_NO_WINDOW 被覆盖丢失: CreationFlags=%#x", attr.CreationFlags)
	}
}

// 本机必须能建出 Job：否则 bg_manage(op=kill) 只剩"杀直接子进程"的退化能力，
// 这条一旦变红就该重新审视"进程树已终止"的所有断言。
func TestNewProcessTreeNotDegraded(t *testing.T) {
	tree := NewProcessTree()
	defer tree.Close()
	if tree.Degraded() {
		t.Fatal("Job Object 建不出来：进程树终止已退化成只杀直接子进程")
	}
}

// TestDegradedStableAcrossClose 钉住挂载事实判据（2026-11-20 回归）：
// Close 收走 job 句柄**不得**把健康执行体翻转成"退化"——同步链（网关 Run 在
// Wait 之后读 Degraded）与异步探针（终态后投影）都依赖这个读数稳定。
func TestDegradedStableAcrossClose(t *testing.T) {
	tree := NewProcessTree()
	if tree.Degraded() {
		t.Skip("本机建不出 Job Object：这条只钉健康形态")
	}
	cmd := exec.Command("cmd.exe", "/c", "exit", "0")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = cmd.Process.Kill(); _, _ = cmd.Process.Wait() }()
	if err := tree.Attach(cmd.Process.Pid); err != nil {
		t.Skip("Attach 失败（进程已退等）：健康形态构造不了")
	}
	if tree.Degraded() {
		t.Fatal("挂进 Job 后不得报退化")
	}
	tree.Close()
	if tree.Degraded() {
		t.Fatal("Close 之后 Degraded 翻转了：判据被收尾顺序污染（回归 2026-11-20）")
	}
	// 退化形态对照：没挂上过的树，Close 前后都报退化。
	degradedTree := &ProcessTree{}
	if !degradedTree.Degraded() {
		t.Fatal("job 从未建成必须报退化")
	}
	degradedTree.Close()
	if !degradedTree.Degraded() {
		t.Fatal("退化形态在 Close 后不得翻成健康")
	}
}
