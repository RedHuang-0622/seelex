package model

import (
	"testing"

	"github.com/RedHuang-0622/seelex/contract/dto"
)

func TestProjectConversationEventsPreservesDocuments(t *testing.T) {
	docs := []dto.ComposerDocument{
		{
			Ref:      "doc:aaa",
			Name:     "需求说明.docx",
			MimeType: "application/vnd.openxmlformats-officedocument.wordprocessingml.document",
			Bytes:    18432,
			Kind:     dto.ComposerDocumentKind,
		},
		{
			Ref:      "doc:bbb",
			Name:     "设计稿.pdf",
			MimeType: "application/pdf",
			Bytes:    204800,
			Kind:     dto.ComposerDocumentKind,
		},
	}
	events := []TranscriptEvent{
		{
			Seq:       7,
			Role:      "user",
			Content:   "根据这两个文档的内容总结",
			Documents: docs,
		},
	}

	messages := ProjectConversationEvents(events, ConversationProjectionPolicy{})
	if len(messages) != 1 {
		t.Fatalf("ProjectConversationEvents 返回 %d 条消息, want 1", len(messages))
	}
	if len(messages[0].Documents) != len(docs) {
		t.Fatalf("messages[0].Documents 长度 = %d, want %d", len(messages[0].Documents), len(docs))
	}
	for i := range docs {
		if messages[0].Documents[i] != docs[i] {
			t.Fatalf("messages[0].Documents[%d] = %+v, want %+v", i, messages[0].Documents[i], docs[i])
		}
	}
}
