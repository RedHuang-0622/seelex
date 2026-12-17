package session

import (
	"strings"
	"sync"

	"github.com/RedHuang-0622/seelex/application/event"
	"github.com/RedHuang-0622/seelex/contract/protocol"
)

// ApprovalUnit is the per-session approval projection surface.
type ApprovalUnit interface {
	AddApproval(id string)
	RemoveApproval(id string)
}

// InteractionObserverDeps supplies the shared snapshot and approval owner.
type InteractionObserverDeps struct {
	Lock                       sync.Locker
	Snapshot                   *model.Snapshot
	ViewSessionID              func() string
	Unit                       func(sessionID string) ApprovalUnit
	PendingBySession           func(sessionID string) []model.Interaction
	BumpRevision               func() uint64
	PublishEvent               func(kind event.EventKind, revision uint64, requestID, sessionID string, payload any)
	PublishSessionStateChanged func(sessionID string)
}

// InteractionObserverApplication owns approval ownership and the view-slot
// mirroring rule.
type InteractionObserverApplication struct {
	deps InteractionObserverDeps
}

// NewInteractionObserver constructs the approval interaction observer.
func NewInteractionObserver(deps InteractionObserverDeps) *InteractionObserverApplication {
	return &InteractionObserverApplication{deps: deps}
}

// Observe records an opened or closed broker interaction by session.
//
// 同一会话多笔待批的单格口径（2026-12-17）：
//   - 单格只放**队列头**（与 MirrorLocked 同一顺序：按待批 ID 升序），新开的卡
//     不得把还在等人拍板的旧卡顶出视图（否则旧卡变成"隐藏但仍阻塞"）；
//   - 当前卡结案、单格镜像出下一张时，**必须补发一次 interaction.opened**——
//     只改单格不发事件，事件驱动的显示面（TUI / 增量订阅）永远看不到下一张；
//   - 隐藏卡的结案只发它自己 id 的 closed（前端按卡 id 匹配），不得清掉可见卡。
func (application *InteractionObserverApplication) Observe(
	sessionID, requestID string,
	interaction *model.Interaction,
) {
	sessionID = strings.TrimSpace(sessionID)
	viewSessionID := application.deps.ViewSessionID()
	// mirrored 是结案后从队列里补到单格的下一张卡：需要单独补发 opened。
	var mirrored *model.Interaction
	slotChanged := false
	application.deps.Lock.Lock()
	if interaction == nil {
		if unit := application.unit(sessionID); unit != nil {
			unit.RemoveApproval(requestID)
		}
		slot := application.deps.Snapshot.Interaction
		switch {
		case slot != nil && (sessionID == "" || (slot.SessionID == sessionID && slot.ID == requestID)):
			oldID := slot.ID
			application.deps.Snapshot.Interaction = nil
			application.MirrorLocked(viewSessionID)
			if next := application.deps.Snapshot.Interaction; next != nil && next.ID != oldID && next.ID != requestID {
				mirrored = next
			}
		case slot == nil && sessionID != "" && sessionID == viewSessionID:
			// 兜底：单格空着但队列里仍有待批（例如上一次结案没走到镜像），补镜像。
			application.MirrorLocked(viewSessionID)
			if next := application.deps.Snapshot.Interaction; next != nil && next.ID != requestID {
				mirrored = next
			}
		}
	} else {
		copied := *interaction
		copied.SessionID = sessionID
		copied.Options = append([]model.InteractionOption(nil), interaction.Options...)
		if unit := application.unit(sessionID); unit != nil {
			unit.AddApproval(requestID)
		}
		if sessionID == "" || sessionID == viewSessionID {
			slot := application.deps.Snapshot.Interaction
			switch {
			case slot == nil, slot.ID == copied.ID:
				application.deps.Snapshot.Interaction = &copied
				slotChanged = true
			case slot.SessionID == sessionID && copied.ID < slot.ID:
				// 确定性队列头（ID 升序）换成了新卡：与 MirrorLocked 同一口径。
				application.deps.Snapshot.Interaction = &copied
				slotChanged = true
			default:
				// 同会话已有另一张待批卡在单格里：保留队列头，新卡等轮到时再发 opened。
			}
		}
	}
	revision := application.deps.BumpRevision()
	application.deps.Lock.Unlock()
	publishSessionID := sessionID
	if publishSessionID == "" {
		publishSessionID = viewSessionID
	}
	if interaction == nil {
		// 先 closed 再 opened：显示面按顺序处理后最终停在下一张卡上。
		application.deps.PublishEvent(event.EventInteractionClosed, revision, requestID, publishSessionID, nil)
		if mirrored != nil {
			application.deps.PublishEvent(event.EventInteractionOpened, revision, mirrored.ID, mirrored.SessionID, mirrored)
		}
		application.deps.PublishSessionStateChanged(publishSessionID)
		return
	}
	switch {
	case sessionID != "" && sessionID != viewSessionID:
		// 后台会话的卡不进视图单格，事件按它自己的会话发布（订阅方自行过滤）。
		application.deps.PublishEvent(event.EventInteractionOpened, revision, requestID, publishSessionID, interaction)
	case slotChanged:
		// 单格实际切到了这张卡。
		application.deps.PublishEvent(event.EventInteractionOpened, revision, requestID, publishSessionID, interaction)
	}
	application.deps.PublishSessionStateChanged(publishSessionID)
}

// MirrorLocked projects the queue head (first pending approval by ID) for one
// session. The caller holds the shared view lock. Open events keep an already
// waiting card in the single slot; Observe publishes interaction.opened when a
// closed card's mirror replaces it with the next pending card.
func (application *InteractionObserverApplication) MirrorLocked(sessionID string) {
	if application.deps.PendingBySession == nil {
		application.deps.Snapshot.Interaction = nil
		return
	}
	pending := application.deps.PendingBySession(sessionID)
	if len(pending) == 0 {
		application.deps.Snapshot.Interaction = nil
		return
	}
	copied := pending[0]
	copied.Options = append([]model.InteractionOption(nil), pending[0].Options...)
	application.deps.Snapshot.Interaction = &copied
}

func (application *InteractionObserverApplication) unit(sessionID string) ApprovalUnit {
	if sessionID == "" || application.deps.Unit == nil {
		return nil
	}
	return application.deps.Unit(sessionID)
}
