package supervisorapp

import (
	"context"
	"fmt"
	"strings"

	"github.com/RedHuang-0622/seelex/boot/frontendapp"
	"github.com/RedHuang-0622/seelex/boot/shared"
	"github.com/RedHuang-0622/seelex/driver/hubclient"
	"github.com/RedHuang-0622/seelex/internal/hostlink"
	"github.com/RedHuang-0622/seelex/internal/localhub"
)

// dependencies.go —— 编排面的依赖接线。
//
// M2（docs/2026-11-10-gui-slimming/plan.md）之后这里只认识零业务 leaf
// （hostlink/localhub/shared）与前端装配面（frontendapp）：编排面只编排进程，
// 不链接 hub/sessiond 实现。

type hostConnOptions = hostlink.ConnOptions
type hostHelloInfo = hostlink.HelloInfo
type DriverPorts = frontendapp.DriverPorts
type DriverDialOptions = frontendapp.DriverDialOptions
type Topology = shared.Topology

const (
	TopologyMono  = shared.TopologyMono
	TopologySplit = shared.TopologySplit
)

var DriverPortsFromClient = frontendapp.DriverPortsFromClient
var (
	ParseTopology   = shared.ParseTopology
	ResolveTopology = shared.ResolveTopology
)

var (
	dialHub             = hostlink.Dial
	acquireInstanceLock = localhub.AcquireInstanceLock
	DeriveInstallID     = localhub.DeriveInstallID

	ReadHubEndpoint       = localhub.ReadHubEndpoint
	HubEndpointPath       = localhub.HubEndpointPath
	DefaultHubStateDir    = localhub.DefaultHubStateDir
	ErrHubEndpointMissing = localhub.ErrHubEndpointMissing
	ErrHubAlreadyRunning  = localhub.ErrHubAlreadyRunning
)

func DialDriver(ctx context.Context, options DriverDialOptions) (*hubclient.Client, error) {
	stateDir := strings.TrimSpace(options.StateDir)
	if stateDir == "" {
		stateDir = DefaultHubStateDir()
	}
	if strings.TrimSpace(options.PipePath) == "" {
		endpoint, err := ReadHubEndpoint(stateDir)
		if err != nil {
			return nil, fmt.Errorf("找不到板子（state_dir=%s）：%w；先启动 seelex-hub", stateDir, err)
		}
		options.PipePath = endpoint.Pipe
	}
	return frontendapp.DialDriver(ctx, options)
}
