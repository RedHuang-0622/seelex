//go:build gui

package gui

import (
	"context"
	"fmt"
	"os"
	"strings"

	"github.com/wailsapp/wails/v2"
	wailsoptions "github.com/wailsapp/wails/v2/pkg/options"
	"github.com/wailsapp/wails/v2/pkg/options/assetserver"
	windowoptions "github.com/wailsapp/wails/v2/pkg/options/windows"
	"github.com/wailsapp/wails/v2/pkg/runtime"
)

func Available() bool { return true }

// defaultInstanceID 是单实例锁的名字（wi-p4-gui-tray）。
//
// 作用域是当前登录会话（Wails 的 Windows 实现用 `wails-app-<id>sim` 命名互斥体 +
// 一个隐藏的事件窗口），所以同一台机器上不同用户各有一个 Seelex 不算冲突。
// 名字必须**跨启动稳定**：改了它，旧进程就拦不住新进程了。
const defaultInstanceID = "seelex-gui"

// wailsWindow 是 windowPort 的 Wails 实现（关窗→隐藏、托盘→唤回）。
//
// 只做"窗口可见性"这一件事：会话收尾归 closeCoordinator，托盘图标归 systrayTray。
type wailsWindow struct {
	ctx  func() context.Context
	tray *systrayTray
}

func (window *wailsWindow) Hide() {
	runtime.WindowHide(window.ctx())
}

func (window *wailsWindow) Show() {
	ctx := window.ctx()
	// 先还原再显示：最小化状态下只 Show 不会把人带到前台。
	runtime.WindowUnminimise(ctx)
	runtime.WindowShow(ctx)
}

func (window *wailsWindow) TrayActive() bool { return window.tray.Active() }

func (window *wailsWindow) SetStatus(status string) { window.tray.SetStatus(status) }

func Run(deps Dependencies, config Options) error {
	bridge, err := NewBridge(deps, config)
	if err != nil {
		return err
	}
	assets, err := frontendAssets()
	if err != nil {
		return err
	}
	width := config.Width
	if width <= 0 {
		width = 1440
	}
	height := config.Height
	if height <= 0 {
		height = 900
	}

	// 关闭/退出协同（wi-p4-gui-tray，D23）：
	//   关窗 = 藏到托盘，进程不退；只有托盘"退出"（或托盘根本没起来时的关窗）
	//   才走真退出。两条路共用同一个 closeCoordinator，收尾语义只有一处实现。
	closer := newCloseCoordinator(deps.Turn, func() { runtime.Quit(bridge.requestContext()) })
	window := &wailsWindow{ctx: bridge.requestContext}
	menu := newTrayMenu(window, closer)
	externalTray := hubOwnsTray()
	var tray *systrayTray
	if !externalTray {
		tray = newSystrayTray(menu, config.IconRoot)
		window.tray = tray
	}
	closer.attachWindow(window)
	// 驱动面的收工口（P2）：nil = 没有板子，退出只断连接（板子没起）。
	// 有它时"托盘退出"才是一次真级联（板把宿主收干净 → 本进程再退）。
	closer.attachResidency(deps.Residency)
	// 无托盘形态的唯一出口：窗口内"退出 Seelex"按钮 → Bridge.QuitSeelex → 同一个
	// `trayMenu.Quit`。接在这里（wails.Run 之前），因为托盘回调与前端调用都可能
	// 在建窗之后立刻发生。
	bridge.SetQuitHandler(menu.Quit)
	// 托盘状态行的 N 从会话目录的 running 行来（TurnControl 只给布尔
	// AnyChatRunning，给不出"几个"）：关窗只隐藏以后，这行是"窗口藏起来但还在
	// 干活"的唯一可见证据。目录没接上就不报数，状态行退化成"有回合在跑"。
	if deps.SessionCatalog != nil {
		closer.setRunningCounter(func() int {
			// 托盘状态行是"窗口藏起来后还在干活"的读数，不属于任何一次前端调用：
			// 没有请求作用域，交 context.Background()（D23）。
			return countRunningSessions(deps.SessionCatalog.ListSessions(context.Background()))
		})
	}
	if tray != nil {
		// 独立 goroutine：Wails 占主线程，systray 自己也要一套消息循环。
		tray.Start()
		defer tray.Stop()
	}

	instanceID := config.InstanceID
	if instanceID == "" {
		instanceID = defaultInstanceID
	}

	appOptions := &wailsoptions.App{
		Title:     bridge.info.Title,
		Width:     width,
		Height:    height,
		MinWidth:  980,
		MinHeight: 640,
		// StartHidden = `--tray` 启动：没有窗口，只有托盘图标（P6 常驻形态的
		// 前身）。窗口仍然被创建（WebView 与 Bridge 要活着），只是不显示。
		StartHidden: config.StartHidden && !externalTray,
		// 单实例锁：第二个进程被命名互斥体挡住后自行退出（Wails 内部 os.Exit(0)），
		// 并把参数发给首实例；首实例只做一件事——把窗口叫回前台。
		// 没有它的话第二个进程会去抢同一份 store / 管道，两个窗口各写一份状态。
		SingleInstanceLock: &wailsoptions.SingleInstanceLock{
			UniqueId: instanceID,
			OnSecondInstanceLaunch: func(wailsoptions.SecondInstanceData) {
				// 正在收尾：把窗口叫回来只会让人对着一扇马上消失的窗。
				if closer.Quitting() {
					fmt.Fprintln(os.Stderr, "seelex：正在退出（级联收尾中），不再唤回窗口")
					return
				}
				window.Show()
				fmt.Fprintln(os.Stderr, "seelex：检测到第二次启动（单实例锁拦下），已把正在运行的窗口唤到前台")
			},
		},
		// Frameless：把系统标题栏整条去掉，窗口顶条改由 UI 自己画（index.html 的
		// `.topbar` 就是标题栏，含品牌、拖动区与最小化/最大化-还原/关闭三键，
		// 接线见 dist/window-controls.js）。
		//
		// 只关标题栏，不关窗口装饰：Windows 侧 `DisableFramelessWindowDecorations`
		// 保持缺省 false，于是 Aero 投影、Win11 圆角照旧，用户仍然能从四边/四角
		// 拉伸窗口（Wails 关掉 WM_NCCALCSIZE 之后靠前端 resize 边框接管，见
		// wails v2.13 frameless 实现）。真把装饰也关掉会得到一个既没有投影也没有
		// 圆角、还看不出边界的矩形——那不是"融为一体"，那是"没做完"。
		Frameless: true,
		AssetServer: &assetserver.Options{
			Assets: assets,
		},
		// 原生文件拖放：Windows 侧走 WebView2 的 postMessageWithAdditionalObjects
		// 拿真实路径，再以 "wails:file-drop" 事件回给 window.runtime.OnFileDrop
		// （前端在 app.js 里注册，drop target 由 --wails-drop-target 声明）。
		//
		// 为什么必须是原生：HTML5 File 在微信 / 临时文件场景可能拿不到字节，
		// 而路径能让宿主当场读盘。它与 HTML5 通道并存，去重在前端按
		// (name,size,mtime)+200ms 做，不在 Go 侧再维护一份"哪条通道先到"的状态。
		DragAndDrop: &wailsoptions.DragAndDrop{
			EnableFileDrop: true,
		},
		// 窗底 = 默认外观（glass 皮肤 · 浅色冷雾）的兜底底色，消除未透明回落时的首帧闪色。
		BackgroundColour: defaultWindowBackgroundColour(),
		OnStartup: func(ctx context.Context) {
			bridge.Start(ctx, func(ctx context.Context, name string, payload any) {
				runtime.EventsEmit(ctx, name, payload)
			})
		},
		// 启动配置警告已经由 bootstrap 写入会话可见区。这里不再使用原生
		// 原生对话框：它会形成阻塞模态框，配置异常时旧会话看起来“打不开”。
		OnDomReady: func(context.Context) {},
		OnBeforeClose: func(context.Context) bool {
			if externalTray {
				// GUI is a window/frontend only when the hub owns the tray.
				// Closing it disconnects this frontend; sessiond and the hub
				// remain alive and can be reopened from the hub menu.
				return false
			}
			return closer.BeforeClose()
		},
		OnShutdown: func(context.Context) {
			tray.Stop()
			bridge.Stop()
		},
		Bind: []interface{}{bridge},
	}

	// 毛玻璃皮肤（默认外观，window-treatment.js 的责任链确认、Bridge.SetWindowAppearance 落盘）：
	// 窗口透明/亚克力**只能在建窗时设**（Wails 没有运行时开关），未落盘新装状态默认按 glass
	// 启用亚克力透明；仅当用户显式落盘为非透明皮肤时才退回实色冷雾窗底。
	if shouldUseTranslucentWindow(config.AppearancePath) {
		appOptions.BackgroundColour = nil
		appOptions.Windows = &windowoptions.Options{
			WebviewIsTransparent: true,
			WindowIsTranslucent:  true,
			BackdropType:         windowoptions.Acrylic,
		}
	}

	return wails.Run(appOptions)
}

func defaultWindowBackgroundColour() *wailsoptions.RGBA {
	return &wailsoptions.RGBA{R: 235, G: 241, B: 247, A: 1}
}

func shouldUseTranslucentWindow(path string) bool {
	if strings.TrimSpace(path) == "" {
		return true
	}
	if _, err := os.Stat(path); os.IsNotExist(err) {
		return true
	}
	return windowWantsTranslucency(path)
}
