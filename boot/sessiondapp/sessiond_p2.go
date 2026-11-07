package sessiondapp

import (
	"context"
	"encoding/json"

	"github.com/RedHuang-0622/seelex/application/assembly"
	apphub "github.com/RedHuang-0622/seelex/application/hub"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
)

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
			return edit.EditUserMessageAndFork(ctx, params.SessionID, params.Request)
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
			return conversation.Chat(hostInvokeTurnContext(ctx), params.Ref, params.Request)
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
