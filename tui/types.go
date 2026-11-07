package tui

import (
	"context"

	"github.com/RedHuang-0622/seelex/contract/dto"
	protocol "github.com/RedHuang-0622/seelex/contract/protocol"
)

// tuiContext 是 TUI 交给端口的 `ctx`（D23）：一次按键 / 一帧渲染**没有请求作用域**
// ——用户按 Esc 不是"取消这次调用"，而是叫停板上的回合（`turn.off`）。所以这里交
// `context.Background()`，取消/超时对端口只对"进程退出"有意义。
//
// 一处出口：`tui` 里所有带 `ctx` 的端口调用都从这里取，免得每个调用点各造一个
// 看起来像作用域的 `ctx.Background()`。
func tuiContext() context.Context { return context.Background() }

// readSnapshot 读视图快照（D21：驱动形态下 `session.snapshot` 会失败，进程内形态下
// 视图也可能没装配）。
//
// Bubble Tea 的 Update 没有上报口，所以失败时：状态行写原因、沿用**上一份**快照——
// 界面停在最后一帧，既不 panic，也不假装"刷新成功了"。
func (model *Model) readSnapshot() protocol.Snapshot {
	snapshot, err := model.deps.Snapshot.Snapshot(tuiContext())
	if err != nil {
		model.uiError = "读取会话快照失败：" + err.Error()
		return model.snapshot
	}
	model.composeSnapshotBoards(&snapshot)
	return snapshot
}

func (model *Model) composeSnapshotBoards(snapshot *protocol.Snapshot) {
	model.boards = nil
	if snapshot == nil || len(snapshot.Runtime.Boards) == 0 {
		return
	}
	model.boards = make(map[protocol.BoardKind]protocol.BoardSnapshot, len(snapshot.Runtime.Boards))
	for _, board := range snapshot.Runtime.Boards {
		if board.Board.IsKnown() {
			model.boards[board.Board] = board
		}
	}
	snapshot.Runtime.WorkTable = protocol.ComposeWorkItems(snapshot.Runtime.Boards)
}

// currentSuggestions 读补全候选（D21：目录没装配时 owner 会报错）。
//
// 失败时列表为空、原因写进状态行。渲染路径（view.go）拿的是 Model 副本，写进副本的
// uiError 不会回流——真正把这句话显示出来的是**按键路径**（tui.go 的 ↑/↓/Tab），
// 那里拿的是会被返回的那一份 Model；渲染路径只负责"没有候选就不画列表"。
func currentSuggestions(model *Model) []dto.Suggestion {
	suggestions, err := model.deps.Completion.Suggestions(tuiContext(), model.textarea.Value())
	if err != nil {
		model.uiError = "补全不可用：" + err.Error()
		return nil
	}
	return suggestions
}
