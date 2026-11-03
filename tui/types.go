package tui

import (
	"github.com/RedHuang-0622/seelex/contract/dto"
	protocol "github.com/RedHuang-0622/seelex/contract/protocol"
)

// readSnapshot 读视图快照（D21：驱动形态下 `session.snapshot` 会失败，进程内形态下
// 视图也可能没装配）。
//
// Bubble Tea 的 Update 没有上报口，所以失败时：状态行写原因、沿用**上一份**快照——
// 界面停在最后一帧，既不 panic，也不假装"刷新成功了"。
func (model *Model) readSnapshot() protocol.Snapshot {
	snapshot, err := model.deps.Snapshot.Snapshot()
	if err != nil {
		model.uiError = "读取会话快照失败：" + err.Error()
		return model.snapshot
	}
	return snapshot
}

// currentSuggestions 读补全候选（D21：目录没装配时 owner 会报错）。
//
// 失败时列表为空、原因写进状态行。渲染路径（view.go）拿的是 Model 副本，写进副本的
// uiError 不会回流——真正把这句话显示出来的是**按键路径**（tui.go 的 ↑/↓/Tab），
// 那里拿的是会被返回的那一份 Model；渲染路径只负责"没有候选就不画列表"。
func currentSuggestions(model *Model) []dto.Suggestion {
	suggestions, err := model.deps.Completion.Suggestions(model.textarea.Value())
	if err != nil {
		model.uiError = "补全不可用：" + err.Error()
		return nil
	}
	return suggestions
}
