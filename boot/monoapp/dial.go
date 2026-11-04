package monoapp

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/RedHuang-0622/seelex/boot/frontendapp"
	"github.com/RedHuang-0622/seelex/boot/hubapp"
	"github.com/RedHuang-0622/seelex/driver/hubclient"
)

type DriverDialOptions = frontendapp.DriverDialOptions

func dialDriverFromState(ctx context.Context, options DriverDialOptions) (*hubclient.Client, error) {
	stateDir := strings.TrimSpace(options.StateDir)
	if stateDir == "" {
		stateDir = hubapp.DefaultHubStateDir()
	}
	if strings.TrimSpace(options.PipePath) == "" {
		endpoint, err := hubapp.ReadHubEndpoint(stateDir)
		if err != nil {
			return nil, fmt.Errorf("找不到板子（state_dir=%s）：%w；先启动 seelex-hub", stateDir, err)
		}
		if err := endpoint.Validate(); err != nil {
			return nil, fmt.Errorf("板子发现文件不可用（%s）：%w", hubapp.HubEndpointPath(stateDir), err)
		}
		options.PipePath = endpoint.Pipe
	}
	if options.ConnectTimeout <= 0 {
		options.ConnectTimeout = 10 * time.Second
	}
	return frontendapp.DialDriver(ctx, options)
}
