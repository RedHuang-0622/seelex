//go:build gui

package gui

import (
	"io/fs"
	"os"
	"path/filepath"
	"testing"
	"testing/fstest"
)

// TestFrontendOverlayPrefersExternalVendor 钉住瘦身后的资源边界：
// 核心前端仍从内嵌 FS 读取，大 vendor 文件从发行包外部目录覆盖读取。
func TestFrontendOverlayPrefersExternalVendor(t *testing.T) {
	base := fstest.MapFS{
		"index.html":            &fstest.MapFile{Data: []byte("embedded")},
		"vendor/pico.min.css":   &fstest.MapFile{Data: []byte("embedded-pico")},
		"vendor/mermaid/absent": &fstest.MapFile{Data: []byte("embedded-placeholder")},
	}
	external := fstest.MapFS{
		"vendor/mermaid/mermaid.min.js": &fstest.MapFile{Data: []byte("external-mermaid")},
		"vendor/pico.min.css":           &fstest.MapFile{Data: []byte("external-pico")},
	}
	overlay := frontendOverlayFS{base: base, externals: []fs.FS{external}}

	if data, err := fs.ReadFile(overlay, "index.html"); err != nil || string(data) != "embedded" {
		t.Fatalf("core asset = %q/%v, want embedded", data, err)
	}
	if data, err := fs.ReadFile(overlay, "vendor/mermaid/mermaid.min.js"); err != nil || string(data) != "external-mermaid" {
		t.Fatalf("vendor asset = %q/%v, want external", data, err)
	}
	if data, err := fs.ReadFile(overlay, "vendor/pico.min.css"); err != nil || string(data) != "external-pico" {
		t.Fatalf("placeholder vendor asset = %q/%v, want external", data, err)
	}
}

// TestLocateFrontendVendorHonorsPackagedLayout 验证发行目录布局：
// SEELEX_FRONTEND_DIR/vendor/mermaid/mermaid.min.js 是完整性探针。
func TestLocateFrontendVendorHonorsPackagedLayout(t *testing.T) {
	root := t.TempDir()
	mermaid := filepath.Join(root, "vendor", "mermaid")
	if err := os.MkdirAll(mermaid, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(mermaid, "mermaid.min.js"), []byte("ok"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("SEELEX_FRONTEND_DIR", root)
	if got := locateFrontendVendor(); got != filepath.Clean(root) {
		t.Fatalf("locateFrontendVendor = %q, want %q", got, filepath.Clean(root))
	}
}

// TestFrontendOverlayPrefersExternalBrandAssets —— D3：品牌图与主题资源可外置覆盖。
func TestFrontendOverlayPrefersExternalBrandAssets(t *testing.T) {
	base := fstest.MapFS{
		"index.html":             &fstest.MapFile{Data: []byte("embedded")},
		"assets/seelex-logo.png": &fstest.MapFile{Data: []byte("embedded-logo")},
		"themes/cold-mist.css":   &fstest.MapFile{Data: []byte("embedded-theme")},
	}
	external := fstest.MapFS{
		"assets/seelex-logo.png": &fstest.MapFile{Data: []byte("external-logo")},
		"themes/cold-mist.css":   &fstest.MapFile{Data: []byte("external-theme")},
	}
	overlay := frontendOverlayFS{base: base, externals: []fs.FS{external}}

	if data, err := fs.ReadFile(overlay, "assets/seelex-logo.png"); err != nil || string(data) != "external-logo" {
		t.Fatalf("品牌图 = %q/%v, want external", data, err)
	}
	if data, err := fs.ReadFile(overlay, "themes/cold-mist.css"); err != nil || string(data) != "external-theme" {
		t.Fatalf("主题 = %q/%v, want external", data, err)
	}
	if data, err := fs.ReadFile(overlay, "index.html"); err != nil || string(data) != "embedded" {
		t.Fatalf("核心文件被外置根夺走 = %q/%v", data, err)
	}
}

// TestFrontendOverlayFallsBackToEmbeddedBrand —— D4：外置只放了一部分时，
// 缺的那部分必须回落到内嵌（不许因为外置不全就整目录变空）。
func TestFrontendOverlayFallsBackToEmbeddedBrand(t *testing.T) {
	base := fstest.MapFS{
		"assets/seelex-logo.png": &fstest.MapFile{Data: []byte("embedded-logo")},
		"themes/cold-mist.css":   &fstest.MapFile{Data: []byte("embedded-theme")},
	}
	external := fstest.MapFS{
		"assets/seelex-logo.png": &fstest.MapFile{Data: []byte("external-logo")},
	}
	overlay := frontendOverlayFS{base: base, externals: []fs.FS{external}}

	if data, err := fs.ReadFile(overlay, "themes/cold-mist.css"); err != nil || string(data) != "embedded-theme" {
		t.Fatalf("外置缺失的主题必须回落内嵌，实际 = %q/%v", data, err)
	}
	if info, err := fs.Stat(overlay, "themes/cold-mist.css"); err != nil || info.IsDir() {
		t.Fatalf("Stat 也必须能落到内嵌：%v", err)
	}
}

// TestFrontendOverlayDirListingUnionsExternalAndEmbedded —— D4：目录列举是并集，
// 外置优先、内嵌补齐；"外置独占"会把内嵌同目录文件整体隐藏成白屏。
func TestFrontendOverlayDirListingUnionsExternalAndEmbedded(t *testing.T) {
	base := fstest.MapFS{
		"assets/a.png": &fstest.MapFile{Data: []byte("embedded-a")},
		"assets/b.png": &fstest.MapFile{Data: []byte("embedded-b")},
	}
	external := fstest.MapFS{
		"assets/a.png": &fstest.MapFile{Data: []byte("external-a")},
	}
	overlay := frontendOverlayFS{base: base, externals: []fs.FS{external}}

	entries, err := fs.ReadDir(overlay, "assets")
	if err != nil {
		t.Fatalf("ReadDir assets: %v", err)
	}
	seen := map[string]int{}
	for _, entry := range entries {
		seen[entry.Name()]++
	}
	if seen["a.png"] != 1 || seen["b.png"] != 1 {
		t.Fatalf("并集列举 = %v，want a 与 b 各一次（外置优先 + 内嵌补齐，不重复）", seen)
	}
	if data, err := fs.ReadFile(overlay, "assets/a.png"); err != nil || string(data) != "external-a" {
		t.Fatalf("并集里的同名文件必须取外置那份 = %q/%v", data, err)
	}
}

// TestLocateFrontendBrandHonorsExplicitRoot —— 只放品牌图（没有 vendor）的外置根
// 也必须能被找到，否则"替换一张图"这件事根本不会发生。
func TestLocateFrontendBrandHonorsExplicitRoot(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "assets"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "assets", "seelex-logo.png"), []byte("ok"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("SEELEX_FRONTEND_DIR", root)
	if got := locateFrontendBrand(); got != filepath.Clean(root) {
		t.Fatalf("locateFrontendBrand = %q, want %q", got, filepath.Clean(root))
	}
}
