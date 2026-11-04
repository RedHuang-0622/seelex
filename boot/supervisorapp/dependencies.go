package supervisorapp

import (
	"context"
	"fmt"
	"strings"

	"github.com/RedHuang-0622/seelex/boot/frontendapp"
	"github.com/RedHuang-0622/seelex/boot/hubapp"
	"github.com/RedHuang-0622/seelex/boot/sessiondapp"
	"github.com/RedHuang-0622/seelex/boot/shared"
	"github.com/RedHuang-0622/seelex/driver/hubclient"
)

type hostConnOptions = sessiondapp.HostConnOptions
type hostHelloInfo = sessiondapp.HostHelloInfo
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
	dialHub             = sessiondapp.DialHost
	acquireInstanceLock = hubapp.AcquireInstanceLock
	DeriveInstallID     = hubapp.DeriveInstallID

	ReadHubEndpoint       = hubapp.ReadHubEndpoint
	HubEndpointPath       = hubapp.HubEndpointPath
	DefaultHubStateDir    = hubapp.DefaultHubStateDir
	ErrHubEndpointMissing = hubapp.ErrHubEndpointMissing
	ErrHubAlreadyRunning  = hubapp.ErrHubAlreadyRunning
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
