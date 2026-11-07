package server

import (
	"context"
	"encoding/json"
	"strings"

	apphub "github.com/RedHuang-0622/seelex/application/hub"
	"github.com/RedHuang-0622/seelex/contract/dto"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
)

func handleAccountList(ctx context.Context, s *Server, _ *connState, frame contracthub.Frame) (any, *contracthub.ProtocolError) {
	var params contracthub.AccountRouteParams
	if err := frame.DecodeParams(&params); err != nil {
		return nil, protocolError(LocalCodeBadFrame, "account.list 参数无法解析: "+err.Error(),
			`参数形如 {"session_id":"s-..."}`)
	}
	params.SessionID = strings.TrimSpace(params.SessionID)
	if err := params.Validate(); err != nil {
		return nil, protocolError(LocalCodeBadFrame, "account.list 参数非法: "+err.Error(),
			"账号读面也必须显式带 session_id，由板路由到所属 sessiond")
	}
	raw, refusal := s.invokeOwner(ctx, params.SessionID, contracthub.MethodAccountList,
		apphub.UnitMethodAccountList, params)
	if refusal != nil {
		return nil, refusal
	}
	var result contracthub.AccountListResult
	if err := json.Unmarshal(raw, &result); err != nil {
		return nil, protocolError(LocalCodeReadFailed, "account.list 回执非法: "+err.Error(),
			"宿主必须回 AccountListResult；凭据不得进入回执")
	}
	return &result, nil
}

func handleAccountSelect(ctx context.Context, s *Server, _ *connState, frame contracthub.Frame) (any, *contracthub.ProtocolError) {
	params, refusal := decodeAccountRef(frame, contracthub.MethodAccountSelect)
	if refusal != nil {
		return nil, refusal
	}
	raw, refusal := s.invokeOwner(ctx, params.SessionID, contracthub.MethodAccountSelect,
		apphub.UnitMethodAccountSelect, params)
	if refusal != nil {
		return nil, refusal
	}
	var result contracthub.AccountSelectResult
	if err := json.Unmarshal(raw, &result); err != nil {
		return nil, protocolError(LocalCodeReadFailed, "account.select 回执非法: "+err.Error(),
			"宿主必须回 AccountSelectResult")
	}
	if delta, err := s.commitSettingsDelta(ctx, params.SessionID, dto.SettingsSession, params.SessionID, map[string]any{
		"op": contracthub.MethodAccountSelect, "name": params.Name,
	}); err != nil {
		result.SettingsError = err.Error()
	} else {
		result.SettingsVersion = delta.ToVersion
	}
	return &result, nil
}

func handleAccountBalance(ctx context.Context, s *Server, _ *connState, frame contracthub.Frame) (any, *contracthub.ProtocolError) {
	params, refusal := decodeAccountRef(frame, contracthub.MethodAccountBalance)
	if refusal != nil {
		return nil, refusal
	}
	raw, refusal := s.invokeOwner(ctx, params.SessionID, contracthub.MethodAccountBalance,
		apphub.UnitMethodAccountBalance, params)
	if refusal != nil {
		return nil, refusal
	}
	var result dto.AccountBalance
	if err := json.Unmarshal(raw, &result); err != nil {
		return nil, protocolError(LocalCodeReadFailed, "account.balance 回执非法: "+err.Error(),
			"宿主必须回 dto.AccountBalance")
	}
	return &result, nil
}

func decodeAccountRef(frame contracthub.Frame, method string) (contracthub.AccountRefParams, *contracthub.ProtocolError) {
	var params contracthub.AccountRefParams
	if err := frame.DecodeParams(&params); err != nil {
		return params, protocolError(LocalCodeBadFrame, method+" 参数无法解析: "+err.Error(),
			`参数形如 {"session_id":"s-...","name":"agent-1"}`)
	}
	params.SessionID = strings.TrimSpace(params.SessionID)
	params.Name = strings.TrimSpace(params.Name)
	if err := params.Validate(); err != nil {
		return params, protocolError(LocalCodeBadFrame, method+" 参数非法: "+err.Error(),
			"session_id 与 name 都必须显式给出")
	}
	return params, nil
}

func handleWorkspaceRead(ctx context.Context, s *Server, _ *connState, frame contracthub.Frame) (any, *contracthub.ProtocolError) {
	var params contracthub.WorkspaceReadParams
	if err := frame.DecodeParams(&params); err != nil {
		return nil, protocolError(LocalCodeBadFrame, "workspace.read 参数无法解析: "+err.Error(),
			`参数形如 {"session_id":"s-...","op":"envs|tree|count|file|diff|git_log|repos|changes|commit"}`)
	}
	params.SessionID = strings.TrimSpace(params.SessionID)
	params.Op = strings.TrimSpace(params.Op)
	if err := params.Validate(); err != nil {
		return nil, protocolError(LocalCodeBadFrame, "workspace.read 参数非法: "+err.Error(),
			"session_id 与合法 op 必填")
	}
	raw, refusal := s.invokeOwner(ctx, params.SessionID, contracthub.MethodWorkspaceRead,
		apphub.UnitMethodWorkspaceRead, params)
	if refusal != nil {
		return nil, refusal
	}
	var result protocolWorkspaceReadResult
	if err := json.Unmarshal(raw, &result); err != nil {
		return nil, protocolError(LocalCodeReadFailed, "workspace.read 回执非法: "+err.Error(),
			"宿主必须按 op 回 WorkspaceReadResult 的对应字段")
	}
	return &result, nil
}

// protocolWorkspaceReadResult is the decode-side spelling of the one shared
// wire shape. Keeping the alias local makes the transport package read as a
// codec while ownership of the shape stays in contract/hub.
type protocolWorkspaceReadResult = contracthub.WorkspaceReadResult
