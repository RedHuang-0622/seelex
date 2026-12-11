package server

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"log"
	"strings"

	apphub "github.com/RedHuang-0622/seelex/application/hub"
	"github.com/RedHuang-0622/seelex/contract/dto"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
	protocol "github.com/RedHuang-0622/seelex/contract/protocol"
)

// handleQueueCommit 是就绪队列**整批提交**的板侧路由：板只校验形状并转发，
// 真正的追加/幂等/保序在归属宿主的应用层（就绪队列是服务端权威事实）。
//
// 回执是 protocol.QueueCommitReceipt（接受 / 实际入队条数 / 幂等跳过条数）。
func handleQueueCommit(ctx context.Context, s *Server, _ *connState, frame contracthub.Frame) (any, *contracthub.ProtocolError) {
	var params contracthub.QueueCommitParams
	if err := frame.DecodeParams(&params); err != nil {
		return nil, protocolError(LocalCodeBadFrame, "queue.commit 参数无法解析: "+err.Error(),
			`参数形如 {"session_id":"s-...","items":[{"client_msg_id":"c-1","content":"..."}]}`)
	}
	params.SessionID = strings.TrimSpace(params.SessionID)
	if err := params.Validate(); err != nil {
		return nil, protocolError(LocalCodeBadFrame, "queue.commit 参数非法: "+err.Error(),
			"session_id 与非空 items 必填；每条 client_msg_id 与 content 非空且同批唯一")
	}
	raw, refusal := s.invokeOwner(ctx, params.SessionID, contracthub.MethodQueueCommit,
		apphub.UnitMethodQueueCommit, params)
	if refusal != nil {
		return nil, refusal
	}
	var result contracthub.QueueCommitResult
	if err := json.Unmarshal(raw, &result); err != nil {
		return nil, protocolError(LocalCodeReadFailed, "queue.commit 回执非法: "+err.Error(),
			"宿主必须回 QueueCommitResult")
	}
	return &result, nil
}

// handleQueueReorder 是**已登记的废弃面**（旧编辑端口）：就绪队列 append-only，
// 排序属于前端那一段（编辑队列）。行为逐字不变，只多一行废弃告警。
//
// 旧面 = queue.reorder；新面 = queue.commit 整批提交；调用方 = 驱动与 GUI；
// 删除里程碑 = M3 前端停用后删除；
// 归零验证命令 = go test ./application/hub/server ./driver/... -count=1。
func handleQueueReorder(ctx context.Context, s *Server, _ *connState, frame contracthub.Frame) (any, *contracthub.ProtocolError) {
	log.Printf("hub: queue.reorder 已废弃（就绪队列 append-only，排序属于前端编辑队列）；新面 = queue.commit")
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

// handleQueueRecall 是**已登记的废弃面**（旧编辑端口）：就绪队列 append-only，
// 撤回属于前端那一段（编辑队列：退回输入框继续编辑）。行为逐字不变，只多一行
// 废弃告警。
//
// 旧面 = queue.recall；新面 = queue.commit 整批提交；调用方 = 驱动与 GUI；
// 删除里程碑 = M3 前端停用后删除；
// 归零验证命令 = go test ./application/hub/server ./driver/... -count=1。
func handleQueueRecall(ctx context.Context, s *Server, _ *connState, frame contracthub.Frame) (any, *contracthub.ProtocolError) {
	log.Printf("hub: queue.recall 已废弃（就绪队列 append-only，撤回属于前端编辑队列）；新面 = queue.commit")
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
	if s.opts.EditFork != nil {
		return handleBoardOwnedMessageEdit(ctx, s, params)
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

func handleBoardOwnedMessageEdit(ctx context.Context, s *Server, params contracthub.MessageEditParams) (any, *contracthub.ProtocolError) {
	parentEntry, err := s.opts.Index.Get(ctx, params.SessionID)
	if err != nil {
		return nil, protocolError(contracthub.ErrCodeSessionNotFound,
			fmt.Sprintf("会话 %q 不在索引里", params.SessionID),
			"先 session.list 确认父会话，再重新打开编辑器")
	}
	childID := newForkSessionID(params.SessionID, params.Request.OperationID)
	createdIndex := false
	if _, err := s.opts.Index.Get(ctx, childID); err != nil {
		now := s.opts.Now().UTC()
		entry := contracthub.SessionEntry{
			SessionID: childID, State: contracthub.SessionStateDormant,
			Title: parentEntry.Title, UpdatedAt: now, LastActiveAt: now,
		}
		if err := s.opts.Index.Put(ctx, entry); err != nil {
			return nil, protocolError(LocalCodeBadFrame, "创建分叉会话索引失败: "+err.Error(),
				"板子先登记子会话身份；索引写入失败时不会尝试跨会话落盘")
		}
		createdIndex = true
	}
	rollbackIndex := func() {
		if createdIndex {
			_ = s.opts.Index.Remove(context.Background(), childID)
		}
	}

	prepare := params
	prepare.PrepareOnly = true
	raw, refusal := s.invokeOwner(ctx, params.SessionID, contracthub.MethodMessageEdit,
		apphub.UnitMethodMessageEdit, prepare)
	if refusal != nil {
		rollbackIndex()
		return nil, refusal
	}
	var plan protocol.EditUserMessageForkResult
	if err := json.Unmarshal(raw, &plan); err != nil {
		rollbackIndex()
		return nil, protocolError(LocalCodeReadFailed, "session.edit_and_fork 准备回执非法: "+err.Error(),
			"父宿主必须回含 fork_request 的准备回执")
	}
	if plan.ForkRequest == nil {
		rollbackIndex()
		return nil, protocolError(LocalCodeReadFailed, "session.edit_and_fork 缺少分叉计划",
			"父宿主必须解析并校验目标，再交回 fork_request")
	}
	if err := s.opts.EditFork.CreateFork(ctx, params.SessionID, childID, *plan.ForkRequest); err != nil {
		rollbackIndex()
		return nil, protocolError(LocalCodeJournalFailed, "创建分叉会话快照失败: "+err.Error(),
			"子会话落盘由 hub 在无跨会话限制的写权域内完成；检查数据根后重试同一 operation_id")
	}
	if _, err := s.Wake(ctx, childID, "session.edit_and_fork"); err != nil {
		_ = s.opts.EditFork.DeleteFork(context.Background(), childID)
		rollbackIndex()
		return nil, wakeFailure(err, childID)
	}
	chatParams := contracthub.ConversationChatParams{
		Ref:     dto.ConversationSessionRef{Kind: dto.ConversationMain, SessionID: childID},
		Request: dto.ConversationChatRequest{Message: params.Request.NewText},
	}
	chatRaw, chatRefusal := s.invokeOwner(ctx, childID, contracthub.MethodConversationChat,
		apphub.UnitMethodConversationChat, chatParams)
	if chatRefusal != nil {
		return nil, chatRefusal
	}
	var receipt dto.ChatReceipt
	if err := json.Unmarshal(chatRaw, &receipt); err != nil || !receipt.Accepted {
		if err == nil {
			err = fmt.Errorf("conversation.chat 未受理")
		}
		return nil, protocolError(LocalCodeReadFailed, "分叉会话首轮提交失败: "+err.Error(),
			"子会话已创建；用返回的 child_session_id 或会话列表重新打开后重试")
	}
	s.publishBoardEvent(contracthub.MethodBoardEvent, "", map[string]any{
		"kind": "sessions.changed", "session_id": childID,
	})
	return &protocol.EditUserMessageForkResult{
		ChildSessionID: childID, ForkPoint: plan.ForkPoint,
	}, nil
}

func newForkSessionID(parentSessionID, operationID string) string {
	sum := sha256.Sum256([]byte(parentSessionID + "\x00" + operationID))
	return fmt.Sprintf("fork_%x", sum[:12])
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
