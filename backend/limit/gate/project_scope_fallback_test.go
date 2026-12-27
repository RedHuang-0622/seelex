package security

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestUnboundFallbackSandboxPermitsBashWorkdir 是 2026-11-14 用户裁决的红测：
// "只要权限允许，bash 没有项目也可做"。
//
// 旧行为：未绑定会话 + 进程默认根也未绑定 → fail closed（"no project is bound
// to this session"），bash 在未绑定会话一律拒绝。新行为：装配层注册了未绑定
// 回退来源（会话级沙箱目录）时，rootsFor 解析沙箱根并惰性自动绑定——workdir、
// 读写解析全部落在沙箱内，路径围栏（withinRoot）原样生效。
func TestUnboundFallbackSandboxPermitsBashWorkdir(t *testing.T) {
	sandboxRoot := t.TempDir()
	scope := NewProjectScope()
	scope.SetUnboundFallback(func(sessionKey string) (string, error) {
		dir := filepath.Join(sandboxRoot, strings.ReplaceAll(sessionKey, "/", "_"))
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return "", err
		}
		return dir, nil
	})

	const sessionKey = "s-fallback-1"
	workdir, err := scope.ResolveWorkdirFor(sessionKey, "")
	if err != nil {
		t.Fatalf("未绑定会话的 workdir 解析应回退沙箱，得到错误: %v", err)
	}
	want := filepath.Join(sandboxRoot, sessionKey)
	if !strings.EqualFold(filepath.Clean(workdir), filepath.Clean(want)) {
		t.Fatalf("workdir = %q, want 沙箱目录 %q", workdir, want)
	}
	if info, err := os.Stat(want); err != nil || !info.IsDir() {
		t.Fatalf("沙箱目录应已惰性创建: %v", err)
	}

	// bash 语义的第二问：写路径解析仍困在沙箱内（围栏原样生效；写允许缺失
	// 父目录，读要求已存在——既有语义）。
	inside, err := scope.ResolveWriteFor(sessionKey, "notes/a.txt")
	if err != nil {
		t.Fatalf("沙箱内写路径解析失败: %v", err)
	}
	if !strings.HasPrefix(strings.ToLower(inside), strings.ToLower(want)) {
		t.Fatalf("解析结果 %q 逃出沙箱 %q", inside, want)
	}
	if _, err := scope.ResolveReadFor(sessionKey, "../outside.txt"); err == nil {
		t.Fatal("沙箱外相对路径必须被围栏拒绝")
	}
	if _, err := scope.ResolveWriteFor(sessionKey, "../escape.txt"); err == nil {
		t.Fatal("沙箱外写路径必须被围栏拒绝")
	}

	// 惰性绑定应缓存：第二次解析同一会话键走同一根（不重复建目录/换目录）。
	again, err := scope.ResolveWorkdirFor(sessionKey, "")
	if err != nil || !strings.EqualFold(filepath.Clean(again), filepath.Clean(want)) {
		t.Fatalf("第二次解析 workdir = %q (err=%v), want 同一沙箱 %q", again, err, want)
	}
}

// 对照组（旧行为不得回退）：未注册回退来源时，未绑定会话维持 fail closed。
func TestUnboundWithoutSourceStillFailsClosed(t *testing.T) {
	scope := NewProjectScope()
	if _, err := scope.ResolveWorkdirFor("s-unbound", ""); err == nil {
		t.Fatal("无回退来源时未绑定会话必须 fail closed")
	}
	if !strings.Contains(scope.RootFor("s-unbound"), "") && scope.RootFor("s-unbound") != "" {
		t.Fatalf("无回退来源时 RootFor 应为空串，实际 %q", scope.RootFor("s-unbound"))
	}
}

// 已绑定会话不受回退影响：优先级仍是 绑定根 > 进程默认根 > 回退沙箱。
func TestBoundSessionKeepsBoundRootOverFallback(t *testing.T) {
	bound := t.TempDir()
	sandboxRoot := t.TempDir()
	scope := NewProjectScope()
	scope.SetUnboundFallback(func(sessionKey string) (string, error) {
		return filepath.Join(sandboxRoot, "should-not-be-used"), nil
	})
	if err := scope.BindFor("s-bound", bound); err != nil {
		t.Fatalf("BindFor: %v", err)
	}
	root := scope.RootFor("s-bound")
	if !strings.EqualFold(filepath.Clean(root), filepath.Clean(bound)) {
		t.Fatalf("已绑定会话的根 = %q, want 绑定根 %q（回退沙箱不得越权覆盖）", root, bound)
	}
}

// 回退来源报错时维持 fail closed（错误带上下文，不静默放行进程 CWD）。
func TestUnboundFallbackSourceErrorFailsClosed(t *testing.T) {
	scope := NewProjectScope()
	scope.SetUnboundFallback(func(sessionKey string) (string, error) {
		return "", os.ErrPermission
	})
	if _, err := scope.ResolveWorkdirFor("s-err", ""); err == nil {
		t.Fatal("回退来源报错时必须 fail closed")
	} else if !strings.Contains(err.Error(), "unbound fallback root") {
		t.Fatalf("错误应带回退上下文，实际 %v", err)
	}
}

// 无工作区（仅 fallback 沙箱）的会话允许显式绝对路径读写；
// 已显式 BindFor 的项目根仍严格拦截越界绝对路径。
func TestUnboundFallbackAllowsAbsolutePathsAndExplicitBindStillBlocks(t *testing.T) {
	sandboxRoot := t.TempDir()
	explicitRoot := t.TempDir()
	outside := filepath.Join(t.TempDir(), "unbound_test.txt")

	scope := NewProjectScope()
	scope.SetUnboundFallback(func(sessionKey string) (string, error) {
		dir := filepath.Join(sandboxRoot, sessionKey)
		return dir, os.MkdirAll(dir, 0o755)
	})
	if err := scope.BindFor("s-explicit", explicitRoot); err != nil {
		t.Fatalf("BindFor s-explicit: %v", err)
	}
	if _, err := scope.ResolveWriteFor("s-explicit", outside); err == nil {
		t.Fatalf("explicitly bound project must reject outside absolute write")
	}
	if resolved, err := scope.ResolveWriteFor("s-unbound", outside); err != nil || resolved != filepath.Clean(outside) {
		t.Fatalf("unbound fallback session should allow absolute write: resolved=%q err=%v", resolved, err)
	}
	if err := os.WriteFile(outside, []byte("ok"), 0o644); err != nil {
		t.Fatal(err)
	}
	if resolved, err := scope.ResolveReadFor("s-unbound", outside); err != nil || resolved != filepath.Clean(outside) {
		t.Fatalf("unbound fallback session should allow absolute read: resolved=%q err=%v", resolved, err)
	}
}
