//go:build tui

package entry

// split_tui_dependencies.go 是组合根到 TUI 的唯一字段搬运。
//
// 关键/边缘端口分级在 boot；端口到界面形状的适配在 tui。
// 门从 `!gui` 收紧为 `tui`（M1 标签矩阵，docs/2026-11-11-tui-slimming/plan.md）：
// 每个前端产物只含自己（决议 1），tui 产物只装 TUI——原"双观察者判据"的
// gui 侧已改为第二个通用驱动观察者（boot/split_frontend_gui_test.go）。
// 单测随被测函数走 `tui` 标签（split_tui_dependencies_test.go）。

import (
	"fmt"

	. "github.com/RedHuang-0622/seelex/boot/frontendapp"
	"github.com/RedHuang-0622/seelex/tui"
)

// splitTUIDriverID 是 split 形态下 TUI 的驱动身份（board.state.frontends[].driver_id）。
const splitTUIDriverID = "seelex-tui"

func splitTUIDependencies(ports DriverPorts, opts SplitOptions) (tui.Dependencies, *tui.DriverClient, error) {
	if err := SplitPortReadiness("TUI", ports, func(message string) {
		fmt.Fprintf(opts.out(), "split(tui)：%s\n", message)
	}); err != nil {
		return tui.Dependencies{}, nil, err
	}
	deps, client := tui.DriverDependencies(tui.DriverPortSet{
		Catalog:      ports.Catalog,
		Reads:        ports.Reads,
		Turns:        ports.Turns,
		Answers:      ports.Answers,
		Observations: ports.Observations,
		Subagents:    ports.Subagents,
		Conversation: ports.Conversation,
		// M5 侧栏「后台异步任务」的 scheduleunit 读格（边缘格：未装配时侧栏
		// 给"未装配"自述，不拒绝启动）。
		ScheduledTasks: ports.ScheduledTaskActions,
		// 空板首条会话的 create/resume（session.create/resume）。
		Lifecycle: ports.Lifecycle,
	}, tui.DriverOptions{
		DriverID: splitTUIDriverID,
		Out:      opts.out(),
	})
	return deps, client, nil
}
