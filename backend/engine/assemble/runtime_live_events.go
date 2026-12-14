package assemble

import "sync"

var liveEventPublishers sync.Map // *Runtime -> func(kind, sessionID string, payload any)

// SetLiveEventPublisher 注入实时瞬态事件发布回调（如 browser.projection），由宿主装配层调用。
func (r *Runtime) SetLiveEventPublisher(fn func(kind, sessionID string, payload any)) {
	if r == nil {
		return
	}
	if fn == nil {
		liveEventPublishers.Delete(r)
		return
	}
	liveEventPublishers.Store(r, fn)
}

// PublishLiveEvent 通过宿主注入的通道发送瞬态事件（未注入时静默忽略）。
func (r *Runtime) PublishLiveEvent(kind, sessionID string, payload any) {
	if r == nil {
		return
	}
	if v, ok := liveEventPublishers.Load(r); ok {
		if fn, ok := v.(func(kind, sessionID string, payload any)); ok && fn != nil {
			fn(kind, sessionID, payload)
		}
	}
}
