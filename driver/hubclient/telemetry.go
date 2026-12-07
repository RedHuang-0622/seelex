package hubclient

import (
	"context"
	"fmt"

	"github.com/RedHuang-0622/seelex/contract/dto"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
	"github.com/RedHuang-0622/seelex/driver/port"
)

var _ port.Telemetry = (*Client)(nil)

// ConfigureTelemetry applies the out-of-process telemetry sidecar config on Hub.
func (c *Client) ConfigureTelemetry(ctx context.Context, cfg dto.TelemetryConfig) (contracthub.TelemetryConfigureResult, error) {
	reply, err := c.call(ctx, contracthub.MethodTelemetryConfigure, contracthub.TelemetryConfigureParams{
		Config: cfg,
	})
	if err != nil {
		return contracthub.TelemetryConfigureResult{}, err
	}
	var result contracthub.TelemetryConfigureResult
	if err := reply.DecodeResult(&result); err != nil {
		return contracthub.TelemetryConfigureResult{}, fmt.Errorf("telemetry.configure 回执无法解析: %w", err)
	}
	return result, nil
}

// TelemetryStatus queries the active telemetry sidecar config, PID, and latest sample.
func (c *Client) TelemetryStatus(ctx context.Context) (contracthub.TelemetryStatusResult, error) {
	reply, err := c.call(ctx, contracthub.MethodTelemetryStatus, map[string]any{})
	if err != nil {
		return contracthub.TelemetryStatusResult{}, err
	}
	var result contracthub.TelemetryStatusResult
	if err := reply.DecodeResult(&result); err != nil {
		return contracthub.TelemetryStatusResult{}, fmt.Errorf("telemetry.status 回执无法解析: %w", err)
	}
	return result, nil
}
