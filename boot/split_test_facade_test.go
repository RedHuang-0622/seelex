package boot

import (
	"context"

	frontendapp "github.com/RedHuang-0622/seelex/boot/frontendapp"
	"github.com/RedHuang-0622/seelex/boot/frontendapp/entry"
	"github.com/RedHuang-0622/seelex/headless"
	"github.com/RedHuang-0622/seelex/tui"
)

func splitTUIDependencies(ports frontendapp.DriverPorts, opts entry.SplitOptions) (tui.Dependencies, *tui.DriverClient, error) {
	return entry.SplitTUIDependencies(ports, opts)
}

func splitHeadlessDependencies(ports frontendapp.DriverPorts, report func(string)) (headless.Dependencies, *headless.DriverView, error) {
	return entry.SplitHeadlessDependencies(ports, report)
}

func attachSplitHeadless(ctx context.Context, opts entry.SplitOptions) (entry.SplitHeadlessAttachment, error) {
	return entry.AttachSplitHeadless(ctx, opts)
}
