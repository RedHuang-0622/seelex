package gui

import (
	"os"
	"strings"
	"testing"
)

// dot_wiring_test.go —— Dot 管理面板必须在嵌入前端里真的接起来（v26）。
//
// 三断言口径与 team_board_wiring_test.go 同款：
//   - 渲染件被真的 import 并被调用；
//   - index.html 有导航与落点；
//   - 桥面真的暴露（Wails Bind 是整体绑定，方法存在即可反射调用）。
//
// Dot 面板**不走快照键**（pull 式：打开/变更后主动刷新），所以这里没有
// snapshot-shape 的第四断言——刻意没有，别"顺手"补一个不存在的键。

func TestEmbeddedDotPanelWiring(t *testing.T) {
	t.Parallel()
	read := func(path string) string {
		t.Helper()
		content, err := embeddedFrontend.ReadFile(path)
		if err != nil {
			t.Fatalf("embedded frontend %s: %v", path, err)
		}
		return string(content)
	}
	app := read("frontend/dist/app.js")
	index := read("frontend/dist/index.html")
	view := read("frontend/dist/dot-view.js")

	// ① 渲染件被真的 import 与调用（app.js 只做接线）。
	if !strings.Contains(app, `from "./dot-view.js"`) {
		t.Fatal("app.js 必须从 ./dot-view.js 引入 Dot 渲染件")
	}
	if !strings.Contains(app, "renderDots(") || !strings.Contains(app, "refreshDotPanel()") {
		t.Fatal("app.js 必须调用 renderDots/refreshDotPanel")
	}
	if !strings.Contains(app, `invoke("DotBoard"`) || !strings.Contains(app, "renderDotBoard(") {
		t.Fatal("app.js 必须接任务运行看板（DotBoard 桥 + renderDotBoard 渲染件）")
	}
	if !strings.Contains(app, `invoke("DotPointers"`) || !strings.Contains(app, "renderDotPointers(") {
		t.Fatal("app.js 必须接 Dot 指针列表（DotPointers 桥 + renderDotPointers 渲染件）")
	}
	// 工作台（2026-11-21）：主区顶部任务进程条真的接起来——渲染件、节流同步、
	// 行点击跳会话（复用 resumeSessionFromList 切换骨架）三件都在。
	if !strings.Contains(app, "renderDotTaskStrip(") || !strings.Contains(app, "syncDotTaskStrip(") {
		t.Fatal("app.js 必须接主区任务进程条（renderDotTaskStrip + syncDotTaskStrip）")
	}
	if !strings.Contains(app, `renderDots(filtered, pinnedLimit, dotPanelSelectedID)`) {
		t.Fatal("app.js 必须按选中态渲染 masteragent 分组列表（renderDots 三参）")
	}
	if !strings.Contains(app, "resumeSessionFromList") || !strings.Contains(app, `data-jump-session`) {
		t.Fatal("app.js 必须把任务行/master 行的 data-jump-session 接到会话切换骨架")
	}
	// ② index.html 有导航与页面落点（含主区进程条落点）。
	for _, want := range []string{
		`data-left-page="dots"`,
		`id="left-page-dots"`,
		`id="dot-view"`,
		`id="new-dot"`,
		`id="dot-task-strip"`,
	} {
		if !strings.Contains(index, want) {
			t.Fatalf("index.html 缺 %s", want)
		}
	}
	// ③ 渲染件暴露的形状函数存在（纯函数面板：build*Spec 是表单 → 入参的唯一形状）。
	for _, want := range []string{"export function renderDots(", "export function buildDotCreateSpec(", "export function buildDotBindSpec(", "export function renderDotBoard(", "export function renderDotTaskStrip(", "export function renderDotPointers("} {
		if !strings.Contains(view, want) {
			t.Fatalf("dot-view.js 缺 %s", want)
		}
	}
	// ④ 防裸 id：渲染件不输出原始 DotID（展示名遮蔽；channel/master 有截断展示）。
	if strings.Contains(view, "master_session_ref.session_id}") && !strings.Contains(view, "slice(0, 10)") {
		t.Fatal("master 会话 id 未做遮蔽展示（防裸 id 回归）")
	}
}

// TestDotBridgeSurface —— 桥面七件事真的在（列表 + 六个显式写 op）。
func TestDotBridgeSurface(t *testing.T) {
	t.Parallel()
	source := func(path string) string {
		t.Helper()
		content, err := embeddedFrontend.ReadFile(path)
		if err != nil {
			t.Fatalf("embedded frontend %s: %v", path, err)
		}
		return string(content)
	}
	app := source("frontend/dist/app.js")
	for _, want := range []string{
		`invoke("DotList")`, `invoke("DotCreate"`, `invoke("DotDelete"`,
		`invoke("DotBindChannel"`, `invoke("DotStart"`, `invoke("DotStop"`,
	} {
		if !strings.Contains(app, want) {
			t.Fatalf("app.js 缺桥调用 %s", want)
		}
	}
	// Go 侧桥方法存在（Wails Bind 是整体绑定：方法在，前端即可反射调用）。
	bridgeSource, err := os.ReadFile("bridge_dots.go")
	if err != nil {
		t.Fatalf("读 bridge_dots.go: %v", err)
	}
	for _, method := range []string{
		"func (bridge *Bridge) DotList(",
		"func (bridge *Bridge) DotCreate(",
		"func (bridge *Bridge) DotDelete(",
		"func (bridge *Bridge) DotBindChannel(",
		"func (bridge *Bridge) DotUnbindChannel(",
		"func (bridge *Bridge) DotStart(",
		"func (bridge *Bridge) DotStop(",
		"func (bridge *Bridge) DotBoard(",
		"func (bridge *Bridge) DotPointers(",
		"func (bridge *Bridge) DotSessionEnd(",
		"func (bridge *Bridge) DotSessionDelete(",
		"func (bridge *Bridge) DotShare(",
		"func (bridge *Bridge) DotRevoke(",
	} {
		if !strings.Contains(string(bridgeSource), method) {
			t.Fatalf("gui 桥缺 %s", method)
		}
	}
}
