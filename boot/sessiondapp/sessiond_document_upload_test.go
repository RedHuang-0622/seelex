package sessiondapp

// sessiond_document_upload_test.go 钉住文档分片缓冲：它与图片共用同一份分片
// 簿记（offset 连续性、元数据不变、10 分钟过期、总量上限），差异只在 finish
// 的落盘调用与回执包装。用例要证明：
//
//  1. 非 finish 帧只累积、不落盘（owner 零调用）；
//  2. finish 帧把**完整**字节交给 owner，回执带 Document；
//  3. 同一 upload_id 的元数据变化显式拒绝（防止两个文件在同一个 transfer 名下混写）。

import (
	"bytes"
	"context"
	"testing"

	"github.com/RedHuang-0622/seelex/contract/dto"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
)

type documentAttachFake struct {
	request dto.ComposerDocumentRequest
	calls   int
}

const docxMIME = "application/vnd.openxmlformats-officedocument.wordprocessingml.document"

func (f *documentAttachFake) AttachUserDocument(_ context.Context, request dto.ComposerDocumentRequest) (dto.ComposerDocument, error) {
	f.calls++
	f.request = request
	return dto.ComposerDocument{
		Ref: "doc-ref", Name: request.Name, MimeType: request.MimeType,
		Bytes: len(request.Data), Kind: dto.ComposerDocumentKind,
	}, nil
}

func documentChunk(uploadID, name, mime string, offset int, finish bool, data string) contracthub.MediaAttachDocumentParams {
	return contracthub.MediaAttachDocumentParams{
		SessionID: "s-doc", UploadID: uploadID, Offset: offset, Finish: finish,
		Name: name, MimeType: mime, Kind: dto.ComposerDocumentKind, Data: []byte(data),
	}
}

func TestDocumentUploadBufferStagesChunksAndCallsOwnerOnce(t *testing.T) {
	owner := &documentAttachFake{}
	buffer := newDocumentUploadBuffer(owner)

	first, err := buffer.Stage(context.Background(), documentChunk("u-1", "季度报告.docx", docxMIME, 0, false, "abc"))
	if err != nil {
		t.Fatalf("first chunk: %v", err)
	}
	if first.UploadID != "u-1" || first.Document != nil {
		t.Fatalf("first = %+v，非 finish 帧不得带 Document", first)
	}
	if owner.calls != 0 {
		t.Fatalf("owner called %d times before finish", owner.calls)
	}

	final, err := buffer.Stage(context.Background(), documentChunk("u-1", "季度报告.docx", docxMIME, 3, true, "def"))
	if err != nil {
		t.Fatalf("final chunk: %v", err)
	}
	if final.Document == nil || final.Document.Ref != "doc-ref" {
		t.Fatalf("final = %+v，finish 帧必须带已落盘文档", final)
	}
	if owner.calls != 1 {
		t.Fatalf("owner called %d times, want 1", owner.calls)
	}
	if !bytes.Equal(owner.request.Data, []byte("abcdef")) {
		t.Fatalf("owner data = %q, want abcdef（分片必须按序拼成一整份）", owner.request.Data)
	}
	if owner.request.Kind != dto.ComposerDocumentKind || owner.request.Name != "季度报告.docx" {
		t.Fatalf("owner request = %+v", owner.request)
	}
}

func TestDocumentUploadBufferRejectsMetadataChange(t *testing.T) {
	buffer := newDocumentUploadBuffer(&documentAttachFake{})
	if _, err := buffer.Stage(context.Background(), documentChunk("u-1", "a.docx", docxMIME, 0, false, "abc")); err != nil {
		t.Fatalf("first chunk: %v", err)
	}
	if _, err := buffer.Stage(context.Background(), documentChunk("u-1", "b.docx", docxMIME, 3, true, "def")); err == nil {
		t.Fatal("metadata changed between chunks was accepted")
	}
}

func TestDocumentUploadBufferRejectsOutOfOrderChunks(t *testing.T) {
	buffer := newDocumentUploadBuffer(&documentAttachFake{})
	if _, err := buffer.Stage(context.Background(), documentChunk("u-1", "a.docx", docxMIME, 4, false, "x")); err == nil {
		t.Fatal("out-of-order first chunk was accepted")
	}
}
