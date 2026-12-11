package model

import (
	"encoding/json"
	"testing"
)

// queue_commit_test.go — 就绪队列整批提交载荷的 wire 形状。
//
// 载荷形状是**契约**：前端编辑队列整批提交、后端回执都按这两个形状走；
// 字段名写错就是跨进程对不上账，所以钉住序列化后的逐字形状。

func TestQueueCommitItemWireShape(t *testing.T) {
	item := QueueCommitItem{
		ClientMsgID:  "m-1",
		Content:      "你好",
		ImageRefs:    []string{"img://a"},
		DocumentRefs: []string{"doc://b"},
	}
	encoded, err := json.Marshal(item)
	if err != nil {
		t.Fatalf("序列化失败：%v", err)
	}
	const want = `{"client_msg_id":"m-1","content":"你好","image_refs":["img://a"],"document_refs":["doc://b"]}`
	if string(encoded) != want {
		t.Fatalf("wire 形状变了：\n got %s\nwant %s", encoded, want)
	}
}

// 可选引用缺席时不得落空键（否则前端分不清"没带附件"与"带了空附件"）。
func TestQueueCommitItemOmitsEmptyOptionalRefs(t *testing.T) {
	encoded, err := json.Marshal(QueueCommitItem{ClientMsgID: "m-2", Content: "只有正文"})
	if err != nil {
		t.Fatalf("序列化失败：%v", err)
	}
	const want = `{"client_msg_id":"m-2","content":"只有正文"}`
	if string(encoded) != want {
		t.Fatalf("wire 形状变了：\n got %s\nwant %s", encoded, want)
	}
}

func TestQueueCommitReceiptWireShape(t *testing.T) {
	receipt := QueueCommitReceipt{
		Accepted:  true,
		SessionID: "sess-1",
		Enqueued:  2,
		Skipped:   1,
	}
	encoded, err := json.Marshal(receipt)
	if err != nil {
		t.Fatalf("序列化失败：%v", err)
	}
	const want = `{"accepted":true,"session_id":"sess-1","enqueued":2,"skipped":1}`
	if string(encoded) != want {
		t.Fatalf("wire 形状变了：\n got %s\nwant %s", encoded, want)
	}
}
