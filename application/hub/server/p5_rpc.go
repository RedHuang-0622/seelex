package server

import (
	"context"
	"encoding/json"
	"strings"

	apphub "github.com/RedHuang-0622/seelex/application/hub"
	"github.com/RedHuang-0622/seelex/contract/dto"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
	protocol "github.com/RedHuang-0622/seelex/contract/protocol"
)

func handleAccountDetails(ctx context.Context, s *Server, _ *connState, frame contracthub.Frame) (any, *contracthub.ProtocolError) {
	var params contracthub.AccountDetailsParams
	if err := frame.DecodeParams(&params); err != nil {
		return nil, protocolError(LocalCodeBadFrame, "account.details 参数无法解析: "+err.Error(), "检查 name")
	}
	return invokeAccountResult[dto.AccountDetails](ctx, s, params.SessionID, params.Name,
		contracthub.MethodAccountDetails, apphub.UnitMethodAccountDetails, params)
}

func handleAccountUpsert(ctx context.Context, s *Server, _ *connState, frame contracthub.Frame) (any, *contracthub.ProtocolError) {
	var params contracthub.AccountUpsertParams
	if err := frame.DecodeParams(&params); err != nil {
		return nil, protocolError(LocalCodeBadFrame, "account.upsert 参数无法解析: "+err.Error(), "检查 draft/update")
	}
	if err := params.Validate(); err != nil {
		return nil, protocolError(LocalCodeBadFrame, "account.upsert 参数非法: "+err.Error(), "只允许 draft 或 update")
	}
	raw, refusal := s.invokeOwner(ctx, params.SessionID, contracthub.MethodAccountUpsert, apphub.UnitMethodAccountUpsert, params)
	if refusal != nil {
		return nil, refusal
	}
	if params.Draft != nil {
		var result dto.AccountAddResult
		if err := json.Unmarshal(raw, &result); err != nil {
			return nil, protocolError(LocalCodeReadFailed, "account.upsert(add) 回执非法: "+err.Error(), "宿主必须回 AccountAddResult")
		}
		return &result, nil
	}
	var result dto.AccountDetails
	if err := json.Unmarshal(raw, &result); err != nil {
		return nil, protocolError(LocalCodeReadFailed, "account.upsert(update) 回执非法: "+err.Error(), "宿主必须回 AccountDetails")
	}
	return &result, nil
}

func handleAccountDelete(ctx context.Context, s *Server, _ *connState, frame contracthub.Frame) (any, *contracthub.ProtocolError) {
	var params contracthub.AccountDetailsParams
	if err := frame.DecodeParams(&params); err != nil {
		return nil, protocolError(LocalCodeBadFrame, "account.delete 参数无法解析: "+err.Error(), "检查 name")
	}
	return invokeAccountResult[dto.AccountDetails](ctx, s, params.SessionID, params.Name,
		contracthub.MethodAccountDelete, apphub.UnitMethodAccountDelete, params)
}

func handleAccountWindow(ctx context.Context, s *Server, _ *connState, frame contracthub.Frame) (any, *contracthub.ProtocolError) {
	var params contracthub.AccountWindowParams
	if err := frame.DecodeParams(&params); err != nil {
		return nil, protocolError(LocalCodeBadFrame, "account.window 参数无法解析: "+err.Error(), "检查 name/window")
	}
	raw, refusal := s.invokeOwner(ctx, params.SessionID, contracthub.MethodAccountWindow, apphub.UnitMethodAccountWindow, params)
	if refusal != nil {
		return nil, refusal
	}
	var result int
	if err := json.Unmarshal(raw, &result); err != nil {
		return nil, protocolError(LocalCodeReadFailed, "account.window 回执非法: "+err.Error(), "宿主必须回 int")
	}
	return result, nil
}

func invokeAccountResult[T any](
	ctx context.Context, s *Server, sessionID, name, protocolMethod, unitMethod string, params any,
) (any, *contracthub.ProtocolError) {
	if strings.TrimSpace(sessionID) == "" || strings.TrimSpace(name) == "" {
		return nil, protocolError(LocalCodeBadFrame, protocolMethod+" 参数非法", "session_id 与 name 必填")
	}
	raw, refusal := s.invokeOwner(ctx, sessionID, protocolMethod, unitMethod, params)
	if refusal != nil {
		return nil, refusal
	}
	var result T
	if err := json.Unmarshal(raw, &result); err != nil {
		return nil, protocolError(LocalCodeReadFailed, protocolMethod+" 回执非法: "+err.Error(), "宿主回执形状不符")
	}
	return &result, nil
}

func handleSSHUserSpaces(ctx context.Context, s *Server, _ *connState, frame contracthub.Frame) (any, *contracthub.ProtocolError) {
	var params contracthub.AccountRouteParams
	if err := frame.DecodeParams(&params); err != nil {
		return nil, protocolError(LocalCodeBadFrame, "ssh.user_spaces 参数无法解析: "+err.Error(), "检查 session_id")
	}
	raw, refusal := s.invokeOwner(ctx, params.SessionID, contracthub.MethodSSHUserSpaces, apphub.UnitMethodSSHUserSpaces, params)
	if refusal != nil {
		return nil, refusal
	}
	var result protocol.SessionSSHInfo
	if err := json.Unmarshal(raw, &result); err != nil {
		return nil, protocolError(LocalCodeReadFailed, "ssh.user_spaces 回执非法: "+err.Error(), "宿主必须回 SessionSSHInfo")
	}
	return &result, nil
}

func handleSSHSet(ctx context.Context, s *Server, _ *connState, frame contracthub.Frame) (any, *contracthub.ProtocolError) {
	var params contracthub.SSHSetParams
	if err := frame.DecodeParams(&params); err != nil {
		return nil, protocolError(LocalCodeBadFrame, "ssh.set 参数无法解析: "+err.Error(), "检查 op")
	}
	if err := params.Validate(); err != nil {
		return nil, protocolError(LocalCodeBadFrame, "ssh.set 参数非法: "+err.Error(), "检查 op")
	}
	raw, refusal := s.invokeOwner(ctx, params.SessionID, contracthub.MethodSSHSet, apphub.UnitMethodSSHSet, params)
	if refusal != nil {
		return nil, refusal
	}
	var result protocol.SessionSSHInfo
	if err := json.Unmarshal(raw, &result); err != nil {
		return nil, protocolError(LocalCodeReadFailed, "ssh.set 回执非法: "+err.Error(), "宿主必须回 SessionSSHInfo")
	}
	return &result, nil
}
