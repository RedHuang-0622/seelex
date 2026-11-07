package server

import (
	"context"
	"errors"
	"strings"

	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
)

func handleHostSubsessionReclaim(
	ctx context.Context,
	s *Server,
	_ *connState,
	frame contracthub.Frame,
) (any, *contracthub.ProtocolError) {
	var params contracthub.HostSubsessionReclaimParams
	if err := frame.DecodeParams(&params); err != nil {
		return nil, protocolError(LocalCodeBadFrame, "host.subsession.reclaim 参数无法解析: "+err.Error(), "检查 main_session_id / session_id")
	}
	if err := params.Validate(); err != nil {
		return nil, protocolError(LocalCodeBadFrame, err.Error(), "只提交团队绑定的一个子会话；主会话不能回收自己")
	}
	if s == nil || s.reclaimer == nil {
		return nil, protocolError(
			contracthub.ErrCodeCapabilityMissing,
			"hub 未装配跨会话回收端口",
			"使用同一数据根启动 hub；team_close 不能在其他会话的 sessiond 内直接删除",
		)
	}
	if err := s.reclaimer.ReclaimSubsession(
		ctx,
		strings.TrimSpace(params.MainSessionID),
		strings.TrimSpace(params.SessionID),
		strings.TrimSpace(params.Reason),
	); err != nil {
		var protocol *contracthub.ProtocolError
		if errors.As(err, &protocol) {
			return nil, protocol
		}
		return nil, protocolError(
			LocalCodeReclaimFailed,
			"跨会话回收失败: "+err.Error(),
			"确认目标仍是该团队的成员/工作项会话，并在团队收口后重试",
		)
	}
	return contracthub.HostSubsessionReclaimResult{
		SessionID: params.SessionID,
		Reclaimed: true,
	}, nil
}
