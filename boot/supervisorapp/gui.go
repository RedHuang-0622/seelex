package supervisorapp

import (
	"context"
	"fmt"
	"io"
	"strings"

	"github.com/RedHuang-0622/seelex/boot/shared"
	"github.com/RedHuang-0622/seelex/internal/startup"
)

// gui.go —— GUI 产品的入口面（infra/gui 的唯一装配路径）。
//
// 决议 2026-11-10（docs/2026-11-10-gui-slimming/plan.md）：GUI 产物只关注 GUI。
// ServeGUI 只做产品校验（前端必须是 gui、拓扑必须是 split），装配与拉起全部复用
// `SplitServe`——那里是 split 流程的唯一实现，这里不复制任何装配知识。
// mono 产物已退役（2026-11-21）：TUI 产物（infra/tui）是默认 seelex 产物。
func ServeGUI(ctx context.Context, flags *startup.Flags, version string, topologyExplicit bool, out io.Writer) error {
	if flags == nil {
		return fmt.Errorf("boot: ServeGUI 的启动项不能为空")
	}
	// 前端必须是 gui（GUI 产物的 ldflags 缺省就是 gui；显式给别的形态 = 明确拒绝，
	// 并给出能跑的那条命令——D7 的"说清缺什么 + 下一步"）。
	frontend := strings.ToLower(strings.TrimSpace(flags.FrontendMode))
	if frontend == "" {
		frontend = "gui"
	}
	if frontend != "gui" {
		return fmt.Errorf("本产物只包含 GUI 前端（拿到 %q）；TUI 请用 tui 标签产物"+
			"（seelex.exe / seelex_tui.exe，-topology=split -frontend tui）", frontend)
	}
	// 拓扑必须是 split（GUI 的缺省形态就是 split）：mono 的进程内装配表已随产物
	// 退役（2026-11-21），"拒绝"必须发生在任何装配之前。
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
