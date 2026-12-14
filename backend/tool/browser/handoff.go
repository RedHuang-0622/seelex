package browser

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
)

// HandoffDecision 表示用户对人工接管请求的响应。
type HandoffDecision string

const (
	HandoffResume HandoffDecision = "resume"
	HandoffAbort  HandoffDecision = "abort"
)

// HandoffCoordinator 协调 browser_handoff 工具调用的挂起与用户唤醒。
type HandoffCoordinator struct {
	mu      sync.Mutex
	seq     atomic.Uint64
	pending map[string]chan HandoffDecision
}

// NewHandoffCoordinator 创建人工接管协调器。
func NewHandoffCoordinator() *HandoffCoordinator {
	return &HandoffCoordinator{
		pending: make(map[string]chan HandoffDecision),
	}
}

// CreatePending 注册一个新的待人工接管请求并返回其唯一 RequestID。
func (c *HandoffCoordinator) CreatePending() string {
	id := fmt.Sprintf("handoff-%d", c.seq.Add(1))
	c.mu.Lock()
	c.pending[id] = make(chan HandoffDecision, 1)
	c.mu.Unlock()
	return id
}

// Wait 阻塞等待用户完成接管或上下文取消。
func (c *HandoffCoordinator) Wait(ctx context.Context, requestID string) (HandoffDecision, error) {
	c.mu.Lock()
	ch, ok := c.pending[requestID]
	c.mu.Unlock()
	if !ok {
		return HandoffAbort, errors.New("browser handoff: 请求不存在")
	}

	defer func() {
		c.mu.Lock()
		delete(c.pending, requestID)
		c.mu.Unlock()
	}()

	select {
	case <-ctx.Done():
		return HandoffAbort, ctx.Err()
	case dec, open := <-ch:
		if !open {
			return HandoffAbort, errors.New("browser handoff: 已取消")
		}
		return dec, nil
	}
}

// Resolve 由前端通过 Bridge 调用，唤醒等待中的 browser_handoff 工具。
func (c *HandoffCoordinator) Resolve(requestID string, decision HandoffDecision) error {
	c.mu.Lock()
	ch, ok := c.pending[requestID]
	if ok {
		delete(c.pending, requestID)
	}
	c.mu.Unlock()
	if !ok {
		return fmt.Errorf("browser handoff: 请求 %q 不存在或已结束", requestID)
	}
	ch <- decision
	close(ch)
	return nil
}

// AbortAll 唤醒并中止所有挂起的人工接管请求（关闭工具族或退出时调用）。
func (c *HandoffCoordinator) AbortAll() {
	c.mu.Lock()
	all := c.pending
	c.pending = make(map[string]chan HandoffDecision)
	c.mu.Unlock()
	for _, ch := range all {
		close(ch)
	}
}
