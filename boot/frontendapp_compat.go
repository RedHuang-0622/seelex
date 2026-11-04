package boot

import (
	"context"
	"fmt"
	"strings"

	"github.com/RedHuang-0622/seelex/boot/frontendapp"
	frontendentry "github.com/RedHuang-0622/seelex/boot/frontendapp/entry"
	"github.com/RedHuang-0622/seelex/driver/hubclient"
)

type SplitOptions = frontendentry.SplitOptions
type DriverDialOptions = frontendapp.DriverDialOptions
type DriverPorts = frontendapp.DriverPorts

var DriverPortsFromClient = frontendapp.DriverPortsFromClient

// DialDriver preserves the root composition-root discovery edge while the
// driver-facing implementation lives in frontendapp.
func DialDriver(ctx context.Context, options DriverDialOptions) (*hubclient.Client, error) {
	if strings.TrimSpace(options.StateDir) == "" {
		options.StateDir = DefaultHubStateDir()
	}
	if strings.TrimSpace(options.PipePath) == "" {
		endpoint, err := ReadHubEndpoint(options.StateDir)
		if err != nil {
			return nil, fmt.Errorf("找不到板子（state_dir=%s）：%w；先启动 seelex-hub", options.StateDir, err)
		}
		if err := endpoint.Validate(); err != nil {
			return nil, fmt.Errorf("板子发现文件不可用（%s）：%w", HubEndpointPath(options.StateDir), err)
		}
		options.PipePath = endpoint.Pipe
	}
	return frontendapp.DialDriver(ctx, options)
}

func SplitAttachHeadless(ctx context.Context, opts SplitOptions) (frontendentry.HeadlessAttachment, error) {
	supervisor, err := EnsureSplitBoard(ctx, opts)
	if err != nil {
		return frontendentry.HeadlessAttachment{}, err
	}
	if strings.TrimSpace(opts.StateDir) == "" {
		opts.StateDir = DefaultHubStateDir()
	}
	opts.PipePath = supervisor.HubPipe()
	return frontendentry.SplitAttachHeadless(ctx, opts)
}
