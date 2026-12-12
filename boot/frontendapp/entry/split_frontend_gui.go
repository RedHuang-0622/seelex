//go:build gui

package entry

// split_frontend_gui.go —— `-tags gui` 产物里 split 形态的 GUI 装配与 TUI/headless 拒绝。
//
// 变更（wi-m9-gui-split）：本轮之前这一支对 "gui" 直接 `splitFrontendNotWired` 拒绝，
// 理由是"GUI 的装配表右值全是进程内 owner"。`wi-m9-gui-port-deps` 交出了端口支撑的
// 装配器（`gui.DriverDependencies`，见 `gui/driver_deps.go`），所以 gui 这一格从
// **拒绝** 改成 **装配**：
//
//	dial 板 → DriverPortsFromClient → splitGUIDependencies → gui.Run
//
// 三条纪律：
//
//  1. **不走 mono 那张表**（`boot/frontend_gui.go` 的 `guiDependencies` / `startGUI`）：
//     那张表的右值是 owner 指针，split 形态下前端进程里根本没有 owner。这里只认识
//     `driver/port`（折端口只有一处：`boot/driver_ports.go` 的 `DriverPortsFromClient`）。
//  2. **关键端口缺失 = 拒绝启动**（D7）：`DriverPorts.Critical()` 非空就报错并点名
//     缺哪一格、做不到什么；边缘格缺失只上报（逐格的降级文案由 gui 侧的桩给出）。
//  3. **装配与开窗口分开**：`SplitAttachGUI` / `attachSplitGUI` 只拨号 + 折端口 + 建
//     `gui.Dependencies`，**不**调 `gui.Run`。判据因此能在不开窗口（桌面纪律）的前提下
//     钉住"装配成功"，窗口只在 `splitServeFrontend` 的最后一行才出现。
//
// 决议 2026-11-10（docs/2026-11-10-gui-slimming/plan.md）：gui 产物只装 GUI，
// 不再承载 headless / TUI。backend 仍然拒绝，`splitFrontendNotWired` 的文案继续
// "说清缺什么 + 可回滚的下一步"。mono + gui 不受本文件影响（mono 走
// `startGUI` 的进程内装配），mono + tui 的点名拒绝在 `boot/frontend.go`。

import (
	"context"
	"fmt"

	. "github.com/RedHuang-0622/seelex/boot/frontendapp"
	"github.com/RedHuang-0622/seelex/driver/hubclient"
	"github.com/RedHuang-0622/seelex/gui"
	"github.com/RedHuang-0622/seelex/internal/startup"
)

// splitGUIDriverID 是 split 形态下 GUI 的驱动身份（board.state.frontends[].driver_id）。
const splitGUIDriverID = "seelex-gui"

// splitWiredFrontends 是 gui 产物里 split 形态**真的装配**的前端清单。
//
// 决议 2026-11-10 后只剩 gui：每个前端产物只含自己，headless 由通用 seelex /
// 独立产物承担。它是分发与判据共用的**同一份**清单：`splitServeFrontend` 按它放行，
// `TestSplitGUIProductWiresReferenceFrontends` 按它断言"其余形态一律拒绝"——
// 加一个形态就要改这里一处，而不是在两张表里各写一遍（D17 的"一件事只有一处"）。
var splitWiredFrontends = []string{"gui"}

// splitFrontendWired 报告这个形态在 gui 产物里是否已迁到驱动面。
func splitFrontendWired(frontend string) bool {
	for _, wired := range splitWiredFrontends {
		if frontend == wired {
			return true
		}
	}
	return false
}

// splitServeFrontend 按前端形态分发（split 形态的服务面，gui 产物这一份）。
func splitServeFrontend(ctx context.Context, frontend string, opts SplitOptions) error {
	if !splitFrontendWired(frontend) {
		switch frontend {
		case "tui":
			return errSplitTUIUnavailable()
		case "headless":
			return errSplitHeadlessUnavailable()
		}
		// backend：驱动迁移还没做，照旧点名拒绝（不静默按 mono 跑）。
		return splitFrontendNotWired(frontend)
	}
	attached, err := SplitAttachGUI(ctx, opts)
	if err != nil {
		return err
	}
	// 断连接即退出的语义（W7）：defer 关的是这条驱动连接，会话在板侧照旧。
	defer attached.Close()
	// 会话书签的后台同步（B4）：ctx 取消（进程退出）即停。只推进书签不缓存行，
	// 淘汰失效由 attach 的 resync/HOST_UNREACHABLE 退避兜底（gui/session_background.go）。
	attached.View.StartBackgroundSync(ctx)
	return gui.Run(attached.Deps, gui.Options{
		Title:          "Seelex",
		Version:        opts.Version,
		AppearancePath: startup.GUIAppearancePath(),
		// 图标客制化偏好与外观设置同一条配置责任链、同一个用户数据根。
		IconPreferencesPath: startup.GUIIconPreferencesPath(),
		InstanceID:          opts.InstanceID,
		StartHidden:         opts.StartHidden,
		// 宿主侧动作（office 打开脚本）按与后台同一条插件根责任链定位。
		PluginRoots: startup.PluginRoots(opts.PluginsPaths),
	})
}

// PreflightSplitFrontend rejects wrong-product/backend modes before the
// supervisor starts a board.
func PreflightSplitFrontend(frontend string) error {
	if splitFrontendWired(frontend) {
		return nil
	}
	switch frontend {
	case "tui":
		return errSplitTUIUnavailable()
	case "headless":
		return errSplitHeadlessUnavailable()
	}
	return splitFrontendNotWired(frontend)
}

// errSplitTUIUnavailable 是"本产物没有 TUI"的唯一说法（gui 标签产物只装 GUI）。
func errSplitTUIUnavailable() error {
	return fmt.Errorf(`当前二进制未包含 TUI（gui 标签产物只装 GUI）；` +
		`split 形态的 TUI 请用不带 "gui" 标签的二进制（-topology=split -frontend tui）`)
}

// errSplitHeadlessUnavailable 是"本产物没有 headless"的唯一说法（决议 2026-11-10：
// headless 由通用 seelex / 独立产物承担，gui 产物不承载）。
func errSplitHeadlessUnavailable() error {
	return fmt.Errorf(`当前二进制未包含 headless（gui 标签产物只装 GUI）；` +
		`split 形态的 headless 请用不带 "gui" 标签的二进制（-topology=split -frontend headless）`)
}

// splitGUIAttachment 是一次 split+gui 装配的结果。
//
// Deps 交给前端；View 是驱动侧视图状态（前端本地状态：当前视图会话 + 翻过的旧页）；
// client 只为收尾存着（`Close` 只断连接）。
type splitGUIAttachment struct {
	Deps   gui.Dependencies
	View   *gui.DriverView
	client *hubclient.Client
}

// GUIAttachment is the exported attachment diagnostics/type name.
type GUIAttachment = splitGUIAttachment

// Close 断开这条驱动连接：会话在板侧照旧跑（split 的退出语义）。
func (a splitGUIAttachment) Close() {
	if a.client != nil {
		_ = a.client.Close()
	}
}

// SplitAttachGUI 是 split 形态下 GUI 的**唯一装配点**：先保证板子在，再拨号装配。
//
// 与 `attachSplitGUI` 的分工和 TUI 那份一样（`SplitAttachTUI` / `attachSplitTUI`）：
// 本函数多一步 `EnsureSplitBoard`（复用已在跑的板，没有才拉起），拆出去是为了让判据
// 能对着"已经在跑的板"验装配，而不必为了验装配去起一个板进程。
//
// 它**不**调 `gui.Run`：窗口生命周期由 `splitServeFrontend` 的最后一行持有。
func SplitAttachGUI(ctx context.Context, opts SplitOptions) (splitGUIAttachment, error) {
	// 板子由本进程拉起也不在这里替它收尾（与 TUI 同一口径）：前端退出的语义是
	// "我走了，会话照旧在板侧跑"。板自己 drain 后退出，或由托盘 / `board.shutdown` 收工。
	if pipe := opts.PipePath; pipe != "" {
		fmt.Fprintf(opts.out(), "split：板 pipe=%s\n", pipe)
	}
	return attachSplitGUI(ctx, opts)
}

// attachSplitGUI 是"拨号 → 折端口 → 建 deps"的那一段（唯一装配路径）。
func attachSplitGUI(ctx context.Context, opts SplitOptions) (splitGUIAttachment, error) {
	client, err := DialDriver(ctx, DriverDialOptions{
		StateDir: opts.StateDir,
		PipePath: opts.PipePath,
		DriverID: splitGUIDriverID,
		Kind:     "gui",
		BuildID:  opts.Version,
		Out:      opts.out(),
	})
	if err != nil {
		return splitGUIAttachment{}, fmt.Errorf("split 形态连板失败：%w", err)
	}
	report := func(message string) {
		fmt.Fprintf(opts.out(), "split(gui)：%s\n", message)
	}
	deps, view, err := splitGUIDependencies(DriverPortsFromClient(client), splitGUIDriverID, report)
	if err != nil {
		_ = client.Close()
		return splitGUIAttachment{}, err
	}
	return splitGUIAttachment{Deps: deps, View: view, client: client}, nil
}

// splitGUIDependencies 是驱动形态 GUI 的装配表（**唯一**装配点，一行一个端口在
// `gui.DriverDependencies` 里；这里只做七行字段搬运——gui 不能 import boot，所以折法
// 在 `gui/driver_deps.go`，输入形状是 `gui.DriverPortSet` 这个最小镜像）。
//
// 返回值第二项是驱动侧视图状态：前端的"选中会话 / 翻页窗口"是本地状态（板上没有
// 这两件事），由装配处持有，交给需要它的那条路径。
func splitGUIDependencies(ports DriverPorts, driverID string, report func(string)) (gui.Dependencies, *gui.DriverView, error) {
	if err := SplitPortReadiness("GUI", ports, report); err != nil {
		return gui.Dependencies{}, nil, err
	}
	deps, view := gui.DriverDependencies(gui.DriverPortSet{
		Catalog:               ports.Catalog,
		Reads:                 ports.Reads,
		EventReads:            ports.EventReads,
		Lifecycle:             ports.Lifecycle,
		Turns:                 ports.Turns,
		Answers:               ports.Answers,
		Observations:          ports.Observations,
		Residency:             ports.Residency,
		SubagentDetail:        ports.SubagentDetail,
		Subagents:             ports.Subagents, // execution.subagent_list → 快照 runtime.subagent_lists（代理树）
		GoalActions:           ports.GoalActions,
		ToolRecordActions:     ports.ToolRecordActions,
		ReferenceActions:      ports.ReferenceActions,
		RoleSessionActions:    ports.RoleSessionActions,
		AccountViewActions:    ports.AccountViewActions,
		WorkspaceReadActions:  ports.WorkspaceReadActions,
		Queue:                 ports.Queue,
		MessageEdit:           ports.MessageEdit,
		Conversation:          ports.Conversation,
		HistorySearchActions:  ports.HistorySearchActions,
		SwitchActions:         ports.SwitchActions,
		RoleSettings:          ports.RoleSettings,
		WorkspaceWriteActions: ports.WorkspaceWriteActions,
		MediaActions:          ports.MediaActions,
		WorkItemActions:       ports.WorkItemActions,
		ScheduledTaskActions:  ports.ScheduledTaskActions,
		Dots:                  ports.Dots,
		DotTaskBoard:          ports.DotTaskBoard,
		DotChatSessions:       ports.DotChatSessions,
		PromptOptimizer:       ports.PromptOptimizer,
		DotActions:            ports.DotActions,
		DotPointers:           ports.DotPointers,
		SessionSubmitter:      ports.SessionSubmitter,
		AccountActions:        ports.AccountActions,
		SessionForker:         ports.SessionForker,
		SessionDeleter:        ports.SessionDeleter,
		SessionArchiver:       ports.SessionArchiver,
		SessionMetaWriter:     ports.SessionMetaWriter,
		Telemetry:             ports.Telemetry,
	}, gui.DriverOptions{
		DriverID: driverID,
		Report:   report,
	})
	// 装配器的产物要自证关键格不为 nil：它一旦退回"空表也能跑"，界面画出来的一切
	// 都在说谎（这一行是编译期断言够不到的那一半）。
	if deps.SessionCatalog == nil || deps.ViewSnapshot == nil || deps.SessionSubmit == nil {
		return gui.Dependencies{}, nil, fmt.Errorf(
			"装配器交回的 gui.Dependencies 缺关键格（SessionCatalog / ViewSnapshot / SessionSubmit）：" +
				"装配器的形状与 driver/port 对不上，先看 gui/driver_deps.go 的映射表")
	}
	return deps, view, nil
}
