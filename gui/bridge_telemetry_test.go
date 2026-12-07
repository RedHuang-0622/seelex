package gui

import (
	"context"
	"errors"
	"testing"

	"github.com/RedHuang-0622/seelex/contract/dto"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
)

type stubTelemetryPort struct {
	lastCfg   dto.TelemetryConfig
	cfgResult contracthub.TelemetryConfigureResult
	statusRes contracthub.TelemetryStatusResult
	err       error
}

func (s *stubTelemetryPort) ConfigureTelemetry(_ context.Context, cfg dto.TelemetryConfig) (contracthub.TelemetryConfigureResult, error) {
	s.lastCfg = cfg
	if s.err != nil {
		return contracthub.TelemetryConfigureResult{}, s.err
	}
	return s.cfgResult, nil
}

func (s *stubTelemetryPort) TelemetryStatus(_ context.Context) (contracthub.TelemetryStatusResult, error) {
	if s.err != nil {
		return contracthub.TelemetryStatusResult{}, s.err
	}
	return s.statusRes, nil
}

func TestBridgeTelemetryForwardsToPort(t *testing.T) {
	stub := &stubTelemetryPort{
		cfgResult: contracthub.TelemetryConfigureResult{
			Config:     dto.TelemetryConfig{Enabled: true, Mode: "builtin", IntervalMS: 1000},
			SidecarPID: 9876,
			Running:    true,
		},
		statusRes: contracthub.TelemetryStatusResult{
			Config:     dto.TelemetryConfig{Enabled: true, Mode: "builtin", IntervalMS: 1000},
			SidecarPID: 9876,
			Running:    true,
			Latest:     &dto.TelemetrySample{Seq: 4},
		},
	}
	bridge := &Bridge{deps: Dependencies{Telemetry: stub}}

	res, err := bridge.ConfigureTelemetry(dto.TelemetryConfig{Enabled: true, Mode: "builtin", IntervalMS: 1000})
	if err != nil {
		t.Fatalf("ConfigureTelemetry: %v", err)
	}
	if !stub.lastCfg.Enabled || res.SidecarPID != 9876 || !res.Running {
		t.Fatalf("unexpected configure result: %+v", res)
	}

	status, err := bridge.TelemetryStatus()
	if err != nil {
		t.Fatalf("TelemetryStatus: %v", err)
	}
	if status.Latest == nil || status.Latest.Seq != 4 {
		t.Fatalf("unexpected status result: %+v", status)
	}

	stub.err = errors.New("hub unavailable")
	if _, err := bridge.ConfigureTelemetry(dto.TelemetryConfig{}); err == nil {
		t.Fatal("expected error from ConfigureTelemetry")
	}
	if _, err := bridge.TelemetryStatus(); err == nil {
		t.Fatal("expected error from TelemetryStatus")
	}
}
