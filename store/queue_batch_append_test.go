package store

import "testing"

// queue_batch_append_test.go — durable 队列**批量追加**（就绪队列整批 commit 的落盘侧）。
//
// 不变量：
//   - 一次提交、同一顺序：整批要么全落盘、要么全不落（崩溃后重建的顺序才对得上）；
//   - 逐条带提交身份（client_msg_id 幂等键随行落盘）；
//   - 空正文不落盘（正文是队列的载荷，空的没有意义）。

// TestQueueAppendBatchItemsKeepsOrder 钉住批量追加的顺序与身份。
func TestQueueAppendBatchItemsKeepsOrder(t *testing.T) {
	store, key := queueFixture(t)
	if err := queueAppendBatchItems(store, key, []QueueBatchItem{
		{Content: "第一条", ClientMsgIDs: []string{"m1"}},
		{Content: "第二条", ClientMsgIDs: []string{"m2"}},
		{Content: "第三条", ClientMsgIDs: []string{"m3"}},
	}); err != nil {
		t.Fatal(err)
	}

	items := queueSnapshot(t, store, key)
	if len(items) != 3 {
		t.Fatalf("落盘行数 = %d，want 3", len(items))
	}
	for index, want := range []string{"第一条", "第二条", "第三条"} {
		if items[index].Content != want {
			t.Fatalf("落盘顺序 = %+v，want [第一条 第二条 第三条]", items)
		}
	}
	for index, want := range []string{"m1", "m2", "m3"} {
		if len(items[index].ClientMsgIDs) != 1 || items[index].ClientMsgIDs[0] != want {
			t.Fatalf("第 %d 行身份 = %v，want [%s]", index, items[index].ClientMsgIDs, want)
		}
	}
}

// TestQueueAppendBatchItemsSkipsBlankContent 钉住空正文不落盘（批量里一条脏数据
// 不能把整批变成"半批"：其余条目照常按序落盘）。
func TestQueueAppendBatchItemsSkipsBlankContent(t *testing.T) {
	store, key := queueFixture(t)
	if err := queueAppendBatchItems(store, key, []QueueBatchItem{
		{Content: "  ", ClientMsgIDs: []string{"blank"}},
		{Content: "正文", ClientMsgIDs: []string{"m1"}},
	}); err != nil {
		t.Fatal(err)
	}

	items := queueSnapshot(t, store, key)
	if len(items) != 1 || items[0].Content != "正文" {
		t.Fatalf("落盘行 = %+v，want 一行正文", items)
	}
}

// TestQueueAppendBatchItemsAppendsToExistingQueue 钉住批量追加是**追加**（不覆盖
// 既有条目）：就绪队列里先有的行必须原样留在前面。
func TestQueueAppendBatchItemsAppendsToExistingQueue(t *testing.T) {
	store, key := queueFixture(t)
	mustEnqueue(t, store, key, "req-existing", "既有行")
	if err := queueAppendBatchItems(store, key, []QueueBatchItem{
		{Content: "新行", ClientMsgIDs: []string{"m1"}},
	}); err != nil {
		t.Fatal(err)
	}

	items := queueSnapshot(t, store, key)
	if len(items) != 2 || items[0].Content != "既有行" || items[1].Content != "新行" {
		t.Fatalf("落盘行 = %+v，want [既有行 新行]", items)
	}
}
