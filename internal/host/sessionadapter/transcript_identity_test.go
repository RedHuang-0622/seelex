package sessionadapter

// transcript_identity_test.go — 持久行身份不丢失（M1 红测先行）。
//
// client_msg_ids 是前端乐观行认领的唯一身份键（AGENTS §8：身份判据只此一处）。
// 落盘转换把它丢掉后，快照/冷恢复路径的权威用户行没有身份，前端的乐观行
// 认领退化为正文猜测、且"陈旧回声回收"在终态被吞时被抑制——重复气泡就此
// 滞留到会话切换。写、读两个方向都必须保留该字段。

import (
	"testing"

	protocol "github.com/RedHuang-0622/seelex/contract/protocol"
	"github.com/RedHuang-0622/seelex/store"
)

func TestStoreTranscriptEventsCarriesClientMsgIDs(t *testing.T) {
	source := []protocol.TranscriptEvent{{
		Seq: 7, TaskID: "chat-1", MessageID: "message-7",
		Role: "user", Kind: "user_input",
		Content:      "看看这个仓库，是干啥的",
		ClientMsgIDs: []string{"cmid-1", "cmid-2"},
	}}
	stored := storeTranscriptEvents(source)
	if len(stored) != 1 {
		t.Fatalf("storeTranscriptEvents 产出 %d 行，want 1", len(stored))
	}
	if len(stored[0].ClientMsgIDs) != 2 || stored[0].ClientMsgIDs[0] != "cmid-1" {
		t.Fatalf("落盘行丢掉了 client_msg_ids：%v（身份是前端认领乐观行的唯一判据，不许在转换处丢失）", stored[0].ClientMsgIDs)
	}
}

func TestAdaptTranscriptEventsCarriesClientMsgIDs(t *testing.T) {
	source := []store.Event{{
		Seq: 7, TaskID: "chat-1", MessageID: "message-7",
		Role: "user", Kind: "user_input",
		Content:      "评价下工程纪律以及相关产品创意",
		ClientMsgIDs: []string{"cmid-3"},
	}}
	back := adaptTranscriptEvents(source)
	if len(back) != 1 {
		t.Fatalf("adaptTranscriptEvents 产出 %d 行，want 1", len(back))
	}
	if len(back[0].ClientMsgIDs) != 1 || back[0].ClientMsgIDs[0] != "cmid-3" {
		t.Fatalf("读回行丢掉了 client_msg_ids：%v（冷恢复/快照按身份认领，不许在转换处丢失）", back[0].ClientMsgIDs)
	}
}

func TestAdaptAndStoreTranscriptEventsZeroCopy(t *testing.T) {
	source := []store.Event{
		{
			Seq: 1, TaskID: "t-1", MessageID: "m-1",
			Role: "user", Kind: "user_input", Content: "hello",
			ClientMsgIDs: []string{"cmid-1"},
			CommitID:     "commit-1",
		},
		{
			Seq: 2, TaskID: "t-1", MessageID: "m-2",
			Role: "assistant", Kind: "tool_call",
			ToolCalls: []store.EventToolCall{{ID: "c1", Name: "read", Arguments: "{}"}},
			CommitID:  "commit-1",
		},
	}

	if got := adaptTranscriptEvents(nil); got == nil || len(got) != 0 {
		t.Fatalf("adaptTranscriptEvents(nil) = %#v, want non-nil empty slice", got)
	}
	if got := storeTranscriptEvents(nil); got == nil || len(got) != 0 {
		t.Fatalf("storeTranscriptEvents(nil) = %#v, want non-nil empty slice", got)
	}

	adaptAllocs := testing.AllocsPerRun(50, func() {
		got := adaptTranscriptEvents(source)
		if len(got) != len(source) || got[0].CommitID != "commit-1" {
			t.Fatalf("unexpected adapted result: %#v", got)
		}
	})
	if adaptAllocs != 0 {
		t.Fatalf("adaptTranscriptEvents allocs = %.1f, want 0 (store.Event and model.TranscriptEvent are identical aliases)", adaptAllocs)
	}

	storeAllocs := testing.AllocsPerRun(50, func() {
		got := storeTranscriptEvents(source)
		if len(got) != len(source) || got[0].CommitID != "commit-1" {
			t.Fatalf("unexpected stored result: %#v", got)
		}
	})
	if storeAllocs != 0 {
		t.Fatalf("storeTranscriptEvents allocs = %.1f, want 0 (store.Event and model.TranscriptEvent are identical aliases)", storeAllocs)
	}
}
