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
	return s.invokeOwnerWithActor(ctx, sessionID, protocolMethod, unitMethod, params, nil)
}

func (s *Server) invokeOwnerWithActor(
	ctx context.Context,
	sessionID, protocolMethod, unitMethod string,
	params any,
	actor *contracthub.HostInvokeActor,
) (result []byte, refusal *contracthub.ProtocolError) {
	raw, err := s.invokeHost(ctx, sessionID, unitMethod, params, actor)
	if err == nil {
		return raw, nil
	}
	if errors.Is(err, apphub.ErrHostNotBound) {
		return nil, protocolError(contracthub.ErrCodeHostUnreachable,
			fmt.Sprintf("会话 %q 当前没有已注册宿主，无法执行 %s", sessionID, protocolMethod),
			"先 session.resume 或 turn.on 拉起宿主，再执行该操作")
	}
	if errors.Is(err, apphub.ErrSessionNotFound) {
		return nil, notFoundSession(sessionID)
	}
	if hostUnavailableError(err) {
		return nil, protocolError(contracthub.ErrCodeHostUnreachable,
			fmt.Sprintf("会话 %q 的 sessiond 未能激活，无法执行 %s: %v", sessionID, protocolMethod, err),
			"检查 hub 的 SEELEX_SESSIOND_BIN / sessiond 启动日志；激活超时后重试")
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

func hostInvokeActor(conn *connState) *contracthub.HostInvokeActor {
	if conn == nil || conn.hello == nil {
		return nil
	}
	actor := &contracthub.HostInvokeActor{
		DriverID:   conn.hello.DriverID,
		DriverKind: conn.hello.Kind,
	}
	if actor.DriverID == "" && actor.DriverKind == "" {
		return nil
	}
	return actor
}
