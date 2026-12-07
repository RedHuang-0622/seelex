package gui

import (
	"errors"

	"github.com/RedHuang-0622/seelex/contract/dto"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
)

// bridge_telemetry.go —— 外挂监控（Telemetry Sidecar）的 Wails 桥。
//
// 桥的原则：只做参数透传与 deps 转发，不持状态、不自启子进程。
// 外挂进程由 Hub 的 TelemetrySidecarManager 统一管理，采样帧经 Hub Fanout
// 的 @board board_event（kind="telemetry.sample"）广播到所有订阅前端。

// ConfigureTelemetry applies the user's out-of-process telemetry configuration
// on Hub and returns the effective normalized config and sidecar PID/liveness.
func (bridge *Bridge) ConfigureTelemetry(cfg dto.TelemetryConfig) (contracthub.TelemetryConfigureResult, error) {
	if bridge == nil || bridge.deps.Telemetry == nil {
		return contracthub.TelemetryConfigureResult{}, errors.New("gui: telemetry 端口未装配")
	}
	return bridge.deps.Telemetry.ConfigureTelemetry(bridge.requestContext(), cfg)
}

// TelemetryStatus queries the active telemetry configuration, sidecar PID, and
// latest sample cached on Hub.
func (bridge *Bridge) TelemetryStatus() (contracthub.TelemetryStatusResult, error) {
	if bridge == nil || bridge.deps.Telemetry == nil {
		return contracthub.TelemetryStatusResult{}, errors.New("gui: telemetry 端口未装配")
	}
	return bridge.deps.Telemetry.TelemetryStatus(bridge.requestContext())
}
