package media

// 输入框文档附件（xlsx / docx / pptx / pdf / csv / txt）的落盘、解析与读回。
//
// 测试策略与 user_image_test.go 一致：用真实存储（临时目录）+ stubHost 测，
// 因为「真的落进该会话媒体分区、跨会话读不到」是存储侧事实，假存储测不出来。
// 夹具 userImageFixture 直接复用——它起的就是「临时存储 + 会话 sess-a → proj-a」
// 这一份宿主替身，文档面不需要第二套。

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/RedHuang-0622/seelex/contract/dto"
)

const (
	xlsxMIME = "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet"
	pdfMIME  = "application/pdf"
)

// documentRequest 组装一条合法的文档上传请求（Kind 固定 "document"）。
func documentRequest(sessionID, name, mimeType string, data []byte) dto.ComposerDocumentRequest {
	return dto.ComposerDocumentRequest{
		SessionID: sessionID,
		Name:      name,
		MimeType:  mimeType,
		Kind:      dto.ComposerDocumentKind,
		Data:      data,
	}
}

// TestAttachUserDocumentStoresIntoSessionPartition 钉住文档落盘的四条事实：
//  1. 字节确实落进**该会话自己**的媒体分区（同名同内容在别的会话读不到）；
//  2. 回执形状（Ref/Name/MimeType/Bytes/Kind）与契约一致；
//  3. 落盘名扩展名按判出的格式归一（大写 .PDF 落成 .pdf）；
//  4. 文档**不**进随图队列：它没有「下一次请求随附」的语义。
func TestAttachUserDocumentStoresIntoSessionPartition(t *testing.T) {
	media, stores := userImageFixture(t)
	ctx := context.Background()
	payload := []byte("%PDF-1.7 document bytes")

	document, err := media.AttachUserDocument(ctx, documentRequest("sess-a", "Report.PDF", pdfMIME, payload))
	if err != nil {
		t.Fatalf("AttachUserDocument: %v", err)
	}
	if document.Ref == "" || document.Bytes != len(payload) {
		t.Fatalf("回执形状 = %+v", document)
	}
	if document.Name != "Report.pdf" {
		t.Fatalf("落盘名 = %q, want 扩展名按格式归一", document.Name)
	}
	if document.MimeType != pdfMIME || document.Kind != dto.ComposerDocumentKind {
		t.Fatalf("回执 MIME/Kind = %q/%q", document.MimeType, document.Kind)
	}

	item, data, err := stores.Media.ReadMedia(ctx, "proj-a", "sess-a", document.Ref)
	if err != nil {
		t.Fatalf("按 ref 读回: %v", err)
	}
	if !bytes.Equal(data, payload) || item.Kind != dto.ComposerDocumentKind || item.Name != "Report.pdf" {
		t.Fatalf("读回媒体 = %+v data=%q", item, data)
	}

	// 1. 会话隔离：另一个会话按同一 ref 既解析不到也读不到。
	if _, err := media.ResolveUserDocuments(ctx, "sess-b", []string{document.Ref}); err == nil {
		t.Fatal("ref 不应跨会话解析")
	}
	if _, err := media.ReadUserDocument(ctx, "sess-b", document.Ref); err == nil {
		t.Fatal("ref 不应跨会话读回")
	}

	// 4. 文档不随下一次请求：待随图队列必须仍为空。
	if got := media.pending.Len("sess-a"); got != 0 {
		t.Fatalf("文档不该进待随图队列: %d", got)
	}
}

// TestAttachUserDocumentRejectsUnsupportedInput 钉住入口的拒绝面：
// 非文档格式 / 扩展名与 MIME 互相矛盾 / 空内容 / 缺会话 / kind 不对 / 缺 MIME
// 都必须**显式失败**，且被拒的请求一条也不许落盘。
func TestAttachUserDocumentRejectsUnsupportedInput(t *testing.T) {
	media, stores := userImageFixture(t)
	cases := []struct {
		name      string
		request   dto.ComposerDocumentRequest
		want      string
		formatErr bool
	}{
		{
			name:      "非文档扩展名",
			request:   documentRequest("sess-a", "run.exe", "application/octet-stream", []byte("MZ")),
			want:      "不支持的文档格式",
			formatErr: true,
		},
		{
			name:      "扩展名与 MIME 矛盾",
			request:   documentRequest("sess-a", "report.pdf", xlsxMIME, []byte("pdf-bytes")),
			want:      "不一致",
			formatErr: true,
		},
		{
			name:    "空内容",
			request: documentRequest("sess-a", "report.pdf", pdfMIME, nil),
			want:    "文档内容为空",
		},
		{
			name:    "缺会话",
			request: documentRequest(" ", "report.pdf", pdfMIME, []byte("pdf-bytes")),
			want:    "缺少会话 ID",
		},
		{
			name: "kind 不是 document",
			request: dto.ComposerDocumentRequest{
				SessionID: "sess-a", Name: "report.pdf", MimeType: pdfMIME,
				Kind: "image", Data: []byte("pdf-bytes"),
			},
			want: "文档种类",
		},
		{
			name:    "缺 MIME",
			request: documentRequest("sess-a", "report.pdf", "  ", []byte("pdf-bytes")),
			want:    "MIME",
		},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			_, err := media.AttachUserDocument(context.Background(), testCase.request)
			if err == nil {
				t.Fatal("必须显式失败")
			}
			if !strings.Contains(err.Error(), testCase.want) {
				t.Fatalf("错误 = %v, want 含 %q", err, testCase.want)
			}
			if testCase.formatErr && !errors.Is(err, dto.ErrDocumentFormatUnsupported) {
				t.Fatalf("格式错误必须包装 ErrDocumentFormatUnsupported: %v", err)
			}
		})
	}
	// 拒绝发生在存储之前：被拒的请求不该留下任何媒体资产。
	if items, err := stores.Media.ListMedia(context.Background(), "proj-a", "sess-a"); err != nil {
		t.Fatal(err)
	} else if len(items) != 0 {
		t.Fatalf("被拒的请求不该留下媒体资产: %+v", items)
	}
}

// TestAttachUserDocumentRejectsBytesOverFormatLimit 钉住格式上限的拒绝面：
// 表格/纯文本 32 MiB 一档（用小上限构造），超限在落盘前就失败，不留资产。
func TestAttachUserDocumentRejectsBytesOverFormatLimit(t *testing.T) {
	media, stores := userImageFixture(t)
	oversized := make([]byte, dto.ComposerDocumentSpreadsheetMaxBytes+1)
	_, err := media.AttachUserDocument(context.Background(), documentRequest("sess-a", "big.xlsx", xlsxMIME, oversized))
	if err == nil || !strings.Contains(err.Error(), "上限") {
		t.Fatalf("超限错误 = %v", err)
	}
	if items, listErr := stores.Media.ListMedia(context.Background(), "proj-a", "sess-a"); listErr != nil {
		t.Fatal(listErr)
	} else if len(items) != 0 {
		t.Fatalf("超限请求不该留下媒体资产: %+v", items)
	}
}

// TestResolveUserDocumentsBuildsMessageMetadata 钉住「提交带文档消息时把 ref 解析成
// 展示元数据」：
//   - 只认**本会话媒体分区**里的 ref，有一个不认识就整条失败；
//   - 顺序按调用方给的顺序保留、按 ref 去重、空串跳过；
//   - 返回的 name/mime/bytes/kind 与 Attach 回执一致（写进用户消息行的就是这份）。
func TestResolveUserDocumentsBuildsMessageMetadata(t *testing.T) {
	media, _ := userImageFixture(t)
	ctx := context.Background()
	sheet, err := media.AttachUserDocument(ctx, documentRequest("sess-a", "budget.xlsx", xlsxMIME, []byte("xlsx-bytes")))
	if err != nil {
		t.Fatal(err)
	}
	pdf, err := media.AttachUserDocument(ctx, documentRequest("sess-a", "manual", pdfMIME, []byte("pdf-bytes")))
	if err != nil {
		t.Fatal(err)
	}

	documents, err := media.ResolveUserDocuments(ctx, "sess-a", []string{pdf.Ref, sheet.Ref, pdf.Ref, "  "})
	if err != nil {
		t.Fatalf("ResolveUserDocuments: %v", err)
	}
	if len(documents) != 2 {
		t.Fatalf("解析结果 = %+v, want 2 条（去重 + 丢空串）", documents)
	}
	if documents[0].Ref != pdf.Ref || documents[1].Ref != sheet.Ref {
		t.Fatalf("顺序没保留: %+v", documents)
	}
	if documents[0].Kind != dto.ComposerDocumentKind {
		t.Fatalf("Kind = %q", documents[0].Kind)
	}
	if documents[1].Name != "budget.xlsx" || documents[1].MimeType != xlsxMIME || documents[1].Bytes != len("xlsx-bytes") {
		t.Fatalf("元数据 = %+v, want 与 Attach 一致", documents[1])
	}

	// 别的会话：同一 ref 解析不到（归属解析跟着会话走）。
	if _, err := media.ResolveUserDocuments(ctx, "sess-b", []string{pdf.Ref}); err == nil {
		t.Fatal("跨会话的 ref 必须拒绝")
	}
	// 不存在的 ref：整条失败，不返回"少一份"的部分结果。
	if _, err := media.ResolveUserDocuments(ctx, "sess-a", []string{pdf.Ref, "media:deadbeef"}); err == nil {
		t.Fatal("不存在的 ref 必须让整条解析失败")
	}
	// 没文档：返回 nil 且不报错。
	if documents, err := media.ResolveUserDocuments(ctx, "sess-a", nil); err != nil || documents != nil {
		t.Fatalf("空 refs = %+v, %v", documents, err)
	}
	// 缺会话：显式报错（不许把元数据算到别的会话上）。
	if _, err := media.ResolveUserDocuments(ctx, " ", []string{pdf.Ref}); err == nil {
		t.Fatal("缺会话必须报错")
	}
}

// TestReadUserDocumentReturnsBytes 钉住文档读面：按 (会话, ref) 读回**原字节**与
// MIME；跨会话读不到，缺会话 / 缺 ref / 未装配存储都显式报错。
func TestReadUserDocumentReturnsBytes(t *testing.T) {
	media, _ := userImageFixture(t)
	ctx := context.Background()
	payload := []byte("csv,payload\n1,2\n")
	document, err := media.AttachUserDocument(ctx, documentRequest("sess-a", "rows.csv", "text/csv", payload))
	if err != nil {
		t.Fatal(err)
	}

	data, err := media.ReadUserDocument(ctx, "sess-a", document.Ref)
	if err != nil {
		t.Fatalf("ReadUserDocument: %v", err)
	}
	if data.Ref != document.Ref || data.MimeType != "text/csv" {
		t.Fatalf("元数据 = %+v", data)
	}
	if !bytes.Equal(data.Data, payload) {
		t.Fatalf("读回字节 = %q", data.Data)
	}

	if _, err := media.ReadUserDocument(ctx, "sess-b", document.Ref); err == nil {
		t.Fatal("别的会话不该能读这份文档")
	}
	if _, err := media.ReadUserDocument(ctx, "sess-a", " "); err == nil {
		t.Fatal("缺 ref 必须报错")
	}
	if _, err := media.ReadUserDocument(ctx, "", document.Ref); err == nil {
		t.Fatal("缺会话必须报错")
	}
}

// TestNilMediaDocumentSurfaceIsInert 钉住零值 *SessionMedia 的文档面：Attach 返回
// 显式错误（不 panic），Resolve/Read 同样显式报错。
func TestNilMediaDocumentSurfaceIsInert(t *testing.T) {
	var media *SessionMedia
	if _, err := media.AttachUserDocument(context.Background(), documentRequest("sess-a", "a.pdf", pdfMIME, []byte("pdf"))); err == nil {
		t.Fatal("未装配存储时 Attach 必须报错")
	}
	if _, err := media.ResolveUserDocuments(context.Background(), "sess-a", []string{"media:abc"}); err == nil {
		t.Fatal("未装配存储时 Resolve 必须报错")
	}
	if _, err := media.ReadUserDocument(context.Background(), "sess-a", "media:abc"); err == nil {
		t.Fatal("未装配存储时 Read 必须报错")
	}
}
