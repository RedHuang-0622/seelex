//go:build tui

package entry

// split_frontend_tui.go —— `-tags tui` 产物里 split 形态的 TUI 装配与
// headless/gui 拒绝（W8 第一步的 tui 一格 + 标签矩阵 M1 的产物语义）。
//
// 为什么 TUI 是三标签矩阵的一格：它是唯一七个端口都已在驱动面上的形态
// （wi-p4-tui-swap 六个 + wi-m3-wire 的子代理读面）。四格边缘端口（补全 / 档位 /
// 队列 / 工具记录）在线上**没有**对应方法（见
// `docs/2026-11-02-tui-hub-driver/README.md` §5 的缺口清单），所以这里不是
// "给个 nil 就算"，而是逐格按 D7 的边缘口径处置：
//
//   - 补全（`port.Completion`）与档位（`port.Switches`）：TUI **没有 nil 判据**
//     （`tui/types.go` 的 currentSuggestions、`tui/tui.go` 的选项键直接调），
//     所以给一个"调用即报错 + 原因"的实现——按键后状态行写"补全未装配：…"，
//     程序不会 panic，也不会假装有候选；
//   - 队列（`port.Queue`）与工具记录（`port.ToolRecords`）：TUI 有显式的 nil 判据
//     （`tui/tui.go:391`、`tui/tool_record_panel.go:27`），整块面板自述"未装配"后
//     退场，所以交 nil 就是本形态的正确值。
//
// 唯一的驱动装配点在 `splitTUIDependencies`：`-topology=split` 的入口与
// `boot.TUIDriverModel`（判据入口）都走它（一份装配，不是两份看起来差不多的表）。
// W8 第二步删掉了 mono 侧的那张表（`tuiLocalDependencies`）与 `SEELEX_TUI_HUB`
// 开关，所以"驱动形态 TUI"今天只有这一张表，没有第二种装配方式
// （门禁：`test/tui_mono_legacy_gate_test.go`）。
//
// 标签矩阵（docs/2026-11-11-tui-slimming/plan.md M1）：本文件的门从 `!gui` 收紧为
// `tui`——tui 产物只装 TUI（决议 1：每个前端产物只含自己）。mono 产物退役
// （2026-11-21）后本产物是默认 seelex 产物；headless 的装配仍留在词表与门禁里但
// 发布链不再编译出对应产物，gui 由 gui 产物承担，两者在本产物里显式拒绝并说明
// 去处（`errSplitHeadlessUnavailable` / `errSplitGUIUnavailable`）。
//
// 「为什么像却不并」（防后人误并）：本文件与 `split_frontend_gui.go`（`gui` 标签）、
// `split_headless.go`（`!gui && !tui` 标签）都有结构几乎一样的
// `splitWiredFrontends` / `splitFrontendWired` / `splitServeFrontend` /
// `PreflightSplitFrontend`——这不是复制；是**标签互斥的产物语义**（决议 1：每产物
// 只含自己的前端，放行面与拒绝文案只在各自标签文件里成立， gui 产物那份对
// headless 说的"请用不带 gui 标签的二进制"在 tui 产物里就是错的）。三个标签集
// 编译期互斥（no-tags、tui、gui 至多成立一个），同名符号不会冲突；也**不要**把
// 这套形状抽成共享判据——判据一收敛共享，三份"本产物缺什么"就失去各自的口径。

import (
	"context"
	"fmt"
	"io"

	. "github.com/RedHuang-0622/seelex/boot/frontendapp"
	"github.com/RedHuang-0622/seelex/tui"
)

// TUIDriverModel assembles a TUI model against an already-running board.
func TUIDriverModel(stateDir, pipePath string, out io.Writer) (tui.Model, *tui.DriverClient, error) {
	attached, err := attachSplitTUI(context.Background(), SplitOptions{
		StateDir: stateDir,
		PipePath: pipePath,
		Out:      out,
	})
	if err != nil {
		return tui.Model{}, nil, err
	}
	return attached.model, attached.client, nil
}

// splitWiredFrontends 是 tui 产物里 split 形态**真的装配**的前端清单
// （决议 1：每产物只含自己，tui 产物只装 TUI）。
//
// 它是分发与判据共用的**同一份**清单：`splitServeFrontend` 按它放行，
// 其余形态一律拒绝。加一个形态就要改这里一处，而不是在两张表里各写一遍
// （D17 的"一件事只有一处"）。与 `split_frontend_gui.go` / `split_headless.go`
// 的同名清单是标签互斥的三份产物口径，不许合并。
var splitWiredFrontends = []string{"tui"}

// splitFrontendWired reports whether the given form is wired in the tui
// product (same shape as the gui/headless file, mutually exclusive by tags).
func splitFrontendWired(frontend string) bool {
	for _, wired := range splitWiredFrontends {
		if frontend == wired {
			return true
		}
	}
	return false
}

// splitServeFrontend 按前端形态分发（split 形态的服务面，tui 产物这一份）。
//
// tui 真的起；headless 与 gui 在本产物里**根本不存在**（不是"没迁到驱动面"），
// backend 仍缺驱动装配。三条拒绝各自说清不同的缺口——两条对本产物兄弟形态，
// 一条（backend）是 D7 的"明说缺什么 + 可回滚的下一步"。
func splitServeFrontend(ctx context.Context, frontend string, opts SplitOptions) error {
	if !splitFrontendWired(frontend) {
		switch frontend {
		case "headless":
			return errSplitHeadlessUnavailable()
		case "gui":
			return errSplitGUIUnavailable()
		}
		// backend：驱动装配随 mono 产物退役（2026-11-21），照旧点名拒绝
		// （不静默按别的形态跑）。
		return splitFrontendNotWired(frontend)
	}
	model, _, err := SplitAttachTUI(ctx, opts)
	if err != nil {
		return err
	}
	return StartTUI(model)
}

// PreflightSplitFrontend rejects wrong-product/backend modes before the
// supervisor starts a board.
func PreflightSplitFrontend(frontend string) error {
	if splitFrontendWired(frontend) {
		return nil
	}
	switch frontend {
	case "headless":
		return errSplitHeadlessUnavailable()
	case "gui":
		return errSplitGUIUnavailable()
	}
	return splitFrontendNotWired(frontend)
}

// errSplitHeadlessUnavailable 是"本产物没有 headless"的唯一说法（tui 产物只装
// TUI；headless 的装配随 mono 产物退役（2026-11-21）已无对应产物，词汇与门禁
// 保留在 `!gui && !tui` 文件里）。
func errSplitHeadlessUnavailable() error {
	return fmt.Errorf(`当前二进制未包含 headless（tui 标签产物只装 TUI）；` +
		`headless 形态随 mono 产物退役（2026-11-21），发布链已无对应产物——` +
		`无标签（!gui && !tui）构建仍编译 headless 装配，但不属于发布面`)
}

// errSplitGUIUnavailable 是"本产物没有 GUI"的唯一说法（tui 产物只装 TUI）。
func errSplitGUIUnavailable() error {
	return fmt.Errorf(`当前二进制未包含 GUI（tui 标签产物只装 TUI）；` +
		`split 形态的 GUI 请用 -tags "gui,desktop,production" 的 gui 产物` +
		`（-topology=split -frontend gui）`)
}

// SplitAttachTUI 拨号并把 TUI 装成**驱动形态**（不含终端循环）。
//
// 与 `TUIDriverModel` 的分工：本函数多了"保证板子在"这一步（`EnsureSplitBoard`），
// 所以它是 split 入口的那一份；终端循环拆出去是为了让进程级判据能把"前端进程起来了
// 吗"与"有没有 TTY"分开验（`test/split_frontend_process_test.go`）。终端循环在
// `tui_loop.go` 的 `StartTUI`（同一 `tui` 标签）。
func SplitAttachTUI(ctx context.Context, opts SplitOptions) (tui.Model, *tui.DriverClient, error) {
	// 板子由本进程拉起也不在这里替它收尾：前端退出的语义是"我走了，会话照旧在板侧跑"
	// （W7 判据）。板自己会在 drain 后退出（EnsureHub 传给它的 --exit-when-drained），
	// 或由托盘/`board.shutdown`（Residency 端口）收工。
	if pipe := opts.PipePath; pipe != "" {
		fmt.Fprintf(opts.out(), "split：板 pipe=%s`n", pipe)
	}
	attached, err := attachSplitTUI(ctx, opts)
	if err != nil {
		return tui.Model{}, nil, err
	}
	return attached.model, attached.client, nil
}

type splitTUIAttachment struct {
	model  tui.Model
	client *tui.DriverClient
	close  func()
}

// attachSplitTUI 是"拨号 → 折端口 → 建模型"的那一段（唯一驱动装配点）。
func attachSplitTUI(ctx context.Context, opts SplitOptions) (splitTUIAttachment, error) {
	client, err := DialDriver(ctx, DriverDialOptions{
		StateDir: opts.StateDir,
		PipePath: opts.PipePath,
		DriverID: splitTUIDriverID,
		Kind:     "tui",
		BuildID:  opts.Version,
		Out:      opts.out(),
	})
	if err != nil {
		return splitTUIAttachment{}, fmt.Errorf("split 形态连板失败：%w", err)
	}
	deps, driven, err := splitTUIDependencies(DriverPortsFromClient(client), opts)
	if err != nil {
		_ = client.Close()
		return splitTUIAttachment{}, err
	}
	return splitTUIAttachment{
		model:  tui.NewModel(deps),
		client: driven,
		close:  func() { _ = client.Close() },
	}, nil
}
