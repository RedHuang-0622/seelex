package server

// p4_document_rpc_test.go 钉住板上文档三格（v31）：
//
//  1. 三个方法名进了分发表与 hello.implemented（S0 契约要求 handler 落地后才可广告）；
//  2. 每格只做「解码 → Validate → host.invoke → 解码回执」，unit 方法名逐字对应，
//     不做任何本地业务判定（落盘 owner 在 sessiond）；
//  3. 非法参数在板上就被拒（坏格式的帧不会落到宿主），错误码是 BAD_FRAME。

import (
	"testing"
	"time"

	apphub "github.com/RedHuang-0622/seelex/application/hub"
	"github.com/RedHuang-0622/seelex/contract/dto"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
)

const docxMIME = "application/vnd.openxmlformats-officedocument.wordprocessingml.document"

func TestDocumentMethodsAreAdvertised(t *testing.T) {
	wanted := map[string]bool{
		contracthub.MethodMediaAttachDocument:  false,
		contracthub.MethodMediaResolveDocument: false,
		contracthub.MethodMediaReadDocument:    false,
	}
	for _, method := range ImplementedMethods() {
		if _, ok := wanted[method]; ok {
			wanted[method] = true
		}
	}
	for method, seen := range wanted {
		if !seen {
			t.Fatalf("hello.implemented 缺 %s（handler 已落地就必须广告；没落地就不许广告）", method)
		}
	}
}

func TestDocumentRoutesReachUnitHandlers(t *testing.T) {
	h := newHarness(t)
	const sessionID = "s-p4-documents"
	mustPut(t, h.index, contracthub.SessionEntry{SessionID: sessionID, State: contracthub.SessionStateDormant})
	driver := h.dialAndHello()
	host := h.dialAndHello()
	mustRegister(t, host, hostRun(sessionID, 0, fixedNow.Add(-time.Minute)))

	cases := []struct {
		method     string
		unitMethod string
		params     any
		result     any
	}{
		{contracthub.MethodMediaAttachDocument, apphub.UnitMethodMediaAttachDocument,
			contracthub.MediaAttachDocumentParams{
				SessionID: sessionID, UploadID: "upload-1", Finish: true,
				Name: "季度报告.docx", MimeType: docxMIME, Kind: dto.ComposerDocumentKind,
				Data: []byte("PK"),
			},
			contracthub.MediaAttachDocumentResult{
				UploadID: "upload-1",
				Document: &dto.ComposerDocument{
					Ref: "doc:1", Name: "季度报告.docx", MimeType: docxMIME,
					Bytes: 2, Kind: dto.ComposerDocumentKind,
				},
			}},
		{contracthub.MethodMediaResolveDocument, apphub.UnitMethodMediaResolveDocument,
			contracthub.MediaResolveDocumentParams{SessionID: sessionID, Refs: []string{"doc:1"}},
			[]dto.ComposerDocument{{Ref: "doc:1", Name: "季度报告.docx", Kind: dto.ComposerDocumentKind}}},
		{contracthub.MethodMediaReadDocument, apphub.UnitMethodMediaReadDocument,
			contracthub.MediaReadDocumentParams{SessionID: sessionID, Ref: "doc:1"},
			dto.ComposerDocumentData{Ref: "doc:1", MimeType: docxMIME, Data: []byte("PK")}},
	}
	for _, tc := range cases {
		seen := make(chan string, 1)
		go func(want any) {
			frame, err := host.next(5 * time.Second)
			if err != nil {
				seen <- "read:" + err.Error()
				return
			}
			var invoke contracthub.HostInvokeParams
			_ = frame.DecodeParams(&invoke)
			seen <- invoke.Method
			reply, writeErr := contracthub.NewResultFrame(frame.ID, want)
			if writeErr == nil {
				_ = host.writer.WriteFrame(reply)
			}
		}(tc.result)

		reply := driver.request(tc.method, tc.params)
		if reply.Failed() {
			t.Fatalf("%s rejected: %+v", tc.method, reply.Error)
		}
		if got := <-seen; got != tc.unitMethod {
			t.Fatalf("%s host.invoke method = %q, want %q", tc.method, got, tc.unitMethod)
		}
	}
}

func TestDocumentAttachRejectsBadParamsOnBoard(t *testing.T) {
	h := newHarness(t)
	const sessionID = "s-p4-documents-reject"
	mustPut(t, h.index, contracthub.SessionEntry{SessionID: sessionID, State: contracthub.SessionStateDormant})
	driver := h.dialAndHello()

	// 不认的格式：必须在板上失败（BAD_FRAME），而不是把一帧垃圾转给宿主再让宿主猜。
	reply := driver.request(contracthub.MethodMediaAttachDocument, contracthub.MediaAttachDocumentParams{
		SessionID: sessionID, UploadID: "u", Name: "payload.bin", MimeType: "application/octet-stream",
		Kind: dto.ComposerDocumentKind, Data: []byte("x"),
	})
	if !reply.Failed() || reply.Error.Code != LocalCodeBadFrame {
		t.Fatalf("未知格式的帧 = %+v，期望 BAD_FRAME 拒绝", reply)
	}

	// 文档当成图片传（kind 不对）：同样在板上拒绝。
	reply = driver.request(contracthub.MethodMediaAttachDocument, contracthub.MediaAttachDocumentParams{
		SessionID: sessionID, UploadID: "u", Name: "a.docx", MimeType: docxMIME,
		Kind: "image", Data: []byte("x"),
	})
	if !reply.Failed() || reply.Error.Code != LocalCodeBadFrame {
		t.Fatalf("kind 不符的帧 = %+v，期望 BAD_FRAME 拒绝", reply)
	}
}
