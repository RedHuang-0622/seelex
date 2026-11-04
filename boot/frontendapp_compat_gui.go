//go:build gui

package boot

import (
	"context"

	frontendentry "github.com/RedHuang-0622/seelex/boot/frontendapp/entry"
)

func SplitAttachGUI(ctx context.Context, opts SplitOptions) (frontendentry.GUIAttachment, error) {
	supervisor, err := EnsureSplitBoard(ctx, opts)
	if err != nil {
		return frontendentry.GUIAttachment{}, err
	}
	if opts.StateDir == "" {
		opts.StateDir = DefaultHubStateDir()
	}
	opts.PipePath = supervisor.HubPipe()
	return frontendentry.SplitAttachGUI(ctx, opts)
}
