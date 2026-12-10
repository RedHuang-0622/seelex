package server

// document_rpc_test.go 钉住板上文档三格（v31）：
//
//  1. 三个方法名进了分发表与 hello.implemented（S0 契约要求 handler 落地后才可广告）；
//  2. 每格只做「解码 → Validate → host.invoke → 解码回执」，unit 方法名逐字对应，
//     不做任何本地业务判定（落盘 owner 在 sessiond）；
//  3. **真坏参数**（缺 session_id / 缺文件名 / 空文件 / kind 不是 document）在板上
//     就被拒，错误码是 BAD_FRAME；**格式本身不是拒绝理由**——文档附件批次
//     （3ee969be）有意删除了扩展名白名单，`dto.DocumentFormatOf` 对任何文件都返回
//     一个展示身份（认不出的落到 DocumentFormatOther），只按大小分软线/硬线
//     （见 contract/dto/composer_document.go 与 contract/hub/document.go 的 Validate）。
//
// 为什么旧的 `TestDocumentAttachRejectsBadParamsOnBoard` 失效：它要求 `payload.bin`
// 回 BAD_FRAME，等于把"我没列出的扩展名"当成"不能收"——这正是该批次要废除的判据
// （AGENTS.md §8：同一判据只许有一份实现；格式身份降级为徽标/落盘归一，不参与收不收）。
// 继续断言它就是与产品语义相反：板子会把 `.bin` 照常转给宿主，实测回 HOST_UNREACHABLE。
// 因此本文件改为钉"只有真坏参数被拒 + 任意扩展名都能过校验"，硬线（100 MiB 收、
// +1 拒）下沉到 contract/hub 用例，避免同一判据在两层各写一遍。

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

func TestDocumentAttachNoFormatWhitelist(t *testing.T) {
	h := newHarness(t)
	const sessionID = "s-p4-documents-no-whitelist"
	mustPut(t, h.index, contracthub.SessionEntry{SessionID: sessionID, State: contracthub.SessionStateDormant})
	driver := h.dialAndHello()

	// 任意扩展名（含认不出的 .bin 与无扩展名）都必须**过校验落到宿主**：
	// 这条板没有装配 HostLauncher，所以回执是 HOST_UNREACHABLE——那正是"已过
	// Validate、已走到 host.invoke"的证据（与 test_util 里其它无宿主用例同一口径）。
	// 若哪天格式白名单又长回来，这里会先拿到 BAD_FRAME 而红。
	for _, name := range []string{"payload.bin", "说明.md", "Makefile"} {
		reply := driver.request(contracthub.MethodMediaAttachDocument, contracthub.MediaAttachDocumentParams{
			SessionID: sessionID, UploadID: "u-" + name, Name: name, MimeType: "application/octet-stream",
			Kind: dto.ComposerDocumentKind, Data: []byte("x"),
		})
		if !reply.Failed() || reply.Error.Code != contracthub.ErrCodeHostUnreachable {
			t.Fatalf("%s 被板子挡在校验层 = %+v，期望 HOST_UNREACHABLE（格式不是拒绝理由，"+
				"只会在 host.invoke 之前因真坏参数回 BAD_FRAME）", name, reply)
		}
	}
}

// TestDocumentAttachRejectsRealBadParamsOnBoard 钉真坏参数的板级拒绝面。
//
// 这里只放**真坏参数**：缺 session_id / 缺文件名 / 空文件 / kind 不是 document。
// 它们都在 `MediaAttachDocumentParams.Validate` 里，同一份判据的权威用例在
// contract/hub（大小硬线与扩展名无关也由那边钉），本用例只证明板上确实执行了它
// （坏帧不会落到宿主）。
func TestDocumentAttachRejectsRealBadParamsOnBoard(t *testing.T) {
	h := newHarness(t)
	const sessionID = "s-p4-documents-reject"
	mustPut(t, h.index, contracthub.SessionEntry{SessionID: sessionID, State: contracthub.SessionStateDormant})
	driver := h.dialAndHello()

	valid := contracthub.MediaAttachDocumentParams{
		SessionID: sessionID, UploadID: "u", Name: "a.docx", MimeType: docxMIME,
		Kind: dto.ComposerDocumentKind, Data: []byte("x"),
	}
	cases := map[string]contracthub.MediaAttachDocumentParams{
		"缺 session_id": func() contracthub.MediaAttachDocumentParams { p := valid; p.SessionID = ""; return p }(),
		"缺文件名":         func() contracthub.MediaAttachDocumentParams { p := valid; p.Name = ""; return p }(),
		"空文件":          func() contracthub.MediaAttachDocumentParams { p := valid; p.Data = nil; return p }(),
		"kind 不是文档":    func() contracthub.MediaAttachDocumentParams { p := valid; p.Kind = "image"; return p }(),
	}
	for label, params := range cases {
		reply := driver.request(contracthub.MethodMediaAttachDocument, params)
		if !reply.Failed() || reply.Error.Code != LocalCodeBadFrame {
			t.Fatalf("%s 的帧 = %+v，期望 BAD_FRAME 拒绝（坏参数不许落到宿主）", label, reply)
		}
	}
}
