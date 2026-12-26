package server

import (
	"context"
	"encoding/json"
	"fmt"

	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
)

// MemoryDispatcher 是 Hub 服务端消费记忆系统 v2 路由器的窄端口
// （由 boot/hubapp.HubMemoryRouter 结构满足）。
type MemoryDispatcher interface {
	Dispatch(ctx context.Context, method string, rawParams json.RawMessage) (any, *contracthub.ProtocolError)
}

func handleMemoryDispatch(ctx context.Context, s *Server, _ *connState, frame contracthub.Frame) (any, *contracthub.ProtocolError) {
	if s.opts.Memory == nil {
		return nil, contracthub.NewProtocolError(
			contracthub.ErrCodeCapabilityMissing,
			fmt.Sprintf("hub 未装配记忆系统路由器，无法执行 %s", frame.Method),
		).WithRemedy("在 hubsrv.Options.Memory 注入 HubMemoryRouter")
	}
	return s.opts.Memory.Dispatch(ctx, frame.Method, paramsOrEmpty(frame))
}
