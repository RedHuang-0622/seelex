package tui

import (
	"strings"

	protocol "github.com/RedHuang-0622/seelex/contract/protocol"
)

// history.go — 历史翻页的两条纪律（与 GUI 同一判据）。
//
//  1. **步长小于一窗**：自动翻页只请求 `window/4`。整窗翻页会让新旧窗口零重叠
//     （旧窗口每一行都被丢掉，含锚点行），于是「往上滚一点就跳到很早的记录」；
//     取 1/4 时相邻页重叠 3/4，锚点必然存活（P0 那次整窗翻页丢锚点的真因）。
//  2. **视口按行守恒**：翻页后按锚点行在新的可见窗口里重算它前面有多少行，
//     用差值平移视口——不按 scrollHeight 猜（尺寸差在整窗后退时≈0）。
//
// 两条都只在**自动翻页**（滚到顶/Home）上生效：显式「加载更早」与 owner 自己的
// 窗口口径不变，避免 TUI 偷偷改动应用的窗口语义。

const historyStepDivisor = 4

// historyLoadStep 返回一次自动翻页应请求的条数。
//
// window<=1 时返回 0：0 在 owner 侧是「用你的窗口大小」，即**别自作主张**——
// 快照没报窗口（旧数据/冷启动）时不猜一个数出来。
func historyLoadStep(window int) int {
	if window <= 1 {
		return 0
	}
	return max(window/historyStepDivisor, 1)
}

// historyAnchor 是翻页前记下的行身份与它前面已经渲染了多少行。
type historyAnchor struct {
	rowID       string
	linesBefore int
	offset      int
}

// rowIdentity 是一条可见消息在锚点里的身份：有 ID 用 ID，旧数据缺 ID 时退回
// (role, content) 的指纹——同一窗口里两行完全相同的消息极罕见，退路够用。
func rowIdentity(message protocol.Message) string {
	if id := strings.TrimSpace(message.ID); id != "" {
		return "id:" + id
	}
	return "fp:" + message.Role + "\x00" + message.Content
}

// linesBeforeRow 统计锚点行之前渲染出来的行数；锚点不在窗口里返回 false。
//
// 渲染口径必须与对话区一致（同一个 Cell.Render），否则守恒量本身是错的。
func linesBeforeRow(messages []protocol.Message, identity string, width int) (int, bool) {
	lines := 0
	for _, message := range messages {
		if rowIdentity(message) == identity {
			return lines, true
		}
		rendered := (Cell{Role: message.Role, Content: message.Content, Tool: message.Tool}).Render(width)
		if rendered == "" {
			continue
		}
		lines += strings.Count(rendered, "\n") + 1
	}
	return 0, false
}

// captureHistoryAnchor 取当前窗口**第一条能渲染出来的消息**当锚点。
func captureHistoryAnchor(messages []protocol.Message, width int, offset int) (historyAnchor, bool) {
	lines := 0
	for _, message := range messages {
		rendered := (Cell{Role: message.Role, Content: message.Content, Tool: message.Tool}).Render(width)
		if rendered == "" {
			continue
		}
		return historyAnchor{
			rowID:       rowIdentity(message),
			linesBefore: lines,
			offset:      offset,
		}, true
	}
	return historyAnchor{}, false
}

// applyHistoryAnchor 把视口平移 `锚点前面新增的行数`，让锚点行停在屏幕上原来的位置。
//
// 锚点行已不在新窗口里（数据被压缩/删除/越界）时**不动视口**：这时任何平移都是
// 猜的，停在新窗口顶部比跳到别处更容易让人找回上下文。
func (model *Model) applyHistoryAnchor(anchor historyAnchor) {
	lines, ok := linesBeforeRow(model.snapshot.Conversation, anchor.rowID, model.width)
	if !ok {
		return
	}
	model.viewport.SetYOffset(anchor.offset + lines - anchor.linesBefore)
}
