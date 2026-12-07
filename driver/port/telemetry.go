package port

import (
	"context"

	"github.com/RedHuang-0622/seelex/contract/dto"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
)

// Telemetry is the Hub out-of-process telemetry sidecar control & status port
// (`telemetry.configure` / `telemetry.status`).
type Telemetry interface {
	ConfigureTelemetry(ctx context.Context, cfg dto.TelemetryConfig) (contracthub.TelemetryConfigureResult, error)
	TelemetryStatus(ctx context.Context) (contracthub.TelemetryStatusResult, error)
}
