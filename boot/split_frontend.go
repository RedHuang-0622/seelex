package boot

// split_frontend.go —— `-topology=split` 的入口装配（W8 第一步：**真接通**）。
//
// 本文件是 split 形态的**唯一入口**，也是"前端进程里没有引擎"这件事在代码里的位置：
// split 不走 `boot.Run`（那条路无条件装配 application.Service / runtime / store），
// 而是在 `main.go` 就被分流到这里。于是"关掉前端不影响会话"不再取决于前端怎么写，
// 而取决于**本文件不装配引擎**——它只做三件事：
//
//	1. EnsureHub：保证有一块可用的板子（复用已在跑的那块，没有才拉起）；
//	2. DialDriver：经唯一拨号点拿到一条已握手的驱动连接；
//	3. 用驱动端口装前端（`DriverPorts` → 各形态的最小依赖）。
//
// 依赖纪律：本文件与同族的 `split_frontend_tui.go` / `split_unwired_ports.go`
// **不得 import `application/*`、`backend/*`、`store/*`** ——
// `test/split_frontend_gate_test.go` 用 AST 钉着（它们一旦认识 owner 层，
// "前端进程里没有引擎"就又变成一句自我声明）。端口形状只从 `driver/port` 与
// `contract/hub` 来，另加启动项（`internal/startup`）。
//
// 今天 split 能起来的前端只有 **tui**（七个端口已全在驱动面上，wi-p4-tui-swap +
// wi-m3-wire）。其余三种形态各自仍持有进程内 owner（gui/bridge.go、headless、
// console 的装配表右值都是 owner 指针），本文件对它们**显式拒绝并点名缺哪一块**：
// D7 的边缘口径是"可运行 + 明说缺什么"，不是静默按 mono 跑（那才是本阶段最危险的
// 一种"看起来对"）。

import (
	"context"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/RedHuang-0622/seelex/internal/startup"
)

// SplitOptions 是一次 split 形态启动的输入（全部可省 = 本机默认安装）。
//
// 与 `SupervisorOptions` 同口径而不是另立一套：StateDir / StorePath / 两个二进制的
// 路径只在编排面解释一次（`boot/residency.go`），这里只做搬运。
type SplitOptions struct {
	// StateDir 是 hub 状态目录（endpoint / 锁文件）；空 = DefaultHubStateDir()。
	StateDir string
	// StorePath 是数据根里的 sessions 目录（与 `-store` 同口径）；空 = 交给板子缺省。
	StorePath string
	// HubBinary / SessiondBinary 覆盖二进制探测；空 = 由编排面按环境变量与同目录探测。
	HubBinary      string
	SessiondBinary string
	// Version 是这次启动的构建标识，随 observer.register 报给板子（board.state 的 build_id）。
	Version string
	// StartHidden 来自 `-tray`：GUI 形态下不显窗口、只留托盘图标（split 入口同样认它）。
	StartHidden bool
	// Out 是编排面读数与降级提示的去处；nil = os.Stderr。
	Out io.Writer
}

func (o SplitOptions) out() io.Writer {
	if o.Out == nil {
		return os.Stderr
	}
	return o.Out
}

func (o SplitOptions) stateDir() string {
	if strings.TrimSpace(o.StateDir) == "" {
		return DefaultHubStateDir()
	}
	return o.StateDir
}

// SplitServe 是 `-topology=split` 的前端启动入口（`main.go` 在 `boot.Run` 之前分流到这里）。
//
// flags 只用于读前端形态与数据根：split 形态**不解释**权限档、插件路径、提示词目录——
// 那些是引擎进程（hub + sessiond）的事，前端进程读了也没用武之地。
func SplitServe(ctx context.Context, flags *startup.Flags, version string, out io.Writer) error {
	if flags == nil {
		return fmt.Errorf("boot: SplitServe 的启动项不能为空")
	}
	topology, err := ParseTopology(flags.Topology)
	if err != nil {
		return err
	}
	if topology != TopologySplit {
		return fmt.Errorf("boot: SplitServe 只服务 split 形态（拿到 %q）：mono 形态走 boot.Run", flags.Topology)
	}
	frontend, err := startup.ParseFrontendMode(flags.FrontendMode)
	if err != nil {
		return fmt.Errorf("前端模式无效: %w", err)
	}
	// StateDir 空着走缺省发现：`DefaultHubStateDir()` 自己认 `SEELEX_HUB_STATE_DIR`，
	// 所以"板子在哪"这件事仍然只有一处（boot/hub_endpoint.go），这里不复制一份。
	return splitServeFrontend(ctx, frontend, SplitOptions{
		StorePath:   startup.ResolveStorePath(flags.StorePath),
		Version:     version,
		StartHidden: flags.Tray,
		Out:         out,
	})
}

// EnsureSplitBoard 保证"有一块可用的板子"（复用已在跑的那块，没有才拉起）。
//
// 只 Ensure **板**，不 EnsureHost：宿主是"板对某个会话"的事（`turn.on` 打到冷会话
// 时板自己按需拉起，见 W7 缺陷 2 的修法），前端启动时不该替用户选定一个会话去烧一个进程。
func EnsureSplitBoard(ctx context.Context, opts SplitOptions) (*Supervisor, error) {
	supervisor, err := NewSupervisor(SupervisorOptions{
		StateDir:       opts.stateDir(),
		StorePath:      opts.StorePath,
		HubBinary:      opts.HubBinary,
		SessiondBinary: opts.SessiondBinary,
		Out:            opts.out(),
	})
	if err != nil {
		return nil, err
	}
	if err := supervisor.EnsureHub(ctx); err != nil {
		return nil, fmt.Errorf("split 形态起板失败：%w", err)
	}
	return supervisor, nil
}

// splitFrontendNotWired 是"这一形态还没迁到驱动面"的唯一说法（headless / backend）。
//
// 措辞分两段：**缺什么**（哪张装配表的右值还是 owner 指针）+ **可回滚的下一步**。
// 它是 W8 之后**唯一**的那句话：老函数 `splitNotWired` 对**所有**形态都说"没接线"，
// 现在只剩这两种——tui 已经真的在驱动面上跑起来了（`split_frontend_tui.go`），
// gui 也已从"拒绝"改成"装配"（`split_frontend_gui.go`，wi-m9-gui-split）。
func splitFrontendNotWired(frontend string) error {
	return fmt.Errorf("拓扑 split 下 %s 前端尚未迁到驱动面（缺：%s 的装配表右值仍是进程内 owner；"+
		"已落地的 tui 走驱动端口）。要用 %s 形态请用 -topology=mono",
		frontend, frontend, frontend)
}
