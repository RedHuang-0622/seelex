package test

// tui_mono_legacy_gate_test.go —— W8 第二步的门禁：**TUI 的两条 mono 入口不许回来**。
//
// 这一格要钉的不是"split 能不能起"（`test/split_frontend_process_test.go` 用真进程
// 证明过），而是"mono 的 TUI 装配**不可能**悄悄长回来"：
//
//	删掉的两条是 `tuiLocalDependencies`（TUI 进进程内装配的那十一行 owner 表）与
//	`SEELEX_TUI_HUB` 开关（"这次启动要不要连板子"）。只要它俩之一回来，
//	TUI 就又有了第二条装配路；而**用例仍会全绿**（两条路都能跑通），
//	"用户按键落到哪张表"就只能靠读代码。
//
// 三条：
//  1. Go 文件的**代码面**不得再出现这两个标识符——AST 直读：标识符名与字符串字面量
//     都算（`os.Getenv("SEELEX_TUI_HUB")` 那种"只剩一个字符串"的写法同样命中），
//     注释不算（注释要能讲清"删了什么、为什么删"，禁它只会把说明赶到文档里）；
//  2. `scripts/**` 与 `.githooks/**` 下的 `*.sh|*.ps1` 走文本扫描（脚本没法 AST，
//     而且环境变量在那里就是代码）；
//  3. 判据不许空转：把带标识符的合成源码喂给**同一个**谓词必须报命中（变异自证），
//     且必检清单里的文件不在盘上必须红（扫描面不许悄悄变窄）。
//
// 扫描面**不含** `docs/**` 与 `stage/**`：它们是当时的记录与发布快照，改它们等于
// 伪造成历史。代码面必须干净，历史面保持原样——这条分工写在这里，是为了下一个人
// "顺手把 docs 也扫一遍"时先看到理由。
//
// 标识符在源码里是拼接出来的（`"SEELEX_TUI" + "_HUB"`）：否则本文件自己就会命中。
// "门禁文件是合法例外"这类例外越少越好——例外一多，门禁就开始骗人。

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// legacyTUIMonoMarkers 是被删除的 mono 入口与客户端伪 Hub 标识符（拼接写法见文件头）。
func legacyTUIMonoMarkers() []string {
	return []string{
		"SEELEX_TUI" + "_HUB",
		"tuiLocal" + "Dependencies",
		"TUI" + "Hub",
		"Dial" + "TUI" + "Hub",
		"TUI" + "Hub" + "Options",
		"TUI" + "Hub" + "DialOptions",
	}
}

// legacyTUIMonoSkipDirs 是不进扫描面的目录：依赖、版本库、构建产物、临时区、历史快照。
//
// `docs`/`stage` 的排除口径见文件头的说明。
var legacyTUIMonoSkipDirs = map[string]bool{
	".git":         true,
	"vendor":       true,
	"dist":         true,
	"stage":        true,
	"docs":         true,
	"tmp":          true,
	"_tmp":         true,
	"_scratch":     true,
	"_logs":        true,
	".tmp":         true,
	".seelex":      true,
	"node_modules": true,
}

// legacyTUIMonoScanned 是"扫到就算进过面"的必检文件：门禁的覆盖面本身要有判据，
// 否则一条路径写错（改名、挪目录）就变成"零命中 = 绿"。
var legacyTUIMonoScanned = []string{
	// 必检清单跟着代码走：boot/monoapp/frontend_tui.go 已随 2026-11-08 mono 前端
	// 退役删除；boot/monoapp/frontend.go 与 infra/mono/main.go 已随 2026-11-21
	// mono 产物退役删除，不再必检。TUI 驱动形态入口的现 owner 是 boot 根 compat
	// 面（M1 标签矩阵随 frontendapp_compat_nogui.go → frontendapp_compat_tui.go
	// 重命名且门改 `tui`）。
	"boot/frontendapp_compat_tui.go",
	"boot/frontendapp/entry/split_frontend_tui.go",
	"boot/frontendapp/entry/split_frontend_gui.go",
	"boot/frontendapp/entry/split_headless.go",
	"boot/supervisorapp/residency.go",
	"tui/driver_client.go",
	"headless/driver_deps.go",
	"scripts/start.sh",
}

// legacyTUIMonoGoRefs 是 Go 代码面的**唯一**谓词：给定一个源文件，返回代码里
// （标识符名 / 字符串字面量）出现的被删标识符。
//
// 注释在 `parser.ParseFile` 的默认模式里就不进 AST，所以"注释讲历史"与"代码复活
// 入口"被这个谓词自然分开——不需要另一份"允许例外"的名单。
func legacyTUIMonoGoRefs(path string, source []byte) ([]string, error) {
	file, err := parser.ParseFile(token.NewFileSet(), path, source, 0)
	if err != nil {
		return nil, err
	}
	markers := legacyTUIMonoMarkers()
	var hits []string
	ast.Inspect(file, func(node ast.Node) bool {
		switch one := node.(type) {
		case *ast.Ident:
			for _, marker := range markers {
				if one.Name == marker {
					hits = append(hits, "标识符 "+marker)
					break
				}
			}
		case *ast.BasicLit:
			if one.Kind != token.STRING {
				return true
			}
			value, unquoteErr := strconv.Unquote(one.Value)
			if unquoteErr != nil {
				return true
			}
			for _, marker := range markers {
				if strings.Contains(value, marker) {
					hits = append(hits, "字符串字面量 "+marker)
					break
				}
			}
		}
		return true
	})
	return hits, nil
}

// legacyTUIMonoScriptHits 是脚本面的谓词：文本扫描（脚本没有 AST）。
func legacyTUIMonoScriptHits(text string) []string {
	var hits []string
	for index, line := range strings.Split(text, "\n") {
		for _, marker := range legacyTUIMonoMarkers() {
			if strings.Contains(line, marker) {
				hits = append(hits, fmt.Sprintf("第 %d 行命中 %s", index+1, marker))
				break
			}
		}
	}
	return hits
}

// legacyTUIMonoScan 扫代码面，返回 相对路径 → 命中说明。
func legacyTUIMonoScan(t *testing.T) map[string][]string {
	t.Helper()

	found := make(map[string][]string)
	walkErr := filepath.WalkDir(".", func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			if legacyTUIMonoSkipDirs[entry.Name()] {
				return filepath.SkipDir
			}
			return nil
		}
		relative := strings.TrimPrefix(filepath.ToSlash(path), "./")
		content, readErr := os.ReadFile(path)
		if readErr != nil {
			return fmt.Errorf("读 %s: %w", path, readErr)
		}
		switch strings.ToLower(filepath.Ext(entry.Name())) {
		case ".go":
			hits, parseErr := legacyTUIMonoGoRefs(path, content)
			if parseErr != nil {
				return fmt.Errorf("解析 %s: %w", path, parseErr)
			}
			if len(hits) > 0 {
				found[relative] = hits
			}
		case ".sh", ".ps1":
			if hits := legacyTUIMonoScriptHits(string(content)); len(hits) > 0 {
				found[relative] = hits
			}
		}
		return nil
	})
	if walkErr != nil {
		t.Fatalf("扫描代码面: %v", walkErr)
	}
	return found
}

// TestTUIMonoLegacyIdentifiersAreGone 是第 1、2 条：两个标识符不许出现在代码面。
func TestTUIMonoLegacyIdentifiersAreGone(t *testing.T) {
	t.Parallel()

	for file, hits := range legacyTUIMonoScan(t) {
		t.Errorf("%s 又出现了已退场的 TUI Hub/mono 标识符：%v——这些标识符已删除："+
			"TUI 没有进程内装配表、也没有\"要不要连板子\"的开关，它的形态是 split（`-topology=split -frontend=tui`）。"+
			"客户端能力在 tui.DriverClient；application/hub 是唯一 hub。"+
			"要恢复 mono 的 TUI，先改这条门禁并写清为什么需要第二条装配路", file, hits)
	}
}

// TestTUIMonoLegacyGateIsNotVacuous 是第 3 条的前一半：同一个谓词对带标识符的源码必须报命中。
func TestTUIMonoLegacyGateIsNotVacuous(t *testing.T) {
	t.Parallel()

	goCases := []struct {
		name string
		code string
		want int
	}{
		{"干净的一段（今天的 boot/frontend_tui.go 就长这样）", `package boot

func TUIDriverModel(stateDir string) error {
	return attachSplitTUI(stateDir)
}`, 0},
		{"加回进程内装配表（标识符）", `package boot

func tuiLocal` + `Dependencies() {}`, 1},
		{"加回开关判定（只剩一个字符串也要抓到）", `package boot

import "os"

func tuiDriverMode() bool { return os.Getenv("SEELEX_TUI` + `_HUB") == "1" }`, 1},
		{"两条都加回", `package boot

var enable = "SEELEX_TUI` + `_HUB"
var table = tuiLocal` + `Dependencies`, 2},
		{"加回客户端伪 Hub", `package boot

type TUI` + `Hub struct{}`, 1},
		{"只出现在注释里：不算（注释要能讲历史）", `package boot

// W8 第二步删掉了 tuiLocal` + `Dependencies 与 SEELEX_TUI` + `_HUB。
func TUIDriverModel() {}`, 0},
	}
	for _, one := range goCases {
		hits, err := legacyTUIMonoGoRefs("synthetic.go", []byte(one.code))
		if err != nil {
			t.Fatalf("%s：合成源码不可解析: %v", one.name, err)
		}
		if len(hits) != one.want {
			t.Fatalf("%s：判出 %d 处命中（%v），期望 %d 处", one.name, len(hits), hits, one.want)
		}
	}

	script := "say \"ok\"\nSEELEX_TUI" + "_HUB=1 ./seelex_tui\n"
	if hits := legacyTUIMonoScriptHits(script); len(hits) != 1 {
		t.Fatalf("脚本面谓词没抓到环境变量赋值：%v", hits)
	}
}

// TestTUIMonoLegacyScanCoversTheCodeFace 是第 3 条的后一半：扫描面必须真的覆盖到该扫的文件。
//
// 为什么这条不是废话：跳过表或扩展名判据只要挑错一个，上面那条用例就变成
// "零命中 = 绿"——判据自己空转是这类门禁最常见的死法。
func TestTUIMonoLegacyScanCoversTheCodeFace(t *testing.T) {
	t.Parallel()

	for _, relative := range legacyTUIMonoScanned {
		path := filepath.FromSlash(relative)
		if _, statErr := os.Stat(path); statErr != nil {
			t.Fatalf("%s 不在：门禁的必检清单跟着代码走，文件改名/挪位就该在这里红", relative)
		}
		dir := filepath.Dir(path)
		for {
			base := filepath.Base(dir)
			if legacyTUIMonoSkipDirs[base] {
				t.Fatalf("%s 所在目录 %q 在跳过表里：门禁扫不到它", relative, base)
			}
			parent := filepath.Dir(dir)
			if parent == dir || dir == "." {
				break
			}
			dir = parent
		}
	}
}
