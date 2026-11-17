package context

import (
	"context"
	"log"

	contextruntime "github.com/RedHuang-0622/seelex/kernel/context"
	kernelstate "github.com/RedHuang-0622/seelex/kernel/state"
)

// CompactionGate 满足 kernel/context 的互斥窄端口（结构满足 + 编译期断言：
// 端口由消费方 kernel/context 定义，实现在本包，composition root 注入）。
var _ contextruntime.CompactionGatePort = (*CompactionGate)(nil)

// CompactionGateDeps supplies the shared view lock and deferred submit action.
type CompactionGateDeps struct {
	Core           *kernelstate.Core
	DeferredSubmit func(context.Context, string, string) error
}

// CompactionGate serializes explicit compaction rounds per session, and
// serializes them against async Phase-A preparation (v2 被动压缩异步化).
//
// 双身份语义：
//   - compacting：显式压缩身份（/compact、compact_context）。turn_start 的
//     回合启动避让只看它——异步制备期间用户回合照常提交，不被 defer（D5 无感）。
//   - asyncPreparing：异步 Phase A 制备身份。显式 Acquire 等待两类身份都空闲
//     （防双份摘要 LLM，D4）；异步 TryAcquire 只要求显式空闲（拿不到 → 本次
//     不启动）。
type CompactionGate struct {
	deps           CompactionGateDeps
	compacting     map[string]struct{}
	asyncPreparing map[string]struct{}
	signal         chan struct{}
}

// NewCompactionGate constructs the per-session compaction gate.
func NewCompactionGate(deps CompactionGateDeps) *CompactionGate {
	return &CompactionGate{
		deps:       deps,
		compacting: make(map[string]struct{}),
		signal:     make(chan struct{}),
	}
}

// IsCompactingLocked reports whether a session has a compaction round.
func (gate *CompactionGate) IsCompactingLocked(sessionID string) bool {
	if gate == nil {
		return false
	}
	_, ok := gate.compacting[sessionID]
	return ok
}

func (gate *CompactionGate) signalLocked() {
	if gate.signal == nil {
		gate.signal = make(chan struct{})
		return
	}
	close(gate.signal)
	gate.signal = make(chan struct{})
}

// SignalLocked returns the current compaction-change signal.
func (gate *CompactionGate) SignalLocked() <-chan struct{} {
	if gate.signal == nil {
		gate.signal = make(chan struct{})
	}
	return gate.signal
}

// Acquire blocks until this session owns its single compaction round, and no
// async preparation is running either (互斥完整：显式与异步不同时跑，防双份
// 摘要 LLM；异步身份先到时显式等待其释放——用户显式操作可接受这段等待，
// 进度条照发）。
func (gate *CompactionGate) Acquire(ctx context.Context, sessionID string) error {
	for {
		gate.deps.Core.ViewMu.Lock()
		if !gate.IsCompactingLocked(sessionID) && !gate.asyncPreparingBusyLocked(sessionID) {
			gate.compacting[sessionID] = struct{}{}
			gate.deps.Core.ViewMu.Unlock()
			return nil
		}
		signal := gate.SignalLocked()
		gate.deps.Core.ViewMu.Unlock()
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-signal:
		}
	}
}

// asyncPreparingBusyLocked 报告异步制备身份是否占用（调用方持有 ViewMu）。
func (gate *CompactionGate) asyncPreparingBusyLocked(sessionID string) bool {
	if gate == nil {
		return false
	}
	_, ok := gate.asyncPreparing[sessionID]
	return ok
}

// TryAcquireAsyncCompaction 非阻塞申请异步制备身份（kernel/context 的
// CompactionGatePort 实现）：显式压缩占用时返回 false——异步本次不启动
// （D4），下回合收尾再判。异步身份之间由 kernel 侧状态机互斥，这里的双
// 占检查是第二道防线。
func (gate *CompactionGate) TryAcquireAsyncCompaction(sessionID string) bool {
	if gate == nil || sessionID == "" {
		return false
	}
	gate.deps.Core.ViewMu.Lock()
	defer gate.deps.Core.ViewMu.Unlock()
	if _, busy := gate.compacting[sessionID]; busy {
		return false
	}
	if gate.asyncPreparingBusyLocked(sessionID) {
		return false
	}
	if gate.asyncPreparing == nil {
		gate.asyncPreparing = make(map[string]struct{})
	}
	gate.asyncPreparing[sessionID] = struct{}{}
	return true
}

// ReleaseAsyncCompaction 释放异步制备身份并唤醒显式等待者。
func (gate *CompactionGate) ReleaseAsyncCompaction(sessionID string) {
	gate.deps.Core.ViewMu.Lock()
	if _, ok := gate.asyncPreparing[sessionID]; ok {
		delete(gate.asyncPreparing, sessionID)
		gate.signalLocked()
	}
	gate.deps.Core.ViewMu.Unlock()
}

// ExplicitCompactionBusy 报告显式压缩是否正占用该会话（兑换前校验用：显式
// 在跑时异步兑换推迟到下一边界，让显式先落地）。
func (gate *CompactionGate) ExplicitCompactionBusy(sessionID string) bool {
	if gate == nil || sessionID == "" {
		return false
	}
	gate.deps.Core.ViewMu.Lock()
	defer gate.deps.Core.ViewMu.Unlock()
	_, busy := gate.compacting[sessionID]
	return busy
}

// Release closes one compaction round and wakes waiters.
func (gate *CompactionGate) Release(sessionID string) {
	gate.deps.Core.ViewMu.Lock()
	if _, ok := gate.compacting[sessionID]; ok {
		delete(gate.compacting, sessionID)
		gate.signalLocked()
	}
	gate.deps.Core.ViewMu.Unlock()
}

// Await waits until the session has no compaction round.
func (gate *CompactionGate) Await(ctx context.Context, sessionID string) error {
	for {
		gate.deps.Core.ViewMu.Lock()
		compacting := gate.IsCompactingLocked(sessionID)
		signal := gate.SignalLocked()
		gate.deps.Core.ViewMu.Unlock()
		if !compacting {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-signal:
		}
	}
}

// DeferSubmitAfterCompaction replays one input after the session's current
// compaction round completes.
func (gate *CompactionGate) DeferSubmitAfterCompaction(ctx context.Context, sessionID, text string) {
	go func() {
		if err := gate.Await(ctx, sessionID); err != nil {
			return
		}
		if err := gate.deps.DeferredSubmit(ctx, sessionID, text); err != nil {
			log.Printf("[submit] deferred submit to %q after compaction: %v", sessionID, err)
		}
	}()
}
