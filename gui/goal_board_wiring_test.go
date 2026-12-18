package gui

import (
	"strings"
	"testing"
)

// TestEmbeddedGoalBoardWiring：「目标」子页的面板必须在嵌入前端里真的接起来。
//
// 用户口径（2026-10-03）：看板出来到工作台的「目标」子页——上面是大的 active seq，
// 下面是我发出的最近一次任务（小字），点开出一份内容详情（资源管理器「内容详情」
// 口径）；目标结束（栈上没有 active 帧）就没有看板。
// 用户口径（2026-10-02）：标签的生命周期也归 goal 状态机——目标结束后面板与它的
// 标签（GOAL 徽标 / goal 域 skill chips）一起退场，不靠 skill 激活态（`$goal`
// 一召回就长期为真，用它当判据就是"goal 已经结束了、标签还贴着"）。
//
// 三处缺一，用户看到的就分别是"没有看板"（模块没接）/ "点了没反应"（点击落点没接）/
// "弹窗是空的"（弹窗元素没进 DOM）。这里逐条钉住。
func TestEmbeddedGoalBoardWiring(t *testing.T) {
	t.Parallel()
	script, err := embeddedFrontend.ReadFile("frontend/dist/app.js")
	if err != nil {
		t.Fatalf("embedded frontend app.js: %v", err)
	}
	workbench, err := embeddedFrontend.ReadFile("frontend/dist/page-workbench.js")
	if err != nil {
		t.Fatalf("embedded frontend page-workbench.js: %v", err)
	}
	index, err := embeddedFrontend.ReadFile("frontend/dist/index.html")
	if err != nil {
		t.Fatalf("embedded frontend index.html: %v", err)
	}
	board, err := embeddedFrontend.ReadFile("frontend/dist/goal-board-view.js")
	if err != nil {
		t.Fatalf("embedded frontend goal-board-view.js: %v", err)
	}
	app := string(script)
	workbenchSource := string(workbench)
	boardSource := string(board)

	if !strings.Contains(workbenchSource, `from "./goal-board-view.js"`) ||
		!strings.Contains(workbenchSource, "renderGoalPanel(") ||
		!strings.Contains(app, `from "./goal-board-view.js"`) ||
		!strings.Contains(app, "renderGoalDetail(") {
		t.Fatal("面板/看板必须由 page-workbench.js 经 ./goal-board-view.js 渲染，详情必须由 app.js 经 renderGoalDetail 渲染")
	}
	if !strings.Contains(workbenchSource, `[data-goal-board-open]`) ||
		!strings.Contains(workbenchSource, `emitDetail({ kind: "goal" })`) ||
		!strings.Contains(app, "openGoalDetail()") {
		t.Fatal("看板卡片的点击落点必须经 WORKBENCH_DETAIL_EVENT 接上详情子页（否则点了没反应）")
	}
	for _, id := range []string{"goal-detail-page", "goal-detail-title", "goal-detail-view"} {
		if !strings.Contains(string(index), `id="`+id+`"`) {
			t.Fatalf("缺少目标详情子页元素 %s", id)
		}
	}
	// 关闭入口唯一（2026-12-18）：关页只走右栏页签上的 ×；面板内的 goal-detail-close 已退场。
	if strings.Contains(string(index), `id="goal-detail-close"`) {
		t.Fatal("目标详情页不得再有第二个关闭入口（index.html 不得出现 goal-detail-close）")
	}
	// 看板的两行与详情面：大 active seq / 小字最近输入 / 完整打点流水。
	// 「序号徽标」2026-10-02 抽成组件库件（components.js renderSeqBadge）：goal 看板与
	// 右栏压缩条目共用同一件，所以这里同时钉"看板复用它"与"徽标本体在组件库里"——
	// 只钉 boardSource 里的类名会让"两处各写一份"重新长回来。
	components, err := embeddedFrontend.ReadFile("frontend/dist/components.js")
	if err != nil {
		t.Fatalf("embedded frontend components.js: %v", err)
	}
	for _, want := range []string{"active seq", "renderSeqBadge(", "goal-board-task", "goal-detail-marks", "progress_all"} {
		if !strings.Contains(boardSource, want) {
			t.Fatalf("看板渲染件缺少 %q", want)
		}
	}
	for _, want := range []string{"export function renderSeqBadge", "seq-badge-num", "seq-badge-unit"} {
		if !strings.Contains(string(components), want) {
			t.Fatalf("序号徽标组件（components.js）缺少 %q", want)
		}
	}
	// 席位轮转的三个概念（轮次/座次/断环）不得从门外再爬回来：面板既不渲染它们，
	// 也没有任何写 goal 状态的入口（前端只读，真值在后端）。
	for _, retired := range []string{"current_seat", "round_error", "break_reason", "goal-gov-broken", "goal-gov-error"} {
		if strings.Contains(app, retired) || strings.Contains(workbenchSource, retired) {
			t.Fatalf("席位轮转已退场，app.js / page-workbench.js 不得再引用 %q", retired)
		}
	}
	// 标签的生命周期归 goal 状态机（2026-10-02 现场）：面板不得拿 skill 激活态当
	// 标签判据——`$goal`/`$teamwork` 一召回就长期为真，目标收口归档后 GOAL 徽标与
	// chips 会一直贴着。判据只能是治理视图里"栈上还有 active 帧"。
	if strings.Contains(app, "goal_skill_active") || strings.Contains(workbenchSource, "goal_skill_active") {
		t.Fatal("「目标」面板的标签必须由 goal 状态机（治理视图的 active 帧）驱动，不得由 skill 激活态驱动")
	}
	if strings.Contains(app, "round_steps") || strings.Contains(workbenchSource, "round_steps") {
		t.Fatal("评审过程已退场：app.js / page-workbench.js 不得再引用 round_steps")
	}
	if strings.Contains(boardSource, "renderGoalSteps") {
		t.Fatal("评审过程已退场：「目标」面板不得再渲染它")
	}
	if !strings.Contains(boardSource, "goal-recovered") || !strings.Contains(boardSource, "自快照恢复") {
		t.Fatal("「目标」看板必须显形 recovered（这一帧来自存档快照）")
	}
	if !strings.Contains(boardSource, "export function renderGoalHistory(") {
		t.Fatal("「目标」面板必须把 history 单成一节渲染（不得混进看板卡片）")
	}
	if !strings.Contains(boardSource, "${renderGoalHistory(governance)}") {
		t.Fatal("renderGoalPanel 必须真的把「历史目标」一节放进面板")
	}
}

// TestEmbeddedGoalContinuationWiring：目标面板**内部**的 ⏸ 暂停 / ⟳ 继续 按钮
// 必须真的接在嵌入前端里（契约 contract/goal_continuation.go）。
//
// 四处缺一，用户看到的就分别是：没有这两个按钮（渲染件没产出）/ 按了弹详情弹窗
// （选择器接错，冒泡到看板卡片）/ 按了没反应（RPC 名没接）/ 永远灰着（判据没读投影）。
// 这里逐条钉住，DOM 级细节（disabled 判据、nil 不渲染、按钮不在卡片 button 里）
// 由同目录的 goal-board-view.test.mjs 与 goal-continuation-wiring.test.mjs 真跑。
func TestEmbeddedGoalContinuationWiring(t *testing.T) {
	t.Parallel()
	workbench, err := embeddedFrontend.ReadFile("frontend/dist/page-workbench.js")
	if err != nil {
		t.Fatalf("embedded frontend page-workbench.js: %v", err)
	}
	board, err := embeddedFrontend.ReadFile("frontend/dist/goal-board-view.js")
	if err != nil {
		t.Fatalf("embedded frontend goal-board-view.js: %v", err)
	}
	styles, err := embeddedFrontend.ReadFile("frontend/dist/styles.css")
	if err != nil {
		t.Fatalf("embedded frontend styles.css: %v", err)
	}
	workbenchSource := string(workbench)
	boardSource := string(board)

	// 1. 渲染：操作条容器 + 两个按钮的属性名（= 契约常量 GoalPauseButtonAttr /
	//    GoalContinueButtonAttr 的值），判据只读投影字段。
	for _, want := range []string{
		"data-goal-continuation",
		"data-goal-pause",
		"data-goal-continue",
		"can_pause",
		"can_continue",
		"export function renderGoalContinuation",
	} {
		if !strings.Contains(boardSource, want) {
			t.Fatalf("续跑操作条的渲染件缺少 %q（契约见 contract/goal_continuation.go）", want)
		}
	}

	// 2. 接线：两个选择器 + 两条 RPC 都在 page-workbench.js 的点击委托里。
	for _, want := range []string{`[data-goal-pause]`, `[data-goal-continue]`, `"GoalPause"`, `"GoalContinue"`} {
		if !strings.Contains(workbenchSource, want) {
			t.Fatalf("page-workbench.js 缺少续跑按钮的接线 %q（点了没反应）", want)
		}
	}
	// 3. 不冒泡：拦默认行为与冒泡必须都在，否则点击落到外层看板卡片上会弹详情。
	if !strings.Contains(workbenchSource, "event.stopPropagation?.()") || !strings.Contains(workbenchSource, "event.preventDefault?.()") {
		t.Fatal("续跑按钮的点击必须 preventDefault + stopPropagation，否则会触发 data-goal-board-open 的详情子页")
	}
	// 4. 失败不静默：页内 role="alert" 错误行（showError(errorLine, error)）是唯一可见出口。
	if !strings.Contains(workbenchSource, "showError(errorLine, error)") || !strings.Contains(workbenchSource, `setAttribute("role", "alert")`) {
		t.Fatal("续跑 RPC 失败必须通过页内 role=alert 错误行报出来，不能静默")
	}
	// 5. 样式跟着现有 goal 看板走，不留没有规则的 DOM。
	for _, want := range []string{".goal-continuation {", ".goal-continuation-btn {", ".goal-continuation-btn:disabled"} {
		if !strings.Contains(string(styles), want) {
			t.Fatalf("styles.css 缺少续跑操作条的样式 %q", want)
		}
	}
}
