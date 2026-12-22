package server

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	apphub "github.com/RedHuang-0622/seelex/application/hub"
	"github.com/RedHuang-0622/seelex/contract/dto"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
)

// dot_chat_rpc.go —— 会话中心聊天面（v30 D4/S03/S08）的板侧处理器：
// dot.chat.{list,create,invite,summon,leave,delete}。
//
// 分工：结构不变式在 store/chatsession；管辖权（owner 可删 / member 禁删 /
// 非成员不可入）与传唤复用判据在 boot 端口实现；本文件只做协议翻译，并把
// summon 的开场白投递到 a2a 会话（走与 turn.on 同一条 Wake + DeliverTurn 链）。

// chatPort 取装配的聊天写面端口；未装配时给出可读的拒绝。
func (s *Server) chatPort() (apphub.ChatSessionManager, *contracthub.ProtocolError) {
	if s.opts.ChatSessionsManager == nil {
		return nil, protocolError(contracthub.ErrCodeCapabilityMissing, "本板未装配聊天会话写面（dot.chat.*）",
			"dot.chat.* 需要数据根上的 chat_sessions 索引；确认 hub 以带 store 的方式启动")
	}
	return s.opts.ChatSessionsManager, nil
}

// handleDotChatList 是 dot.chat.list：某 Dot 的全部聊天窗口。
func handleDotChatList(ctx context.Context, s *Server, _ *connState, frame contracthub.Frame) (any, *contracthub.ProtocolError) {
	chat, refused := s.chatPort()
	if refused != nil {
		return nil, refused
	}
	var params contracthub.DotChatListParams
	if err := json.Unmarshal(paramsOrEmpty(frame), &params); err != nil {
		return nil, protocolError(LocalCodeBadFrame, "dot.chat.list 参数无法解析: "+err.Error(),
			`参数形如 {"dot_id":"…"}`)
	}
	if err := params.Validate(); err != nil {
		return nil, protocolError(LocalCodeBadFrame, "dot.chat.list 参数非法: "+err.Error(), "dot_id 必填")
	}
	sessions, err := chat.List(ctx, strings.TrimSpace(params.DotID))
	if err != nil {
		return nil, protocolError(LocalCodeBadFrame, "读聊天会话失败: "+err.Error(), "索引损坏按 store/chatsession 诊断处置")
	}
	return &contracthub.DotChatListResult{Sessions: sessions}, nil
}

// handleDotChatCreate 是 dot.chat.create：直聊/群聊建档。
func handleDotChatCreate(ctx context.Context, s *Server, _ *connState, frame contracthub.Frame) (any, *contracthub.ProtocolError) {
	chat, refused := s.chatPort()
	if refused != nil {
		return nil, refused
	}
	var params contracthub.DotChatCreateParams
	if err := json.Unmarshal(paramsOrEmpty(frame), &params); err != nil {
		return nil, protocolError(LocalCodeBadFrame, "dot.chat.create 参数无法解析: "+err.Error(),
			`参数形如 {"owner_dot_id":"…","kind":"direct|group|dot_a2a","title":"…","member_dot_ids":[…]}`)
	}
	if err := params.Validate(); err != nil {
		return nil, protocolError(LocalCodeBadFrame, "dot.chat.create 参数非法: "+err.Error(), err.Error())
	}
	session, err := chat.Create(ctx, apphub.ChatCreateInput{
		Kind:             string(params.Kind),
		Title:            params.Title,
		OwnerDotID:       params.OwnerDotID,
		CoordinatorDotID: params.CoordinatorDotID,
		Members:          params.MemberDotIDs,
	})
	if err != nil {
		return nil, protocolError(LocalCodeBadFrame, "dot.chat.create 失败: "+err.Error(), "结构不变式与判据见 store/chatsession")
	}
	s.logf("dot.chat.create: session=%s kind=%s owner=%s", session.SessionID, session.Kind, session.OwnerDotID)
	s.publishBoardEvent(contracthub.MethodBoardEvent, "", map[string]any{
		"kind": "sessions.changed", "session_ids": []string{session.SessionID},
	})
	return &contracthub.DotChatCreateResult{Session: session}, nil
}

// handleDotChatInvite 是 dot.chat.invite：把 Dot 拉进群聊。
func handleDotChatInvite(ctx context.Context, s *Server, _ *connState, frame contracthub.Frame) (any, *contracthub.ProtocolError) {
	chat, refused := s.chatPort()
	if refused != nil {
		return nil, refused
	}
	var params contracthub.DotChatInviteParams
	if err := json.Unmarshal(paramsOrEmpty(frame), &params); err != nil {
		return nil, protocolError(LocalCodeBadFrame, "dot.chat.invite 参数无法解析: "+err.Error(),
			`参数形如 {"session_id":"…","actor_dot_id":"…","dot_id":"…","role":"member"}`)
	}
	if err := params.Validate(); err != nil {
		return nil, protocolError(LocalCodeBadFrame, "dot.chat.invite 参数非法: "+err.Error(), err.Error())
	}
	session, err := chat.Invite(ctx, params.SessionID, params.ActorDotID, params.DotID, params.Role)
	if err != nil {
		return nil, protocolError(LocalCodeBadFrame, "dot.chat.invite 失败: "+err.Error(),
			"非 owner/coordinator 会被结构性拒绝（not_in_jurisdiction）")
	}
	s.logf("dot.chat.invite: session=%s dot=%s", params.SessionID, params.DotID)
	return &contracthub.DotChatSessionResult{Session: session}, nil
}

// handleDotChatSummon 是 dot.chat.summon：传唤另一 Dot（S08）。
// 新建/复用 a2a 会话后，把开场白作为目标 Dot 的第一回合投进该会话
// （Wake + DeliverTurn 与 turn.on 同一条链；目标 Dot 应答后，发起方经
// dot_chat_grep/dot_chat_inspect 在该会话读回答案）。
func handleDotChatSummon(ctx context.Context, s *Server, _ *connState, frame contracthub.Frame) (any, *contracthub.ProtocolError) {
	chat, refused := s.chatPort()
	if refused != nil {
		return nil, refused
	}
	var params contracthub.DotChatSummonParams
	if err := json.Unmarshal(paramsOrEmpty(frame), &params); err != nil {
		return nil, protocolError(LocalCodeBadFrame, "dot.chat.summon 参数无法解析: "+err.Error(),
			`参数形如 {"caller_dot_id":"…","target_dot_id":"…","opening_line":"…"}`)
	}
	if err := params.Validate(); err != nil {
		return nil, protocolError(LocalCodeBadFrame, "dot.chat.summon 参数非法: "+err.Error(), err.Error())
	}
	session, err := chat.Summon(ctx, params.CallerDotID, params.TargetDotID, params.OpeningLine)
	if err != nil {
		return nil, protocolError(LocalCodeBadFrame, "dot.chat.summon 失败: "+err.Error(), "传唤会话按同对 Dot 确定性复用")
	}
	opening := strings.TrimSpace(params.OpeningLine)
	if opening != "" {
		// 开场白 = 目标 Dot 在 a2a 会话的第一回合（@ 目标 Dot：唤醒仲裁直聊分支永远唤醒）。
		if _, _, bound := s.hostConn(session.SessionID); !bound {
			if _, wakeErr := s.Wake(ctx, session.SessionID, "dot.chat.summon"); wakeErr != nil {
				return nil, wakeFailure(wakeErr, session.SessionID)
			}
		}
		turnID := s.nextTurnID(session.SessionID)
		if deliverErr := s.DeliverTurn(session.SessionID, turnID, "", contracthub.HostInput{
			Text: opening,
			Dot: &contracthub.DotTurnContext{
				DotID: params.TargetDotID, SenderName: params.CallerDotID,
				ChatSessionID: session.SessionID,
				Mentions:      []dto.MentionRef{{TargetKind: dto.MentionTargetDot, TargetID: params.TargetDotID}},
				// a2a 传唤会话是双 Dot 同室：开场白必须以**被传唤者**的人设跑
				// （宿主固定人设是发起方/owner——S08 的应答视角靠这一格修正）。
				WakeDots: []string{params.TargetDotID},
			},
		}); deliverErr != nil {
			return nil, protocolError(contracthub.ErrCodeHostUnreachable,
				fmt.Sprintf("a2a 会话 %q 的宿主不可达: %v", session.SessionID, deliverErr),
				"传唤会话已建档；开场白投递失败可重试 dot.chat.summon（复用同一会话）")
		}
	}
	s.logf("dot.chat.summon: session=%s caller=%s target=%s", session.SessionID, params.CallerDotID, params.TargetDotID)
	s.publishBoardEvent(contracthub.MethodBoardEvent, "", map[string]any{
		"kind": "sessions.changed", "session_ids": []string{session.SessionID},
	})
	return &contracthub.DotChatSummonResult{Session: session}, nil
}

// handleDotChatLeave 是 dot.chat.leave：成员退群（owner 退群触发顺位继承）。
func handleDotChatLeave(ctx context.Context, s *Server, _ *connState, frame contracthub.Frame) (any, *contracthub.ProtocolError) {
	chat, refused := s.chatPort()
	if refused != nil {
		return nil, refused
	}
	var params contracthub.DotChatLeaveParams
	if err := json.Unmarshal(paramsOrEmpty(frame), &params); err != nil {
		return nil, protocolError(LocalCodeBadFrame, "dot.chat.leave 参数无法解析: "+err.Error(),
			`参数形如 {"session_id":"…","dot_id":"…"}`)
	}
	if err := params.Validate(); err != nil {
		return nil, protocolError(LocalCodeBadFrame, "dot.chat.leave 参数非法: "+err.Error(), err.Error())
	}
	session, err := chat.Leave(ctx, params.SessionID, params.DotID)
	if err != nil {
		return nil, protocolError(LocalCodeBadFrame, "dot.chat.leave 失败: "+err.Error(),
			"owner 退群会顺位继承；全员退群转 orphan 只读归档")
	}
	s.logf("dot.chat.leave: session=%s dot=%s", params.SessionID, params.DotID)
	return &contracthub.DotChatSessionResult{Session: session}, nil
}

// handleDotChatDelete 是 dot.chat.delete：owner 专属（S03——member 结构性拒绝
// guest_cannot_delete；非成员 not_in_jurisdiction）。
func handleDotChatDelete(ctx context.Context, s *Server, _ *connState, frame contracthub.Frame) (any, *contracthub.ProtocolError) {
	chat, refused := s.chatPort()
	if refused != nil {
		return nil, refused
	}
	var params contracthub.DotChatDeleteParams
	if err := json.Unmarshal(paramsOrEmpty(frame), &params); err != nil {
		return nil, protocolError(LocalCodeBadFrame, "dot.chat.delete 参数无法解析: "+err.Error(),
			`参数形如 {"session_id":"…","actor_dot_id":"…"}`)
	}
	if err := params.Validate(); err != nil {
		return nil, protocolError(LocalCodeBadFrame, "dot.chat.delete 参数非法: "+err.Error(), err.Error())
	}
	view, found, getErr := chatLookupView(ctx, s, params.SessionID)
	if getErr != nil {
		return nil, protocolError(LocalCodeBadFrame, "读聊天会话失败: "+getErr.Error(), "")
	}
	if err := chat.Delete(ctx, params.SessionID, params.ActorDotID); err != nil {
		return nil, protocolError(LocalCodeBadFrame, "dot.chat.delete 失败: "+err.Error(),
			"owner 才能删除；member 收 guest_cannot_delete，非成员收 not_in_jurisdiction")
	}
	s.logf("dot.chat.delete: session=%s actor=%s", params.SessionID, params.ActorDotID)
	s.publishBoardEvent(contracthub.MethodBoardEvent, "", map[string]any{
		"kind": "sessions.changed", "session_ids": []string{params.SessionID},
	})
	if !found {
		return &contracthub.DotChatSessionResult{Deleted: true}, nil
	}
	return &contracthub.DotChatSessionResult{Session: view, Deleted: true}, nil
}

// chatLookupView 是 handler 的只读视图（走同一 manager 的 List 反查，避免再造
// 第二个读面）。
func chatLookupView(ctx context.Context, s *Server, sessionID string) (dto.ChatSessionView, bool, error) {
	chat, refused := s.chatPort()
	if refused != nil {
		return dto.ChatSessionView{}, false, refused
	}
	_ = chat
	if s.opts.ChatSessions == nil {
		return dto.ChatSessionView{}, false, nil
	}
	return s.opts.ChatSessions.Get(ctx, sessionID)
}
