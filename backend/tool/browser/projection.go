package browser

import (
	"sync"
	"sync/atomic"
	"time"

	"github.com/RedHuang-0622/seelex/contract/dto"
)

// ProjectionHub 负责维护每个会话的最新浏览器投影帧，并以节流方式推给前端流。
type ProjectionHub struct {
	mu        sync.Mutex
	latest    map[string]dto.BrowserProjectionFrame
	seq       atomic.Uint64
	publisher func(dto.BrowserProjectionFrame)
}

// NewProjectionHub 创建一个浏览器投影发布中心。
func NewProjectionHub(publisher func(dto.BrowserProjectionFrame)) *ProjectionHub {
	return &ProjectionHub{
		latest:    make(map[string]dto.BrowserProjectionFrame),
		publisher: publisher,
	}
}

// Emit 更新会话最新投影状态并发布事件（为保证瞬态序列单调，每次更新自增 Seq）。
func (h *ProjectionHub) Emit(frame dto.BrowserProjectionFrame) dto.BrowserProjectionFrame {
	frame.Seq = h.seq.Add(1)
	if frame.UpdatedAt == 0 {
		frame.UpdatedAt = time.Now().UnixMilli()
	}
	h.mu.Lock()
	h.latest[frame.SessionID] = frame
	pub := h.publisher
	h.mu.Unlock()
	if pub != nil {
		pub(frame)
	}
	return frame
}

// Latest 返回指定会话的最新浏览器投影帧（供重连 resync 或切回页签时拉取）。
func (h *ProjectionHub) Latest(sessionID string) (dto.BrowserProjectionFrame, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	f, ok := h.latest[sessionID]
	return f, ok
}
