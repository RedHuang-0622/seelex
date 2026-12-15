package sessiondapp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/RedHuang-0622/Seele/seelectx"
	"github.com/RedHuang-0622/Seele/types"
	"github.com/RedHuang-0622/seelex/application/assembly"
	applicationconversation "github.com/RedHuang-0622/seelex/application/conversation"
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

// sessiondQueueAttachmentResolver 按会话媒体分区解析附件 ref（唯一实现：
// backend/tool/io/media.SessionMedia 的 ResolveUserImages / ResolveUserDocuments）。
//
// ref 不在本会话媒体分区时返回错误——宁可让用户重选，也不写一条指着打不开的
// 附件的消息。解析纪律只有这一份（application/conversation.ResolveQueueCommitBatch
// 负责把它变成整批失败）。
func sessiondQueueAttachmentResolver(ctx context.Context, sessionAssembly *SessionAssembly) applicationconversation.QueueAttachmentResolver {
	return func(sessionID string, imageRefs, documentRefs []string) ([]dto.ComposerImage, []dto.ComposerDocument, error) {
		if sessionAssembly == nil || sessionAssembly.Runtime == nil || sessionAssembly.Runtime.ComposerMedia() == nil {
			return nil, nil, errors.New("会话媒体面未装配")
		}
		media := sessionAssembly.Runtime.ComposerMedia()
		images, err := media.ResolveUserImages(ctx, sessionID, imageRefs)
		if err != nil {
			return nil, nil, err
		}
		documents, err := media.ResolveUserDocuments(ctx, sessionID, documentRefs)
		if err != nil {
			return nil, nil, err
		}
		return images, documents, nil
	}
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
		// 就绪队列**整批提交**（两段队列的第二段入口）：板只做路由，
		// 权威追加/幂等/保序在会话域的应用层（就绪队列是服务端权威事实）。
		out[apphub.UnitMethodQueueCommit] = func(ctx context.Context, raw json.RawMessage) (any, error) {
			var params contracthub.QueueCommitParams
			if err := json.Unmarshal(raw, &params); err != nil {
				return nil, err
			}
			if err := params.Validate(); err != nil {
				return nil, err
			}
			// 附件 ref 在**目标宿主**解析（会话媒体分区在这里）：任一条解析
			// 失败 → 整批失败，不入队任何一条（半批入队会让用户以为这一批都
			// 进去了，剩下那几条凭空消失）。
			items, err := applicationconversation.ResolveQueueCommitBatch(
				params.SessionID, params.Items, sessiondQueueAttachmentResolver(ctx, sessionAssembly))
			if err != nil {
				return nil, err
			}
			receipt, err := queue.QueueCommit(params.SessionID, items)
			if err != nil {
				return nil, err
			}
			return contracthub.QueueCommitResult{Receipt: receipt}, nil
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
		// 文档附件的两格端口在注册时定下（装配期固定）：提交面是
		// application/session.SubmitApplication，解析面是本宿主会话媒体分区。
		var documentChatSubmit attachmentChatSubmitter
		if submit := components.Session.Submit; submit != nil {
			documentChatSubmit = submit
		}
		var documentChatMedia documentRefResolver
		if sessionAssembly.Runtime != nil {
			if media := sessionAssembly.Runtime.ComposerMedia(); media != nil {
				documentChatMedia = media
			}
		}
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
			// 带附件的一条输入走附件感知提交面（图片/文档 ref 在本会话媒体分区解析成
			// 展示元数据）；其余形状逐字交给 unified 会话面。
			if len(params.Request.DocumentRefs) > 0 || len(params.Request.ImageRefs) > 0 {
				return submitChatWithDocumentRefs(turnCtx, params.Ref, params.Request, documentChatSubmit, documentChatMedia)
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

// attachmentChatSubmitter 是会话提交口的带附件形态（唯一实现：
// `application/session.SubmitApplication`；结构满足，装配处直接交出组件指针）。
type attachmentChatSubmitter interface {
	SubmitToSessionWithAttachmentsReceipt(
		ctx context.Context,
		sessionID, text string,
		images []dto.ComposerImage,
		documents []dto.ComposerDocument,
		clientMsgID string,
	) (dto.ChatReceipt, error)
}

// documentRefResolver 是宿主媒体分区的一份窄读面：把会话里已落盘的图片/文档 ref
// 解析成展示元数据（唯一实现：`backend/tool/io/media.SessionMedia.ResolveUserImages`
// 与 `ResolveUserDocuments`）。
type documentRefResolver interface {
	ResolveUserImages(ctx context.Context, sessionID string, refs []string) ([]dto.ComposerImage, error)
	ResolveUserDocuments(ctx context.Context, sessionID string, refs []string) ([]dto.ComposerDocument, error)
}

// submitChatWithDocumentRefs 是 conversation.chat 的**唯一**带附件分支。
//
// 为什么要在这里单独走一次、而不是继续 `UnifiedApplication.Chat`：统一会话面的
// 主会话适配器只把正文转给提交口（`UnifiedDeps.SubmitToSession` 没有附件通道），
// 附件 ref 到不了 `application/session.SubmitApplication`。本函数先把图片/文档 ref
// 在**本会话媒体分区**解析成展示元数据，再交给同一份附件感知提交实现（准入顺序、
// 草稿物化、标题派生、排队与回执仍全部由那个 owner 负责，这里不复制它们）。
//
// 解析失败（任一 ref 不在本会话媒体分区 / 空 ref）整条显式拒绝：与 mono 形态的
// GUI 桥面同口径——宁可让用户重选，也不写一条指着打不开的附件的消息。
func submitChatWithDocumentRefs(
	ctx context.Context,
	ref dto.ConversationSessionRef,
	request dto.ConversationChatRequest,
	submit attachmentChatSubmitter,
	resolve documentRefResolver,
) (dto.ChatReceipt, error) {
	ref = dto.NormalizeConversationRef(ref)
	if ref.Kind != dto.ConversationMain {
		return dto.ChatReceipt{}, fmt.Errorf("conversation.chat: 附件只支持主会话（收到 %q）", ref.Kind)
	}
	if submit == nil {
		return dto.ChatReceipt{}, errors.New("conversation.chat: 会话提交面未装配，无法携带附件")
	}
	if resolve == nil {
		return dto.ChatReceipt{}, errors.New("conversation.chat: 宿主没有媒体解析面，无法解析附件")
	}
	if len(request.ImageRefs) == 0 && len(request.DocumentRefs) == 0 {
		return dto.ChatReceipt{}, errors.New("conversation.chat: 附件 ref 全部为空或解析结果为空")
	}
	var images []dto.ComposerImage
	if len(request.ImageRefs) > 0 {
		resolved, err := resolve.ResolveUserImages(ctx, ref.SessionID, request.ImageRefs)
		if err != nil {
			return dto.ChatReceipt{}, fmt.Errorf("conversation.chat: 图片附件解析失败: %w", err)
		}
		if len(resolved) == 0 {
			return dto.ChatReceipt{}, errors.New("conversation.chat: 图片附件 ref 全部为空或解析结果为空")
		}
		images = resolved
	}
	var documents []dto.ComposerDocument
	if len(request.DocumentRefs) > 0 {
		resolved, err := resolve.ResolveUserDocuments(ctx, ref.SessionID, request.DocumentRefs)
		if err != nil {
			return dto.ChatReceipt{}, fmt.Errorf("conversation.chat: 文档附件解析失败: %w", err)
		}
		if len(resolved) == 0 {
			return dto.ChatReceipt{}, errors.New("conversation.chat: 文档附件 ref 全部为空或解析结果为空")
		}
		documents = resolved
	}
	receipt, err := submit.SubmitToSessionWithAttachmentsReceipt(
		ctx, ref.SessionID, request.Message, images, documents, strings.TrimSpace(request.ClientMsgID),
	)
	if err != nil {
		return dto.ChatReceipt{}, err
	}
	// 回执规范化与 unified 主会话适配器同形（那里是唯一先例）：身份字段以 ref /
	// 请求为准，空 recovery 落在 live。提交面本身也会填这三格，这里只是保证两条
	// 路径对前端给出同一种回执。
	receipt.SessionID = ref.SessionID
	receipt.ClientMsgID = strings.TrimSpace(request.ClientMsgID)
	if receipt.State == "" {
		receipt.State = dto.RecoveryLive
	}
	return receipt, nil
}
