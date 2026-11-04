//go:build !gui

package boot

// split_frontend_tui.go —— split 形态下 **tui** 前端的那一格（W8 第一步的落地）。
//
// 为什么 TUI 先成：它是唯一七个端口都已在驱动面上的形态（wi-p4-tui-swap 六个 +
// wi-m3-wire 的子代理读面）。剩下的四格（补全 / 档位 / 队列 / 工具记录）在线上
// **没有**对应方法（见 `docs/2026-11-02-tui-hub-driver/README.md` §5 的缺口清单），
// 所以这里不是"给个 nil 就算"，而是逐格按 D7 的边缘口径处置：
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

import (
	"context"
	"fmt"

	"github.com/RedHuang-0622/seelex/contract/dto"
	"github.com/RedHuang-0622/seelex/driver/port"
	"github.com/RedHuang-0622/seelex/tui"
)

// splitServeFrontend 按前端形态分发（split 形态的服务面，不带 gui 标签的这一份）。
//
// tui 真的起；gui 在本产物里**根本不存在**（不是"没迁到驱动面"），所以它的说法与
// headless / backend 分开：前者是"这个二进制没有 GUI"，后者是"驱动迁移还没做"。
// 两条都属于 D7 的"明说缺什么 + 下一步"，只是缺的东西不同。
func splitServeFrontend(ctx context.Context, frontend string, opts SplitOptions) error {
	switch frontend {
	case "tui":
		model, _, err := SplitAttachTUI(ctx, opts)
		if err != nil {
			return err
		}
		return StartTUI(model)
	case "gui":
		return fmt.Errorf(`当前二进制未包含 GUI（不带 "gui" 标签的产物没有 GUI 前端）；` +
			`split 形态的 GUI 请用 -tags "gui,desktop,production" 的产物（-topology=split -frontend gui）`)
	default:
		return splitFrontendNotWired(frontend)
	}
}

// SplitAttachTUI 拨号并把 TUI 装成**驱动形态**（不含终端循环）。
//
// 与 `TUIDriverModel` 的分工：本函数多了"保证板子在"这一步（`EnsureSplitBoard`），
// 所以它是 split 入口的那一份；终端循环拆出去是为了让进程级判据能把"前端进程起来了
// 吗"与"有没有 TTY"分开验（`test/split_frontend_process_test.go`）。
func SplitAttachTUI(ctx context.Context, opts SplitOptions) (tui.Model, *TUIHub, error) {
	supervisor, err := EnsureSplitBoard(ctx, opts)
	if err != nil {
		return tui.Model{}, nil, err
	}
	// 板子由本进程拉起也不在这里替它收尾：前端退出的语义是"我走了，会话照旧在板侧跑"
	// （W7 判据）。板自己会在 drain 后退出（EnsureHub 传给它的 --exit-when-drained），
	// 或由托盘/`board.shutdown`（Residency 端口）收工。
	if pipe := supervisor.HubPipe(); pipe != "" {
		fmt.Fprintf(opts.out(), "split：板 pipe=%s`n", pipe)
	}
	attached, err := attachSplitTUI(ctx, opts)
	if err != nil {
		return tui.Model{}, nil, err
	}
	return attached.model, attached.hub, nil
}

type splitTUIAttachment struct {
	model tui.Model
	hub   *TUIHub
	close func()
}

// attachSplitTUI 是"拨号 → 折端口 → 建模型"的那一段（唯一驱动装配点）。
func attachSplitTUI(ctx context.Context, opts SplitOptions) (splitTUIAttachment, error) {
	client, err := DialDriver(ctx, DriverDialOptions{
		StateDir: opts.StateDir,
		DriverID: splitTUIDriverID,
		Kind:     "tui",
		BuildID:  opts.Version,
		Out:      opts.out(),
	})
	if err != nil {
		return splitTUIAttachment{}, fmt.Errorf("split 形态连板失败：%w", err)
	}
	hub, err := NewTUIHub(DriverPortsFromClient(client), TUIHubOptions{
		DriverID: splitTUIDriverID,
		Out:      opts.out(),
	})
	if err != nil {
		_ = client.Close()
		return splitTUIAttachment{}, err
	}
	return splitTUIAttachment{
		model: tui.NewModel(splitTUIDependencies(hub)),
		hub:   hub,
		close: func() { _ = client.Close() },
	}, nil
}

// splitTUIDriverID 是 split 形态下 TUI 的驱动身份（board.state.frontends[].driver_id）。
const splitTUIDriverID = "seelex-tui"

// splitUnwiredReason 是"这一格为什么没有"的统一措辞。
//
// 关键点：说清**是什么不在**（owner 在引擎进程里）与**下一步**（等协议补齐 / 用 mono），
// 而不是一句"不可用"。
func splitUnwiredReason(port, owner, next string) string {
	return fmt.Sprintf("split 形态下前端进程里没有引擎：%s 的 owner（%s）在 hub/sessiond 侧，%s",
		port, owner, next)
}

// splitTUIDependencies 是驱动形态 TUI 的装配表（一行一个端口）。
//
// 十一行里七行接板（hub 同时满足），四行是"确实没有"的格（见文件头）。
func splitTUIDependencies(hub *TUIHub) tui.Dependencies {
	return tui.Dependencies{
		Snapshot:    hub, // session.snapshot        → protocol.Snapshot 投影
		Events:      hub, // observer.register/ack   → event.Subscription
		Submission:  hub, // turn.on                 → 回执（只表示受理，D16）
		Interaction: hub, // interaction.answer      → 裁决回执
		Lifecycle:   hub, // turn.off                → 中止回执
		History:     hub, // session.history         → 接缝去重后的窗口
		Subagents:   hub, // execution.subagent_list → 子代理摘要（Alt+S 面板）
		// 以下四格线上没有方法（P6 待补协议），按 D7 边缘口径处置：
		Completion: splitUnwiredCompletion{reason: splitUnwiredReason(
			"输入补全（port.Completion）", "application/input.Application",
			"补全列表在 split 形态下暂无来源（按 Tab 会在这里收到原因）")},
		Effort: splitUnwiredSwitches{reason: splitUnwiredReason(
			"策略档位（port.Switches）", "application/policy.SwitchApplication",
			"档位旋钮在 split 形态下暂无线上方法（Ctrl+E 会在这里收到原因）")},
		Queue:      nil, // 队列面板按 nil 自述"未装配"后整块退场
		ToolRecord: nil, // 工具记录看板同上
	}
}

// —— 两格"调用即报错"的降级实现（TUI 对这两格没有 nil 判据）——

type splitUnwiredCompletion struct{ reason string }

var _ port.Completion = splitUnwiredCompletion{}

func (u splitUnwiredCompletion) Suggestions(context.Context, string) ([]dto.Suggestion, error) {
	return nil, fmt.Errorf("%s", u.reason)
}

type splitUnwiredSwitches struct{ reason string }

var _ port.Switches = splitUnwiredSwitches{}

func (u splitUnwiredSwitches) SetFullAccess(context.Context, bool) (bool, error) {
	return false, fmt.Errorf("%s", u.reason)
}

func (u splitUnwiredSwitches) SetPermissionTier(context.Context, string) (string, error) {
	return "", fmt.Errorf("%s", u.reason)
}

func (u splitUnwiredSwitches) SwitchEffort(context.Context, string) error {
	return fmt.Errorf("%s", u.reason)
}

func (u splitUnwiredSwitches) SetReasoningEffort(context.Context, string) error {
	return fmt.Errorf("%s", u.reason)
}

func (u splitUnwiredSwitches) SetLoopLimit(context.Context, int) error {
	return fmt.Errorf("%s", u.reason)
}

func (u splitUnwiredSwitches) SetSessionReleaseWindow(context.Context, int) (int, error) {
	return 0, fmt.Errorf("%s", u.reason)
}

func (u splitUnwiredSwitches) SessionReleaseWindow(context.Context) int { return 0 }

func (u splitUnwiredSwitches) SwitchPlugin(context.Context, string) error {
	return fmt.Errorf("%s", u.reason)
}
