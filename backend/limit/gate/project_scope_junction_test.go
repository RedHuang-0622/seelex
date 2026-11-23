//go:build windows

package security

// project_scope_junction_test.go —— **junction 逃逸**的回归钉（plan 步骤 7：
// "补 symlink、junction、TOCTOU"的 junction 半边）。
//
// junction（IO_REPARSE_TAG_MOUNT_POINT）与符号链接在 Windows 上是两种 reparse
// point：os.Symlink 需要特权，junction 不需要（mklink /J 任何用户可建）。路径门
// 的判据是"EvalSymlinks 解析出的**真实路径**必须仍在 realRoot 内"——junction 必须被
// 同一判据拦住，不能因为"它不是 symlink"就走另一条不解析的路。
//
// 注意读/写两条判定路径的差异（见 project_scope.go）：
//   - 读：candidate 整链 EvalSymlinks → 越界拒绝；
//   - 写：**最近存在祖先** EvalSymlinks → 越界拒绝（允许创建缺失父目录的同时
//     拒绝穿过 symlink 目录写）。

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// mustJunctionDir 用 mklink /J 建 junction（不需要符号链接特权）。
func mustJunctionDir(t *testing.T, link, target string) {
	t.Helper()
	cmd := exec.Command("cmd.exe", "/d", "/s", "/c", "mklink", "/J", link, target)
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("建 junction 失败（%s -> %s）: %v: %s", link, target, err, string(output))
	}
}

func TestProjectScopeRejectsJunctionEscapeRead(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	outsideFile := filepath.Join(outside, "secret.txt")
	if err := os.WriteFile(outsideFile, []byte("leak"), 0o644); err != nil {
		t.Fatal(err)
	}
	mustJunctionDir(t, filepath.Join(root, "escape"), outside)

	scope := NewProjectScope()
	if err := scope.Bind(root); err != nil {
		t.Fatal(err)
	}

	// 读 junction 指向的外部文件：整链解析出 realRoot 外 → 拒绝。
	if _, err := scope.ResolveReadFor("", filepath.Join("escape", "secret.txt")); err == nil {
		t.Fatal("junction 逃逸读被放行：越界文件内容可被工具读走")
	}
}

func TestProjectScopeRejectsJunctionEscapeWrite(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	mustJunctionDir(t, filepath.Join(root, "escape"), outside)

	scope := NewProjectScope()
	if err := scope.Bind(root); err != nil {
		t.Fatal(err)
	}

	// 写 junction 指向的外部路径：最近存在祖先 = junction（在根内字面上），
	// 解析后 realRoot 外 → 拒绝。
	if _, err := scope.ResolveWriteFor("", filepath.Join("escape", "planted.txt")); err == nil {
		t.Fatal("junction 逃逸写被放行：工具可经 junction 写越界文件")
	}
	if _, err := os.Stat(filepath.Join(outside, "planted.txt")); err == nil {
		t.Fatal("越界文件真的被写出来了")
	}
}

func TestProjectScopeAllowsLegitimateRelativePathsAfterJunctionCheck(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	mustJunctionDir(t, filepath.Join(root, "escape"), outside)
	if err := os.WriteFile(filepath.Join(root, "normal.txt"), []byte("ok"), 0o644); err != nil {
		t.Fatal(err)
	}

	scope := NewProjectScope()
	if err := scope.Bind(root); err != nil {
		t.Fatal(err)
	}
	// 阴性对照：junction 存在时，根内的正常读写必须照常可用
	// （守卫不许把整个根判成不可用）。
	got, err := scope.ResolveReadFor("", "normal.txt")
	if err != nil {
		t.Fatalf("根内正常读被误拒: %v", err)
	}
	if filepath.Base(got) != "normal.txt" {
		t.Fatalf("正常读的解析结果异常: %s", got)
	}
	if _, err := scope.ResolveWriteFor("", "new-normal.txt"); err != nil {
		t.Fatalf("根内正常写被误拒: %v", err)
	}
	_ = outside
}
