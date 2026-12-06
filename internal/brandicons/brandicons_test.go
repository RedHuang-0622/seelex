package brandicons

import (
	"bytes"
	"log"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// brandicons_test.go 钉住运行期图标（B 类）的解析口径：
// 责任链顺序、外置优先、缺失/损坏显式降级并出声、内置兜底与入库 .ico 逐字节同一。
//
// 这里**不开托盘、不起窗口**：托盘起不来会把"关窗=隐藏"变成"关不掉也退不出"，
// 所以判据必须落在"字节从哪来、降级时有没有说话"上，而不是落在真实托盘上。

// captureLog 收下解析过程写进终端的那几行（"出声"是本契约的一部分，不是可选日志）。
func captureLog(t *testing.T, run func()) string {
	t.Helper()
	var buf bytes.Buffer
	flags := log.Flags()
	log.SetOutput(&buf)
	log.SetFlags(0)
	defer func() {
		log.SetOutput(os.Stderr)
		log.SetFlags(flags)
	}()
	run()
	return buf.String()
}

// writeIcon 在 root 下放一个名字为 name 的图标文件。
func writeIcon(t *testing.T, root, name string, data []byte) string {
	t.Helper()
	if err := os.MkdirAll(root, 0o700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, name)
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// minimalICO 是一个 magic 合法的小 ICO（解析只校验容器头，不校验图像数据）。
func minimalICO() []byte { return []byte{0x00, 0x00, 0x01, 0x00, 0x01, 0x00, 0x10, 0x10} }

// minimalPNG 是一个 magic 合法的小 PNG。
func minimalPNG() []byte {
	return []byte{0x89, 'P', 'N', 'G', 0x0d, 0x0a, 0x1a, 0x0a, 0x00, 0x00, 0x00, 0x0d}
}

// TestTrayIconChainOrder —— 链序：显式 > 环境变量 > <exe>/icons > <exe>/../icons。
func TestTrayIconChainOrder(t *testing.T) {
	exe := filepath.Join("C:", "app", "bin", "seelex_gui.exe")
	roots := RootChain("D:/explicit", "D:/env", exe)
	want := []string{
		"D:/explicit",
		"D:/env",
		filepath.Join("C:", "app", "bin", DirName),
		filepath.Join("C:", "app", "bin", "..", DirName),
	}
	if len(roots) != len(want) {
		t.Fatalf("链长 = %d（%v），want %d（%v）", len(roots), roots, len(want), want)
	}
	for i := range want {
		if roots[i] != want[i] {
			t.Fatalf("链第 %d 项 = %q，want %q（链序即优先级，错了就是外置放错地方）", i, roots[i], want[i])
		}
	}

	// 空项不许产生空根：空根会被当成"当前目录"，等于凭空多出一条 CWD 查找。
	for _, roots := range [][]string{RootChain("", "", ""), RootChain("  ", "  ", "")} {
		for _, root := range roots {
			if strings.TrimSpace(root) == "" {
				t.Fatalf("链上出现空根：%v", roots)
			}
		}
	}
}

// TestTrayIconPrefersExternalRoot —— D1：外置 tray.ico 胜出（运行期可替换）。
func TestTrayIconPrefersExternalRoot(t *testing.T) {
	root := t.TempDir()
	path := writeIcon(t, root, TrayICO, minimalICO())
	t.Setenv(EnvDir, "")

	tray := ResolveTray(root)
	if tray.Degraded {
		t.Fatalf("外置根里有合法 %s 却判成降级：%+v", TrayICO, tray)
	}
	if !bytes.Equal(tray.Data, minimalICO()) {
		t.Fatalf("托盘字节不是外置文件内容（len=%d）", len(tray.Data))
	}
	if !strings.Contains(tray.Source, path) {
		t.Fatalf("Source = %q，want 指向 %q（排障要能看出图标从哪来）", tray.Source, path)
	}
}

// TestTrayIconPrefersExplicitOverEnv —— 显式 rung 高于环境变量。
func TestTrayIconPrefersExplicitOverEnv(t *testing.T) {
	explicit, env := t.TempDir(), t.TempDir()
	writeIcon(t, explicit, TrayICO, minimalICO())
	writeIcon(t, env, TrayICO, minimalPNG())
	t.Setenv(EnvDir, env)

	tray := ResolveTray(explicit)
	if !bytes.Equal(tray.Data, minimalICO()) {
		t.Fatalf("显式根没有胜过环境变量根（拿到 len=%d）", len(tray.Data))
	}
}

// TestTrayIconFallsBackToPNGInSameRoot —— 同一根内 tray.ico 优先，其次 tray.png。
func TestTrayIconFallsBackToPNGInSameRoot(t *testing.T) {
	root := t.TempDir()
	path := writeIcon(t, root, TrayPNG, minimalPNG())
	t.Setenv(EnvDir, "")

	tray := ResolveTray(root)
	if !bytes.Equal(tray.Data, minimalPNG()) || !strings.Contains(tray.Source, path) {
		t.Fatalf("没有命中 %s：%+v", TrayPNG, tray)
	}
}

// TestTrayIconFallsBackWhenRootMissing —— D5：路径指向不存在 → 降级 + 出声。
func TestTrayIconFallsBackWhenRootMissing(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "no-such-icons")
	t.Setenv(EnvDir, missing)

	var tray Tray
	out := captureLog(t, func() { tray = ResolveTray("") })

	if len(tray.Data) == 0 {
		t.Fatal("降级后托盘字节为空：托盘会起不来")
	}
	if !tray.Degraded || tray.Reason == "" {
		t.Fatalf("缺失外置根必须显式降级并给出原因：%+v", tray)
	}
	if !strings.Contains(out, missing) {
		t.Fatalf("降级没有出声点名那个不存在的目录，日志=%q", out)
	}
}

// TestTrayIconRejectsCorruptFile —— D5：文件损坏 → 不许把垃圾字节交给托盘，降级 + 出声。
func TestTrayIconRejectsCorruptFile(t *testing.T) {
	root := t.TempDir()
	path := writeIcon(t, root, TrayICO, []byte("junk"))
	t.Setenv(EnvDir, "")

	var tray Tray
	out := captureLog(t, func() { tray = ResolveTray(root) })

	if bytes.Equal(tray.Data, []byte("junk")) {
		t.Fatal("损坏的图标字节被直接交给了托盘")
	}
	if !tray.Degraded {
		t.Fatalf("损坏必须显式降级：%+v", tray)
	}
	if !strings.Contains(out, path) {
		t.Fatalf("损坏没有出声点名那个文件，日志=%q", out)
	}
}

// TestTrayIconNeverEmpty —— 根是文件不是目录、空根等边界：永远有可用字节。
func TestTrayIconNeverEmpty(t *testing.T) {
	notADir := writeIcon(t, t.TempDir(), "plain-file", []byte("x"))
	t.Setenv(EnvDir, "")

	for name, explicit := range map[string]string{"根是文件": notADir, "无显式根": ""} {
		tray := ResolveTray(explicit)
		if len(tray.Data) == 0 {
			t.Fatalf("%s：托盘字节为空", name)
		}
		if !isIconBytes(tray.Data) {
			t.Fatalf("%s：兜底字节不是合法图标容器", name)
		}
	}
}

// TestEmbeddedFallbackIsTheRepositoryIcon —— 内置兜底必须与入库的
// gui/icons/seelex.ico **逐字节相同**。本目录那一份是 scripts/make-icon.sh 写出的
// 生成副本；没有这条门禁，"改了品牌图只重建 .ico"就会让托盘悄悄停在旧图标上。
func TestEmbeddedFallbackIsTheRepositoryIcon(t *testing.T) {
	repo, err := os.ReadFile(filepath.Join("..", "..", "gui", "icons", "seelex.ico"))
	if err != nil {
		t.Fatalf("read gui/icons/seelex.ico: %v", err)
	}
	t.Setenv(EnvDir, "")

	tray := ResolveTray("")
	if !bytes.Equal(tray.Data, repo) {
		t.Fatalf("内置兜底与 gui/icons/seelex.ico 不是同一份字节（兜底 %d B，入库 %d B）"+
			"——跑 scripts/make-icon.sh 重新生成副本", len(tray.Data), len(repo))
	}
}
