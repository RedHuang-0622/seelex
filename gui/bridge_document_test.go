package gui

// bridge_document_test.go —— 输入框文档附件的桥面判据（v31）。
//
// 它和 composer_media_test.go 的分工：那边钉图片（data URL 容错、尺寸字段），
// 这里钉文档——base64 只在桥面解码、四格参数原样透传、空内容与超过 32 MiB
// 传输上限在**落盘之前**显式失败、未装配宿主显式报错（不静默成功）。

import (
	"bytes"
	"encoding/base64"
	"errors"
	"strings"
	"testing"
)

func TestBridgeAttachComposerDocumentForwardsDecodedBytes(t *testing.T) {
	fake := newFakeApplication()
	deps := fake.deps()
	composer := &fakeComposerMedia{}
	deps.Composer = composer
	bridge, err := NewBridge(deps, Options{Title: "Seelex Test", Version: "test"})
	if err != nil {
		t.Fatal(err)
	}

	payload := []byte("docx-bytes")
	document, err := bridge.AttachComposerDocument(
		"sess-doc", "季度报告.docx",
		"application/vnd.openxmlformats-officedocument.wordprocessingml.document",
		base64.StdEncoding.EncodeToString(payload),
	)
	if err != nil {
		t.Fatalf("AttachComposerDocument: %v", err)
	}
	if len(composer.attachedDocuments) != 1 {
		t.Fatalf("媒体面收到 %d 次文档调用, want 1", len(composer.attachedDocuments))
	}
	sent := composer.attachedDocuments[0]
	if sent.SessionID != "sess-doc" || sent.Name != "季度报告.docx" || sent.Kind != "document" {
		t.Fatalf("参数没原样透传: %+v", sent)
	}
	if !bytes.Equal(sent.Data, payload) {
		t.Fatalf("字节没解码透传: %q", sent.Data)
	}
	if document.Ref == "" || document.Bytes != len(payload) {
		t.Fatalf("返回值 = %+v", document)
	}
}

func TestBridgeAttachComposerDocumentRejectsEmptyAndOversized(t *testing.T) {
	fake := newFakeApplication()
	deps := fake.deps()
	composer := &fakeComposerMedia{}
	deps.Composer = composer
	bridge, err := NewBridge(deps, Options{})
	if err != nil {
		t.Fatal(err)
	}

	if _, err := bridge.AttachComposerDocument("sess-doc", "a.docx", "x", ""); err == nil {
		t.Fatal("空内容必须报错")
	}
	if _, err := bridge.AttachComposerDocument("sess-doc", "a.docx", "x", "%%%"); err == nil {
		t.Fatal("坏 base64 必须报错")
	}
	// 32 MiB 传输上限：先按编码长度挡掉，免得把超限 payload 先解出来再拒绝。
	oversized := make([]byte, composerDocumentHardLimit+1)
	if _, err := bridge.AttachComposerDocument(
		"sess-doc", "a.pdf", "application/pdf",
		base64.StdEncoding.EncodeToString(oversized),
	); err == nil {
		t.Fatal("超过 32 MiB 的文档必须报错")
	} else if !strings.Contains(err.Error(), "过大") || !strings.Contains(err.Error(), "33554432") {
		t.Fatalf("超限错误文案必须点名上限: %v", err)
	}
	if len(composer.attachedDocuments) != 0 {
		t.Fatal("解码失败/超限不该落到媒体面")
	}

	composer.documentErr = errors.New("composer: 不支持的文档格式")
	payload := base64.StdEncoding.EncodeToString([]byte("x"))
	if _, err := bridge.AttachComposerDocument("sess-doc", "a.docx", "x", payload); err == nil {
		t.Fatal("媒体面的错误必须原样冒出来")
	} else if !strings.Contains(err.Error(), "不支持的文档格式") {
		t.Fatalf("错误被改写: %v", err)
	}

	// 未装配宿主：显式报"不支持"，不是静默成功。
	bareDeps := fake.deps()
	bareDeps.Composer = nil
	bare, err := NewBridge(bareDeps, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := bare.AttachComposerDocument("sess-doc", "a.docx", "x", payload); err == nil {
		t.Fatal("未装配 Composer 必须报错")
	}
}
