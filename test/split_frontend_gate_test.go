package test

// split_frontend_gate_test.go —— W8 第一步的门禁：**split 入口不装配引擎**。
//
// 这一格要钉的不是"split 能不能起"（那由 `test/split_frontend_process_test.go`
// 用真进程证明），而是"它的实现里**不可能**装着引擎"：
//
//	split 的全部意义是"关掉前端不影响会话"。只要 `boot/split_*.go` 里出现一行
//	`application/assembly` 或 `store` 的 import，前端进程就又能自己装配 owner 了，
//	而**用例仍会全绿**（因为它跑得通）——这正是最需要机器判据的一类退化。
//
// 三条：
//  1. `boot/split_frontend.go` / `boot/split_frontend_tui.go` / `boot/split_frontend_gui.go`
//     的 import 里不得出现 application / backend / store 层（AST 直读，不看注释）；
//  2. `main.go` 必须在 `boot.Run` **之前**分流 split（源码顺序判据：装配根只许在
//     mono 那条路上被调用）；
//  3. 判据本身不许空转：把一条违禁 import 喂给同一个谓词必须被判违（变异自证）。

import (
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// splitEntryFiles 是 split 形态的实现面（入口 + 前端装配）。
var splitEntryFiles = []string{
	"boot/frontendapp/entry/split_frontend.go",
	"boot/frontendapp/entry/split_frontend_tui.go",
	"boot/frontendapp/entry/split_frontend_gui.go",
	"boot/frontendapp/entry/split_headless.go",
	"boot/frontendapp/entry/split_tui_dependencies.go",
	"boot/frontendapp/driver_ports.go",
	"boot/frontendapp/split_driver_ports.go",
	"boot/frontendapp/tui_dial.go",
}

// splitForbiddenPrefixes 是 split 入口**不得**依赖的层：引擎装配根、引擎实现、存储。
//
// 注意 `application/assembly/componentgraph` 也在这个前缀里：split 入口不需要
// 任何 Components 表——它装的是驱动端口，不是 owner。要一份装配表，说明引擎又回来了。
var splitForbiddenPrefixes = []string{
	"github.com/RedHuang-0622/seelex/application",
	"github.com/RedHuang-0622/seelex/backend",
	"github.com/RedHuang-0622/seelex/store",
	"github.com/RedHuang-0622/seelex/internal/host",
}

// splitForbiddenImports 是判据的**唯一**实现：给定一组 import 路径，返回违禁的那些。
//
// 单独成函数是为了第 3 条（变异自证）能用同一个谓词跑一条合成输入——
// 判据与自证共用一份逻辑，而不是各写一遍。
func splitForbiddenImports(imports []string) []string {
	var violations []string
	for _, imported := range imports {
		for _, prefix := range splitForbiddenPrefixes {
			if imported == prefix || strings.HasPrefix(imported, prefix+"/") {
				violations = append(violations, imported)
				break
			}
		}
	}
	return violations
}

// TestSplitEntryFilesStayOutOfOwnerLayers 是第 1 条：split 入口的 import 不碰 owner 层。
func TestSplitEntryFilesStayOutOfOwnerLayers(t *testing.T) {
	t.Parallel()

	checked := 0
	for _, relative := range splitEntryFiles {
		path := filepath.FromSlash(relative)
		if _, statErr := os.Stat(path); statErr != nil {
			t.Fatalf("%s 不在：split 入口是这一格的主体，它消失必须让本门禁红", relative)
		}
		file, parseErr := parser.ParseFile(token.NewFileSet(), path, nil, parser.ImportsOnly)
		if parseErr != nil {
			t.Fatalf("解析 %s: %v", relative, parseErr)
		}
		imports := make([]string, 0, len(file.Imports))
		for _, imported := range file.Imports {
			spec, unquoteErr := strconv.Unquote(imported.Path.Value)
			if unquoteErr != nil {
				t.Fatalf("%s 的 import 字面量 %s 不可解: %v", relative, imported.Path.Value, unquoteErr)
			}
			imports = append(imports, spec)
		}
		if violations := splitForbiddenImports(imports); len(violations) > 0 {
			t.Errorf("%s import 了 %v：split 入口不得依赖应用层/引擎/存储——"+
				"前端进程里一旦能装配 owner，「关掉前端不影响会话」就不再是结构事实", relative, violations)
		}
		checked++
	}
	if checked != len(splitEntryFiles) {
		t.Fatalf("只检查了 %d/%d 个 split 入口文件", checked, len(splitEntryFiles))
	}
}

// TestMainRoutesSplitBeforeAssembling 是第 2 条：入口必须先分辨拓扑再装配。
func TestMainRoutesSplitBeforeAssembling(t *testing.T) {
	t.Parallel()

	source, readErr := os.ReadFile("main.go")
	if readErr != nil {
		t.Fatalf("读 main.go: %v", readErr)
	}
	text := string(source)
	splitAt := strings.Index(text, "supervisorapp.SplitServe(")
	runAt := strings.Index(text, "monoapp.Run(monoapp.Options{")
	if splitAt < 0 {
		t.Fatalf("main.go 没有调用 supervisorapp.SplitServe：split 形态无处可去")
	}
	if runAt < 0 {
		t.Fatalf("main.go 没有装配根调用（monoapp.Run）：本判据的参照点没了，先看是不是入口改名了")
	}
	if splitAt > runAt {
		t.Fatalf("main.go 里 boot.SplitServe 出现在 monoapp.Run 之后：split 会先把引擎装配起来再说自己不用它")
	}
}

// TestSplitGateIsNotVacuous 是第 3 条：把一条违禁 import 喂给同一个谓词，必须被判违。
//
// 变异自证的意思：谁把 `boot/split_frontend.go` 改成 import `application/assembly`，
// 上面那条用例就会红；本用例证明"红"是谓词真的会做的事，而不是一句祝愿。
func TestSplitGateIsNotVacuous(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name    string
		imports []string
		want    int
	}{
		{"干净的一组（split 入口今天真的长这样）", []string{
			"github.com/RedHuang-0622/seelex/driver/port",
			"github.com/RedHuang-0622/seelex/driver/hubclient",
			"github.com/RedHuang-0622/seelex/contract/dto",
			"github.com/RedHuang-0622/seelex/internal/startup",
			"github.com/RedHuang-0622/seelex/tui",
		}, 0},
		{"加回装配根", []string{"github.com/RedHuang-0622/seelex/application/assembly"}, 1},
		{"加回 owner 包", []string{"github.com/RedHuang-0622/seelex/application/input"}, 1},
		{"加回存储", []string{"github.com/RedHuang-0622/seelex/store/root"}, 1},
		{"加回引擎", []string{"github.com/RedHuang-0622/seelex/backend/engine/assemble"}, 1},
		{"加回宿主桥", []string{"github.com/RedHuang-0622/seelex/internal/host"}, 1},
	}
	for _, one := range cases {
		got := len(splitForbiddenImports(one.imports))
		if got != one.want {
			t.Fatalf("%s：判出 %d 条违禁，期望 %d 条", one.name, got, one.want)
		}
	}
}

// ---- GUI 瘦身 M0 红测（docs/2026-11-10-gui-slimming/plan.md）----
//
// 上面的 AST 门禁管“split 入口源码不得 import owner 层”；这里补的是 GUI 瘦身的
// 另一半：gui 标签下 frontend entry 的**闭包**不得回流 TUI/headless 实现——
// import 可以经转发间接回流，闭包判据才钉得住。

// frontendEntryGUIForbiddenRoots 是 gui 标签下 entry 闭包不得携带的前端实现根。
var frontendEntryGUIForbiddenRoots = []string{
	seelexModulePath + "/tui",
	seelexModulePath + "/headless",
}

// TestFrontendEntryGUIBuildExcludesTUIAndHeadless 是 M1 的退出判据。当前红：
// test_facade.go、split_tui_dependencies.go、tui_loop.go 都是无标签生产文件，
// gui 产物闭包含 tui、tui/splash、headless。
func TestFrontendEntryGUIBuildExcludesTUIAndHeadless(t *testing.T) {
	deps := goListDeps(t, seelexModulePath+"/boot/frontendapp/entry", "gui", "desktop", "production")
	offenders := collectForbiddenDeps(deps, frontendEntryGUIForbiddenRoots)
	if len(offenders) > 0 {
		t.Fatalf("gui 标签的 frontendapp/entry 闭包回流 TUI/headless 实现（M1 待切断，方案 docs/2026-11-10-gui-slimming/plan.md）：\n%s",
			strings.Join(offenders, "\n"))
	}
}

// TestTestFacadeNotInGUIProduct 是 M1 的文件级 tripwire：test_facade.go 用生产
// 文件名（无 _test.go 后缀、无构建标签）为包级验收测试搬运 TUI/headless 依赖。
// 要么删除，要么改成真正的测试文件；只要它还在以生产身份 import 这两个包，
// GUI 产物就带着观察者实现。
func TestTestFacadeNotInGUIProduct(t *testing.T) {
	t.Parallel()

	const relative = "boot/frontendapp/entry/test_facade.go"
	path := filepath.FromSlash(relative)
	if _, statErr := os.Stat(path); os.IsNotExist(statErr) {
		return // M1 删除后的期望形态
	}
	file, parseErr := parser.ParseFile(token.NewFileSet(), path, nil, parser.ImportsOnly)
	if parseErr != nil {
		t.Fatalf("解析 %s: %v", relative, parseErr)
	}
	imports := make([]string, 0, len(file.Imports))
	for _, imported := range file.Imports {
		spec, unquoteErr := strconv.Unquote(imported.Path.Value)
		if unquoteErr != nil {
			t.Fatalf("%s 的 import 字面量 %s 不可解: %v", relative, imported.Path.Value, unquoteErr)
		}
		imports = append(imports, spec)
	}
	offenders := collectForbiddenDeps(imports, frontendEntryGUIForbiddenRoots)
	if len(offenders) > 0 {
		t.Fatalf("%s 以生产文件身份 import %v：GUI 产物被塞回 TUI/headless。"+
			"相关测试应移入 entry 包测试文件或专用夹具（M1，方案 docs/2026-11-10-gui-slimming/plan.md）",
			relative, offenders)
	}
}
