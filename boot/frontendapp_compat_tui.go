//go:build tui

package boot

// frontendapp_compat_tui.go —— boot 根对 TUI 驱动入口的 compat 面。
//
// 标签矩阵（docs/2026-11-11-tui-slimming/plan.md M1）：由 `!gui` 收紧为 `tui`——
// 两个入口只属于 tui 产物（mono 产物退役 2026-11-21 后，tui 标签产物就是默认
// seelex 产物）：mono（无标签）产物曾不再装配 TUI 驱动入口，tui 标签产物经 boot
// 根 compat 面复用 entry 的唯一装配（`frontendentry.TUIDriverModel` /
// `frontendentry.SplitAttachTUI`，不新增第二份装配）。
//
// 同身份迁移：`TUIDriverModel` / `SplitAttachTUI` 的身份逐字不变，只随文件换标签；
// `test/tui_mono_legacy_gate_test.go` 的 owner 必检清单同步到本文件名。

import (
	"context"
	"io"

	frontendentry "github.com/RedHuang-0622/seelex/boot/frontendapp/entry"
	"github.com/RedHuang-0622/seelex/boot/hubapp"
	"github.com/RedHuang-0622/seelex/tui"
)

func TUIDriverModel(stateDir string, out io.Writer) (tui.Model, *tui.DriverClient, error) {
	if stateDir == "" {
		stateDir = hubapp.DefaultHubStateDir()
	}
	endpoint, err := hubapp.ReadHubEndpoint(stateDir)
	if err != nil {
		return tui.Model{}, nil, err
	}
	return frontendentry.TUIDriverModel(stateDir, endpoint.Pipe, out)
}

func SplitAttachTUI(ctx context.Context, opts SplitOptions) (tui.Model, *tui.DriverClient, error) {
	supervisor, err := EnsureSplitBoard(ctx, opts)
	if err != nil {
		return tui.Model{}, nil, err
	}
	if opts.StateDir == "" {
		opts.StateDir = DefaultHubStateDir()
	}
	opts.PipePath = supervisor.HubPipe()
	return frontendentry.SplitAttachTUI(ctx, opts)
}
