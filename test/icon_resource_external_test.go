package test

import (
	"strings"
	"testing"
)

// icon_resource_external_test.go 是 B 类（运行期可替换）图标资源的仓库级门禁。
//
// A 类（exe 自身图标）由 test/icon_resource_test.go 钉：那条链只能链接期注入，
// 改法固定为"改 gui/icons/seelex-logo.png + 跑 scripts/make-icon.sh"。
// 本文件钉 B 类的三件事：
//  1. 两处托盘（GUI 自带托盘 + hub 常驻托盘）都**不再**吃第三方内嵌图标；
//  2. 两处托盘走**同一份**解析实现（同一判据只许一处，AGENTS.md §8.3）；
//  3. "怎么换图标"在三份文档里都写得出（A 类换法 + B 类外置目录/环境变量）。

// TestNoThirdPartyEmbeddedTrayIcon —— D1/D2：托盘图标必须脱离
// github.com/energye/systray/icon 的内嵌字节，且两处共用 icons.ResolveTray。
func TestNoThirdPartyEmbeddedTrayIcon(t *testing.T) {
	t.Parallel()

	for _, path := range []string{"gui/tray_systray.go", "boot/hubapp/tray.go"} {
		source := readRepoFile(t, path)
		if strings.Contains(source, "energye/systray/icon") {
			t.Errorf("%s 仍引用第三方内嵌图标 github.com/energye/systray/icon："+
				"托盘图标运行期不可替换；改用 internal/brandicons 的 brandicons.ResolveTray", path)
		}
		if !strings.Contains(source, "brandicons.ResolveTray") {
			t.Errorf("%s 没有调用 brandicons.ResolveTray：两处托盘必须共用同一份解析实现", path)
		}
	}
}

// TestIconReplacementIsDocumented —— D6：A/B 分界与换法必须写在文档里。
func TestIconReplacementIsDocumented(t *testing.T) {
	t.Parallel()

	readme := readRepoFile(t, "README.md")
	for _, token := range []string{"scripts/make-icon.sh", "gui/icons/seelex-logo.png", "SEELEX_ICON_DIR", "tray.ico"} {
		if !strings.Contains(readme, token) {
			t.Errorf("README.md 缺少 %q：使用者要知道 A 类怎么换、B 类放哪里", token)
		}
	}

	guiReadme := readRepoFile(t, "gui/README.md")
	for _, token := range []string{"SEELEX_ICON_DIR", "tray.ico"} {
		if !strings.Contains(guiReadme, token) {
			t.Errorf("gui/README.md 缺少 %q：外置图标目录的解析口径属于 gui 侧事实", token)
		}
	}

	scriptsReadme := readRepoFile(t, "scripts/README.md")
	for _, token := range []string{"make-icon.sh", "gui/icons/seelex-logo.png"} {
		if !strings.Contains(scriptsReadme, token) {
			t.Errorf("scripts/README.md 缺少 %q：图标再生成的唯一入口要说清", token)
		}
	}
}
