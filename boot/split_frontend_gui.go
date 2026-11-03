//go:build gui

package boot

// split_frontend_gui.go —— `-tags gui` 产物里 split 形态的那一格（W8 第一步）。
//
// 为什么这里一行装配都没有：带 gui 标签的二进制**不含 TUI 前端**（`boot/frontend_gui.go`
// 没有 TUI 入口，TUI 只在不带标签的产物里），而 GUI 前端的装配表（`guiDependencies`）
// 右值全是进程内 owner——split 形态下它会立刻撞上"前端进程里没有引擎"。
// 于是这一支的唯一正确行为是**如实拒绝并点名**（D7：边缘缺就明说缺什么），
// 而不是拉一个空表把界面画出来。
//
// 等 GUI 的驱动迁移落地（`gui/bridge.go` 的方法体从 application.Service 换成
// DriverPorts），把 `splitServeFrontend` 换成与 `!gui` 同构的那份即可。

import (
	"context"
	"fmt"
)

func splitServeFrontend(ctx context.Context, frontend string, opts SplitOptions) error {
	_ = ctx
	_ = opts
	if frontend == "tui" {
		return fmt.Errorf(`当前二进制未包含 TUI（gui 标签产物只装 GUI）；` +
			`split 形态的 TUI 请用不带 "gui" 标签的二进制（-topology=split -frontend tui）`)
	}
	return splitFrontendNotWired(frontend)
}
