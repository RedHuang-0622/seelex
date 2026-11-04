package monoapp

// mono_policy_adapter.go —— W1 第二批的**形状适配器**（mono 形态专用，W8 split 转缺省后整文件删除）。
//
// 为什么需要它（D20，用户 2026-11-03 拍板选 B）：`driver/port.Switches` 是**跨进程**契约面，
// 方法带 `ctx`——远端一次调用可能被取消、可能超时，契约不带 `ctx` 就没法表达这件事。
// 而进程内的 owner（`application/policy.SwitchApplication`）**没有取消源**：mono 形态下
// Wails 方法层给的是 `bridge.requestContext()`，本地实现从头到尾不读它。
//
// 实测样板（`docs/2026-11-09-residency-and-startup/w1-contract-census.md` §8）两条路的代价：
//  1. 把 `ctx` 灌进 owner（计划原方案 A）：`policyunit` 两个方法就牵出约 20 个文件——owner、
//     `application/assembly` 的内部调用面、`headless` 的第二份同形声明 `PermissionTierSwitcher`、
//     `e2e/scenario` 与十余处直调 owner 的测试；外推 75 个方法 ≈ 500+ 文件。而且
//     `tui/tui.go`、`headless/headless.go` 只能造一个空 `ctx`（装饰形参）。
//  2. **在这里做形状对齐**（本方案 B）：一行转发，`ctx` 明确丢弃，理由集中在这一个文件里。
//
// 纪律（谁破谁负责）：
//   - 本文件**零判据**——不校验、不兜底、不翻译错误，只把 `ctx` 去掉。谁在这里加第一个
//     `if`，谁就把"契约"复制成了第二份判据。
//   - `SwitchPlugin` **不丢** `ctx`：owner 侧这个方法真的读它（插件装配要传递取消），
//     原样转交。`SetFullAccess` / `SessionReleaseWindow` 自 D23 起也带 `ctx`（端口面
//     统一形状），它们在 owner 侧不读，于是和其余各格一样在这里丢掉。
//   - `ctx` 之外一个字节都不改：`SetFullAccess` 的 `error` 是 **owner 自己返回的**
//     （它写盘，D21），这里只是照抄 `return adapter.owner.SetFullAccess(on)`——
//     适配器不合成 `nil`、不翻译错误，那正是 D20 禁止的第二份判据。
//   - W8 把 split 转缺省之后，mono 绑定整体退场，这个文件跟着删——不留任何调用方。

import (
	"context"

	"github.com/RedHuang-0622/seelex/application/policy"
	"github.com/RedHuang-0622/seelex/driver/port"
)

// monoPolicySwitches 把进程内 owner 折成跨进程契约面（mono 绑定专用）。
type monoPolicySwitches struct {
	owner *policy.SwitchApplication
}

// 编译期钉住：owner 换了形状、契约面换了形状，这里都会红——这是适配器唯一该有的"判据"。
var _ port.Switches = monoPolicySwitches{}

func (adapter monoPolicySwitches) SetFullAccess(_ context.Context, on bool) (bool, error) {
	return adapter.owner.SetFullAccess(on)
}

func (adapter monoPolicySwitches) SetPermissionTier(_ context.Context, tier string) (string, error) {
	return adapter.owner.SetPermissionTier(tier)
}

func (adapter monoPolicySwitches) SwitchEffort(_ context.Context, level string) error {
	return adapter.owner.SwitchEffort(level)
}

func (adapter monoPolicySwitches) SetReasoningEffort(_ context.Context, effort string) error {
	return adapter.owner.SetReasoningEffort(effort)
}

func (adapter monoPolicySwitches) SetLoopLimit(_ context.Context, limit int) error {
	return adapter.owner.SetLoopLimit(limit)
}

func (adapter monoPolicySwitches) SetSessionReleaseWindow(_ context.Context, window int) (int, error) {
	return adapter.owner.SetSessionReleaseWindow(window)
}

func (adapter monoPolicySwitches) SessionReleaseWindow(_ context.Context) int {
	return adapter.owner.SessionReleaseWindow()
}

// SwitchPlugin **不丢** ctx：owner 侧这个方法真的读它（插件装配要传递取消）。
func (adapter monoPolicySwitches) SwitchPlugin(ctx context.Context, name string) error {
	return adapter.owner.SwitchPlugin(ctx, name)
}
