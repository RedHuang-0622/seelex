package conversation

import (
	"context"
	"sync"

	"github.com/RedHuang-0622/seelex/application/prompt"
	"github.com/RedHuang-0622/seelex/contract/dto"
)

// TurnStarter is the admission boundary consumed by submissions.
type TurnStarter interface {
	StartFor(ctx context.Context, sessionID string, request Request) error
}

// TurnAdmissionStarter is the optional receipt-preserving turn boundary.
type TurnAdmissionStarter interface {
	StartForAdmission(ctx context.Context, sessionID string, request Request) (dto.ChatReceipt, error)
}

// SubmissionDeps supplies request policy and the view transition needed only
// when the currently viewed draft is materialized.
type SubmissionDeps struct {
	TransitionLock   func() sync.Locker
	CurrentSessionID func() string
	MaterializeDraft func(input string) error
	Request          *RequestApplication
	Layers           func() []prompt.PromptLayer
	EffortFor        func(sessionID string) string
	BudgetFor        func(effort string) prompt.ReActBudget
	Start            TurnStarter
}

// SubmissionApplication owns accepted-input construction and draft
// materialization before turn admission.
type SubmissionApplication struct {
	deps SubmissionDeps
}

// NewSubmission constructs the submission application.
func NewSubmission(deps SubmissionDeps) *SubmissionApplication {
	return &SubmissionApplication{deps: deps}
}

// Submit materializes the viewed draft and submits to that session.
func (application *SubmissionApplication) Submit(ctx context.Context, input string) error {
	sessionID := application.deps.CurrentSessionID()
	// 输入框图片是**会话视图**上的附件：草稿落成会话的那条路径走 sigil/普通
	// 两条提交口，都不带图（星号路由把输入交给后端路由器，图不属于那条路）。
	request := application.requestFor(sessionID, input, nil, nil)
	lock := application.deps.TransitionLock()
	lock.Lock()
	err := application.deps.MaterializeDraft(request.DisplayInput)
	lock.Unlock()
	if err != nil {
		return err
	}
	return application.deps.Start.StartFor(ctx, sessionID, request)
}

// SubmitFor submits to an explicit background session without consuming the
// viewed draft.
func (application *SubmissionApplication) SubmitFor(ctx context.Context, sessionID, input string) error {
	return application.SubmitForWithImages(ctx, sessionID, input, nil)
}

// SubmitForWithImages 是带图片附件的显式会话提交：图片属于**这一条输入**，
// 随 Request 一起入队/起始，最终写进这条 user 事件行（见 Request.Images）。
func (application *SubmissionApplication) SubmitForWithImages(
	ctx context.Context,
	sessionID, input string,
	images []dto.ComposerImage,
) error {
	_, err := application.SubmitForWithAttachmentsReceipt(ctx, sessionID, input, images, nil, "")
	return err
}

// SubmitForWithAttachments 是带图片与文档附件的显式会话提交。文档与图片同一条
// 纪律：属于这一条输入，随 Request 一起入队/起始并入用户事件行。
func (application *SubmissionApplication) SubmitForWithAttachments(
	ctx context.Context,
	sessionID, input string,
	images []dto.ComposerImage,
	documents []dto.ComposerDocument,
) error {
	_, err := application.SubmitForWithAttachmentsReceipt(ctx, sessionID, input, images, documents, "")
	return err
}

// SubmitForWithImagesReceipt submits one explicit-session input and returns the
// owner's admission identity. The old SubmitForWithImages method stays an error
// wrapper so non-receipt callers do not acquire a parallel submit path.
func (application *SubmissionApplication) SubmitForWithImagesReceipt(
	ctx context.Context,
	sessionID, input string,
	images []dto.ComposerImage,
	clientMsgID string,
) (dto.ChatReceipt, error) {
	return application.SubmitForWithAttachmentsReceipt(ctx, sessionID, input, images, nil, clientMsgID)
}

// SubmitForWithAttachmentsReceipt is the single attachment-aware admission
// implementation; the image-only entry points delegate with nil documents.
func (application *SubmissionApplication) SubmitForWithAttachmentsReceipt(
	ctx context.Context,
	sessionID, input string,
	images []dto.ComposerImage,
	documents []dto.ComposerDocument,
	clientMsgID string,
) (dto.ChatReceipt, error) {
	request := application.requestFor(sessionID, input, images, documents).WithClientMsgIDs(clientMsgID)
	if starter, ok := application.deps.Start.(TurnAdmissionStarter); ok {
		return starter.StartForAdmission(ctx, sessionID, request)
	}
	if err := application.deps.Start.StartFor(ctx, sessionID, request); err != nil {
		return dto.ChatReceipt{}, err
	}
	return dto.ChatReceipt{
		Accepted: true, SessionID: sessionID, ClientMsgID: requestClientMsgID(request),
		State: dto.RecoveryLive,
	}, nil
}

func (application *SubmissionApplication) requestFor(
	sessionID, input string,
	images []dto.ComposerImage,
	documents []dto.ComposerDocument,
) Request {
	request := application.deps.Request.NewRequestWithAttachments(input, application.deps.Layers(), images, documents)
	request.Budget = application.deps.BudgetFor(application.deps.EffortFor(sessionID))
	return request
}

func requestClientMsgID(request Request) string {
	if len(request.ClientMsgIDs) == 0 {
		return ""
	}
	return request.ClientMsgIDs[len(request.ClientMsgIDs)-1]
}
