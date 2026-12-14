package assemble

import (
	"context"
	"encoding/json"
	"sync"
)

var (
	liveEventPublishers  sync.Map // *Runtime -> func(kind, sessionID string, payload any)
	browserActionHandler sync.Map // *Runtime -> func(ctx context.Context, raw json.RawMessage) (any, error)
)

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

// SetBrowserActionHandler 注入受控浏览器 host.invoke 动作处理器（由工程会话宿主装配层调用）。
func (r *Runtime) SetBrowserActionHandler(fn func(ctx context.Context, raw json.RawMessage) (any, error)) {
	if r == nil {
		return
	}
	if fn == nil {
		browserActionHandler.Delete(r)
		return
	}
	browserActionHandler.Store(r, fn)
}

// BrowserActionHandler 返回宿主注入的受控浏览器动作处理器（未装配返回 nil）。
func (r *Runtime) BrowserActionHandler() func(ctx context.Context, raw json.RawMessage) (any, error) {
	if r == nil {
		return nil
	}
	if v, ok := browserActionHandler.Load(r); ok {
		if fn, ok := v.(func(ctx context.Context, raw json.RawMessage) (any, error)); ok {
			return fn
		}
	}
	return nil
}
