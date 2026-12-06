package gui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	protocol "github.com/RedHuang-0622/seelex/contract/protocol"
)

func newIconBridge(t *testing.T, path string) *Bridge {
	t.Helper()
	bridge, err := NewBridge(newFakeApplication().deps(), Options{Title: "Seelex Test", IconPreferencesPath: path})
	if err != nil {
		t.Fatal(err)
	}
	return bridge
}

// 没有落盘文件时读面是内置默认：图标客制化永远不该阻断启动。
func TestIconPreferencesDefaultsToBuiltin(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "gui-icon-preferences.json")

	got, err := readIconPreferences(path)
	if err != nil {
		t.Fatalf("缺文件应回落默认，不该报错: %v", err)
	}
	if got.Set != protocol.IconSetBuiltIn || len(got.Overrides) != 0 {
		t.Fatalf("缺文件应回落内置默认且无覆盖，得到 %+v", got)
	}
}

// 未知图标集是**写路径**的显式失败：旧驱动/笔误发的词不许被静默降级吞掉。
func TestSetIconPreferencesRejectsUnknownSet(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "gui-icon-preferences.json")
	bridge := newIconBridge(t, path)

	if _, err := bridge.SetIconPreferences("cdn", nil); err == nil {
		t.Fatal("未知图标集应显式失败")
	}
	if _, statErr := os.Stat(path); statErr == nil {
		t.Fatal("显式失败时不得落盘")
	}
}

// 畸形覆盖语法同样显式失败（读路径宽容、写路径严格，见 plan §2.4）。
func TestSetIconPreferencesRejectsMalformedOverride(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "gui-icon-preferences.json")
	bridge := newIconBridge(t, path)

	for _, spec := range []string{"rocket_launch", "cdn:rocket", "custom:", ""} {
		if _, err := bridge.SetIconPreferences(protocol.IconSetMaterialSymbols, map[string]string{"send": spec}); err == nil {
			t.Fatalf("畸形覆盖 %q 应显式失败", spec)
		}
	}
	if _, statErr := os.Stat(path); statErr == nil {
		t.Fatal("显式失败时不得落盘")
	}
}

// 自定义图标名不得逃出用户数据根。
func TestSetIconPreferencesRejectsCustomPathEscape(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "gui-icon-preferences.json")
	bridge := newIconBridge(t, path)

	for _, spec := range []string{"custom:../evil", "custom:a/b", "custom:.."} {
		if _, err := bridge.SetIconPreferences(protocol.IconSetBuiltIn, map[string]string{"send": spec}); err == nil {
			t.Fatalf("路径逃逸 %q 应显式失败", spec)
		}
	}
	if _, statErr := os.Stat(path); statErr == nil {
		t.Fatal("显式失败时不得落盘")
	}
}

// 自定义图标指向不存在 → 显式降级（status + note），图标集本身照常生效。
func TestCustomIconMissingFileDegrades(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	path := filepath.Join(dir, "gui-icon-preferences.json")
	bridge := newIconBridge(t, path)

	got, err := bridge.SetIconPreferences(protocol.IconSetMaterialSymbols, map[string]string{"send": "custom:ghost"})
	if err != nil {
		t.Fatalf("文件缺失是降级不是失败: %v", err)
	}
	if got.Set != protocol.IconSetMaterialSymbols {
		t.Fatalf("图标集应照常生效: %+v", got)
	}
	override, ok := got.Overrides["send"]
	if !ok {
		t.Fatal("覆盖项应出现在读面")
	}
	if override.Status != protocol.IconOverrideStatusMissing {
		t.Fatalf("缺失文件应标记 missing，得到 %q", override.Status)
	}
	if override.SVG != "" {
		t.Fatal("缺失文件不得带 SVG 正文")
	}
	if !strings.Contains(override.Note, "ghost") {
		t.Fatalf("note 应点名缺失的文件: %q", override.Note)
	}
}

// 自定义 SVG 必须过安全校验：脚本、事件属性、外链一律 invalid。
func TestCustomIconRejectsUnsafeSVG(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	path := filepath.Join(dir, "gui-icon-preferences.json")
	if err := os.MkdirAll(filepath.Join(dir, "icons"), 0o755); err != nil {
		t.Fatal(err)
	}
	bridge := newIconBridge(t, path)

	unsafe := map[string]string{
		"script":  `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24"><script>alert(1)</script></svg>`,
		"onload":  `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" onload="alert(1)"><path d="M0 0h24"/></svg>`,
		"href":    `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24"><a href="https://example.com"><path d="M0 0h24"/></a></svg>`,
		"foreign": `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24"><foreignObject><div>x</div></foreignObject></svg>`,
		"notsvg":  `hello world`,
	}
	for name, body := range unsafe {
		if err := os.WriteFile(filepath.Join(dir, "icons", name+".svg"), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
		got, err := bridge.SetIconPreferences(protocol.IconSetBuiltIn, map[string]string{"send": "custom:" + name})
		if err != nil {
			t.Fatalf("%s: 不安全 SVG 是降级不是写失败: %v", name, err)
		}
		override := got.Overrides["send"]
		if override.Status != protocol.IconOverrideStatusInvalid {
			t.Fatalf("%s: 应标记 invalid，得到 %q", name, override.Status)
		}
		if override.SVG != "" {
			t.Fatalf("%s: 不安全 SVG 不得下发正文", name)
		}
	}
}

// 合法单根 SVG 原样下发，供前端内联渲染。
func TestCustomIconServesSafeSVG(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	path := filepath.Join(dir, "gui-icon-preferences.json")
	if err := os.MkdirAll(filepath.Join(dir, "icons"), 0o755); err != nil {
		t.Fatal(err)
	}
	body := `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24"><path d="M4 12h16"/></svg>`
	if err := os.WriteFile(filepath.Join(dir, "icons", "logo.svg"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	bridge := newIconBridge(t, path)

	got, err := bridge.SetIconPreferences(protocol.IconSetBuiltIn, map[string]string{"send": "custom:logo"})
	if err != nil {
		t.Fatal(err)
	}
	override := got.Overrides["send"]
	if override.Status != protocol.IconOverrideStatusOK || override.SVG != body {
		t.Fatalf("合法 SVG 应原样下发: %+v", override)
	}
}

// 落盘正文自解释：写 → 读回一致。
func TestIconPreferencesRoundTrip(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "nested", "gui-icon-preferences.json")
	bridge := newIconBridge(t, path)

	if _, err := bridge.SetIconPreferences(protocol.IconSetMaterialSymbols, map[string]string{
		"send":     "material-symbols:rocket_launch",
		"terminal": "builtin:terminal",
	}); err != nil {
		t.Fatal(err)
	}

	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("应已落盘: %v", err)
	}
	if !strings.Contains(string(raw), `"set": "material-symbols"`) {
		t.Fatalf("落盘正文应自解释: %s", raw)
	}

	back, err := bridge.IconPreferences()
	if err != nil {
		t.Fatal(err)
	}
	if back.Set != protocol.IconSetMaterialSymbols {
		t.Fatalf("读回图标集不符: %+v", back)
	}
	if back.Overrides["send"].Status != protocol.IconOverrideStatusOK {
		t.Fatalf("非 custom 覆盖应恒为 ok: %+v", back.Overrides["send"])
	}
	if back.Overrides["terminal"].Spec != "builtin:terminal" {
		t.Fatalf("读回覆盖规格不符: %+v", back.Overrides["terminal"])
	}
}

// 宿主没给落盘路径（浏览器预览 / 未接线）：写是 no-op，读回内置默认，都不报错。
func TestBridgeIconPreferencesWithoutPathIsDefault(t *testing.T) {
	t.Parallel()
	bridge, err := NewBridge(newFakeApplication().deps(), Options{Title: "Seelex Test"})
	if err != nil {
		t.Fatal(err)
	}
	got, err := bridge.SetIconPreferences(protocol.IconSetMaterialSymbols, nil)
	if err != nil {
		t.Fatalf("无落盘路径应静默成功: %v", err)
	}
	if got.Set != protocol.IconSetMaterialSymbols {
		t.Fatalf("无落盘路径时内存档位仍应生效: %+v", got)
	}
}
