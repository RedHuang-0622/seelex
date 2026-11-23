//go:build !gui && !tui && !im

package entry

// split_headless.go 是 split 形态下 headless 的唯一装配点，也是**无标签产物**
// split 形态的服务面（M1 标签矩阵，docs/2026-11-11-tui-slimming/plan.md）。
//
// headless 是无窗口参考消费者：拨号板 → 折统一端口 → headless.DriverDependencies
// → 现有回环 RPC/SSE 服务。它不装配 application/backend/store，也不会打开窗口。
// 门从 `!gui` 收紧为 `!gui && !tui`（决议 1：每个前端产物只含自己）——gui 产物
// 不承载 headless（决议 2026-11-10，docs/2026-11-10-gui-slimming/plan.md），
// tui 产物也不承载（docs/2026-11-11-tui-slimming/plan.md）。mono 产物退役
// （2026-11-21）后发布链不再编译出无标签产物：本文件的词汇与门禁保留
// （headless 形态仍是仓库判据基建的一部分），但当前没有产物编译它。
//
// 「为什么像却不并」（防后人误并）：本文件与 `split_frontend_gui.go`（`gui` 标签）、
// `split_frontend_tui.go`（`tui` 标签）都有结构几乎一样的 `splitWiredFrontends` /
// `splitFrontendWired` / `splitServeFrontend` / `PreflightSplitFrontend`——这不是
// 复制；是**标签互斥的产物语义**（决议 1：每产物只含自己的前端，放行面与拒绝文案
// 只在各自标签文件里成立——本产物对 tui 说"请用 seelex_tui（tui 标签产物）"，
// gui 产物那份对 tui 说的"请用不带 gui 标签的二进制"在这里就是错的）。三个标签集
// 编译期互斥（no-tags、tui、gui 至多成立一个），同名符号不会冲突；也**不要**把
// 这套形状抽成共享判据——判据一收敛共享，三份"本产物缺什么"就失去各自的口径。

import (
	"context"
	"fmt"

	. "github.com/RedHuang-0622/seelex/boot/frontendapp"
	"github.com/RedHuang-0622/seelex/driver/hubclient"
	"github.com/RedHuang-0622/seelex/headless"
)

// splitWiredFrontends 是无标签产物里 split 形态**真的装配**的前端清单
// （决议 1：每产物只含自己，无标签产物 split 只装 headless）。
//
// 它是分发与判据共用的**同一份**清单：`splitServeFrontend` 按它放行，
// 其余形态一律拒绝。加一个形态就要改这里一处，而不是在两张表里各写一遍
// （D17 的"一件事只有一处"）。与 `split_frontend_gui.go` / `split_frontend_tui.go`
// 的同名清单是标签互斥的三份产物口径，不许合并。
var splitWiredFrontends = []string{"headless"}

// splitFrontendWired reports whether the given form is wired in the no-tags
// product (same shape as the gui/tui file, mutually exclusive by tags).
func splitFrontendWired(frontend string) bool {
	for _, wired := range splitWiredFrontends {
		if frontend == wired {
			return true
		}
	}
	return false
}

// splitServeFrontend 按前端形态分发（split 形态的服务面，无标签产物这一份）。
//
// headless 真的起；tui 与 gui 在本产物里**根本不存在**（不是"没迁到驱动面"），
// backend 仍缺驱动装配。三条拒绝各自说清不同的缺口——两条对本产物兄弟形态，
// 一条（backend）是 D7 的"明说缺什么 + 可回滚的下一步"。
func splitServeFrontend(ctx context.Context, frontend string, opts SplitOptions) error {
	if !splitFrontendWired(frontend) {
		switch frontend {
		case "tui":
			return errSplitTUIUnavailable()
		case "gui":
			return errSplitGUIUnavailable()
		}
		// backend：驱动装配随 mono 产物退役（2026-11-21），照旧点名拒绝
		// （不静默按别的形态跑）。
		return splitFrontendNotWired(frontend)
	}
	attached, err := SplitAttachHeadless(ctx, opts)
	if err != nil {
		return err
	}
	// 断连接即退出的语义（W7）：defer 关的是这条驱动连接，会话在板侧照旧。
	defer attached.Close()
	return headless.Run(attached.Deps)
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
	case "gui":
		return errSplitGUIUnavailable()
	}
	return splitFrontendNotWired(frontend)
}

// errSplitTUIUnavailable 是"本产物没有 TUI"的唯一说法（无标签产物 split 只装
// headless；TUI 由 tui 标签产物承担，决议 2026-11-10。mono 产物退役 2026-11-21
// 后 seelex.exe 本身就是 tui 标签产物）。
func errSplitTUIUnavailable() error {
	return fmt.Errorf(`当前二进制未包含 TUI（无标签产物 split 只装 headless）；` +
		`split 形态的 TUI 请用 tui 标签产物（seelex.exe / seelex_tui.exe，` +
		`组合根 infra/tui）——-tags tui 构建的二进制（-topology=split -frontend tui）`)
}

// errSplitGUIUnavailable 是"本产物没有 GUI"的唯一说法（无标签产物 split 只装
// headless）。
func errSplitGUIUnavailable() error {
	return fmt.Errorf(`当前二进制未包含 GUI（无标签产物 split 只装 headless）；` +
		`split 形态的 GUI 请用 -tags "gui,desktop,production" 的 gui 产物` +
		`（-topology=split -frontend gui）`)
}

const splitHeadlessDriverID = "seelex-headless"

type splitHeadlessAttachment struct {
	Deps   headless.Dependencies
	View   *headless.DriverView
	client *hubclient.Client
}

func (a splitHeadlessAttachment) Close() {
	if a.client != nil {
		_ = a.client.Close()
	}
}

// SplitAttachHeadless 保证板子在，再拨号装配 headless；不启动 HTTP 循环。
func SplitAttachHeadless(ctx context.Context, opts SplitOptions) (splitHeadlessAttachment, error) {
	if pipe := opts.PipePath; pipe != "" {
		fmt.Fprintf(opts.out(), "split：板 pipe=%s\n", pipe)
	}
	return attachSplitHeadless(ctx, opts)
}

func attachSplitHeadless(ctx context.Context, opts SplitOptions) (splitHeadlessAttachment, error) {
	client, err := DialDriver(ctx, DriverDialOptions{
		StateDir: opts.StateDir,
		PipePath: opts.PipePath,
		DriverID: splitHeadlessDriverID,
		Kind:     "headless",
		BuildID:  opts.Version,
		Out:      opts.out(),
	})
	if err != nil {
		return splitHeadlessAttachment{}, fmt.Errorf("split 形态连板失败：%w", err)
	}
	report := func(message string) {
		fmt.Fprintf(opts.out(), "split(headless)：%s\n", message)
	}
	deps, view, err := splitHeadlessDependencies(DriverPortsFromClient(client), report)
	if err != nil {
		_ = client.Close()
		return splitHeadlessAttachment{}, err
	}
	return splitHeadlessAttachment{Deps: deps, View: view, client: client}, nil
}

func splitHeadlessDependencies(ports DriverPorts, report func(string)) (headless.Dependencies, *headless.DriverView, error) {
	if err := SplitPortReadiness("headless", ports, report); err != nil {
		return headless.Dependencies{}, nil, err
	}
	deps, view := headless.DriverDependencies(headless.DriverPortSet{
		Catalog:        ports.Catalog,
		Reads:          ports.Reads,
		Lifecycle:      ports.Lifecycle,
		Turns:          ports.Turns,
		Answers:        ports.Answers,
		Observations:   ports.Observations,
		Workspace:      ports.WorkspaceWriteActions,
		WorkspaceRead:  ports.WorkspaceReadActions,
		ToolRecords:    ports.ToolRecordActions,
		Switches:       ports.SwitchActions,
		ScheduledTasks: ports.ScheduledTaskActions,
	}, headless.DriverOptions{
		DriverID: splitHeadlessDriverID,
		Report:   report,
	})
	if deps.Snapshot == nil || deps.Catalog == nil || deps.Submission == nil {
		return headless.Dependencies{}, nil, fmt.Errorf(
			"装配器交回的 headless.Dependencies 缺关键格（Snapshot / Catalog / Submission）")
	}
	return deps, view, nil
}
