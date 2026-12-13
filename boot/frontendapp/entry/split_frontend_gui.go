//go:build gui

package entry

// split_frontend_gui.go —— `-tags gui` 产物里 split 形态的 GUI 分发与 TUI/headless 拒绝。
//
// 共享的 hub 拨号与 gui.Dependencies 装配已抽至同包 `split_gui_attach.go`
// （`//go:build !tui && !im`），供 Wails 桌面入口与纯 Go `gui-web` 共用，不复制第二份。

import (
	"context"
	"fmt"

	"github.com/RedHuang-0622/seelex/gui"
)

// splitWiredFrontends 是 gui 产物里 split 形态**真的装配**的前端清单。
var splitWiredFrontends = []string{"gui"}

// splitFrontendWired 报告这个形态在 gui 产物里是否已迁到驱动面。
func splitFrontendWired(frontend string) bool {
	for _, wired := range splitWiredFrontends {
		if frontend == wired {
			return true
		}
	}
	return false
}

// splitServeFrontend 按前端形态分发（split 形态的服务面，gui 产物这一份）。
func splitServeFrontend(ctx context.Context, frontend string, opts SplitOptions) error {
	if !splitFrontendWired(frontend) {
		switch frontend {
		case "tui":
			return errSplitTUIUnavailable()
		case "headless":
			return errSplitHeadlessUnavailable()
		}
		return splitFrontendNotWired(frontend)
	}
	attached, err := SplitAttachGUI(ctx, opts)
	if err != nil {
		return err
	}
	defer attached.Close()
	attached.View.StartBackgroundSync(ctx)
	return gui.Run(attached.Deps, guiOptionsFromSplit(opts))
}

// PreflightSplitFrontend rejects wrong-product/backend modes before the
// supervisor starts a board.
func PreflightSplitFrontend(frontend string) error {
	if splitFrontendWired(frontend) {
		return nil
	}
	switch frontend {
	case "tui":
		return errSplitTUIUnavailable()
	case "headless":
		return errSplitHeadlessUnavailable()
	}
	return splitFrontendNotWired(frontend)
}

// errSplitTUIUnavailable 是"本产物没有 TUI"的唯一说法（gui 标签产物只装 GUI）。
func errSplitTUIUnavailable() error {
	return fmt.Errorf(`当前二进制未包含 TUI（gui 标签产物只装 GUI）；` +
		`split 形态的 TUI 请用不带 "gui" 标签的二进制（-topology=split -frontend tui）`)
}

// errSplitHeadlessUnavailable 是"本产物没有 headless"的唯一说法（决议 2026-11-10：
// headless 由通用 seelex / 独立产物承担，gui 产物不承载）。
func errSplitHeadlessUnavailable() error {
	return fmt.Errorf(`当前二进制未包含 headless（gui 标签产物只装 GUI）；` +
		`split 形态的 headless 请用不带 "gui" 标签的二进制（-topology=split -frontend headless）`)
}
