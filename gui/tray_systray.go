//go:build gui

package gui

import (
	"sync"
	"sync/atomic"

	"github.com/RedHuang-0622/seelex/internal/brandicons"
	"github.com/energye/systray"
)

// tray_systray.go 是 trayPort 的真实实现（wi-p4-gui-tray 的 `energye/systray` 壳）。
//
// 三件平台事实决定了它的形状：
//  1. **托盘必须独立 goroutine**：Wails 独占主线程跑它自己的消息循环，
//     systray.Run 内部也自成一套 GetMessage 循环，两者不能挤在一条线程上；
//  2. **回调可能来自任意 goroutine**（消息循环协程）：菜单动作只能调到
//     trayMenu / closeCoordinator 这些自带锁的入口，不许直接碰 Wails 运行时状态机；
//  3. **图标字节由 internal/brandicons 解析**：外置目录优先（<exe>/icons/tray.ico 等），
//     缺失或损坏时显式降级到内嵌图标（gui/icons/seelex.ico 的生成副本）并写一行终端日志。
//     解析**永不失败**（任何分支都返回可用字节）：托盘图标错了只是难看，
//     而托盘起不来会把"关窗=隐藏"变成"关不掉也退不出"。
//     旧的"用库自带内嵌图标"口径已废：第三方字节运行期不可替换。
type systrayTray struct {
	menu *trayMenu
	// iconRoot 是图标根责任链的显式 rung（gui.Options.IconRoot）；空 = 不注入。
	iconRoot string

	mu         sync.Mutex
	statusText string
	statusItem *systray.MenuItem

	started atomic.Bool
	ready   chan struct{}
	stop    sync.Once
}

func newSystrayTray(menu *trayMenu, iconRoot string) *systrayTray {
	return &systrayTray{menu: menu, iconRoot: iconRoot, ready: make(chan struct{})}
}

// Start 起托盘（阻塞调用留给它自己的 goroutine）。
func (tray *systrayTray) Start() {
	go systray.Run(tray.onReady, tray.onExit)
}

// Active 报告托盘图标是否已经就位（关窗语义据此在"隐藏"与"退出"之间切换）。
func (tray *systrayTray) Active() bool { return tray != nil && tray.started.Load() }

// WaitReady 等托盘就位（`--tray` 启动要让"没有窗口"先有图标可点，否则用户会
// 得到一个既看不见窗口、托盘里也找不到的进程）。超时由调用方决定。
func (tray *systrayTray) WaitReady() <-chan struct{} { return tray.ready }

// SetStatus 更新状态行与 tooltip（可在 onReady 之前调：先记下来，就位后补上）。
func (tray *systrayTray) SetStatus(status string) {
	if tray == nil {
		return
	}
	tray.mu.Lock()
	tray.statusText = status
	item := tray.statusItem
	tray.mu.Unlock()
	if item != nil && status != "" {
		item.SetTitle(status)
		systray.SetTooltip("Seelex · " + status)
	}
}

// Stop 摘图标并结束消息循环（幂等）。
func (tray *systrayTray) Stop() {
	if tray == nil {
		return
	}
	tray.stop.Do(func() { systray.Quit() })
}

func (tray *systrayTray) onReady() {
	systray.SetIcon(brandicons.ResolveTray(tray.iconRoot).Data)
	systray.SetTitle("Seelex")
	tray.mu.Lock()
	status := tray.statusText
	tray.mu.Unlock()
	if status == "" {
		status = "Seelex"
	}
	systray.SetTooltip("Seelex · " + status)

	show := systray.AddMenuItem("显示 Seelex 窗口", "把窗口叫回前台（会话仍在跑）")
	systray.AddSeparator()
	statusItem := systray.AddMenuItem(status, "当前状态")
	statusItem.Disable()
	systray.AddSeparator()
	closeFrontend := systray.AddMenuItem("关闭当前前端", "由 hub 吊销本前端连接并终止本进程；会话继续在后台运行")
	quit := systray.AddMenuItem("全局退出", "先关闭全部 sessiond，再关闭全部 frontend，最后由 hub 退出")

	// 左键单击图标 = 显示窗口：比"先右键、再点显示"少一步，是托盘应用的常识。
	systray.SetOnClick(func(systray.IMenu) { tray.menu.Show() })

	tray.mu.Lock()
	tray.statusItem = statusItem
	tray.mu.Unlock()

	show.Click(func() { tray.menu.Show() })
	closeFrontend.Click(func() { tray.menu.CloseFrontend() })
	quit.Click(func() { tray.menu.Quit() })

	tray.started.Store(true)
	close(tray.ready)
}

func (tray *systrayTray) onExit() {
	tray.started.Store(false)
}
