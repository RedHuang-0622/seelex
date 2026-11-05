package entry

// split_tui_dependencies.go 是组合根到 TUI 的唯一字段搬运。
//
// 关键/边缘端口分级在 boot；端口到界面形状的适配在 tui。该文件不依赖构建标签，
// 因为 gui 产物里也可能同时启动 TUI 观察者做双观察者判据。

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
	}, tui.DriverOptions{
		DriverID: splitTUIDriverID,
		Out:      opts.out(),
	})
	return deps, client, nil
}
