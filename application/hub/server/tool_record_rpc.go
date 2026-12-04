package server

import (
	"context"
	"encoding/json"
	"strings"

	apphub "github.com/RedHuang-0622/seelex/application/hub"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
	protocol "github.com/RedHuang-0622/seelex/contract/protocol"
)

func handleToolRecordBoard(ctx context.Context, s *Server, _ *connState, frame contracthub.Frame) (any, *contracthub.ProtocolError) {
	var params contracthub.ToolRecordParams
	if err := frame.DecodeParams(&params); err != nil {
		return nil, protocolError(LocalCodeBadFrame, "tool_record.board 参数无法解析: "+err.Error(),
			`参数形如 {"session_id":"s-...","op":"board|enabled|set_enabled"}`)
	}
	params.SessionID = strings.TrimSpace(params.SessionID)
	if err := params.Validate(); err != nil {
		return nil, protocolError(LocalCodeBadFrame, "tool_record.board 参数非法: "+err.Error(),
			"所有 tool_record 操作都必须显式带 session_id")
	}
	raw, refusal := s.invokeOwner(ctx, params.SessionID, contracthub.MethodToolRecordBoard,
		apphub.UnitMethodToolRecordBoard, params)
	if refusal != nil {
		return nil, refusal
	}
	var result contracthub.ToolRecordResult
	if err := json.Unmarshal(raw, &result); err != nil {
		return nil, protocolError(LocalCodeReadFailed, "tool_record.board 回执非法: "+err.Error(),
			"宿主必须回 ToolRecordResult")
	}
	return &result, nil
}

func handleReferenceResult(ctx context.Context, s *Server, _ *connState, frame contracthub.Frame) (any, *contracthub.ProtocolError) {
	var params contracthub.ReferenceToolResultParams
	if err := frame.DecodeParams(&params); err != nil {
		return nil, protocolError(LocalCodeBadFrame, "reference.tool_result 参数无法解析: "+err.Error(),
			`参数形如 {"session_id":"s-...","result_ref":"...","offset":0,"limit":100}`)
	}
	params.SessionID = strings.TrimSpace(params.SessionID)
	if err := params.Validate(); err != nil {
		return nil, protocolError(LocalCodeBadFrame, "reference.tool_result 参数非法: "+err.Error(),
			"必须显式带 session_id 和 result_ref")
	}
	raw, refusal := s.invokeOwner(ctx, params.SessionID, contracthub.MethodReferenceResult,
		apphub.UnitMethodReferenceResult, params)
	if refusal != nil {
		return nil, refusal
	}
	var result protocol.ToolResultPage
	if err := json.Unmarshal(raw, &result); err != nil {
		return nil, protocolError(LocalCodeReadFailed, "reference.tool_result 回执非法: "+err.Error(),
			"宿主必须回 ToolResultPage")
	}
	return &result, nil
}

func handleRoleSessionRead(ctx context.Context, s *Server, _ *connState, frame contracthub.Frame) (any, *contracthub.ProtocolError) {
	var params contracthub.RoleSessionReadParams
	if err := frame.DecodeParams(&params); err != nil {
		return nil, protocolError(LocalCodeBadFrame, "role_session.read 参数无法解析: "+err.Error(),
			`参数形如 {"main_session_id":"s-...","role_name":"...","role_session_id":"..."}`)
	}
	params.MainSessionID = strings.TrimSpace(params.MainSessionID)
	params.RoleName = strings.TrimSpace(params.RoleName)
	if err := params.Validate(); err != nil {
		return nil, protocolError(LocalCodeBadFrame, "role_session.read 参数非法: "+err.Error(),
			"main_session_id 与 role_name 必填")
	}
	raw, refusal := s.invokeOwner(ctx, params.MainSessionID, contracthub.MethodRoleSessionRead,
		apphub.UnitMethodRoleSessionRead, params)
	if refusal != nil {
		return nil, refusal
	}
	var result contracthub.RoleSessionReadResult
	if err := json.Unmarshal(raw, &result); err != nil {
		return nil, protocolError(LocalCodeReadFailed, "role_session.read 回执非法: "+err.Error(),
			"宿主必须回 dto.RoleSnapshot")
	}
	return &result, nil
}
