package entry

// split_frontend.go —— `-topology=split` 的入口装配（W8 第一步：**真接通**）。
//
// 本文件是 split 形态的**唯一入口**，也是"前端进程里没有引擎"这件事在代码里的位置：
// split 不走 `boot.Run`（那条路无条件装配 application.Service / runtime / store），
// 而是在 `main.go` 就被分流到这里。于是"关掉前端不影响会话"不再取决于前端怎么写，
// 而取决于**本文件不装配引擎**——它只做三件事：
//
//	1. 接收 supervisor 已保证可用的 pipe/state-dir；
//	2. DialDriver：经唯一拨号点拿到一条已握手的驱动连接；
//	3. 用驱动端口装前端（`DriverPorts` → 各形态的最小依赖）。
//
// 依赖纪律：本文件与同族的 `split_frontend_tui.go` / `split_unwired_ports.go`
// **不得 import `application/*`、`backend/*`、`store/*`** ——
// `test/split_frontend_gate_test.go` 用 AST 钉着（它们一旦认识 owner 层，
// "前端进程里没有引擎"就又变成一句自我声明）。端口形状只从 `driver/port` 与
// `contract/hub` 来，另加启动项（`internal/startup`）。
//
// 今天 split 能起来的前端是 **tui / gui**（headless 的装配随 mono 产物退役
// （2026-11-21）仍在词表与门禁里，但发布链不再编译出对应产物）。backend 形态随
// mono 退役后没有进程内 owner 装配表，本文件对它显式拒绝；D7 的边缘口径是
// "可运行 + 明说缺什么"，不是静默按别的形态跑。

import (
	"context"
	"fmt"
	"io"
	"os"
)

// SplitOptions 是一次 split 形态启动的输入（全部可省 = 本机默认安装）。
type SplitOptions struct {
	// StateDir 是 hub 状态目录（用于 install_id 派生）。
	StateDir string
	// PipePath 是 supervisor 保证可用的 hub 管道。
	PipePath string
	// StorePath and binary overrides are carried for the supervisor composition
	// edge; the frontend itself does not interpret them.
	StorePath      string
	HubBinary      string
	SessiondBinary string
	// Version 是这次启动的构建标识，随 observer.register 报给板子（board.state 的 build_id）。
	Version string
	// InstanceID 是 GUI 单实例锁身份。由 state dir 派生，保证同一安装单实例、
	// 不同安装/隔离数据根可并行；空值由 GUI 宿主回退旧默认。
	InstanceID string
	// StartHidden 来自 `-tray`：GUI 形态下不显窗口、只留托盘图标（split 入口同样认它）。
	StartHidden bool
	// IMConfigPath 是 im 驱动的凭据配置路径（v26，仅 -frontend im；空 =
	// SEELEX_IM_CONFIG，见 im.LoadConfig）。
	IMConfigPath string
	// PluginsPaths 是 `-plugins` 旗标原值（逗号分隔）：GUI 的宿主侧动作
	// （office 打开脚本）要按同一条责任链定位插件根，不能另写一条查找规则。
	PluginsPaths string
	// Out 是编排面读数与降级提示的去处；nil = os.Stderr。
	Out io.Writer
}

func (o SplitOptions) out() io.Writer {
	if o.Out == nil {
		return os.Stderr
	}
	return o.Out
}

// StartSplit starts a split frontend after the supervisor has resolved the board.
func StartSplit(ctx context.Context, frontend string, opts SplitOptions) error {
	if err := PreflightSplitFrontend(frontend); err != nil {
		return err
	}
	return splitServeFrontend(ctx, frontend, opts)
}

// splitFrontendNotWired 是"这一形态没有驱动装配"的唯一说法（目前是 backend）。
//
// 措辞分两段：**缺什么** + **如实说明**。它是 W8 之后**唯一**的那句话：老函数
// `splitNotWired` 对**所有**形态都说"没接线"，现在只剩这两种——tui 已经真的在
// 驱动面上跑起来了（`split_frontend_tui.go`），gui 也已从"拒绝"改成"装配"
// （`split_frontend_gui.go`，wi-m9-gui-split）。mono 产物退役（2026-11-21）后
// 不再有"-topology=mono 逃生口"，文案如实说明退役事实。
func splitFrontendNotWired(frontend string) error {
	return fmt.Errorf("拓扑 split 下 %s 前端尚未迁到驱动面（缺：%s 的装配表右值仍是进程内 owner；"+
		"已落地的 tui 走驱动端口）。mono 产物已退役（2026-11-21）：%s 形态随 mono 退役，"+
		"如需进程内 owner 装配请走 sessiond/hub split 栈",
		frontend, frontend, frontend)
}
