package startup

import (
	"flag"
	"time"

	"github.com/RedHuang-0622/seelex/internal/buildinfo"
)

// Flags 是一次启动的全部命令行参数。它是**启动项可复用**的关键：任何入口
// （`go run .`、发布二进制、GUI 宿主、诊断入口）都只需 `BindFlags` 一次再把自己那份
// Options 交给 wiring/bootstrap，不必各自复述一遍 flag 名与默认值。
//
// 默认值即安全基线（见 e2e/release 契约：`-permission` 默认 manual、`-frontend`
// 默认 tui）。版本号与默认前端**不在这里**：它们是构建期 ldflags 注入点，权威值在
// internal/buildinfo（`-X github.com/RedHuang-0622/seelex/internal/buildinfo.Version`）。
type Flags struct {
	StorePath      string
	PluginsPaths   string
	PermissionMode string
	FrontendMode   string
	BackendPrompt  string
	BackendTimeout time.Duration
	BackendLogPath string
	BackendProject string
	ShowVersion    bool
	// Tray 是 `-tray`：GUI 形态下启动不显窗口，只留托盘图标（wi-p4-gui-tray）。
	// 关窗语义随之变成"隐藏到托盘"，只有托盘"退出"才真的退出。
	Tray bool
	// Topology 是 `-topology` 的**字面值**：`mono`（前端进程自己承载引擎）| `split`
	// （引擎在 hub + sessiond 里，前端只是驱动）。
	//
	// 缺省值是 mono：gui / headless / backend 三种前端今天只有它跑得起来（装配表右值
	// 仍是进程内 owner），它也是"忘了填"时的安全侧。**TUI 不一样**：它的 mono 入口
	// 已在 W8 第二步删除（wi-m5-w8-tui-legacy），缺省形态是 split —— 这个按前端取
	// 缺省的判断在 `boot.ResolveTopology`，不在 flag 默认值里（字面值仍是 mono，
	// 所以"显式给了 -topology=mono"与"没给"必须分得开，见 TopologyExplicit）。
	Topology string
	// Diagnose 是 `-diagnose`：连一次板子，把驱动端口按**关键/边缘**两档打印成
	// 人话清单后退出（诊断可读化，wi-m4-product）。它**不装配引擎、不起前端**，
	// 所以在"装配会失败"的机器上照样给得出读数；实现在 boot/diagnose.go。
	Diagnose bool
	// IMConfigPath 是 `-im-config`（v26，仅 -frontend im）：im 驱动的凭据配置
	// （config/im.yaml；token 不进日志/示例文件，见 im/config.go）。空 =
	// SEELEX_IM_CONFIG 环境变量。
	IMConfigPath string
}

// BindFlags 把启动参数注册到 fs 并返回读写句柄；flag 名、默认值与说明文案是
// 对外契约（脚本、文档与 e2e 契约都读它），改动必须同步 README 与用例。
func BindFlags(fs *flag.FlagSet) *Flags {
	flags := &Flags{}
	fs.StringVar(&flags.StorePath, "store", ".seelex/sessions", "持久化存储路径")
	fs.StringVar(&flags.PluginsPaths, "plugins", "", "Plugin 根目录（逗号分隔，可多根）；留空走责任链：$SEELEX_PLUGINS > <exe>/plugins > <exe>/../plugins > plugins(CWD)")
	fs.StringVar(&flags.PermissionMode, "permission", "confirm", "权限模式: confirm(默认) | auto_high(自主编辑) | plan(计划) | full(完全访问)；旧档位 manual/edit/auto/full 与别名 full_access 可读并折算")
	fs.StringVar(&flags.FrontendMode, "frontend", buildinfo.DefaultFrontend, "前端模式: tui | gui | headless | backend | im(im 标签产物)")
	fs.StringVar(&flags.BackendPrompt, "backend-prompt", "", "后端诊断请求（仅 -frontend backend；为空时从标准输入逐行读取）")
	fs.DurationVar(&flags.BackendTimeout, "backend-timeout", 2*time.Minute, "后端单次诊断请求的最大等待时间")
	fs.StringVar(&flags.BackendLogPath, "backend-log", "", "后端诊断日志文件（仅 -frontend backend；仍同步输出到标准输出）")
	fs.StringVar(&flags.BackendProject, "backend-project", "", "后端诊断绑定的项目根目录（仅 -frontend backend；显式提供才会绑定）")
	fs.BoolVar(&flags.ShowVersion, "version", false, "打印 Version 与 ProtoVersion 两行后退（与 seelex-hub/seelex-sessiond 同格式）")
	fs.BoolVar(&flags.Tray, "tray", false, `启动后不显窗口，只留托盘图标（仅 gui 形态；关窗=隐藏到托盘，托盘"退出"才退出）`)
	fs.StringVar(&flags.Topology, "topology", "mono", `启动拓扑: mono(缺省；gui/headless/backend 专用，tui 已不需要) | split(引擎在 hub+sessiond，前端只是驱动；tui 的缺省形态)`)
	fs.BoolVar(&flags.Diagnose, "diagnose", false, "连一次板子并按关键/边缘两档打印驱动端口清单后退出（不装配引擎，不起前端）")
	fs.StringVar(&flags.IMConfigPath, "im-config", "", "im 驱动的凭据配置路径（仅 -frontend im；缺省读 SEELEX_IM_CONFIG）")
	return flags
}

// TopologyExplicit 报告 `-topology` 到底有没有出现在命令行上（必须在 fs.Parse 之后调用）。
//
// 为什么需要它：`-topology` 的默认值就是 `mono`，"没给"与"给了 mono"的值一样，
// 但两者的语义不同——没给时要按前端取缺省（tui → split），给了就必须照办
// （mono + tui 由 `boot.StartFrontend` 点名拒绝，不许被悄悄改拓扑）。
// `Flags.Topology` 字段本身分不出这两件事，而 flag 包里只有 `Visit` 这个事实源。
func TopologyExplicit(fs *flag.FlagSet) bool {
	given := false
	if fs == nil {
		return false
	}
	fs.Visit(func(f *flag.Flag) {
		if f.Name == "topology" {
			given = true
		}
	})
	return given
}
