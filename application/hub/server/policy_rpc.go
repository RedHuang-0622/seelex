package server

import (
	"context"
	"encoding/json"
	"strings"

	apphub "github.com/RedHuang-0622/seelex/application/hub"
	"github.com/RedHuang-0622/seelex/contract/dto"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
)

func handlePolicyRead(ctx context.Context, s *Server, _ *connState, frame contracthub.Frame) (any, *contracthub.ProtocolError) {
	return handlePolicy(ctx, s, frame, contracthub.MethodPolicyRead, apphub.UnitMethodPolicyRead)
}

func handlePolicyWrite(ctx context.Context, s *Server, _ *connState, frame contracthub.Frame) (any, *contracthub.ProtocolError) {
	return handlePolicy(ctx, s, frame, contracthub.MethodPolicyWrite, apphub.UnitMethodPolicyWrite)
}

func handlePolicy(
	ctx context.Context,
	s *Server,
	frame contracthub.Frame,
	protocolMethod, unitMethod string,
) (any, *contracthub.ProtocolError) {
	var params contracthub.PolicyParams
	if err := frame.DecodeParams(&params); err != nil {
		return nil, protocolError(LocalCodeBadFrame, protocolMethod+" 参数无法解析: "+err.Error(),
			`参数形如 {"session_id":"s-...","op":"...","role":"..."}`)
	}
	params.SessionID = strings.TrimSpace(params.SessionID)
	params.Op = strings.TrimSpace(params.Op)
	params.Role = strings.TrimSpace(params.Role)
	if err := params.Validate(); err != nil {
		return nil, protocolError(LocalCodeBadFrame, protocolMethod+" 参数非法: "+err.Error(),
			"session_id、合法 op 与 role 操作所需的 role 必填")
	}
	raw, refusal := s.invokeOwner(ctx, params.SessionID, protocolMethod, unitMethod, params)
	if refusal != nil {
		return nil, refusal
	}
	var result contracthub.PolicyResult
	if err := json.Unmarshal(raw, &result); err != nil {
		return nil, protocolError(LocalCodeReadFailed, protocolMethod+" 回执非法: "+err.Error(),
			"宿主必须回 PolicyResult")
	}
	if protocolMethod == contracthub.MethodPolicyWrite {
		scope, scopeID := policySettingsScope(params)
		delta, err := s.commitSettingsDelta(ctx, params.SessionID, scope, scopeID, params)
		if err != nil {
			// The owner already applied the policy. Returning a protocol error
			// here would invite a retry of a committed operation.
			result.SettingsError = err.Error()
		} else {
			result.SettingsVersion = delta.ToVersion
			s.publishPolicyChanged(params.SessionID, params.Op, delta.Scope, delta.ScopeID, delta.ToVersion)
		}
	}
	return &result, nil
}

func (s *Server) publishPolicyChanged(
	sessionID, op string,
	scope dto.SettingsScope,
	scopeID string,
	version uint64,
) {
	if s == nil || s.opts.Push == nil {
		return
	}
	payload, err := json.Marshal(contracthub.PolicyChangedPayload{
		SessionID: sessionID, Op: op, Scope: string(scope), ScopeID: scopeID, Version: version,
	})
	if err != nil {
		s.logf("policy.changed 编码失败：%v", err)
		return
	}
	if _, err := s.opts.Push.Publish(context.Background(), apphub.Event{
		SessionID: sessionID, Kind: contracthub.MethodPolicyChanged, Payload: payload,
	}); err != nil {
		s.logf("policy.changed 推送失败：%v", err)
	}
}

func policySettingsScope(params contracthub.PolicyParams) (dto.SettingsScope, string) {
	if strings.HasPrefix(params.Op, "role.") {
		return dto.SettingsRole, params.Role
	}
	return dto.SettingsSession, params.SessionID
}
