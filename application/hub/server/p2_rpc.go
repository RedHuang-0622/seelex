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

func handleQueueReorder(ctx context.Context, s *Server, _ *connState, frame contracthub.Frame) (any, *contracthub.ProtocolError) {
	var params contracthub.QueueReorderParams
	if err := frame.DecodeParams(&params); err != nil {
		return nil, protocolError(LocalCodeBadFrame, "queue.reorder 参数无法解析: "+err.Error(),
			`参数形如 {"session_id":"s-...","from":0,"to":1}`)
	}
	params.SessionID = strings.TrimSpace(params.SessionID)
	if err := params.Validate(); err != nil {
		return nil, protocolError(LocalCodeBadFrame, "queue.reorder 参数非法: "+err.Error(),
			"session_id 与两个非负下标必填")
	}
	raw, refusal := s.invokeOwner(ctx, params.SessionID, contracthub.MethodQueueReorder,
		apphub.UnitMethodQueueReorder, params)
	if refusal != nil {
		return nil, refusal
	}
	var result contracthub.QueueReorderResult
	if err := json.Unmarshal(raw, &result); err != nil {
		return nil, protocolError(LocalCodeReadFailed, "queue.reorder 回执非法: "+err.Error(),
			"宿主必须回 QueueReorderResult")
	}
	return &result, nil
}

func handleQueueRecall(ctx context.Context, s *Server, _ *connState, frame contracthub.Frame) (any, *contracthub.ProtocolError) {
	var params contracthub.QueueRecallParams
	if err := frame.DecodeParams(&params); err != nil {
		return nil, protocolError(LocalCodeBadFrame, "queue.recall 参数无法解析: "+err.Error(),
			`参数形如 {"session_id":"s-...","index":0}`)
	}
	params.SessionID = strings.TrimSpace(params.SessionID)
	if err := params.Validate(); err != nil {
		return nil, protocolError(LocalCodeBadFrame, "queue.recall 参数非法: "+err.Error(),
			"session_id 与非负 index 必填")
	}
	raw, refusal := s.invokeOwner(ctx, params.SessionID, contracthub.MethodQueueRecall,
		apphub.UnitMethodQueueRecall, params)
	if refusal != nil {
		return nil, refusal
	}
	var result contracthub.QueueRecallResult
	if err := json.Unmarshal(raw, &result); err != nil {
		return nil, protocolError(LocalCodeReadFailed, "queue.recall 回执非法: "+err.Error(),
			"宿主必须回 QueueRecallResult")
	}
	return &result, nil
}

func handleMessageEdit(ctx context.Context, s *Server, _ *connState, frame contracthub.Frame) (any, *contracthub.ProtocolError) {
	var params contracthub.MessageEditParams
	if err := frame.DecodeParams(&params); err != nil {
		return nil, protocolError(LocalCodeBadFrame, "session.edit_and_fork 参数无法解析: "+err.Error(),
			`参数形如 {"session_id":"s-...","request":{...}}`)
	}
	params.SessionID = strings.TrimSpace(params.SessionID)
	if err := params.Validate(); err != nil {
		return nil, protocolError(LocalCodeBadFrame, "session.edit_and_fork 参数非法: "+err.Error(),
			"原子编辑必须带 session_id 与完整 request")
	}
	raw, refusal := s.invokeOwner(ctx, params.SessionID, contracthub.MethodMessageEdit,
		apphub.UnitMethodMessageEdit, params)
	if refusal != nil {
		return nil, refusal
	}
	var result protocol.EditUserMessageForkResult
	if err := json.Unmarshal(raw, &result); err != nil {
		return nil, protocolError(LocalCodeReadFailed, "session.edit_and_fork 回执非法: "+err.Error(),
			"宿主必须回 EditUserMessageForkResult")
	}
	return &result, nil
}

func handleHistorySearch(ctx context.Context, s *Server, _ *connState, frame contracthub.Frame) (any, *contracthub.ProtocolError) {
	var params contracthub.HistorySearchParams
	if err := frame.DecodeParams(&params); err != nil {
		return nil, protocolError(LocalCodeBadFrame, "history.search 参数无法解析: "+err.Error(),
			`参数形如 {"session_id":"s-...","query":"...","limit":3}`)
	}
	params.SessionID = strings.TrimSpace(params.SessionID)
	params.Query = strings.TrimSpace(params.Query)
	if err := params.Validate(); err != nil {
		return nil, protocolError(LocalCodeBadFrame, "history.search 参数非法: "+err.Error(),
			"session_id 与非空 query 必填")
	}
	raw, refusal := s.invokeOwner(ctx, params.SessionID, contracthub.MethodHistorySearch,
		apphub.UnitMethodHistorySearch, params)
	if refusal != nil {
		return nil, refusal
	}
	var result dto.SearchResult
	if err := json.Unmarshal(raw, &result); err != nil {
		return nil, protocolError(LocalCodeReadFailed, "history.search 回执非法: "+err.Error(),
			"宿主必须回 dto.SearchResult")
	}
	return &result, nil
}

func handleConversationView(ctx context.Context, s *Server, _ *connState, frame contracthub.Frame) (any, *contracthub.ProtocolError) {
	var params contracthub.ConversationViewParams
	if err := frame.DecodeParams(&params); err != nil {
		return nil, protocolError(LocalCodeBadFrame, "conversation.view 参数无法解析: "+err.Error(),
			`参数形如 {"ref":{...},"request":{...}}`)
	}
	if err := params.Validate(); err != nil {
		return nil, protocolError(LocalCodeBadFrame, "conversation.view 参数非法: "+err.Error(),
			"conversation ref 必须能定位所属 sessiond")
	}
	routeSession, _ := contracthub.ConversationRouteSessionID(params.Ref)
	raw, refusal := s.invokeOwner(ctx, routeSession, contracthub.MethodConversationView,
		apphub.UnitMethodConversationView, params)
	if refusal != nil {
		return nil, refusal
	}
	var result dto.SessionRecordPage
	if err := json.Unmarshal(raw, &result); err != nil {
		return nil, protocolError(LocalCodeReadFailed, "conversation.view 回执非法: "+err.Error(),
			"宿主必须回 dto.SessionRecordPage")
	}
	return &result, nil
}

func handleConversationChat(ctx context.Context, s *Server, _ *connState, frame contracthub.Frame) (any, *contracthub.ProtocolError) {
	var params contracthub.ConversationChatParams
	if err := frame.DecodeParams(&params); err != nil {
		return nil, protocolError(LocalCodeBadFrame, "conversation.chat 参数无法解析: "+err.Error(),
			`参数形如 {"ref":{...},"request":{"message":"..."}}`)
	}
	if err := params.Validate(); err != nil {
		return nil, protocolError(LocalCodeBadFrame, "conversation.chat 参数非法: "+err.Error(),
			"ref 与非空 message 必填")
	}
	routeSession, _ := contracthub.ConversationRouteSessionID(params.Ref)
	raw, refusal := s.invokeOwner(ctx, routeSession, contracthub.MethodConversationChat,
		apphub.UnitMethodConversationChat, params)
	if refusal != nil {
		return nil, refusal
	}
	var result dto.ChatReceipt
	if err := json.Unmarshal(raw, &result); err != nil {
		return nil, protocolError(LocalCodeReadFailed, "conversation.chat 回执非法: "+err.Error(),
			"宿主必须回 dto.ChatReceipt")
	}
	return &result, nil
}

func handleConversationRecover(ctx context.Context, s *Server, _ *connState, frame contracthub.Frame) (any, *contracthub.ProtocolError) {
	var params contracthub.ConversationRecoverParams
	if err := frame.DecodeParams(&params); err != nil {
		return nil, protocolError(LocalCodeBadFrame, "conversation.recover 参数无法解析: "+err.Error(),
			`参数形如 {"ref":{...}}`)
	}
	if err := params.Validate(); err != nil {
		return nil, protocolError(LocalCodeBadFrame, "conversation.recover 参数非法: "+err.Error(),
			"conversation ref 必须能定位所属 sessiond")
	}
	routeSession, _ := contracthub.ConversationRouteSessionID(params.Ref)
	raw, refusal := s.invokeOwner(ctx, routeSession, contracthub.MethodConversationRecover,
		apphub.UnitMethodConversationRecover, params)
	if refusal != nil {
		return nil, refusal
	}
	var result dto.SessionRecovery
	if err := json.Unmarshal(raw, &result); err != nil {
		return nil, protocolError(LocalCodeReadFailed, "conversation.recover 回执非法: "+err.Error(),
			"宿主必须回 dto.SessionRecovery；该方法是只读状态投影")
	}
	return &result, nil
}
