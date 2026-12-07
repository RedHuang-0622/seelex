package hub

import "github.com/RedHuang-0622/seelex/contract/dto"

// TelemetryConfigureParams is the request payload for `telemetry.configure`.
// It carries the user's desired out-of-process telemetry sidecar configuration.
type TelemetryConfigureParams struct {
	Config dto.TelemetryConfig `json:"config"`
}

// TelemetryConfigureResult is the reply payload for `telemetry.configure`.
// It returns the normalized effective configuration and live sidecar process state.
type TelemetryConfigureResult struct {
	Config     dto.TelemetryConfig `json:"config"`
	SidecarPID int                 `json:"sidecar_pid"`
	Running    bool                `json:"running"`
}

// TelemetryStatusResult is the reply payload for `telemetry.status`.
// It reports the active configuration, sidecar liveness, and latest sample if any.
type TelemetryStatusResult struct {
	Config     dto.TelemetryConfig  `json:"config"`
	SidecarPID int                  `json:"sidecar_pid"`
	Running    bool                 `json:"running"`
	Latest     *dto.TelemetrySample `json:"latest,omitempty"`
}
