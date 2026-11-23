package server

import (
	"context"
	"encoding/json"
	"errors"

	apphub "github.com/RedHuang-0622/seelex/application/hub"
	"github.com/RedHuang-0622/seelex/contract/dto"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
)

// dot_sessions_rpc.go —— v29 的 Dot 指针与管辖权管理面：
//   - dot.session.list
//   - dot.session.continue
//   - dot.session.end
//   - dot.session.delete
//   - dot.share
//   - dot.revoke
//
// 越权是结构性拒绝（not_in_jurisdiction / guest_cannot_delete / pointer_not_active），
// 绝不产生审批卡、绝不挂起。

func (s *Server) dotPointerPort() (apphub.DotSessionPointers, *contracthub.ProtocolError) {
	if s.opts.DotPointers == nil {
		return nil, protocolError(contracthub.ErrCodeCapabilityMissing,
			"本板未装配 Dot 指针仓储（--store-path 缺失或 boot 未接线）",
			"dot.session.* 与 dot.share/revoke 需要数据根上的 dots/<id>/dots_pointer.jsonl")
	}
	return s.opts.DotPointers, nil
}

func dotJurisdictionFailure(err error) *contracthub.ProtocolError {
	var refusal apphub.DotJurisdictionRefusal
	if errors.As(err, &refusal) && refusal != nil {
		code := refusal.JurisdictionCode()
		remedy := "检查该会话是否在当前 Dot 的指针管辖内（dot.session.list）"
		switch code {
		case contracthub.DotRefusalGuestCannotDelete:
			remedy = "客场地 Dot 只能 continue/end，不能 delete；请由 owner Dot 删除"
		case contracthub.DotRefusalPointerNotActive:
			remedy = "指针已结束、已孤立或会话已删除，不能继续操作"
		}
		return protocolError(code, err.Error(), remedy)
	}
	return protocolError(LocalCodeBadFrame, err.Error(),
		"检查 dot_id、session_id 与 grants（grants 仅允许 continue / end）")
}

func handleDotSessionList(ctx context.Context, s *Server, _ *connState, frame contracthub.Frame) (any, *contracthub.ProtocolError) {
	pointers, refused := s.dotPointerPort()
	if refused != nil {
		return nil, refused
	}
	var params contracthub.DotSessionListParams
	if err := json.Unmarshal(paramsOrEmpty(frame), &params); err != nil {
		return nil, protocolError(LocalCodeBadFrame, "dot.session.list 参数无法解析: "+err.Error(),
			`参数形如 {"dot_id":"dot-..."}`)
	}
	if err := params.Validate(); err != nil {
		return nil, protocolError(LocalCodeBadFrame, err.Error(), "提供目标 dot_id")
	}
	list, err := pointers.List(ctx, params.DotID)
	if err != nil {
		return nil, dotJurisdictionFailure(err)
	}
	if list == nil {
		list = []dto.DotPointerView{}
	}
	return &contracthub.DotSessionListResult{Pointers: list}, nil
}

func handleDotSessionContinue(ctx context.Context, s *Server, _ *connState, frame contracthub.Frame) (any, *contracthub.ProtocolError) {
	pointers, refused := s.dotPointerPort()
	if refused != nil {
		return nil, refused
	}
	var params contracthub.DotSessionOpParams
	if err := json.Unmarshal(paramsOrEmpty(frame), &params); err != nil {
		return nil, protocolError(LocalCodeBadFrame, "dot.session.continue 参数无法解析: "+err.Error(),
			`参数形如 {"dot_id":"dot-...","session_id":"..."}`)
	}
	if err := params.Validate(contracthub.MethodDotSessionContinue); err != nil {
		return nil, protocolError(LocalCodeBadFrame, err.Error(), "提供 dot_id 与 session_id")
	}
	view, err := pointers.Authorize(ctx, params.DotID, params.SessionID, "continue")
	if err != nil {
		return nil, dotJurisdictionFailure(err)
	}
	return &contracthub.DotSessionOpResult{Pointer: view}, nil
}

func handleDotSessionEnd(ctx context.Context, s *Server, _ *connState, frame contracthub.Frame) (any, *contracthub.ProtocolError) {
	pointers, refused := s.dotPointerPort()
	if refused != nil {
		return nil, refused
	}
	var params contracthub.DotSessionOpParams
	if err := json.Unmarshal(paramsOrEmpty(frame), &params); err != nil {
		return nil, protocolError(LocalCodeBadFrame, "dot.session.end 参数无法解析: "+err.Error(),
			`参数形如 {"dot_id":"dot-...","session_id":"..."}`)
	}
	if err := params.Validate(contracthub.MethodDotSessionEnd); err != nil {
		return nil, protocolError(LocalCodeBadFrame, err.Error(), "提供 dot_id 与 session_id")
	}
	view, err := pointers.End(ctx, params.DotID, params.SessionID)
	if err != nil {
		return nil, dotJurisdictionFailure(err)
	}
	return &contracthub.DotSessionOpResult{Pointer: view}, nil
}

func handleDotSessionDelete(ctx context.Context, s *Server, conn *connState, frame contracthub.Frame) (any, *contracthub.ProtocolError) {
	pointers, refused := s.dotPointerPort()
	if refused != nil {
		return nil, refused
	}
	var params contracthub.DotSessionOpParams
	if err := json.Unmarshal(paramsOrEmpty(frame), &params); err != nil {
		return nil, protocolError(LocalCodeBadFrame, "dot.session.delete 参数无法解析: "+err.Error(),
			`参数形如 {"dot_id":"dot-...","session_id":"..."}`)
	}
	if err := params.Validate(contracthub.MethodDotSessionDelete); err != nil {
		return nil, protocolError(LocalCodeBadFrame, err.Error(), "提供 dot_id 与 session_id")
	}
	view, err := pointers.Authorize(ctx, params.DotID, params.SessionID, "delete")
	if err != nil {
		return nil, dotJurisdictionFailure(err)
	}
	// 如果会话仍在索引中，走既有 session.delete 链（同时触发 MarkSessionGone）；
	// 如果会话已不在索引里，直接打墓碑确保状态收敛。
	if _, idxErr := s.opts.Index.Get(ctx, params.SessionID); idxErr == nil {
		delPayload, _ := json.Marshal(contracthub.SessionDeleteParams{SessionID: params.SessionID})
		delFrame := contracthub.Frame{
			V:      frame.V,
			ID:     frame.ID,
			Method: contracthub.MethodSessionDelete,
			Params: delPayload,
		}
		if _, delRefused := handleSessionDelete(ctx, s, conn, delFrame); delRefused != nil {
			return nil, delRefused
		}
	} else {
		_, _ = pointers.MarkSessionGone(ctx, params.SessionID)
	}
	view.State = "session_gone"
	return &contracthub.DotSessionOpResult{Pointer: view, Deleted: true}, nil
}

func handleDotShare(ctx context.Context, s *Server, _ *connState, frame contracthub.Frame) (any, *contracthub.ProtocolError) {
	pointers, refused := s.dotPointerPort()
	if refused != nil {
		return nil, refused
	}
	var params contracthub.DotShareParams
	if err := json.Unmarshal(paramsOrEmpty(frame), &params); err != nil {
		return nil, protocolError(LocalCodeBadFrame, "dot.share 参数无法解析: "+err.Error(),
			`参数形如 {"dot_id":"...","session_id":"...","guest_dot_id":"...","grants":["continue","end"]}`)
	}
	if err := params.Validate(); err != nil {
		return nil, protocolError(LocalCodeBadFrame, err.Error(), "检查 dot.share 参数")
	}
	view, err := pointers.Share(ctx, params.DotID, params.SessionID, params.GuestDotID, params.Grants)
	if err != nil {
		return nil, dotJurisdictionFailure(err)
	}
	return &contracthub.DotShareResult{Pointer: view}, nil
}

func handleDotRevoke(ctx context.Context, s *Server, _ *connState, frame contracthub.Frame) (any, *contracthub.ProtocolError) {
	pointers, refused := s.dotPointerPort()
	if refused != nil {
		return nil, refused
	}
	var params contracthub.DotRevokeParams
	if err := json.Unmarshal(paramsOrEmpty(frame), &params); err != nil {
		return nil, protocolError(LocalCodeBadFrame, "dot.revoke 参数无法解析: "+err.Error(),
			`参数形如 {"dot_id":"...","session_id":"...","guest_dot_id":"..."}`)
	}
	if err := params.Validate(); err != nil {
		return nil, protocolError(LocalCodeBadFrame, err.Error(), "检查 dot.revoke 参数")
	}
	view, err := pointers.Revoke(ctx, params.DotID, params.SessionID, params.GuestDotID)
	if err != nil {
		return nil, dotJurisdictionFailure(err)
	}
	return &contracthub.DotShareResult{Pointer: view}, nil
}
