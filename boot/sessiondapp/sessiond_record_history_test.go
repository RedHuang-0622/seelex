package sessiondapp

// sessiond_record_history_test.go —— 跨进程子代理「会话记录」可见性的判据。
//
// 为什么这组用例必须存在：跨进程子代理的父侧拿不到活的会话对象，GUI「子代理详情 →
// 会话记录」在冷读路径上**只读 `Record.History`**（`runtime_agent_conversation.go` 的
// `subagentConversationRecords` / `teammateConversationRecords`）。而 `sessiond_record.go`
// 的 begin/noteRound/finish 过去只写 Summary / ResultJSON，从不碰 History——于是子代理
// 在跑、GUI 里那条会话记录却永远是空的。
//
// 判据（逐条对应本次修复）：
//  1. 连续两个回合后 History 恰好两条，内容分别是两轮的正文预览（role=assistant）；
//  2. History 有界：条目数不超过上限、Content 总字节不超过上限，最新一条不丢；
//  3. 空正文不追加空消息（"没产出"与"产出为空"是两件事）；
//  4. 单回合从未经过 noteRound 时，finish 补一条终态预览；已经入过 History 的不重复补。

import (
	"strings"
	"testing"
	"unicode/utf8"
)

// TestSubsessionRecordHistoryKeepsRoundPreviews 是判据 1：两轮正文各留一条预览。
func TestSubsessionRecordHistoryKeepsRoundPreviews(t *testing.T) {
	rig := newRecordRig(t)
	rig.record.begin()

	if err := rig.runTurn(&recordTestTurn{deltas: []string{"第一轮", "正文"}}); err != nil {
		t.Fatalf("第一回合: %v", err)
	}
	if err := rig.runTurn(&recordTestTurn{deltas: []string{"第二轮正文"}}); err != nil {
		t.Fatalf("第二回合: %v", err)
	}

	record := rig.load()
	if len(record.History) != 2 {
		t.Fatalf("History 长度 = %d，want 2（跨进程父侧只有这一份会话记录）", len(record.History))
	}
	for index, want := range []string{"第一轮正文", "第二轮正文"} {
		message := record.History[index]
		if message.Role != "assistant" {
			t.Fatalf("History[%d].Role = %q，want assistant", index, message.Role)
		}
		if message.Content == nil {
			t.Fatalf("History[%d].Content 是 nil：预览必须落成正文而不是空壳", index)
		}
		if got := *message.Content; got != want {
			t.Fatalf("History[%d].Content = %q，want %q", index, got, want)
		}
	}
}

// TestSubsessionRecordHistoryIsBounded 是判据 2：条目数与总字节都有界，最新一条保留。
func TestSubsessionRecordHistoryIsBounded(t *testing.T) {
	rig := newRecordRig(t)
	rig.record.begin()

	// 每轮 ≈2.1KiB：跑满条目上限后再多跑几轮，两个上限都会被逼到。
	body := strings.Repeat("长", 700)
	for i := 0; i < subsessionHistoryMaxEntries+10; i++ {
		rig.record.noteRound(body, nil)
	}

	record := rig.load()
	if len(record.History) == 0 {
		t.Fatal("History 为空：有正文的回合必须留下预览")
	}
	if len(record.History) > subsessionHistoryMaxEntries {
		t.Fatalf("History 条目数 = %d，超过上限 %d（记录会随回合数无限膨胀）",
			len(record.History), subsessionHistoryMaxEntries)
	}
	total := 0
	for _, message := range record.History {
		if message.Content != nil {
			total += len(*message.Content)
		}
	}
	if total > subsessionHistoryMaxBytes {
		t.Fatalf("History Content 总字节 = %d，超过上限 %d", total, subsessionHistoryMaxBytes)
	}
	last := record.History[len(record.History)-1]
	if last.Content == nil || *last.Content != body {
		t.Fatalf("最新一条被丢了或内容不对：%+v", last.Content)
	}
	t.Logf("有界结果：条目=%d 总字节=%d（上限 %d 条 / %d 字节）",
		len(record.History), total, subsessionHistoryMaxEntries, subsessionHistoryMaxBytes)
}

// TestSubsessionRecordHistoryTruncatesLongRound 覆盖「超限截断并标注」：单条预览有界、
// 是合法 UTF-8、并带截断标注（不把半截多字节字符写进记录）。
func TestSubsessionRecordHistoryTruncatesLongRound(t *testing.T) {
	rig := newRecordRig(t)
	rig.record.begin()

	body := strings.Repeat("长正文", 4000) // 12000 字节，远超单条上限
	rig.record.noteRound(body, nil)

	record := rig.load()
	if len(record.History) != 1 {
		t.Fatalf("History 长度 = %d，want 1", len(record.History))
	}
	content := *record.History[0].Content
	if len(content) > subsessionHistoryPreviewLimit {
		t.Fatalf("单条预览 %d 字节，超过上限 %d", len(content), subsessionHistoryPreviewLimit)
	}
	if !strings.Contains(content, "已截断") {
		t.Fatalf("超限预览没有截断标注：%q", content)
	}
	if !utf8.ValidString(content) {
		t.Fatal("截断切断了多字节字符：预览不是合法 UTF-8")
	}
	if !strings.HasPrefix(content, "长正文") {
		t.Fatalf("预览不是正文前缀：%q", content)
	}
}

// TestSubsessionRecordHistorySkipsBlankText 是判据 3：空正文不追加空消息。
func TestSubsessionRecordHistorySkipsBlankText(t *testing.T) {
	rig := newRecordRig(t)
	rig.record.begin()

	rig.record.noteRound("  \n\t ", nil)
	if got := rig.load().History; len(got) != 0 {
		t.Fatalf("空白正文被判成了产出：History = %+v", got)
	}
}

// TestSubsessionRecordHistoryBackfillsOnFinish 是判据 4：收口补齐"最后一轮未入 History"。
func TestSubsessionRecordHistoryBackfillsOnFinish(t *testing.T) {
	t.Run("从未 noteRound", func(t *testing.T) {
		rig := newRecordRig(t)
		rig.record.begin()
		// 生产里 lastText 由 noteRound 写入；这里模拟"正文进了 lastText 但没走回合装饰层"
		// （单回合收口前就结束的路径）。
		rig.record.mu.Lock()
		rig.record.lastText = "收口时才可见的正文"
		rig.record.mu.Unlock()

		rig.record.finish(nil)

		record := rig.load()
		if len(record.History) != 1 {
			t.Fatalf("History 长度 = %d，want 1（终态记录至少要有一条正文预览）", len(record.History))
		}
		if record.History[0].Content == nil || *record.History[0].Content != "收口时才可见的正文" {
			t.Fatalf("补写的预览内容不对：%+v", record.History[0].Content)
		}
	})

	t.Run("已入过 History 不重复", func(t *testing.T) {
		rig := newRecordRig(t)
		rig.record.begin()
		if err := rig.runTurn(&recordTestTurn{deltas: []string{"回合正文"}}); err != nil {
			t.Fatalf("回合失败: %v", err)
		}
		rig.record.finish(nil)

		record := rig.load()
		if len(record.History) != 1 {
			t.Fatalf("History 长度 = %d，want 1（finish 不重复补同一轮）", len(record.History))
		}
		if record.History[0].Content == nil || *record.History[0].Content != "回合正文" {
			t.Fatalf("History[0] 内容不对：%+v", record.History[0].Content)
		}
	})
}
