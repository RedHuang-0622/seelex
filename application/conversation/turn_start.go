package conversation

import (
	"context"
	"errors"
	"strings"
	"sync"

	"github.com/RedHuang-0622/seelex/application/event"
	sessioncase "github.com/RedHuang-0622/seelex/application/session/state"
	"github.com/RedHuang-0622/seelex/contract/dto"
	"github.com/RedHuang-0622/seelex/contract/protocol"
)

// ErrHostTurnBusy is returned when the host direct path asks the Application to
// start a turn while the same session already has one running.
var ErrHostTurnBusy = errors.New("conversation: host turn already running")

// HostTurnBeginPort starts a turn with a caller-owned request ID.
type HostTurnBeginPort interface {
	BeginWithRequestIDLocked(
		context.Context, string, TurnUnit, Request, StartOptions, string,
	) (context.Context, string, model.TranscriptEvent)
}

// TurnBeginPort starts the authoritative turn transaction under the current
// view lock. TurnProcessApplication is the production implementation.
type TurnBeginPort interface {
	BeginLocked(context.Context, string, TurnUnit, Request, StartOptions) (context.Context, string, model.TranscriptEvent)
}

// TurnStartViewPort is the view-write surface consumed by turn admission.
type TurnStartViewPort interface {
	SessionTitleFor(sessionID string) model.SessionTitle
	SetSessionTitleLocked(sessionID string, title model.SessionTitle)
	AppendMessageWithOriginLocked(role, content string, tool *model.ToolCall, origin model.MessageOrigin) *model.Message
	AppendMessageWithOriginLockedFor(sessionID, role, content string, tool *model.ToolCall, origin model.MessageOrigin) *model.Message
	BumpLocked() uint64
	// SetTurnSpeakerLocked 登记本回合人设主体（v30 M2 尾巴；回合内行归属读它）。
	SetTurnSpeakerLocked(sessionID, speaker string)
}

// TurnStartDeps supplies admission state and host mechanisms. Business
// ordering remains owned by TurnStartApplication.
type TurnStartDeps struct {
	ViewMu                    *sync.RWMutex
	Lifecycle                 func() (closed, draining bool)
	CurrentSessionIDLocked    func() string
	SessionUnit               func(sessionID string) *sessioncase.SessionUnit
	IsActive                  func(sessionID string) bool
	IsRestoringLocked         func(sessionID string) bool
	IsCompactingLocked        func(sessionID string) bool
	Queue                     *QueueApplication
	Process                   TurnBeginPort
	View                      TurnStartViewPort
	TitleFor                  func(input string) model.SessionTitle
	SetActiveSessionName      func(name string)
	SetSessionChat            func(sessionID string, chat model.ChatState)
	PublishChatState          func(sessionID string)
	SetCurrentTaskBatch       func(sessionID, requestID string)
	PublishRuntimeProjections func()
	DiscardMailbox            func(sessionID string)
	PublishEvent              func(kind event.EventKind, revision uint64, requestID, sessionID string, payload any)
	ResetLiveBarrier          func(sessionID string)
	Dispatch                  func(ctx context.Context, sessionID, requestID string, request Request)
	DeferUntilRestored        func(ctx context.Context, sessionID, input string)
	DeferAfterCompaction      func(ctx context.Context, sessionID, input string)
	Debug                     func(format string, args ...any)
	ClosedError               error
	DrainingError             error
}

// TurnStartApplication owns submission admission and the turn-start
// projection sequence.
type TurnStartApplication struct {
	deps TurnStartDeps
}

// NewTurnStart constructs the turn-start application.
func NewTurnStart(deps TurnStartDeps) *TurnStartApplication {
	return &TurnStartApplication{deps: deps}
}

// StartCurrent starts or queues one request in the currently viewed session.
func (application *TurnStartApplication) StartCurrent(ctx context.Context, request Request) error {
	_, err := application.StartCurrentAdmission(ctx, request)
	return err
}

// StartCurrentAdmission starts or queues a request in the viewed session and
// returns the acceptance identity consumed by conversation.chat.
func (application *TurnStartApplication) StartCurrentAdmission(ctx context.Context, request Request) (dto.ChatReceipt, error) {
	application.deps.ViewMu.Lock()
	sessionID := application.deps.CurrentSessionIDLocked()
	return application.startLocked(ctx, sessionID, request)
}

// StartFor starts or queues one request for an explicit session.
func (application *TurnStartApplication) StartFor(ctx context.Context, sessionID string, request Request) error {
	_, err := application.StartForAdmission(ctx, sessionID, request)
	return err
}

// StartForAdmission is StartFor with the authoritative acceptance receipt.
func (application *TurnStartApplication) StartForAdmission(ctx context.Context, sessionID string, request Request) (dto.ChatReceipt, error) {
	application.deps.ViewMu.Lock()
	return application.startLocked(ctx, sessionID, request)
}

// StartHost starts the existing Application turn transaction with a
// caller-owned hub turn ID, without dispatching through the normal engine
// runner. The host executes the stream and then finishes through RunWithStream.
func (application *TurnStartApplication) StartHost(
	ctx context.Context,
	sessionID, requestID string,
	request Request,
) (context.Context, error) {
	application.deps.ViewMu.Lock()
	if application.deps.Lifecycle != nil {
		closed, draining := application.deps.Lifecycle()
		if closed || draining {
			application.deps.ViewMu.Unlock()
			if closed && application.deps.ClosedError != nil {
				return nil, application.deps.ClosedError
			}
			if draining && application.deps.DrainingError != nil {
				return nil, application.deps.DrainingError
			}
			return nil, context.Canceled
		}
	}
	unit := application.deps.SessionUnit(sessionID)
	if unit.ChatState().Running {
		application.deps.ViewMu.Unlock()
		return nil, ErrHostTurnBusy
	}
	// 宿主送来的这一轮同样是用户的显式提交：清急停暂停位（与 startLocked 同一口径）。
	unit.SetQueueHeld(false)
	unit.SetPaused(false)
	process, ok := application.deps.Process.(HostTurnBeginPort)
	if !ok {
		application.deps.ViewMu.Unlock()
		return nil, errors.New("conversation: turn process does not support host request IDs")
	}
	active := application.deps.IsActive(sessionID)
	if application.deps.ResetLiveBarrier != nil {
		application.deps.ResetLiveBarrier(sessionID)
	}
	chatContext, actualID, userEvent := process.BeginWithRequestIDLocked(
		ctx, sessionID, unit, request,
		StartOptions{MarkBusy: true, TaskProgressAfterMirror: active},
		requestID,
	)
	application.ensureTitleLocked(sessionID, active, request.DisplayInput)
	user, assistant := application.appendTurnMessagesLocked(sessionID, actualID, active, request.DisplayInput, userEvent, request.SpeakerRoleName)
	revision := uint64(0)
	if active {
		revision = application.deps.View.BumpLocked()
	}
	application.deps.ViewMu.Unlock()
	application.publishStart(sessionID, actualID, revision, user, assistant, userEvent)
	return chatContext, nil
}

func (application *TurnStartApplication) startLocked(
	ctx context.Context,
	sessionID string,
	request Request,
) (dto.ChatReceipt, error) {
	receipt := chatReceipt(sessionID, request)
	if application.deps.Lifecycle != nil {
		closed, draining := application.deps.Lifecycle()
		if closed {
			application.deps.ViewMu.Unlock()
			if application.deps.ClosedError != nil {
				return dto.ChatReceipt{}, application.deps.ClosedError
			}
			return dto.ChatReceipt{}, context.Canceled
		}
		if draining {
			application.deps.ViewMu.Unlock()
			if application.deps.DrainingError != nil {
				return dto.ChatReceipt{}, application.deps.DrainingError
			}
			return dto.ChatReceipt{}, context.Canceled
		}
	}
	if application.deps.IsRestoringLocked(sessionID) {
		application.deps.ViewMu.Unlock()
		if application.deps.DeferUntilRestored != nil {
			application.deps.DeferUntilRestored(ctx, sessionID, request.DisplayInput)
		}
		return receipt, nil
	}

	unit := application.deps.SessionUnit(sessionID)
	active := application.deps.IsActive(sessionID)
	// 显式提交 = 用户动作 = 恢复：清掉急停留下的队列暂停位与暂停位。
	// 这是急停位**唯一**的复位点之一（另一处是 host.deliver 的 StartHost）；
	// 清除后本轮照常排队/起跑，回合收尾也会正常提升队列。
	unit.SetQueueHeld(false)
	unit.SetPaused(false)
	if unit.ChatState().Running {
		receipt.Queued = true
		receipt.QueueIndex = len(unit.PendingRequests())
		revision := application.deps.Queue.EnqueueLocked(sessionID, unit, request, active)
		application.deps.ViewMu.Unlock()
		application.deps.Queue.AfterEnqueue(sessionID, revision, request)
		return receipt, nil
	}
	if application.deps.IsCompactingLocked(sessionID) {
		application.deps.ViewMu.Unlock()
		if application.deps.DeferAfterCompaction != nil {
			application.deps.DeferAfterCompaction(ctx, sessionID, request.DisplayInput)
		}
		return receipt, nil
	}
	merged, drained := application.deps.Queue.DrainLocked(unit, request)
	if drained {
		request = merged
		application.deps.SetSessionChat(sessionID, unit.ChatState())
	}
	if application.deps.ResetLiveBarrier != nil {
		application.deps.ResetLiveBarrier(sessionID)
	}

	chatContext, requestID, userEvent := application.deps.Process.BeginLocked(
		ctx, sessionID, unit, request, StartOptions{
			MarkBusy: true, TaskProgressAfterMirror: active,
		},
	)
	application.ensureTitleLocked(sessionID, active, request.DisplayInput)
	user, assistant := application.appendTurnMessagesLocked(sessionID, requestID, active, request.DisplayInput, userEvent, request.SpeakerRoleName)
	revision := uint64(0)
	if active {
		revision = application.deps.View.BumpLocked()
	}
	application.deps.ViewMu.Unlock()

	application.publishStart(sessionID, requestID, revision, user, assistant, userEvent)
	if application.deps.Debug != nil {
		application.deps.Debug(
			"startChatFor session=%s request=%s input=%q active=%v",
			sessionID, requestID, request.DisplayInput, active,
		)
	}
	application.deps.Dispatch(chatContext, sessionID, requestID, request)
	receipt.TurnID = requestID
	return receipt, nil
}

func chatReceipt(sessionID string, request Request) dto.ChatReceipt {
	receipt := dto.ChatReceipt{Accepted: true, SessionID: sessionID, State: dto.RecoveryLive}
	if len(request.ClientMsgIDs) > 0 {
		receipt.ClientMsgID = request.ClientMsgIDs[len(request.ClientMsgIDs)-1]
	}
	return receipt
}

func (application *TurnStartApplication) ensureTitleLocked(sessionID string, active bool, input string) {
	if application.deps.View.SessionTitleFor(sessionID).Value != "" {
		return
	}
	title := application.deps.TitleFor(input)
	application.deps.View.SetSessionTitleLocked(sessionID, title)
	if active && application.deps.SetActiveSessionName != nil {
		application.deps.SetActiveSessionName(title.Value)
	}
}

func (application *TurnStartApplication) appendTurnMessagesLocked(
	sessionID string,
	requestID string,
	active bool,
	input string,
	userEvent model.TranscriptEvent,
	speaker string,
) (model.Message, model.Message) {
	userOrigin := model.MessageOriginOf(userEvent)
	// v30 M2 尾巴：本回合的人设主体进 view 域一格（回合内追加的 assistant/tool
	// 行归属从这里读）；本回合的占位 origin 直接按 speaker 落款。
	application.deps.View.SetTurnSpeakerLocked(sessionID, speaker)
	originRole := strings.TrimSpace(speaker)
	if originRole == "" {
		originRole = model.RoleNameMain
	}
	mainOrigin := AssistantMessageOrigin(sessionID, requestID, userEvent, originRole)
	if active {
		return *application.deps.View.AppendMessageWithOriginLocked("user", input, nil, userOrigin),
			*application.deps.View.AppendMessageWithOriginLocked("assistant", "", nil, mainOrigin)
	}
	return *application.deps.View.AppendMessageWithOriginLockedFor(sessionID, "user", input, nil, userOrigin),
		*application.deps.View.AppendMessageWithOriginLockedFor(sessionID, "assistant", "", nil, mainOrigin)
}

// AssistantMessageOrigin returns the one stable identity used by an accepted
// turn's streaming assistant placeholder. The final transcript row has its own
// durable message id; this placeholder must never borrow a user row's id while
// the turn is still streaming.
func AssistantMessageOrigin(sessionID, requestID string, userEvent model.TranscriptEvent, speaker string) model.MessageOrigin {
	roleName := strings.TrimSpace(speaker)
	if roleName == "" {
		roleName = model.RoleNameMain
	}
	return model.MessageOrigin{
		ID:            "turn:" + requestID + ":assistant",
		RoleName:      roleName,
		RoleSessionID: sessionID,
		RoundID:       userEvent.RoundID,
	}
}

func (application *TurnStartApplication) publishStart(
	sessionID, requestID string,
	revision uint64,
	user, assistant model.Message,
	userEvent model.TranscriptEvent,
) {
	// 回合身份随载荷走（M2）：前端清理 turn:<turn_id>:user 临时行只认载荷
	// turn_id 这一个身份源，信封与载荷必须同值——四头猜测集合会在跨轮交错
	// 时漏掉上一轮的临时行，把同一句话画成两个气泡。
	user.TurnID = requestID
	assistant.TurnID = requestID
	application.deps.SetCurrentTaskBatch(sessionID, requestID)
	application.deps.PublishRuntimeProjections()
	application.deps.DiscardMailbox(sessionID)
	application.deps.PublishChatState(sessionID)
	application.deps.PublishEvent(event.EventMessageAdded, revision, requestID, sessionID, user)
	application.deps.PublishEvent(event.EventMessageAdded, revision, requestID, sessionID, assistant)
	application.deps.PublishEvent(event.EventSnapshotChanged, revision, requestID, sessionID, nil)
	_ = userEvent
}
