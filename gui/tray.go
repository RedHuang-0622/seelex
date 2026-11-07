package gui

import "os"

const hubOwnsTrayEnv = "SEELEX_HUB_OWNS_TRAY"

// hubOwnsTray reports the split topology where the long-lived hub owns the
// system tray and the GUI is only a closable window/frontend.
func hubOwnsTray() bool { return os.Getenv(hubOwnsTrayEnv) == "1" }

// tray.go 是托盘菜单的**语义**（wi-p4-gui-tray）：显示窗口 / 看状态 /
// 关闭当前前端 / 全局退出。真实图标与消息循环在 tray_systray.go
// （`//go:build gui`），本文件不带构建标签，所以菜单语义能在 `go test ./gui`
// 里被钉死：托盘"退出"必须经过 closeCoordinator，不许另开一条退出口。
//
// 纪律（判据直接测它们）：
//  1. 托盘"退出"= closeCoordinator.QuitFromTray，**不是** runtime.Quit：
//     收尾（拒新活 → 等 idle → 超时才取消）只能有一处实现。
//  2. 关窗（BeforeClose）**恒只隐藏**（P2 起不看托盘在不在）：不拒新活、不启动
//     收尾，有活会话也一样——"跑完就退"不是关窗的默认行为。
//  3. 托盘"显示窗口"= windowPort.Show，不重建窗口、不重启会话。
//  4. 状态行由 closeCoordinator 写（它是唯一知道"在跑/在退出"的地方），
//     托盘只读。

// trayPort 是托盘图标本身的生命周期（真实实现：energye/systray）。
// nil = 没有托盘（非 GUI 构建 / 托盘起不来），此时关窗回到"关窗即退出"。
type trayPort interface {
	// Start 起托盘：独立 goroutine + 自己的消息循环（Wails 占着主线程）。
	Start()
	// Stop 摘图标并结束消息循环（幂等；进程退出前调一次）。
	Stop()
	// SetStatus 更新 tooltip 与菜单里的状态行。
	SetStatus(string)
}

// trayMenu 是托盘菜单的动作表。
type trayMenu struct {
	window windowPort
	closer *closeCoordinator
}

func newTrayMenu(window windowPort, closer *closeCoordinator) *trayMenu {
	return &trayMenu{window: window, closer: closer}
}

// Show 是"显示窗口"：把藏在托盘的窗口叫回来（最小化也还原）。
func (menu *trayMenu) Show() {
	if menu == nil || menu.window == nil {
		return
	}
	menu.window.Show()
}

// Quit 是"退出"：**唯一的真退出入口**（P2）。
//
// 它做两件事，顺序固定：级联（板子把在册宿主收干净）→ 本进程收尾（拒新活 →
// 等 idle → quit）。两步都在 `closeCoordinator.QuitFromTray` 里，托盘菜单只是
// 触发点——"收尾只允许一处实现"，这条纪律从 wi-p4-gui-tray 起没变。
//
// 无托盘形态（托盘起不来）时，窗口内的"退出 Seelex"按钮走的是**同一个方法**
// （gui/bridge.go 的 QuitSeelex），所以两条入口不可能长出两套语义。
func (menu *trayMenu) Quit() {
	if menu == nil || menu.closer == nil {
		return
	}
	menu.closer.QuitFromTray()
}

// CloseFrontend closes only this local frontend. The hub revokes the online
// frontend connection and terminates its process after the receipt is written.
func (menu *trayMenu) CloseFrontend() {
	if menu == nil || menu.closer == nil {
		return
	}
	menu.closer.CloseCurrentFrontend()
}

// Status 是菜单里给用户看的那一行状态（后台运行中 / N 个回合在跑 / 退出中）。
func (menu *trayMenu) Status() string {
	if menu == nil || menu.closer == nil {
		return ""
	}
	return menu.closer.Status()
}
