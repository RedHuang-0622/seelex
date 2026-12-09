package startup

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// -store 解析与数据根标记（hub/sessiond 同源判据）。
//
// 判据只有一处：ResolveSessionStorageRootAt（相对路径按调用方给的启动根解析）。
// 已解析出的绝对路径再喂回去必须原样返回——这正是"launcher 传绝对路径、下游
// 不再按自己的 CWD 解析"的机制。

func TestResolveSessionStorageRootAtResolvesRelativeAgainstLaunchRoot(t *testing.T) {
	launchRoot := t.TempDir()
	root, err := ResolveSessionStorageRootAt(filepath.Join(".seelex", "sessions"), launchRoot)
	if err != nil {
		t.Fatalf("解析相对 -store: %v", err)
	}
	want := filepath.Join(launchRoot, ".seelex", "sessions")
	if root.StorePath != want {
		t.Fatalf("StorePath = %q, want %q", root.StorePath, want)
	}
	if root.DataRoot != filepath.Dir(want) {
		t.Fatalf("DataRoot = %q, want %q", root.DataRoot, filepath.Dir(want))
	}
	if !root.Relative || !root.Missing {
		t.Fatalf("root = %+v，want relative+missing（新数据根不得静默吞掉）", root)
	}
}

func TestResolveSessionStorageRootAtKeepsAbsolutePathIndependentOfCWD(t *testing.T) {
	first, err := ResolveSessionStorageRootAt(filepath.Join("store-root", "sessions"), t.TempDir())
	if err != nil {
		t.Fatalf("解析第一次: %v", err)
	}
	// 同一相对值 + 同一启动根，即便调用方进程的 CWD 不同，结果也必须相同：
	// 下游拿到的是这个绝对值，不再自己解析。
	again, err := ResolveSessionStorageRootAt(first.StorePath, t.TempDir())
	if err != nil {
		t.Fatalf("解析已绝对化的值: %v", err)
	}
	if again.StorePath != first.StorePath || again.Relative {
		t.Fatalf("绝对路径被二次改写: first=%+v again=%+v", first, again)
	}
}

func TestResolveSessionStorageRootAtRejectsEmptyValue(t *testing.T) {
	if _, err := ResolveSessionStorageRootAt("  ", t.TempDir()); err == nil {
		t.Fatal("空 -store 必须显式拒绝（不落盘 = 会话变成一次性的）")
	}
}

func TestSessionRootWarningsNameLaunchRootAndNewRoot(t *testing.T) {
	launchRoot := t.TempDir()
	root, err := ResolveSessionStorageRootAt(filepath.Join(".seelex", "sessions"), launchRoot)
	if err != nil {
		t.Fatal(err)
	}
	lines := root.Warnings()
	if len(lines) != 2 {
		t.Fatalf("warnings = %v，want 相对路径 + 目录不存在两条", lines)
	}
	joined := strings.Join(lines, "\n")
	for _, want := range []string{launchRoot, root.StorePath, "相对路径"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("告警缺少 %q: %s", want, joined)
		}
	}
}

func TestSessionRootMarkerMismatchIsRefusedNamingBothRoots(t *testing.T) {
	stateDir := t.TempDir()
	recorded, err := ResolveSessionStorageRootAt(filepath.Join("root-a", "sessions"), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := WriteSessionRootMarker(stateDir, recorded, "hub"); err != nil {
		t.Fatalf("写标记: %v", err)
	}
	current, err := ResolveSessionStorageRootAt(filepath.Join("root-b", "sessions"), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	err = CheckSessionRootMarker(stateDir, current, "sessiond")
	if err == nil {
		t.Fatal("根不一致必须显式拒绝")
	}
	for _, want := range []string{recorded.StorePath, current.StorePath, "hub", "sessiond"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("拒绝原因未点名 %q: %v", want, err)
		}
	}
}

func TestSessionRootMarkerMatchesAndBootstraps(t *testing.T) {
	stateDir := t.TempDir()
	root, err := ResolveSessionStorageRootAt(filepath.Join("root-a", "sessions"), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	// 首次启动（没有标记）：写入本进程解析出的根，不报错。
	if err := CheckSessionRootMarker(stateDir, root, "hub"); err != nil {
		t.Fatalf("首次启动应建立标记: %v", err)
	}
	raw, err := os.ReadFile(SessionRootMarkerPath(stateDir))
	if err != nil {
		t.Fatalf("读标记文件: %v", err)
	}
	var marker SessionRootMarker
	if err := json.Unmarshal(raw, &marker); err != nil {
		t.Fatalf("标记文件不是合法 JSON: %v", err)
	}
	if marker.StorePath != root.StorePath || marker.Writer != "hub" || marker.RecordedAt.IsZero() {
		t.Fatalf("marker = %+v，want store=%q writer=hub", marker, root.StorePath)
	}
	if err := CheckSessionRootMarker(stateDir, root, "sessiond"); err != nil {
		t.Fatalf("同一根必须放行: %v", err)
	}
}
