package monoapp

// mono_turn_adapter.go —— W4 前奏（D23）：`port.TurnControl` 的形状适配器
// （mono 形态专用，W8 split 转缺省后整文件删除）。
//
// 为什么需要它：D23 把端口面上最后 17 格无 `ctx` 的方法补齐，其中四格属于
// `port.TurnControl`（`BeginGracefulShutdown` / `AnyChatRunning` / `CancelAllChats` /
// `CancelChat`）。而 owner（`application/lifecycle.Application`）是**本进程**的收口
// 实现：它持有的是本进程的会话单元登记表，没有也不该有取消源。mono 形态下前端交来的
// `ctx`（`gui` 的 `bridge.requestContext()` / `tui` 的 `tuiContext()`）在这里被丢弃，
// 理由与 D20 同一把尺：**端口是跨进程契约，owner 是进程内实现**。
//
// 纪律（受 `test/mono_adapter_shape_test.go` 的 AST 门禁管辖）：
//   - 每个方法一行转发、零判据：不校验、不兜底、不翻译错误；
//   - `ctx` 之外一个字节都不改：`CancelChat` 的 `error` 是 owner 自己返回的（D21），
//     适配器不合成分支，也不合成 `nil`；
//   - `WaitForIdle` 的 `ctx` **原样转交**——owner 真的读它（等 idle 有超时预算）。

import (
	"context"

	"github.com/RedHuang-0622/seelex/application/lifecycle"
	"github.com/RedHuang-0622/seelex/driver/port"
)

// monoTurnControl 折 `port.TurnControl`（turnunit 的进程内形态）。
type monoTurnControl struct {
	owner *lifecycle.Application
}

var _ port.TurnControl = monoTurnControl{}

func (adapter monoTurnControl) BeginGracefulShutdown(_ context.Context) {
	adapter.owner.BeginGracefulShutdown()
}

func (adapter monoTurnControl) AnyChatRunning(_ context.Context) bool {
	return adapter.owner.AnyChatRunning()
}

func (adapter monoTurnControl) CancelAllChats(_ context.Context) {
	adapter.owner.CancelAllChats()
}

func (adapter monoTurnControl) CancelChat(_ context.Context, requestID string) (bool, error) {
	return adapter.owner.CancelChat(requestID)
}

// WaitForIdle **不丢** ctx：owner 侧这个方法真的读它（等 idle 的超时预算）。
func (adapter monoTurnControl) WaitForIdle(ctx context.Context) error {
	return adapter.owner.WaitForIdle(ctx)
}
