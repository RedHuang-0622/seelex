package server

import (
	"context"
	"encoding/json"

	apphub "github.com/RedHuang-0622/seelex/application/hub"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
)

func handleSessionFork(ctx context.Context, s *Server, _ *connState, frame contracthub.Frame) (any, *contracthub.ProtocolError) {
	var params contracthub.SessionForkParams
	if err := frame.DecodeParams(&params); err != nil {
		return nil, protocolError(LocalCodeBadFrame, "session.fork 参数无法解析: "+err.Error(), "检查 parent_session_id")
	}
	raw, refusal := s.invokeOwner(ctx, params.ParentSessionID, contracthub.MethodSessionFork, apphub.UnitMethodSessionFork, params)
	if refusal != nil {
		return nil, refusal
	}
	var child string
	if err := json.Unmarshal(raw, &child); err != nil {
		return nil, protocolError(LocalCodeReadFailed, "session.fork 回执非法: "+err.Error(), "宿主必须回 child session id")
	}
	return &contracthub.SessionForkResult{ChildSessionID: child}, nil
}

func handleSessionDelete(ctx context.Context, s *Server, _ *connState, frame contracthub.Frame) (any, *contracthub.ProtocolError) {
	var params contracthub.SessionDeleteParams
	if err := frame.DecodeParams(&params); err != nil {
		return nil, protocolError(LocalCodeBadFrame, "session.delete 参数无法解析: "+err.Error(), "检查 session_id")
	}
	_, refusal := s.invokeOwner(ctx, params.SessionID, contracthub.MethodSessionDelete, apphub.UnitMethodSessionDelete, params)
	if refusal != nil {
		return nil, refusal
	}
	return map[string]any{"deleted": true}, nil
}

func handleSessionArchive(ctx context.Context, s *Server, _ *connState, frame contracthub.Frame) (any, *contracthub.ProtocolError) {
	var params contracthub.SessionArchiveParams
	if err := frame.DecodeParams(&params); err != nil {
		return nil, protocolError(LocalCodeBadFrame, "session.archive 参数无法解析: "+err.Error(), "检查 session_id")
	}
	_, refusal := s.invokeOwner(ctx, params.SessionID, contracthub.MethodSessionArchive, apphub.UnitMethodSessionArchive, params)
	if refusal != nil {
		return nil, refusal
	}
	return map[string]any{"archived": true}, nil
}

func handleSessionMeta(ctx context.Context, s *Server, _ *connState, frame contracthub.Frame) (any, *contracthub.ProtocolError) {
	var params contracthub.SessionMetaParams
	if err := frame.DecodeParams(&params); err != nil {
		return nil, protocolError(LocalCodeBadFrame, "session.meta 参数无法解析: "+err.Error(), "检查 meta")
	}
	_, refusal := s.invokeOwner(ctx, params.SessionID, contracthub.MethodSessionMeta, apphub.UnitMethodSessionMeta, params)
	if refusal != nil {
		return nil, refusal
	}
	return &params.Meta, nil
}
