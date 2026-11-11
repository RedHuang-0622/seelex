package supervisorapp

import (
	"context"
	"fmt"
	"io"
	"strings"

	"github.com/RedHuang-0622/seelex/boot/shared"
	"github.com/RedHuang-0622/seelex/internal/startup"
)

// tui.go —— TUI 产品的入口面（infra/tui 的唯一装配路径，M3 接线；
// docs/2026-11-11-tui-slimming/plan.md M2）。
//
// 决议 2026-11-11：TUI 产物只关注 TUI。ServeTUI 只做产品校验（前端必须是 tui、
// 拓扑必须是 split），装配与拉起全部复用 `SplitServe`——那里是 split 流程的唯一
// 实现，这里不复制任何装配知识。通用 `seelex` 入口（infra/mono 产物）继续服务
// headless/backend；mono 产物不经本函数（mono 走 bootstrap.Run）。
func ServeTUI(ctx context.Context, flags *startup.Flags, version string, topologyExplicit bool, out io.Writer) error {
	if flags == nil {
		return fmt.Errorf("boot: ServeTUI 的启动项不能为空")
	}
	// 前端必须是 tui（TUI 产物的 ldflags 缺省就是 tui；显式给别的形态 = 明确拒绝，
	// 并给出能跑的那条命令——D7 的"说清缺什么 + 下一步"）。
	frontend := strings.ToLower(strings.TrimSpace(flags.FrontendMode))
	if frontend == "" {
		frontend = "tui"
	}
	if frontend != "tui" {
		return fmt.Errorf("本产物只包含 TUI 前端（拿到 %q）；%s 请用通用 seelex 入口"+
			"（-topology=split -frontend %s）", frontend, frontend, frontend)
	}
	// 拓扑必须是 split（TUI 的缺省形态就是 split，见 shared.ResolveTopology）：
	// mono 的进程内装配表不在本产物闭包里，"拒绝"必须发生在任何装配之前。
	topology, err := shared.ResolveTopology(flags.Topology, frontend, topologyExplicit)
	if err != nil {
		return err
	}
	if topology != shared.TopologySplit {
		return fmt.Errorf("本产物只服务 split 形态（-topology=%s）：mono 请用通用 seelex 入口", topology)
	}
	flags.FrontendMode = frontend
	flags.Topology = string(topology)
	return SplitServe(ctx, flags, version, out)
}
