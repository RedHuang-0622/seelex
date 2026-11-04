package server

import (
	"context"
	"encoding/json"
	"strings"

	apphub "github.com/RedHuang-0622/seelex/application/hub"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
)

func handleGoalPause(ctx context.Context, s *Server, conn *connState, frame contracthub.Frame) (any, *contracthub.ProtocolError) {
	return handleGoalControl(ctx, s, frame, contracthub.MethodGoalPause, apphub.UnitMethodGoalPause)
}

func handleGoalContinue(ctx context.Context, s *Server, conn *connState, frame contracthub.Frame) (any, *contracthub.ProtocolError) {
	return handleGoalControl(ctx, s, frame, contracthub.MethodGoalContinue, apphub.UnitMethodGoalContinue)
}

func handleGoalControl(
	ctx context.Context,
	s *Server,
	frame contracthub.Frame,
	method, unitMethod string,
) (any, *contracthub.ProtocolError) {
	var params contracthub.GoalControlParams
	if err := frame.DecodeParams(&params); err != nil {
		return nil, protocolError(LocalCodeBadFrame, method+" 参数无法解析: "+err.Error(),
			`参数形如 {"session_id":"s-..."}`)
	}
	params.SessionID = strings.TrimSpace(params.SessionID)
	if err := params.Validate(); err != nil {
		return nil, protocolError(LocalCodeBadFrame, method+" 参数非法: "+err.Error(),
			"目标动作必须显式指名会话：板不替驱动猜当前视图")
	}
	raw, refusal := s.invokeOwner(ctx, params.SessionID, method, unitMethod, params)
	if refusal != nil {
		return nil, refusal
	}
	var result contracthub.GoalControlResult
	if err := json.Unmarshal(raw, &result); err != nil {
		return nil, protocolError(LocalCodeReadFailed, method+" 回执形状非法: "+err.Error(),
			"宿主必须回 GoalControlResult（session_id/action/accepted）")
	}
	if result.SessionID != params.SessionID || !result.Accepted {
		return nil, protocolError(LocalCodeReadFailed, method+" 回执未确认受理",
			"宿主回执与请求不一致；检查 sessiond 的目标写位装配")
	}
	return &result, nil
}
