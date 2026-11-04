//go:build !gui

package monoapp

import (
	"fmt"
	"io"

	"github.com/RedHuang-0622/seelex/application"
	assemble "github.com/RedHuang-0622/seelex/backend/engine/assemble"
	frontendentry "github.com/RedHuang-0622/seelex/boot/frontendapp/entry"
	"github.com/RedHuang-0622/seelex/boot/hubapp"
	"github.com/RedHuang-0622/seelex/tui"
)

func guiAvailable() bool { return false }

func startGUI(*application.Service, *assemble.Runtime, string, string, bool) error {
	return fmt.Errorf(`当前二进制未包含 GUI；请使用 go run -tags "gui,desktop,production" . -frontend gui`)
}

// 驱动形态的装配表**不在这里**：它在 `boot/split_frontend_tui.go` 的
// `splitTUIDependencies`（一行一个端口：七行接板，四行按 D7 明说"没有"）。
// 本文件只剩驱动形态的两个入口（TUIDriverModel / StartTUI）与 !gui 产物的 GUI 占位。
//
// W8 第二步（`wi-m5-w8-tui-legacy`）从这里删掉了两条 **mono** 入口：
//
//   - 进程内装配表（`tuiLocalDependencies`，十一行 owner 适配器）；
//   - `SEELEX_TUI_HUB` 开关与它的判定（"这次启动要不要连板子"）。
//
// 为什么现在能删：TUI 的七个驱动端口已全部在驱动面上（wi-p4-tui-swap 六个 +
// wi-m3-wire 的子代理读面），真进程判据 `TestSplitFrontendExitKeepsTheSession`
// 证明它在 split 形态下起得来、且前端退出不影响会话。于是"TUI 在进程内装配"
// 不再是回滚点，而是一条会让人以为前端自带引擎的岔路（两条并存时，谁在替谁
// 装配 owner 就只能靠读代码才知道）。
//
// `-topology=mono` **留着**：gui / headless / backend 三种前端的装配表右值今天
// 还是进程内 owner，mono 是它们唯一能跑的形态（见 `boot/frontend.go` 的说明与
// `splitFrontendNotWired` 的点名拒绝）。mono + tui 现在是**点名拒绝**，不是静默
// 退回进程内装配——那张表已经不存在了。
//
// 门禁：`test/tui_mono_legacy_gate_test.go` 钉着"这两个标识符不许回来"。

// TUIDriverModel 是驱动形态的**唯一装配点**：拨号 → 折端口 → 建模型。
//
// 前提是"板子已在跑"（判据入口 `test/tui_hub_wire_test.go`、
// `test/subsession_read_surface_test.go` 都是这个前提）；`-topology=split` 的
// 入口走 `SplitAttachTUI`——同一个 `attachSplitTUI`，只多一步"保证板子在"
// （EnsureSplitBoard）。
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

// StartTUI 跑终端循环。装配与循环分开：进程级判据要能把"前端进程起来了"与
// "有没有 TTY"分开验（`test/split_frontend_process_test.go`）。
func StartTUI(model tui.Model) error {
	return frontendentry.StartTUI(model)
}
