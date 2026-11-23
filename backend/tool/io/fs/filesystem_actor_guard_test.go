package fs

// filesystem_actor_guard_test.go —— 写前终件守卫的回归钉（2026-11-21 沙箱改造
// M-B，plan 步骤 7）：终件是 symlink/junction 时 Write/Edit 拒绝跟随写入。
//
// 路径门（backend/limit/gate 的逐段 reparse 检测）已拦"解析期可见"的逃逸面；
// 本守卫收窄"解析之后、打开之前"的换装窗口（TOCTOU）。POSIX 的 O_NOFOLLOW
// 在内核边界闭合窗口；Windows 靠打开前的形态复检。

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestWriteRejectsSymlinkFinalComponent(t *testing.T) {
	if runtime.GOOS == "windows" {
		// Windows 上建文件符号链接需要 SeCreateSymbolicLinkPrivilege（提权终端
		// 才有）；junction 只能指向目录，"终件是链接的文件写"在本平台造不出来。
		// 形态判据本身由 gate 的 junction 用例钉（project_scope_junction_test.go）。
		t.Skip("Windows 文件符号链接需要特权；junction 判据由 gate 包的用例钉")
	}
	root := t.TempDir()
	outside := t.TempDir()
	outsideFile := filepath.Join(outside, "victim.txt")
	if err := os.WriteFile(outsideFile, []byte("original"), 0o644); err != nil {
		t.Fatal(err)
	}
	inside := filepath.Join(root, "link.txt")
	if err := os.Symlink(outsideFile, inside); err != nil {
		t.Fatal(err)
	}

	actor := NewFileSystemActor()
	if err := actor.Write(inside, []byte("overwrite")); err == nil {
		t.Fatal("终件是 symlink 的写入被放行：越界文件会被覆盖")
	}
	body, err := os.ReadFile(outsideFile)
	if err != nil {
		t.Fatal(err)
	}
	if string(body) != "original" {
		t.Fatalf("越界文件内容被改写：%q", string(body))
	}

	// Edit 同判据：read-modify-write 不许经链接落到根外。
	if _, err := actor.Edit(inside, "original", "edited"); err == nil {
		t.Fatal("终件是 symlink 的 edit 被放行")
	}
	if !strings.Contains(rejectReason(t, actor, inside), "拒绝跟随") {
		t.Fatal("拒绝理由应说明拒绝跟随写入")
	}
}

// TestWriteAllowsRegularNewFile 阴性对照：守卫不许误伤正常新建与覆写。
func TestWriteAllowsRegularNewFile(t *testing.T) {
	actor := NewFileSystemActor()
	path := filepath.Join(t.TempDir(), "regular.txt")
	if err := actor.Write(path, []byte("ok")); err != nil {
		t.Fatalf("正常新建被误拒: %v", err)
	}
	if err := actor.Write(path, []byte("ok2")); err != nil {
		t.Fatalf("正常覆写被误拒: %v", err)
	}
}

func rejectReason(t *testing.T, actor FileSystem, path string) string {
	t.Helper()
	err := actor.Write(path, []byte("x"))
	if err == nil {
		t.Fatal("期望写入被拒绝")
	}
	var reparseErr *reparseError
	if !errors.As(err, &reparseErr) {
		t.Fatalf("拒绝应是结构化 reparseError，实际 %T: %v", err, err)
	}
	return err.Error()
}
