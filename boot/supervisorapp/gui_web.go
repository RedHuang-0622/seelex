//go:build !tui && !im

package supervisorapp

import (
	"context"
	"fmt"
	"io"
	"strings"

	"github.com/RedHuang-0622/seelex/boot/frontendapp/entry"
	"github.com/RedHuang-0622/seelex/internal/startup"
)

// GUIWebOptions 配置纯 Go Web Dev Build 入口（infra/gui-web）。
type GUIWebOptions struct {
	Addr           string
	FrontendDir    string
	Watch          bool
	StateDir       string
	PipePath       string
	HubBinary      string
	SessiondBinary string
	Ready          func(url string)
}

// ServeGUIWeb 确保 split hub 就绪后以纯 Go HTTP + SSE 形态启动 GUI Bridge，
// 供浏览器调试复用现有 hub/sessiond 与 gui/frontend/dist。
func ServeGUIWeb(ctx context.Context, flags *startup.Flags, version string, web GUIWebOptions, out io.Writer) error {
	if flags == nil {
		return fmt.Errorf("boot: ServeGUIWeb 的启动项不能为空")
	}
	opts := SplitOptions{
		StateDir:       strings.TrimSpace(web.StateDir),
		PipePath:       strings.TrimSpace(web.PipePath),
		StorePath:      strings.TrimSpace(flags.StorePath),
		HubBinary:      strings.TrimSpace(web.HubBinary),
		SessiondBinary: strings.TrimSpace(web.SessiondBinary),
		Version:        version,
		PluginsPaths:   flags.PluginsPaths,
		Out:            out,
	}
	opts, err := prepareSplitBoard(ctx, opts)
	if err != nil {
		return err
	}
	return entry.RunSplitGUIWeb(ctx, opts, entry.GUIWebOptions{
		Addr:        web.Addr,
		FrontendDir: web.FrontendDir,
		Watch:       web.Watch,
		Ready:       web.Ready,
	})
}
