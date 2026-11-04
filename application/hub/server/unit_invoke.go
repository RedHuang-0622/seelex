package server

import (
	"context"
	"errors"
	"fmt"

	apphub "github.com/RedHuang-0622/seelex/application/hub"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
)

// invokeOwner is the only host.invoke error-mapping edge for driver-facing
// unit routes.
func (s *Server) invokeOwner(
	ctx context.Context,
	sessionID, protocolMethod, unitMethod string,
	params any,
) (result []byte, refusal *contracthub.ProtocolError) {
	raw, err := s.InvokeHost(ctx, sessionID, unitMethod, params)
	if err == nil {
		return raw, nil
	}
	if errors.Is(err, apphub.ErrHostNotBound) {
		return nil, protocolError(contracthub.ErrCodeHostUnreachable,
			fmt.Sprintf("会话 %q 当前没有已注册宿主，无法执行 %s", sessionID, protocolMethod),
			"先 session.resume 或 turn.on 拉起宿主，再执行该操作")
	}
	var hostErr *contracthub.ProtocolError
	if errors.As(err, &hostErr) {
		return nil, hostErr
	}
	if errors.Is(err, ErrHostNoReply) {
		return nil, protocolError(contracthub.ErrCodeHostUnreachable,
			protocolMethod+" 已发给宿主，但宿主没有回执: "+err.Error(),
			"重试；持续失败时检查 sessiond 是否卡住")
	}
	return nil, protocolError(LocalCodeReadFailed, protocolMethod+" 失败: "+err.Error(),
		"看 sessiond 日志；该操作的 owner 在宿主侧")
}
