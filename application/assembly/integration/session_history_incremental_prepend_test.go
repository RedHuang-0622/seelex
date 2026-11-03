package integration

import (
	"testing"
)

// 本文件钉「加载更早」时的**窗口重叠**语义（2026-10-31）。
//
// 现场：GUI 对话区往上滚一点就"跳到很早的会话记录"、阅读位置不连贯。前端
// 恢复阅读位置的唯一稳定手段是 `captureScrollAnchor`/`restoreScrollAnchor`
// ——记住视口顶部那条消息的 key，装完新窗口后把它按回原来的视口位置（见
// gui/frontend/dist/conversation-view.js）。这条锚点**要求旧窗口的行还留在
// 新窗口里**；旧行整批消失时锚点必然找不到，只能退回「按 scrollHeight 增量」
// 的补偿，而整窗后退时新旧高度几乎相等、增量≈0，用户就被留在新窗口的顶部
// ——那是整整一页之前的内容。
//
// 因此可见窗口的装法决定前端能不能保住阅读位置：
//   - limit == window（旧调用方传 0）：窗口整体后退一页，与旧窗口**零重叠**，
//     旧窗口每一行都被丢掉（含锚点行）；
//   - limit <  window（增量步长）：窗口只后退 limit 行，重叠 window-limit 行，
//     锚点行仍在窗口里，前端能精确还原视口位置。

// TestLoadMoreHistoryIncrementalStepKeepsAnchorRow 是修复的正向判据：
// 增量步长（limit < window）读回更早历史时，旧窗口的首行（也就是前端锚点）
// 必须还在可见窗口里，且窗口仍是 [offset, offset+len) 的连续区间。
func TestLoadMoreHistoryIncrementalStepKeepsAnchorRow(t *testing.T) {
	defer withHistoryWindow(8)()

	service, _ := openLongSession(t, 8, 40)
	assertRange(t, "cold tail window", viewSnapshot(t, service.components.frontendSnapshot), 32, 8)

	// 前端记下的锚点 = 视口顶部那条消息 = 窗口首行。
	anchor := visibleContents(viewSnapshot(t, service.components.frontendSnapshot))[0]
	if anchor != "durable-32" {
		t.Fatalf("anchor row = %q, want durable-32", anchor)
	}

	if err := service.components.conversationHistoryQuery.LoadMoreHistory(2); err != nil {
		t.Fatalf("load more history (incremental): %v", err)
	}
	snapshot := viewSnapshot(t, service.components.frontendSnapshot)
	assertRange(t, "incremental step back", snapshot, 30, 8)

	visible := visibleContents(snapshot)
	found := false
	for _, content := range visible {
		if content == anchor {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("增量步长翻页后锚点行 %q 必须仍在可见窗口里（锚点行整批消失 = 前端无法还原阅读位置），visible=%v", anchor, visible)
	}
}

// TestLoadMoreHistoryFullPageDropsEveryOldRow 钉住整窗翻页的既有语义，并说明
// 它的代价：与前一个窗口零重叠，前端锚点必然失效。这不是要改的行为（显式
// 「加载更早」按钮仍按整页走），而是自动翻页不能走这条路径的原因。
func TestLoadMoreHistoryFullPageDropsEveryOldRow(t *testing.T) {
	defer withHistoryWindow(8)()

	service, _ := openLongSession(t, 8, 40)
	before := map[string]bool{}
	for _, content := range visibleContents(viewSnapshot(t, service.components.frontendSnapshot)) {
		before[content] = true
	}

	// limit=0 → 整窗一页（前端「加载更早」按钮与轮轴回读仍走这条）。
	if err := service.components.conversationHistoryQuery.LoadMoreHistory(0); err != nil {
		t.Fatalf("load more history (full page): %v", err)
	}
	snapshot := viewSnapshot(t, service.components.frontendSnapshot)
	assertRange(t, "full page back", snapshot, 24, 8)

	for _, content := range visibleContents(snapshot) {
		if before[content] {
			t.Fatalf("整窗翻页不应与旧窗口重叠，却出现了 %q（重叠会让本判据失效，需重看 Prepend 语义）", content)
		}
	}
}
