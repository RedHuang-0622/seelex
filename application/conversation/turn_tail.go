package conversation

import (
	"context"

	session_runtime "github.com/RedHuang-0622/seelex/kernel/session"
)

// TurnTailDeps supplies post-lock completion callbacks.
type TurnTailDeps struct {
	RebindWorkspaceWhenIdle func()
	// MarkPromotedConsumed 把本轮实际提升的条目集合（promotedIDs）标记为该轮
	// 消费。用身份集合而非"全部 queued"：提升窗口里新入队或已被撤回的条目
	// 不属于本轮，误标会让它们随确认出队而丢失。
	MarkPromotedConsumed    func(location session_runtime.Location, sessionID, requestID string, promotedIDs []string) error
	Publish                 func(publication Publication)
	StartNext               func(ctx context.Context, sessionID, requestID string, request Request)
	ReconcileSessionRelease func()
	FlushToolRecord         func(sessionID string)
	// OnTurnBoundary 是回合收尾评估点（被动压缩异步化 v2，D13-b）：在 Publish
	// 之后、StartNext 之前调用——此刻本回合引擎调用已归零、提升轮尚未派发，
	// 是边界兑换（若 ready）与过线触发调度（若 idle）的干净窗口。stale 回合
	// 不进 tail，天然不评估。nil = 异步压缩通道未装配。
	OnTurnBoundary func(sessionID string)
	Debug          func(format string, args ...any)
}

// TurnTailApplication owns the asynchronous post-lock tail.
type TurnTailApplication struct {
	deps TurnTailDeps
}

// NewTurnTail constructs the tail application.
func NewTurnTail(deps TurnTailDeps) *TurnTailApplication {
	return &TurnTailApplication{deps: deps}
}

// Complete settles promoted input, publishes, starts the next turn and flushes.
func (application *TurnTailApplication) Complete(location session_runtime.Location, publication Publication, nextContext context.Context) {
	application.deps.RebindWorkspaceWhenIdle()
	if application.deps.Debug != nil {
		application.deps.Debug(
			"runChat tail session=%s request=%s err=%v processQueue=%v nextRequest=%q",
			publication.SessionID, publication.RequestID, publication.TurnErr,
			publication.Promotion.Promoted, publication.Promotion.RequestID,
		)
	}
	if publication.Promotion.Promoted && publication.Promotion.RequestID != "" {
		if err := application.deps.MarkPromotedConsumed(location, publication.SessionID, publication.Promotion.RequestID, publication.Promotion.Request.ClientMsgIDs); err != nil &&
			application.deps.Debug != nil {
			application.deps.Debug(
				"durable queue mark consumed session=%s turn=%s err=%v",
				publication.SessionID, publication.Promotion.RequestID, err,
			)
		}
	}
	application.deps.Publish(publication)
	// 回合收尾评估点：先兑换（上一轮制备的 ready 物料，D13-b），再评估调度
	// （本轮对话流过软线则后台起 Phase A，D1）。都在 StartNext 之前——此刻
	// 引擎空闲、提升轮未派发，Phase A 与下一回合并发正是无感并发目标（D5）。
	if application.deps.OnTurnBoundary != nil {
		application.deps.OnTurnBoundary(publication.SessionID)
	}
	if publication.Promotion.Promoted {
		application.deps.StartNext(nextContext, publication.SessionID, publication.Promotion.RequestID, publication.Promotion.Request)
	}
	application.deps.ReconcileSessionRelease()
	application.deps.FlushToolRecord(publication.SessionID)
}
