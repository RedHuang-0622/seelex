//go:build !tui && !im

package entry

import (
	"context"

	"github.com/RedHuang-0622/seelex/gui"
)

// GUIWebOptions 配置 split 形态的纯 Go Web GUI 宿主（gui-web）。
type GUIWebOptions struct {
	Addr        string
	FrontendDir string
	Watch       bool
	Ready       func(url string)
}

// RunSplitGUIWeb 复用 SplitAttachGUI 装配连接已运行的 hub，并以纯 Go HTTP + SSE
// 宿主启动 gui.RunWeb，使桌面 exe 与浏览器前端共用同一份 Bridge 与 dist 资源。
func RunSplitGUIWeb(ctx context.Context, opts SplitOptions, webOpts GUIWebOptions) error {
	attached, err := SplitAttachGUI(ctx, opts)
	if err != nil {
		return err
	}
	defer attached.Close()
	attached.View.StartBackgroundSync(ctx)
	return gui.RunWeb(ctx, attached.Deps, guiOptionsFromSplit(opts), gui.WebOptions{
		Addr:        webOpts.Addr,
		FrontendDir: webOpts.FrontendDir,
		Watch:       webOpts.Watch,
	}, webOpts.Ready)
}
