package sessiondapp

import (
	"encoding/json"
	"errors"
	"sync"

	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
	kernelevent "github.com/RedHuang-0622/seelex/kernel/event"
)

// ErrLiveBridgeUnbound means Application attempted to publish before the host
// completed registration.
var ErrLiveBridgeUnbound = errors.New("boot: sessiond live bridge is not bound")

// LiveBridge routes already-projectable application events through the host's
// synchronous lane admission path. It replaces the old asynchronous hub
// subscription in production.
type LiveBridge struct {
	mu        sync.RWMutex
	host      *SessiondHost
	sessionID string
}

// NewLiveBridge constructs an unbound bridge.
func NewLiveBridge() *LiveBridge { return &LiveBridge{} }

// Bind attaches the bridge after host.register.
func (bridge *LiveBridge) Bind(host *SessiondHost) {
	if bridge == nil || host == nil {
		return
	}
	bridge.mu.Lock()
	bridge.host = host
	bridge.sessionID = host.Upid().SessionID
	bridge.mu.Unlock()
}

// PublishLive implements the Application-owned live sink.
func (bridge *LiveBridge) PublishLive(event kernelevent.Event) error {
	if bridge == nil || event.Kind == "" || !forwardApplicationEventKind(event.Kind) {
		return nil
	}
	bridge.mu.RLock()
	host, sessionID := bridge.host, bridge.sessionID
	bridge.mu.RUnlock()
	if host == nil {
		return ErrLiveBridgeUnbound
	}
	if event.SessionID != "" && sessionID != "" && event.SessionID != sessionID {
		return nil
	}
	payload, err := encodeApplicationEvent(event)
	if err != nil {
		return err
	}
	return host.publishLive(contracthub.HostEventApplication, payload, liveSourceSeq(event))
}

func liveSourceSeq(event kernelevent.Event) uint64 {
	if event.Kind != kernelevent.EventBoardChanged {
		return 0
	}
	var board struct {
		PersistedSeq uint64 `json:"persisted_seq"`
	}
	if json.Unmarshal(event.Payload, &board) != nil {
		return 0
	}
	return board.PersistedSeq
}

// PublishSessionFact 把一条**展示状态事实的观察**上报给板（F4）。
//
// 与 PublishLive 的分工：PublishLive 承载应用层语义事件（板原样扇出给驱动）；
// 这里承载的是板要**消费**的观察面事实（`session.status` / `.viewed` / `.forget`），
// 板把它喂给唯一账本，再广播"目录变了"。因此它不走应用事件白名单，也不落会话事件库。
//
// 跨会话上报直接丢弃：租约按会话授予，一个宿主进程只承载它自己的会话；把别人的
// 事实挂到自己名下会让侧栏的绿/红点长在错误的行上（静默错比不收更坏）。
func (bridge *LiveBridge) PublishSessionFact(kind, sessionID string, payload any) error {
	if bridge == nil {
		return nil
	}
	bridge.mu.RLock()
	host, own := bridge.host, bridge.sessionID
	bridge.mu.RUnlock()
	if host == nil {
		return ErrLiveBridgeUnbound
	}
	if own != "" && sessionID != "" && sessionID != own {
		return nil
	}
	return host.publishLive(kind, payload, 0)
}
