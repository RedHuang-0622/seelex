package monoapp

import (
	"fmt"
	"io"

	"github.com/RedHuang-0622/seelex/application"
	"github.com/RedHuang-0622/seelex/application/assembly"
	assemble "github.com/RedHuang-0622/seelex/backend/engine/assemble"
	"github.com/RedHuang-0622/seelex/boot/shared"
	"github.com/RedHuang-0622/seelex/console"
	"github.com/RedHuang-0622/seelex/internal/startup"
)

// StartFrontend 按 `-frontend` 选择形态。mono 形态今天只剩一个前端：
// **backend 诊断台**——gui / headless / tui 的装配表已全部迁到 split 驱动面
// （2026-11-08 mono 前端形态退役，见 docs/2026-11-07-split-only-transport/），
// 进程内 owner 不再有任何前端消费方。
//
// runtime 是引擎宿主的唯一指针（GUI 已退役，今天没有消费方；参数保留以维持
// `boot.Run` → `StartFrontend` 的装配序稳定，见 app.go Serve）。
func StartFrontend(flags *startup.Flags, app *application.Service, runtime *assemble.Runtime, backendOutput io.Writer, startupWarning string, version string) error {
	topology, err := shared.ParseTopology(flags.Topology)
	if err != nil {
		return err
	}
	// split 形态**不经过这里**：它的入口是 `boot.SplitServe`（`main.go` 在装配前
	// 分流，前端进程里没有引擎）。走到这里说明某个入口先把引擎装起来了、又想跑
	// split —— 那正是 split 要避免的现场，所以显式拒绝，不静默按 mono 跑。
	if topology == shared.TopologySplit {
		return fmt.Errorf("boot: split 形态不走 StartFrontend（本进程已经装配了引擎）；" +
			"入口应先分辨拓扑再走 boot.SplitServe")
	}
	// 走到这里拓扑是 mono。判据放在 `ComponentsFor` 之前——拒绝一条不具备该
	// 形态的启动，不该先把引擎查一遍。
	if err := monoFrontendRejection(flags.FrontendMode); err != nil {
		return err
	}
	components := assembly.ComponentsFor(app)
	return console.Start(consoleDependencies(components), flags.BackendPrompt, flags.BackendTimeout, backendOutput)
}

// monoFrontendRejection 是"这个前端在 mono 形态下还有没有装配表"的唯一判据。
//
// 2026-11-08 起 mono 只剩 backend：gui / headless / tui 的装配都在 split 驱动面
// （`boot/frontendapp*` 与 `entry/`），mono 下它们一律点名拒绝。
//
// 返回错误表示"这条组合没有装配表"，措辞必须给出**能跑的那条命令**
// （D7：边缘缺就明说缺什么 + 下一步）。
//
// 两个调用点（同一个判据，不是两份说法）：`boot.Run` 在装配之前早退（不让引擎白装），
// `StartFrontend` 在分发口再自证一次（第二个入口绕过 Run 时也不留洞）。
func monoFrontendRejection(frontend string) error {
	if frontend == "backend" || frontend == "" {
		return nil
	}
	return fmt.Errorf("boot: mono 形态只装配 backend 诊断台（%s 的装配已全部迁到 split 驱动面：前端进程不再自带引擎）；"+
		"请用 `-topology=split -frontend=%s`（不给 -topology 时 tui/gui 也走 split）", frontend, frontend)
}
