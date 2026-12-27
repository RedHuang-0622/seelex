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
// 实现，这里不复制任何装配知识。mono 产物已退役（2026-11-21）：本产物就是默认
// seelex 产物，进程内 owner 装配不再有任何产物承载。
func ServeTUI(ctx context.Context, flags *startup.Flags, version string, topologyExplicit bool, out io.Writer) error {
	if flags == nil {
		return fmt.Errorf("boot: ServeTUI 的启动项不能为空")
	}
	// 参数解析后的前置校验：非法 -permission 必须在起板前立即失败，避免空等 10s 误报起板超时。
	if _, err := startup.ParsePermissionProfile(flags.PermissionMode); err != nil {
		return fmt.Errorf("非法 -permission=%s", err)
	}
	// 前端放行面是**标签互斥的产物语义**（product_frontends_{default,im}.go）：
	// 缺省产物只装 TUI；`-tags im` 产物只装 im 驱动。显式给别的形态 = 明确拒绝，
	// 并给出能跑的那条命令——D7 的"说清缺什么 + 下一步"。
	frontend := strings.ToLower(strings.TrimSpace(flags.FrontendMode))
	if frontend == "" {
		frontend = "tui"
	}
	if !productAllowsFrontend(frontend) {
		return fmt.Errorf("%s", productFrontendRejection(frontend))
	}
	// 拓扑必须是 split（TUI 的缺省形态就是 split，见 shared.ResolveTopology）：
	// mono 的进程内装配表已随产物退役，"拒绝"必须发生在任何装配之前。
	topology, err := shared.ResolveTopology(flags.Topology, frontend, topologyExplicit)
	if err != nil {
		return err
	}
	if topology != shared.TopologySplit {
		return fmt.Errorf("本产物只服务 split 形态（-topology=%s）：mono 产物已退役"+
			"（2026-11-21），-topology=mono 已无对应产物", topology)
	}
	flags.FrontendMode = frontend
	flags.Topology = string(topology)
	return SplitServe(ctx, flags, version, out)
}
