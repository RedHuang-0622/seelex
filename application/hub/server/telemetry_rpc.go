package server

import (
	"context"
	"encoding/json"

	"github.com/RedHuang-0622/seelex/contract/dto"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
)

// handleTelemetryConfigure applies the requested out-of-process telemetry
// sidecar configuration and returns the effective state.
func handleTelemetryConfigure(_ context.Context, s *Server, _ *connState, frame contracthub.Frame) (any, *contracthub.ProtocolError) {
	if s.telemetry == nil {
		return nil, protocolError(LocalCodeMethodNotImplemented,
			"hub 未装配外挂监控管理器（TelemetrySidecarManager）",
			"检查 hub/server 装配路径")
	}
	var params contracthub.TelemetryConfigureParams
	if err := json.Unmarshal(paramsOrEmpty(frame), &params); err != nil {
		return nil, protocolError(LocalCodeBadFrame, "telemetry.configure 参数无法解析: "+err.Error(),
			`参数形如 {"config":{"enabled":true,"mode":"builtin","interval_ms":2000,"metrics":[...]}}`)
	}
	if err := s.telemetry.Configure(params.Config); err != nil {
		return nil, protocolError(LocalCodeBadFrame, "外挂监控配置失败: "+err.Error(),
			"检查 Python 运行时、内置脚本路径或自定义 script_cmd 配置")
	}
	pid := s.telemetry.SidecarPID()
	return &contracthub.TelemetryConfigureResult{
		Config:     s.telemetry.Config(),
		SidecarPID: pid,
		Running:    pid > 0,
	}, nil
}

// handleTelemetryStatus reports the active telemetry configuration, sidecar
// process state, and most recent broadcast sample.
func handleTelemetryStatus(_ context.Context, s *Server, _ *connState, _ contracthub.Frame) (any, *contracthub.ProtocolError) {
	if s.telemetry == nil {
		return nil, protocolError(LocalCodeMethodNotImplemented,
			"hub 未装配外挂监控管理器（TelemetrySidecarManager）",
			"检查 hub/server 装配路径")
	}
	pid := s.telemetry.SidecarPID()
	result := &contracthub.TelemetryStatusResult{
		Config:     s.telemetry.Config(),
		SidecarPID: pid,
		Running:    pid > 0,
	}
	if sample, ok := s.telemetry.Latest(); ok {
		copied := sample
		result.Latest = &copied
	}
	return result, nil
}

// telemetryTopology snapshots lightweight Hub-owned running session and LRU
// residency counts for outgoing telemetry frames.
func (s *Server) telemetryTopology() TelemetryTopologySnapshot {
	snap := TelemetryTopologySnapshot{
		LRUCurrent: len(s.liveSessionIDs()),
		LRULimit:   s.limits().MaxLiveHosts,
	}
	if s.opts.Index == nil {
		return snap
	}
	entries, err := s.opts.Index.List(context.Background())
	if err != nil {
		return snap
	}
	for _, entry := range entries {
		reasons := s.residency.Reasons(entry.SessionID, entry)
		if isTelemetryRunningReasons(reasons) {
			snap.RunningSessions++
		}
	}
	return snap
}

func isTelemetryRunningReasons(reasons []contracthub.BusyReason) bool {
	for _, r := range reasons {
		switch r {
		case contracthub.BusyReasonTurnActive,
			contracthub.BusyReasonBackgroundJobs,
			contracthub.BusyReasonAwaitingApproval,
			contracthub.BusyReasonSubsessionAlive:
			return true
		}
	}
	return false
}

// publishTelemetrySample broadcasts a telemetry sample over the @board stream
// as a board_event so all subscribed GUI frontends receive live updates without
// polluting any session's durable event sequence.
func (s *Server) publishTelemetrySample(sample dto.TelemetrySample) {
	s.publishBoardEvent(contracthub.MethodBoardEvent, "", map[string]any{
		"kind":   "telemetry.sample",
		"sample": sample,
	})
}
