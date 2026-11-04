package monoapp

// mono_local_adapter.go —— W4 前奏（D23）：三张**不过界**端口（`port.Completion` /
// `port.Prompts` / `port.PerfReader`）+ `port.ViewSnapshot` 的形状适配器
// （mono 形态专用，W8 split 转缺省后整文件删除）。
//
// 这四格原来都是**直连**（`gui.Dependencies` 里交的就是 owner 指针）。D23 把端口面上
// 最后 17 格补上 `ctx` 之后，owner 的 `Suggestions(value)` / `Layers()` /
// `PerfStats()` / `Snapshot()` 就不再逐字满足端口形状，于是各自需要一个一行转发。
//
// 关于"不过界的三格为什么也要 ctx"：`Completion` / `Prompts` / `PerfReader` 按
// plan §1 判定永不过界（本地补全 / 私有指令前缀 / 本机指标），所以这里丢掉的 `ctx`
// **将来也不会被用上**。仍然补，是为了让端口面上没有异形（D23 的"统一形状比这一格
// 今天用不上更值钱"）；丢弃点集中在这一个文件里，理由写在这里。
//
// 受 `test/mono_adapter_shape_test.go` 管辖：一行转发、零判据。

import (
	"context"

	"github.com/RedHuang-0622/seelex/application/input"
	"github.com/RedHuang-0622/seelex/application/observability"
	"github.com/RedHuang-0622/seelex/application/prompt"
	view_state "github.com/RedHuang-0622/seelex/application/session/viewstate"
	"github.com/RedHuang-0622/seelex/contract/dto"
	protocol "github.com/RedHuang-0622/seelex/contract/protocol"
	"github.com/RedHuang-0622/seelex/driver/port"
)

// monoCompletion 折 `port.Completion`（LOCAL：本地输入补全，永不过界）。
type monoCompletion struct {
	owner *input.Application
}

var _ port.Completion = monoCompletion{}

func (adapter monoCompletion) Suggestions(_ context.Context, value string) ([]dto.Suggestion, error) {
	return adapter.owner.Suggestions(value)
}

// monoPrompts 折 `port.Prompts`（LOCAL：私有指令前缀，不得下发）。
type monoPrompts struct {
	owner *prompt.PromptStack
}

var _ port.Prompts = monoPrompts{}

func (adapter monoPrompts) Layers(_ context.Context) []dto.PromptLayer {
	return adapter.owner.Layers()
}

// monoPerfReader 折 `port.PerfReader`（LOCAL：本机进程指标）。
type monoPerfReader struct {
	owner *observability.PerfApplication
}

var _ port.PerfReader = monoPerfReader{}

func (adapter monoPerfReader) PerfStats(_ context.Context) (protocol.PerfStats, error) {
	return adapter.owner.PerfStats()
}

// monoViewSnapshot 折 `port.ViewSnapshot`（进程内视图状态的整份快照）。
type monoViewSnapshot struct {
	owner *view_state.SnapshotApplication
}

var _ port.ViewSnapshot = monoViewSnapshot{}

func (adapter monoViewSnapshot) Snapshot(_ context.Context) (protocol.Snapshot, error) {
	return adapter.owner.Snapshot()
}
