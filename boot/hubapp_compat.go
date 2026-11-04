package boot

import "github.com/RedHuang-0622/seelex/boot/hubapp"

type HubEndpoint = hubapp.HubEndpoint
type EndpointStatus = hubapp.EndpointStatus
type HubOptions = hubapp.HubOptions
type HubApp = hubapp.HubApp

var (
	ErrHubEndpointMissing = hubapp.ErrHubEndpointMissing
	ErrHubAlreadyRunning  = hubapp.ErrHubAlreadyRunning

	ReadHubEndpoint    = hubapp.ReadHubEndpoint
	WriteHubEndpoint   = hubapp.WriteHubEndpoint
	RemoveHubEndpoint  = hubapp.RemoveHubEndpoint
	HubEndpointPath    = hubapp.HubEndpointPath
	DefaultHubStateDir = hubapp.DefaultHubStateDir
	DeriveInstallID    = hubapp.DeriveInstallID
	RunHub             = hubapp.RunHub
	HubSelfCheck       = hubapp.HubSelfCheck
	HubHostLauncher    = hubapp.HubHostLauncher
	WriteVersion       = hubapp.WriteVersion
)

func acquireInstanceLock(stateDir, installID string) (*hubapp.InstanceLock, error) {
	return hubapp.AcquireInstanceLock(stateDir, installID)
}
