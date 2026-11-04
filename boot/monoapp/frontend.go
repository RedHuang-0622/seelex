package monoapp

import (
	"fmt"
	"io"

	"github.com/RedHuang-0622/seelex/application"
	"github.com/RedHuang-0622/seelex/application/assembly"
	assemble "github.com/RedHuang-0622/seelex/backend/engine/assemble"
	"github.com/RedHuang-0622/seelex/boot/shared"
	"github.com/RedHuang-0622/seelex/console"
	"github.com/RedHuang-0622/seelex/headless"
	"github.com/RedHuang-0622/seelex/internal/startup"
)

// StartFrontend 按 `-frontend` 选择形态，并把装配表交出的 owner 直接给该形态。
//
// 这里不构造统一前端门面。各形态需要的窄端口由 frontend_ports.go 逐行绑定到
// owner，前端包只持有自己声明的最小依赖。
//
// runtime 是引擎宿主的唯一指针：GUI 的图片附件面（输入框拖拽/粘贴的图直接送进
// 会话媒体分区）只存在于引擎里，应用层不认识它，所以由组合根把它交下去——这也是
// 唯一不走 Components 的一格（理由见 gui/dependencies.go 的 ComposerMedia）。
func StartFrontend(flags *startup.Flags, app *application.Service, runtime *assemble.Runtime, backendOutput io.Writer, startupWarning string, version string) error {
	topology, err := shared.ParseTopology(flags.Topology)
	if err != nil {
		return err
	}
	// split 形态**不经过这里**：它的入口是 `boot.SplitServe`（`main.go` 在装配前
	// 分流，前端进程里没有引擎）。走到这里说明某个入口先把引擎装起来了、又想跑
	// split —— 那正是 split 要避免的现场，所以显式拒绝，不静默按 mono 跑。
	//
	// backend 的装配表右值仍是进程内 owner；gui 与 headless 已有 split 装配，
	// 但 mono 入口仍按进程内 owner 启动。
	if topology == shared.TopologySplit {
		return fmt.Errorf("boot: split 形态不走 StartFrontend（本进程已经装配了引擎）；" +
			"入口应先分辨拓扑再走 boot.SplitServe")
	}
	// 走到这里拓扑是 mono。TUI 在 mono 下**没有**装配表了（W8 第二步删掉了
	// `tuiLocalDependencies`），所以 mono + tui 要点名拒绝：悄悄替用户改成 split、
	// 或者退回进程内装配，都是"看起来对"的那种错。判据放在 `ComponentsFor` 之前
	// ——拒绝一条不具备该形态的启动，不该先把引擎查一遍。
	if err := monoFrontendRejection(flags.FrontendMode); err != nil {
		return err
	}
	components := assembly.ComponentsFor(app)
	switch flags.FrontendMode {
	case "gui":
		if err := startGUI(app, runtime, startupWarning, version, flags.Tray); err != nil {
			return fmt.Errorf("GUI 错误: %w", err)
		}
		return nil
	case "headless":
		// headless 调试入口：无窗口装配同一批 owner，经
		// SEELEX_HEADLESS_PORT 回环 RPC + 事件流驱动（headless/）。
		if err := headless.Run(headlessDependencies(components)); err != nil {
			return fmt.Errorf("headless 错误: %w", err)
		}
		return nil
	case "backend":
		return console.Start(consoleDependencies(components), flags.BackendPrompt, flags.BackendTimeout, backendOutput)
	default:
		return fmt.Errorf("不支持的前端模式 %q", flags.FrontendMode)
	}
}

// monoFrontendRejection 是"这个前端在 mono 形态下还有没有装配表"的唯一判据。
//
// 今天只有 tui 没有：它的两条 mono 入口（进程内装配表 `tuiLocalDependencies` +
// `SEELEX_TUI_HUB` 开关）已在 W8 第二步删除，TUI 的缺省形态改成 split
// （`boot.ResolveTopology`）。其余三种前端（gui / headless / backend）的装配表
// 右值仍是进程内 owner，mono 就是它们唯一能跑的形态——所以它们返回 nil。
//
// 返回 nil 表示"可以继续按 mono 装配"；返回错误表示"这条组合没有装配表"，
// 措辞必须给出**能跑的那条命令**（D7：边缘缺就明说缺什么 + 下一步）。
//
// 两个调用点（同一个判据，不是两份说法）：`boot.Run` 在装配之前早退（不让引擎白装），
// `StartFrontend` 在分发口再自证一次（第二个入口绕过 Run 时也不留洞）。
func monoFrontendRejection(frontend string) error {
	if frontend != "tui" {
		return nil
	}
	return fmt.Errorf("boot: TUI 已不在 mono 形态下装配（前端进程不再自带引擎：进程内装配表在 W8 第二步删除）；" +
		"TUI 的形态是 split，请用 `-topology=split -frontend=tui`（不给 -topology 时 TUI 也走 split）")
}
