//go:build !gui

package boot

import (
	"context"
	"io"

	frontendentry "github.com/RedHuang-0622/seelex/boot/frontendapp/entry"
	"github.com/RedHuang-0622/seelex/boot/hubapp"
	"github.com/RedHuang-0622/seelex/tui"
)

func TUIDriverModel(stateDir string, out io.Writer) (tui.Model, *tui.DriverClient, error) {
	if stateDir == "" {
		stateDir = hubapp.DefaultHubStateDir()
	}
	endpoint, err := hubapp.ReadHubEndpoint(stateDir)
	if err != nil {
		return tui.Model{}, nil, err
	}
	return frontendentry.TUIDriverModel(stateDir, endpoint.Pipe, out)
}

func SplitAttachTUI(ctx context.Context, opts SplitOptions) (tui.Model, *tui.DriverClient, error) {
	supervisor, err := EnsureSplitBoard(ctx, opts)
	if err != nil {
		return tui.Model{}, nil, err
	}
	if opts.StateDir == "" {
		opts.StateDir = DefaultHubStateDir()
	}
	opts.PipePath = supervisor.HubPipe()
	return frontendentry.SplitAttachTUI(ctx, opts)
}
