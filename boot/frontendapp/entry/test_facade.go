package entry

import (
	"context"

	. "github.com/RedHuang-0622/seelex/boot/frontendapp"
	"github.com/RedHuang-0622/seelex/headless"
	"github.com/RedHuang-0622/seelex/tui"
)

// Test-facing facades preserve package-level acceptance tests after T3 moved
// the production implementations out of the root boot package.
type SplitHeadlessAttachment = splitHeadlessAttachment

func SplitTUIDependencies(ports DriverPorts, opts SplitOptions) (tui.Dependencies, *tui.DriverClient, error) {
	return splitTUIDependencies(ports, opts)
}

func SplitHeadlessDependencies(ports DriverPorts, report func(string)) (headless.Dependencies, *headless.DriverView, error) {
	return splitHeadlessDependencies(ports, report)
}

func AttachSplitHeadless(ctx context.Context, opts SplitOptions) (SplitHeadlessAttachment, error) {
	return attachSplitHeadless(ctx, opts)
}
