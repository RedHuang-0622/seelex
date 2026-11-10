package hubapp

import "github.com/RedHuang-0622/seelex/internal/localhub"

// exports.go —— hub 发现文件/单实例锁/探针的兼容面。
//
// 实现随 M2（docs/2026-11-10-gui-slimming/plan.md）下沉 internal/localhub：
// 编排面（boot/supervisorapp）需要 endpoint 读取、install id、实例锁，但不得
// 为此链接 hub server。本文件只保留旧名字；死亡条件：hubapp 内部调用点直连
// localhub 后删除（台账见 docs/2026-11-10-gui-slimming/code-changes.md）。

type (
	// HubEndpoint 是 `<stateDir>/hub.endpoint.json` 的内容。
	HubEndpoint = localhub.HubEndpoint
	// EndpointStatus 是「这份发现文件还能不能用」的判定结果。
	EndpointStatus = localhub.EndpointStatus
	// InstanceLock 是 hub 的单实例锁句柄。
	InstanceLock = localhub.InstanceLock

	// instanceLock / acquireInstanceLock 是 hubapp 内部沿用的旧名字（兼容面）。
	instanceLock = localhub.InstanceLock
)

// acquireInstanceLock 是 hubapp 内部沿用的旧名字（兼容面）。
var acquireInstanceLock = localhub.AcquireInstanceLock

// HubEndpointFileName 是发现文件的名字。
const HubEndpointFileName = localhub.HubEndpointFileName

var (
	// ErrHubEndpointMissing 表示 stateDir 下没有 endpoint 文件。
	ErrHubEndpointMissing = localhub.ErrHubEndpointMissing
	// ErrHubAlreadyRunning 是「本机已经有一个 hub」的显式判据。
	ErrHubAlreadyRunning = localhub.ErrHubAlreadyRunning

	ReadHubEndpoint    = localhub.ReadHubEndpoint
	WriteHubEndpoint   = localhub.WriteHubEndpoint
	RemoveHubEndpoint  = localhub.RemoveHubEndpoint
	HubEndpointPath    = localhub.HubEndpointPath
	DefaultHubStateDir = localhub.DefaultHubStateDir
	DeriveInstallID    = localhub.DeriveInstallID

	// AcquireInstanceLock exposes the hub's one-instance guard to the supervisor.
	AcquireInstanceLock = localhub.AcquireInstanceLock

	// CurrentBootID 读内核给出的启动标识（endpoint 探针与启动日志共用）。
	CurrentBootID = localhub.CurrentBootID
)
