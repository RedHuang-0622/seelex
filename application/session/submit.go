package session

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/RedHuang-0622/seelex/contract/dto"
)

// SubmitDeps supplies draft materialization, loaded/content state sampling,
// restore and the conversation submit command.
type SubmitDeps struct {
	Materialize func(sessionID, text string) error
	// IsDraftTarget runs before Materialize. A freshly materialized draft has
	// an activated engine but no persisted SessionRecord yet; Resume would try
	// to cold-load that non-existent file and reject the first question.
	IsDraftTarget func(sessionID string) bool
	Loaded        func(sessionID string) (loaded, contentUnloaded bool)
	Resume        func(sessionID string) error
	// RouteSigil hands a command/skill invocation to the existing application
	// input router. The callback binds the explicit session before dispatch.
	RouteSigil func(context.Context, string, string) error
	// Submit 把一条输入交给对话提交口；images 是这条输入随行的图片附件
	// （输入框拖拽 / 粘贴），没有图时为 nil。
	Submit func(context.Context, string, string, []dto.ComposerImage) error
	// SubmitReceipt is the receipt-preserving variant of Submit. When absent,
	// the caller gets the historical minimal accepted receipt after Submit.
	SubmitReceipt func(context.Context, string, string, []dto.ComposerImage, string) (dto.ChatReceipt, error)
	// SubmitWithAttachments 是同一个提交口的带附件变体：images 与 documents 是
	// 这条输入随行的附件。未装配时带文档的提交必须显式失败（不得静默丢文档）；
	// 纯文本/只带图的旧行为仍走 Submit/SubmitReceipt。
	SubmitWithAttachments func(context.Context, string, string, []dto.ComposerImage, []dto.ComposerDocument, string) error
	// SubmitWithAttachmentsReceipt is the receipt-preserving attachment variant.
	SubmitWithAttachmentsReceipt func(
		context.Context, string, string,
		[]dto.ComposerImage, []dto.ComposerDocument, string, string,
	) (dto.ChatReceipt, error)
	// DocumentModelInput 把已解析的文档元数据变成只给模型看的文字（文本内联正文
	// 或非文本文档的可行动诊断）。它只拼进 ModelInput，绝不改 DisplayInput。
	// 带文档提交时缺席会显式失败——文档内容不能静默丢。
	DocumentModelInput func(context.Context, string, []dto.ComposerDocument) (string, error)
}

// SubmitApplication owns explicit-session admission order: draft gate, load
// check, restore when needed, then submit. It does not own queue or chat state.
type SubmitApplication struct {
	deps SubmitDeps
}

func NewSubmit(deps SubmitDeps) *SubmitApplication {
	return &SubmitApplication{deps: deps}
}

// SubmitToSession 提交一条纯文本输入（无图片附件）。
//
// 它是**唯一的准入路径**，带附件的入口（SubmitToSessionWithImages /
// SubmitToSessionWithAttachments）走同一份实现：准入顺序（草稿门禁 → 装载检查
// → 必要时恢复 → 提交）不许出现第二份。
func (application *SubmitApplication) SubmitToSession(ctx context.Context, sessionID, text string) error {
	return application.SubmitToSessionWithAttachments(ctx, sessionID, text, nil, nil)
}

// SubmitToSessionWithImages 提交一条带图片附件的输入。
//
// 图片由调用方（GUI 桥面）按会话媒体分区解析成展示元数据；本层不解释图片，
// 只把它挂在这次输入上——归属、配额与「能不能随请求送进模型」仍归媒体域。
func (application *SubmitApplication) SubmitToSessionWithImages(
	ctx context.Context,
	sessionID, text string,
	images []dto.ComposerImage,
) error {
	return application.SubmitToSessionWithAttachments(ctx, sessionID, text, images, nil)
}

// SubmitToSessionWithAttachments 提交一条带图片与文档附件的输入。文档与图片同
// 一条纪律：由调用方按会话媒体分区解析成展示元数据，本层只挂在这次输入上；
// 装配里没有能携带文档的提交口时显式失败，不静默丢文档。
func (application *SubmitApplication) SubmitToSessionWithAttachments(
	ctx context.Context,
	sessionID, text string,
	images []dto.ComposerImage,
	documents []dto.ComposerDocument,
) error {
	_, err := application.SubmitToSessionWithAttachmentsReceipt(ctx, sessionID, text, images, documents, "")
	return err
}

// SubmitToSessionWithReceipt submits one input and preserves the client
// submission identity through the same admission order used by the old API.
func (application *SubmitApplication) SubmitToSessionWithReceipt(
	ctx context.Context,
	sessionID, text, clientMsgID string,
) (dto.ChatReceipt, error) {
	return application.SubmitToSessionWithAttachmentsReceipt(ctx, sessionID, text, nil, nil, clientMsgID)
}

// SubmitToSessionWithImagesReceipt is the image-only spelling of the single
// attachment-aware admission implementation.
func (application *SubmitApplication) SubmitToSessionWithImagesReceipt(
	ctx context.Context,
	sessionID, text string,
	images []dto.ComposerImage,
	clientMsgID string,
) (dto.ChatReceipt, error) {
	return application.SubmitToSessionWithAttachmentsReceipt(ctx, sessionID, text, images, nil, clientMsgID)
}

// SubmitToSessionWithAttachmentsReceipt is the single admission implementation.
func (application *SubmitApplication) SubmitToSessionWithAttachmentsReceipt(
	ctx context.Context,
	sessionID, text string,
	images []dto.ComposerImage,
	documents []dto.ComposerDocument,
	clientMsgID string,
) (dto.ChatReceipt, error) {
	sessionID = strings.TrimSpace(sessionID)
	if sessionID == "" {
		return dto.ChatReceipt{}, errors.New("session ID is required")
	}
	receipt := dto.ChatReceipt{
		Accepted: true, SessionID: sessionID, ClientMsgID: strings.TrimSpace(clientMsgID),
		State: dto.RecoveryLive,
	}
	wasDraft := application.deps.IsDraftTarget != nil && application.deps.IsDraftTarget(sessionID)
	if err := application.deps.Materialize(sessionID, text); err != nil {
		return dto.ChatReceipt{}, err
	}
	loaded, contentUnloaded := application.deps.Loaded(sessionID)
	if !wasDraft && (!loaded || contentUnloaded) {
		if err := application.deps.Resume(sessionID); err != nil {
			return dto.ChatReceipt{}, err
		}
	}
	if dto.HasSigilPrefix(text) {
		if len(images) > 0 || len(documents) > 0 {
			return dto.ChatReceipt{}, errors.New("command and skill input cannot carry attachments")
		}
		if application.deps.RouteSigil == nil {
			return dto.ChatReceipt{}, errors.New("application input router is not wired")
		}
		return receipt, application.deps.RouteSigil(ctx, sessionID, text)
	}
	modelInput := ""
	if len(documents) > 0 {
		if application.deps.DocumentModelInput == nil {
			return dto.ChatReceipt{}, errors.New("document model input resolver is not wired")
		}
		resolved, err := application.deps.DocumentModelInput(ctx, sessionID, documents)
		if err != nil {
			return dto.ChatReceipt{}, fmt.Errorf("document model input failed: %w", err)
		}
		modelInput = resolved
	}
	if application.deps.SubmitWithAttachmentsReceipt != nil {
		return application.deps.SubmitWithAttachmentsReceipt(ctx, sessionID, text, images, documents, modelInput, receipt.ClientMsgID)
	}
	if len(documents) > 0 {
		if application.deps.SubmitWithAttachments == nil {
			return dto.ChatReceipt{}, errors.New("document attachments are not wired to a submitter")
		}
		if err := application.deps.SubmitWithAttachments(ctx, sessionID, text, images, documents, modelInput); err != nil {
			return dto.ChatReceipt{}, err
		}
		return receipt, nil
	}
	if application.deps.SubmitReceipt != nil {
		return application.deps.SubmitReceipt(ctx, sessionID, text, images, receipt.ClientMsgID)
	}
	if err := application.deps.Submit(ctx, sessionID, text, images); err != nil {
		return dto.ChatReceipt{}, err
	}
	return receipt, nil
}
