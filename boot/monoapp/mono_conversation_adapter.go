package monoapp

// mono_conversation_adapter.go —— W1 第二批（conversationunit）的形状适配器（D20）。
//
// 同一姿势、同一纪律：**每个方法一行转发、零判据**，受
// `test/mono_adapter_shape_test.go` 的 AST 门禁管辖。
//
// 本批 4 格：`History.LoadMoreHistory` / `History.LoadLatestHistory` /
// `Queue.ReorderQueuedInput` / `Queue.RecallQueuedInput`。

import (
	"context"

	"github.com/RedHuang-0622/seelex/application/conversation"
	"github.com/RedHuang-0622/seelex/application/history"
	"github.com/RedHuang-0622/seelex/driver/port"
)

// monoHistory 折 `port.History`。
type monoHistory struct {
	owner *history.Application
}

var _ port.History = monoHistory{}

func (adapter monoHistory) LoadMoreHistory(_ context.Context, limit int) error {
	return adapter.owner.LoadMoreHistory(limit)
}

func (adapter monoHistory) LoadLatestHistory(_ context.Context) error {
	return adapter.owner.LoadLatestHistory()
}

// monoQueue 折 `port.Queue`。
type monoQueue struct {
	owner *conversation.QueueApplication
}

var _ port.Queue = monoQueue{}

func (adapter monoQueue) ReorderQueuedInput(_ context.Context, sessionID string, from, to int) error {
	return adapter.owner.ReorderQueuedInput(sessionID, from, to)
}

func (adapter monoQueue) RecallQueuedInput(_ context.Context, sessionID string, index int) (string, error) {
	return adapter.owner.RecallQueuedInput(sessionID, index)
}
