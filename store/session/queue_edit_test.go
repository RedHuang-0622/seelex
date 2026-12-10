package session

import "testing"

func queueEditState() LifecycleState {
	return LifecycleState{Queue: []QueueRow{
		{Seq: 1, ItemID: "q:a", ClientMsgIDs: []string{"a"}, Content: "A", State: QueueQueued},
		{Seq: 2, ItemID: "q:b", ClientMsgIDs: []string{"b"}, Content: "B", State: QueueQueued},
		{Seq: 3, ItemID: "q:c", ClientMsgIDs: []string{"c"}, Content: "C", State: QueueQueued},
	}}
}

func TestRemoveQueuedByClientMsgIDs(t *testing.T) {
	state, changed := RemoveQueued(queueEditState(), []string{"b"})
	if !changed || len(state.Queue) != 2 {
		t.Fatalf("remove changed=%v queue=%+v", changed, state.Queue)
	}
	if state.Queue[0].Content != "A" || state.Queue[1].Content != "C" {
		t.Fatalf("order after remove = %+v", state.Queue)
	}
	if _, changed := RemoveQueued(state, []string{"missing"}); changed {
		t.Fatal("不存在的身份不得报告 changed")
	}
	if _, changed := RemoveQueued(state, nil); changed {
		t.Fatal("空身份集合不得删除任何项")
	}
}

func TestReorderQueuedByClientMsgIDs(t *testing.T) {
	state, changed := ReorderQueued(queueEditState(), []string{"c", "a", "b"})
	if !changed {
		t.Fatal("换序应报告 changed")
	}
	got := []string{state.Queue[0].Content, state.Queue[1].Content, state.Queue[2].Content}
	if got[0] != "C" || got[1] != "A" || got[2] != "B" {
		t.Fatalf("order = %v, want [C A B]", got)
	}
	// 身份集与顺序表不一致时保留现状，避免部分重排把队列搬乱。
	if _, changed := ReorderQueued(queueEditState(), []string{"a", "missing"}); changed {
		t.Fatal("身份不完整时不得重排")
	}
}
