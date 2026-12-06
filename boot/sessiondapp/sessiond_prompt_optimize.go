package sessiondapp

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/RedHuang-0622/Seele/seelectx"
	"github.com/RedHuang-0622/Seele/types"
	"github.com/RedHuang-0622/seelex/application/assembly"
	apphub "github.com/RedHuang-0622/seelex/application/hub"
	"github.com/RedHuang-0622/seelex/application/promptopt"
	"github.com/RedHuang-0622/seelex/contract/dto"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
)

// quickChatCompleter 把引擎 QuickChat / StreamCompleter 折成 promptopt.Completer
// + promptopt.StreamCompleter（单轮、无工具、独立 history；在 Dot 会话里自动注入 RoleDot）。
type quickChatSource interface {
	QuickChat() (seelectx.QuickChat, error)
}

type quickChatCompleter struct {
	runtime quickChatSource
	dotID   string
}

type quickChatStreamSource interface {
	CompleteStream(ctx context.Context, messages []types.Message, onChunk func(string)) (string, error)
}

func (c quickChatCompleter) scopedContext(ctx context.Context) context.Context {
	if c.dotID != "" {
		return dto.WithSceneScope(ctx, dto.SceneScope{
			SceneID: "dot:" + c.dotID,
			Role:    dto.RoleDot,
		})
	}
	return ctx
}

func (c quickChatCompleter) Complete(ctx context.Context, system, user string) (string, error) {
	qc, err := c.runtime.QuickChat()
	if err != nil {
		return "", err
	}
	message, err := qc.Complete(c.scopedContext(ctx), seelectx.QuickChatRequest{
		Messages: []types.Message{
			{Role: "system", Content: &system},
			{Role: "user", Content: &user},
		},
	})
	if err != nil {
		return "", err
	}
	if message.Content == nil {
		return "", nil
	}
	return *message.Content, nil
}

func (c quickChatCompleter) CompleteStream(ctx context.Context, system, user string, onDelta func(string)) (string, error) {
	if streamer, ok := c.runtime.(quickChatStreamSource); ok {
		return streamer.CompleteStream(c.scopedContext(ctx), []types.Message{
			{Role: "system", Content: &system},
			{Role: "user", Content: &user},
		}, onDelta)
	}
	text, err := c.Complete(ctx, system, user)
	if err == nil && onDelta != nil && text != "" {
		onDelta(text)
	}
	return text, err
}

func hostInvokeTurnContext(ctx context.Context) context.Context {
	if ctx == nil {
		return context.Background()
	}
	// conversation.chat returns an acceptance receipt; the turn it starts is
	// asynchronous and must outlive the host.invoke RPC. handleInvoke cancels its
	// per-call context as soon as the receipt is produced, so deriving the turn
	// context from it cancels every remotely submitted turn before the stream
	// starts. Values (not request cancellation) stay attached for diagnostics.
	return context.WithoutCancel(ctx)
}

// SessionP2Invocations registers the existing conversation owner methods as
// host units. It only lifts and shifts calls; queue ordering, edit/fork
// atomicity, search budgets and recovery classification stay in their owners.
func SessionP2Invocations(sessionAssembly *SessionAssembly) map[string]InvokeHandler {
	return SessionP2InvocationsWithStream(sessionAssembly, "", nil, nil)
}

// SessionP2InvocationsWithStream 与 SessionP2Invocations 同源，额外注入 Dot 身份
// 与插件清单（供 conversation.chat / prompt.optimize 注入完整 Dot 上下文）及
// 提示词优化流式推送回调（经 host.event.publish 推往前端）。
func SessionP2InvocationsWithStream(sessionAssembly *SessionAssembly, dotID string, dotPlugins []string, publishPromptDelta func(streamID, text string)) map[string]InvokeHandler {
	if sessionAssembly == nil || sessionAssembly.Application == nil {
		return nil
	}
	components := assembly.ComponentsFor(sessionAssembly.Application)
	out := make(map[string]InvokeHandler)

	if queue := components.Conversation.Queue; queue != nil {
		out[apphub.UnitMethodQueueReorder] = func(_ context.Context, raw json.RawMessage) (any, error) {
			var params contracthub.QueueReorderParams
			if err := json.Unmarshal(raw, &params); err != nil {
				return nil, err
			}
			if err := params.Validate(); err != nil {
				return nil, err
			}
			if err := queue.ReorderQueuedInput(params.SessionID, params.From, params.To); err != nil {
				return nil, err
			}
			return contracthub.QueueReorderResult{}, nil
		}
		out[apphub.UnitMethodQueueRecall] = func(_ context.Context, raw json.RawMessage) (any, error) {
			var params contracthub.QueueRecallParams
			if err := json.Unmarshal(raw, &params); err != nil {
				return nil, err
			}
			if err := params.Validate(); err != nil {
				return nil, err
			}
			text, err := queue.RecallQueuedInput(params.SessionID, params.Index)
			if err != nil {
				return nil, err
			}
			return contracthub.QueueRecallResult{Text: text}, nil
		}
	}
	if edit := components.Conversation.EditFork; edit != nil {
		out[apphub.UnitMethodMessageEdit] = func(ctx context.Context, raw json.RawMessage) (any, error) {
			var params contracthub.MessageEditParams
			if err := json.Unmarshal(raw, &params); err != nil {
				return nil, err
			}
			if err := params.Validate(); err != nil {
				return nil, err
			}
			if params.PrepareOnly {
				return edit.PrepareUserMessageFork(ctx, params.SessionID, params.Request)
			}
			turnCtx := hostInvokeTurnContext(ctx)
			if dotID != "" {
				turnCtx = dotTurnContext(turnCtx, dotID, params.SessionID, sessionAssembly.Runtime, dotPlugins)
			}
			return edit.EditUserMessageAndFork(turnCtx, params.SessionID, params.Request)
		}
	}
	if search := components.Conversation.HistorySearch; search != nil {
		out[apphub.UnitMethodHistorySearch] = func(ctx context.Context, raw json.RawMessage) (any, error) {
			var params contracthub.HistorySearchParams
			if err := json.Unmarshal(raw, &params); err != nil {
				return nil, err
			}
			if err := params.Validate(); err != nil {
				return nil, err
			}
			return search.SearchHistory(ctx, params.Query, params.Limit)
		}
	}
	// v30 M4/D11：提示词优化（QuickChat / StreamCompleter 承载；优化判据在 application/promptopt）。
	// dot-session 装配同样可用（Dot 管理面板优化 dot_system 提示词走 master 宿主 + RoleDot）。
	if sessionAssembly.Runtime != nil {
		service := promptopt.Service{Completer: quickChatCompleter{runtime: sessionAssembly.Runtime, dotID: dotID}}
		out[apphub.UnitMethodPromptOptimize] = func(ctx context.Context, raw json.RawMessage) (any, error) {
			var request dto.PromptOptimizeRequest
			if err := json.Unmarshal(raw, &request); err != nil {
				return nil, err
			}
			streamID := ""
			if request.ContextMeta != nil {
				streamID = request.ContextMeta["_stream_id"]
			}
			if publishPromptDelta != nil {
				return service.OptimizeStream(ctx, request, func(partial string) {
					publishPromptDelta(streamID, partial)
				})
			}
			return service.Optimize(ctx, request)
		}
	}
	if conversation := components.Conversation.Unified; conversation != nil {
		out[apphub.UnitMethodConversationView] = func(ctx context.Context, raw json.RawMessage) (any, error) {
			var params contracthub.ConversationViewParams
			if err := json.Unmarshal(raw, &params); err != nil {
				return nil, err
			}
			if err := params.Validate(); err != nil {
				return nil, err
			}
			return conversation.View(ctx, params.Ref, params.Request)
		}
		out[apphub.UnitMethodConversationChat] = func(ctx context.Context, raw json.RawMessage) (any, error) {
			var params contracthub.ConversationChatParams
			if err := json.Unmarshal(raw, &params); err != nil {
				return nil, err
			}
			if err := params.Validate(); err != nil {
				return nil, err
			}
			turnCtx := hostInvokeTurnContext(ctx)
			if dotID != "" {
				turnCtx = dotTurnContext(turnCtx, dotID, params.Ref.SessionID, sessionAssembly.Runtime, dotPlugins)
				if msgID := strings.TrimSpace(params.Request.ClientMsgID); msgID != "" {
					turnCtx = WithTurnClientMsgIDs(turnCtx, msgID)
				} else if len(TurnClientMsgIDsFromContext(turnCtx)) == 0 {
					turnCtx = WithTurnClientMsgIDs(turnCtx, "gui-"+strings.TrimSpace(params.Ref.SessionID))
				}
			}
			return conversation.Chat(turnCtx, params.Ref, params.Request)
		}
		out[apphub.UnitMethodConversationRecover] = func(ctx context.Context, raw json.RawMessage) (any, error) {
			var params contracthub.ConversationRecoverParams
			if err := json.Unmarshal(raw, &params); err != nil {
				return nil, err
			}
			if err := params.Validate(); err != nil {
				return nil, err
			}
			return conversation.Recover(ctx, params.Ref)
		}
	}
	return out
}
