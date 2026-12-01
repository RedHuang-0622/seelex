package server

import (
	"context"
	"encoding/json"
	"strings"

	apphub "github.com/RedHuang-0622/seelex/application/hub"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
)

// prompt_optimize_rpc.go —— prompt.optimize 的板侧处理器（v30 M4/D11）：
// 板只做 host.invoke 隧道翻译——参数校验后把 dto.PromptOptimizeRequest 交给
// params.SessionID 指定的活宿主（引擎 QuickChat 承载，优化判据在
// application/promptopt），回执原样带回。板不解释提示词、不缓存改写稿。
func handlePromptOptimize(ctx context.Context, s *Server, _ *connState, frame contracthub.Frame) (any, *contracthub.ProtocolError) {
	var params contracthub.PromptOptimizeParams
	if err := json.Unmarshal(paramsOrEmpty(frame), &params); err != nil {
		return nil, protocolError(LocalCodeBadFrame, "prompt.optimize 参数无法解析: "+err.Error(),
			`参数形如 {"session_id":"…","target_kind":"dot_system|subagent_role|user_composer","draft":"…"}`)
	}
	if err := params.Validate(); err != nil {
		return nil, protocolError(LocalCodeBadFrame, "prompt.optimize 参数非法: "+err.Error(), err.Error())
	}
	raw, err := s.InvokeHost(ctx, strings.TrimSpace(params.SessionID), apphub.UnitMethodPromptOptimize, params.PromptOptimizeRequest)
	if err != nil {
		return nil, promptOptimizeFailure(err, strings.TrimSpace(params.SessionID))
	}
	var result contracthub.PromptOptimizeResult
	if err := json.Unmarshal(raw, &result); err != nil {
		return nil, protocolError(LocalCodeBadFrame, "prompt.optimize 回执无法解析: "+err.Error(), "")
	}
	return &result, nil
}

// promptOptimizeFailure 把激活/隧道失败翻成线上码。
//
// 映射表只有 wakeFailure 一份（会话不存在 / 本板不能拉起 / 拉起失败 / 宿主没回执
// 各是各的事实）：这里不另写一份，只补方法名前缀保留现场可读性。尤其是
// "会话不在索引里"必须是 SESSION_NOT_FOUND——曾经一律折叠成 HOST_UNREACHABLE，
// 现场只会看到「hub: session not found」，排查被引向宿主进程方向。
func promptOptimizeFailure(err error, sessionID string) *contracthub.ProtocolError {
	protocol := wakeFailure(err, sessionID)
	if protocol != nil {
		protocol.Message = "prompt.optimize 宿主调用失败: " + protocol.Message
	}
	return protocol
}
