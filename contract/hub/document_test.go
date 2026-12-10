package hub_test

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/RedHuang-0622/seelex/contract/dto"
	"github.com/RedHuang-0622/seelex/contract/hub"
)

// 本文件是「用户把文件上传进会话」这一格的契约侧判据
// （docs/2026-12-03-document-io/contract-freeze.md）。
//
// 它只钉形状、两条大小线与错误语义，不碰媒体分区实现：上传复用图片分片的
// upload_id/offset/finish 机制，但走**独立**的 DTO 与方法名，既有
// MediaAttachParams 的形状与图片上限一格未动。
//
// 2026-12-11 口径：**格式不是拒绝理由**。md、代码文件、以及任何没被列过的
// 扩展名都必须能过 Validate；只有「超过硬线 100 MiB」才拒（软线 32 MiB 只提示）。

func documentAttachParams(name, mime string) hub.MediaAttachDocumentParams {
	return hub.MediaAttachDocumentParams{
		SessionID: "s1",
		UploadID:  "u1",
		Offset:    0,
		Name:      name,
		MimeType:  mime,
		Kind:      dto.ComposerDocumentKind,
		Data:      []byte("chunk"),
	}
}

// TestDocumentFormatOfRecognizesFormats 钉住身份与两条大小线的同源关系：
// 软线一律 32 MiB（提示），硬线一律 100 MiB（拒绝）——身份只改措辞，不改阈值。
func TestDocumentFormatOfRecognizesFormats(t *testing.T) {
	cases := []struct {
		name       string
		mime       string
		wantFormat dto.DocumentFormat
	}{
		{"预算.xlsx", "", dto.DocumentFormatXLSX},
		{"预算.xlsx", "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet", dto.DocumentFormatXLSX},
		{"方案.docx", "application/octet-stream", dto.DocumentFormatDOCX},
		{"汇报.pptx", "", dto.DocumentFormatPPTX},
		{"合同.pdf", "application/pdf", dto.DocumentFormatPDF},
		{"表格.csv", "", dto.DocumentFormatCSV},
		{"说明.txt", "text/plain; charset=utf-8", dto.DocumentFormatTXT},
		// md 与代码文件必须被判成「自己那一族」，而不是 Other。
		{"子代理-生命周期与派发.md", "", dto.DocumentFormatMD},
		{"README.markdown", "", dto.DocumentFormatMD},
		{"main.go", "", dto.DocumentFormatCode},
		{"app.tsx", "text/plain", dto.DocumentFormatCode},
		{"config.json", "", dto.DocumentFormatCode},
		// 没有扩展名时按 MIME 判；大小写与参数都要归一。
		{"upload.bin", "Application/PDF", dto.DocumentFormatPDF},
		{"上传.bin", "application/vnd.openxmlformats-officedocument.presentationml.presentation", dto.DocumentFormatPPTX},
		{"粘贴.md", "text/markdown", dto.DocumentFormatMD},
	}
	for _, tc := range cases {
		spec := dto.DocumentFormatOf(tc.name, tc.mime)
		if spec.Format != tc.wantFormat {
			t.Fatalf("DocumentFormatOf(%q, %q) = %+v，期望身份 %s",
				tc.name, tc.mime, spec, tc.wantFormat)
		}
		if spec.SoftBytes != dto.ComposerDocumentSoftLimitBytes || spec.MaxBytes != dto.ComposerDocumentMaxBytes {
			t.Fatalf("DocumentFormatOf(%q, %q) 的大小线 = soft %d / max %d，期望 %d / %d",
				tc.name, tc.mime, spec.SoftBytes, spec.MaxBytes,
				dto.ComposerDocumentSoftLimitBytes, dto.ComposerDocumentMaxBytes)
		}
	}
}

// TestDocumentFormatOfNeverRejects 是本轮缺陷的回归判据：不认的扩展名、老格式
// （xls/doc/ppt）、以及扩展名与 MIME 矛盾的伪装文件，一律**落到身份**而不是报错。
func TestDocumentFormatOfNeverRejects(t *testing.T) {
	for _, tc := range []struct{ name, mime string }{
		{"payload.exe", "application/octet-stream"},
		{"旧表格.xls", "application/vnd.ms-excel"},
		{"旧文档.doc", "application/msword"},
		{"假装.xlsx", "application/pdf"}, // 扩展名优先，不再以「不一致」拒绝
		{"无扩展名", ""},
		{"", ""},
		{"Makefile", ""},
		{"奇怪的资产.архив", "application/octet-stream"},
	} {
		spec := dto.DocumentFormatOf(tc.name, tc.mime)
		if spec.MaxBytes != dto.ComposerDocumentMaxBytes || spec.SoftBytes != dto.ComposerDocumentSoftLimitBytes {
			t.Fatalf("DocumentFormatOf(%q, %q) = %+v，期望照常给出两条大小线", tc.name, tc.mime, spec)
		}
		if spec.Format == "" {
			t.Fatalf("DocumentFormatOf(%q, %q) 的身份不得为空串", tc.name, tc.mime)
		}
	}
}

// TestDocumentFormatOfMismatchPrefersExtension：改名伪装时以扩展名为准（用户的
// 手选意图优先），而不是像旧实现那样报「扩展名与 MIME 不一致」。
func TestDocumentFormatOfMismatchPrefersExtension(t *testing.T) {
	if spec := dto.DocumentFormatOf("假装.xlsx", "application/pdf"); spec.Format != dto.DocumentFormatXLSX {
		t.Fatalf("DocumentFormatOf(假装.xlsx, application/pdf) = %s，期望按扩展名取 xlsx", spec.Format)
	}
}

// TestDocumentSizeNoticeSoftLine：软线只提示、不拒绝；文案里必须带官网依据。
func TestDocumentSizeNoticeSoftLine(t *testing.T) {
	spec := dto.DocumentFormatOf("note.md", "")
	if notice := spec.SizeNotice(dto.ComposerDocumentSoftLimitBytes); notice != "" {
		t.Fatalf("恰好等于软线不该提示：%q", notice)
	}
	notice := spec.SizeNotice(dto.ComposerDocumentSoftLimitBytes + 1)
	if notice == "" {
		t.Fatal("超过软线必须给提示")
	}
	if !strings.Contains(notice, "32 MiB") || !strings.Contains(notice, "已照常收下") {
		t.Fatalf("软线文案应说明阈值与「照常收下」：%q", notice)
	}
	if spec.TooLarge(dto.ComposerDocumentSoftLimitBytes + 1) {
		t.Fatal("超过软线不等于超过硬线：软线不得参与拒绝")
	}
	if !spec.TooLarge(dto.ComposerDocumentMaxBytes + 1) {
		t.Fatal("超过硬线必须判超大")
	}
}

// TestMediaAttachDocumentRejectsOversizeChunk：单帧必须是 512 KiB 上限，
// 与图片分片一致，但上限常量来自文档契约。
func TestMediaAttachDocumentRejectsOversizeChunk(t *testing.T) {
	params := documentAttachParams("预算.xlsx", "")
	params.Data = make([]byte, dto.ComposerDocumentChunkBytes+1)
	if err := params.Validate(); err == nil || !strings.Contains(err.Error(), "chunk") {
		t.Fatalf("超限分片 Validate = %v，期望点名 chunk", err)
	}
}

// TestMediaAttachDocumentSizeLines：硬线对所有身份同值（100 MiB），边界处恰好
// 等于上限必须放行。软线不参与 Validate（它只提示）。
func TestMediaAttachDocumentSizeLines(t *testing.T) {
	cases := []struct {
		name    string
		mime    string
		offset  int
		dataLen int
		wantErr bool
	}{
		{"预算.xlsx", "", dto.ComposerDocumentMaxBytes - 1, 2, true},
		{"预算.xlsx", "", dto.ComposerDocumentMaxBytes - 1, 1, false},
		{"合同.pdf", "application/pdf", dto.ComposerDocumentMaxBytes - 1, 1, false},
		// 超过软线但远低于硬线：必须放行（软线只提示）。
		{"大一点的说明.md", "", dto.ComposerDocumentSoftLimitBytes, 1, false},
	}
	for _, tc := range cases {
		params := documentAttachParams(tc.name, tc.mime)
		params.Offset = tc.offset
		params.Data = make([]byte, tc.dataLen)
		params.Finish = true
		err := params.Validate()
		if tc.wantErr {
			if err == nil || !strings.Contains(err.Error(), "limit") {
				t.Fatalf("%s@%d+%d Validate = %v，期望超限错误", tc.name, tc.offset, tc.dataLen, err)
			}
			continue
		}
		if err != nil {
			t.Fatalf("%s@%d+%d Validate = %v，期望放行", tc.name, tc.offset, tc.dataLen, err)
		}
	}
}

// TestMediaAttachDocumentAcceptsMarkdownAndCode 是本轮缺陷的协议侧回归判据：
// md / 代码 / 陌生扩展名 / 缺 MIME 都必须照收（旧实现会回
// "dto: unsupported document format"）。
func TestMediaAttachDocumentAcceptsMarkdownAndCode(t *testing.T) {
	for _, tc := range []struct{ name, mime string }{
		{"子代理-生命周期与派发.md", ""},
		{"子代理-生命周期与派发.md", "text/markdown"},
		{"main.go", ""},
		{"app.tsx", "text/plain"},
		{"server.rs", ""},
		{"Makefile", ""},
		{"payload.bin", "application/octet-stream"},
		{"payload.exe", "application/octet-stream"},
		{"旧表格.xls", "application/vnd.ms-excel"},
	} {
		params := documentAttachParams(tc.name, tc.mime)
		if err := params.Validate(); err != nil {
			t.Fatalf("%q (%q) Validate = %v，期望照收", tc.name, tc.mime, err)
		}
	}
}

// TestMediaAttachDocumentRequiresFields：必填、非负 offset 与固定 Kind。
// 注意 mime_type **不在**必填之列：缺 MIME 由 dto.DocumentMIMETypeOf 兜底。
func TestMediaAttachDocumentRequiresFields(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(*hub.MediaAttachDocumentParams)
		want   string
	}{
		{"session", func(p *hub.MediaAttachDocumentParams) { p.SessionID = "" }, "session_id"},
		{"upload", func(p *hub.MediaAttachDocumentParams) { p.UploadID = "" }, "upload_id"},
		{"name", func(p *hub.MediaAttachDocumentParams) { p.Name = "" }, "name"},
		{"data", func(p *hub.MediaAttachDocumentParams) { p.Data = nil }, "data"},
		{"offset", func(p *hub.MediaAttachDocumentParams) { p.Offset = -1 }, "offset"},
		{"kind", func(p *hub.MediaAttachDocumentParams) { p.Kind = "image" }, "kind"},
	}
	for _, tc := range cases {
		params := documentAttachParams("预算.xlsx", "")
		tc.mutate(&params)
		err := params.Validate()
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Fatalf("%s 缺失 Validate = %v，期望点名 %q", tc.name, err, tc.want)
		}
	}
}

// TestComposerDocumentJSONRoundTrip：文档卡与上传请求的 wire 形状。
// 请求的 Data 必须 json:"-"（裸字节不过 wire，分片走 hub 帧）。
func TestComposerDocumentJSONRoundTrip(t *testing.T) {
	document := dto.ComposerDocument{
		Ref:      "document:abc123",
		Name:     "预算.xlsx",
		MimeType: "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet",
		Bytes:    2048,
		Kind:     dto.ComposerDocumentKind,
	}
	encoded, err := json.Marshal(document)
	if err != nil {
		t.Fatal(err)
	}
	var back dto.ComposerDocument
	if err := json.Unmarshal(encoded, &back); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(back, document) {
		t.Fatalf("ComposerDocument 往返 = %+v，期望 %+v", back, document)
	}

	// 软线提示只在超过软线时落键（omitempty）：绝大多数文件不该多出一个空字段。
	if strings.Contains(string(encoded), `"size_notice"`) {
		t.Fatalf("未超过软线时 size_notice 不得落键：%s", encoded)
	}
	noticed := document
	noticed.SizeNotice = "文件 40 MiB 超过软线 32 MiB"
	encodedNotice, err := json.Marshal(noticed)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(encodedNotice), `"size_notice"`) {
		t.Fatalf("超过软线时必须带 size_notice：%s", encodedNotice)
	}

	request := dto.ComposerDocumentRequest{
		SessionID: "s1",
		Name:      "预算.xlsx",
		MimeType:  "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet",
		Kind:      dto.ComposerDocumentKind,
		Data:      []byte("raw-bytes"),
	}
	encoded, err = json.Marshal(request)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(encoded), `"data"`) {
		t.Fatalf("ComposerDocumentRequest 的 Data 不得落 wire：%s", encoded)
	}
	if !strings.Contains(string(encoded), `"kind":"document"`) {
		t.Fatalf("ComposerDocumentRequest 缺少 kind=document：%s", encoded)
	}
	var requestBack dto.ComposerDocumentRequest
	if err := json.Unmarshal(encoded, &requestBack); err != nil {
		t.Fatal(err)
	}
	if requestBack.Data != nil {
		t.Fatalf("Data 必须 json:\"-\"，反序列化后 = %v", requestBack.Data)
	}
	if requestBack.SessionID != "s1" || requestBack.Kind != dto.ComposerDocumentKind {
		t.Fatalf("ComposerDocumentRequest 往返 = %+v", requestBack)
	}
}

// TestMediaAttachDocumentResultOmitsNilDocument：非 Finish 分片的回执只带
// upload_id，不落空的 document 键。
func TestMediaAttachDocumentResultOmitsNilDocument(t *testing.T) {
	encoded, err := json.Marshal(hub.MediaAttachDocumentResult{UploadID: "u1"})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(encoded), `"document"`) {
		t.Fatalf("nil Document 不得落键：%s", encoded)
	}
	encoded, err = json.Marshal(hub.MediaAttachDocumentResult{
		UploadID: "u1",
		Document: &dto.ComposerDocument{Ref: "document:1", Name: "a.xlsx", Kind: dto.ComposerDocumentKind},
	})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(encoded), `"document"`) {
		t.Fatalf("Finish 回执必须带 document：%s", encoded)
	}
}

// TestDocumentIngestViewJSONOmitEmpty：解析状态视图的缺省字段不落键，
// UpdatedAt 是真实时刻（time.Time 的 omitempty 不生效，所以这里必须显式带键）。
func TestDocumentIngestViewJSONOmitEmpty(t *testing.T) {
	view := dto.DocumentIngestView{
		Ref:       "document:abc123",
		SessionID: "s1",
		Phase:     string(dto.DocumentIngestPending),
		Format:    "xlsx",
		Bytes:     2048,
		UpdatedAt: time.Date(2026, 12, 3, 10, 30, 0, 0, time.UTC),
	}
	encoded, err := json.Marshal(view)
	if err != nil {
		t.Fatal(err)
	}
	text := string(encoded)
	for _, absent := range []string{`"error"`, `"truncated"`} {
		if strings.Contains(text, absent) {
			t.Fatalf("零值字段 %s 不得落键：%s", absent, text)
		}
	}
	for _, present := range []string{`"updated_at"`, `"phase":"pending"`, `"bytes":2048`} {
		if !strings.Contains(text, present) {
			t.Fatalf("缺少 %s：%s", present, text)
		}
	}
	var back dto.DocumentIngestView
	if err := json.Unmarshal(encoded, &back); err != nil {
		t.Fatal(err)
	}
	if !back.UpdatedAt.Equal(view.UpdatedAt) || back.Ref != view.Ref || back.TextBytes != 0 {
		t.Fatalf("DocumentIngestView 往返 = %+v", back)
	}

	failed := view
	failed.Phase = string(dto.DocumentIngestFailed)
	failed.Error = "无可用文档引擎"
	failed.Truncated = true
	failed.TextBytes = 1024
	encoded, err = json.Marshal(failed)
	if err != nil {
		t.Fatal(err)
	}
	text = string(encoded)
	for _, present := range []string{`"error":"无可用文档引擎"`, `"truncated":true`, `"text_bytes":1024`} {
		if !strings.Contains(text, present) {
			t.Fatalf("失败视图缺少 %s：%s", present, text)
		}
	}
}

// TestDocumentIngestPhaseVocabulary：状态机四态与事件 kind 是跨层词表。
func TestDocumentIngestPhaseVocabulary(t *testing.T) {
	for _, phase := range []dto.DocumentIngestPhase{
		dto.DocumentIngestPending,
		dto.DocumentIngestParsing,
		dto.DocumentIngestReady,
		dto.DocumentIngestFailed,
	} {
		if strings.TrimSpace(string(phase)) == "" {
			t.Fatal("DocumentIngestPhase 不得为空")
		}
	}
	want := map[dto.DocumentIngestPhase]string{
		dto.DocumentIngestPending: "pending",
		dto.DocumentIngestParsing: "parsing",
		dto.DocumentIngestReady:   "ready",
		dto.DocumentIngestFailed:  "failed",
	}
	for phase, literal := range want {
		if string(phase) != literal {
			t.Fatalf("phase %q = %q，期望 %q", phase, string(phase), literal)
		}
	}
	if dto.DocumentIngestEventKind != "document.ingest" {
		t.Fatalf("DocumentIngestEventKind = %q", dto.DocumentIngestEventKind)
	}
}

// TestDocumentMethodsRegistered：三个方法名是驱动 → 板身份，未知方法必须显式拒绝。
func TestDocumentMethodsRegistered(t *testing.T) {
	for _, method := range []string{
		hub.MethodMediaAttachDocument,
		hub.MethodMediaResolveDocument,
		hub.MethodMediaReadDocument,
	} {
		if !hub.IsKnownMethod(method) {
			t.Fatalf("IsKnownMethod(%q) = false", method)
		}
		direction, ok := hub.MethodDirectionOf(method)
		if !ok || direction != hub.DirectionDriverToBoard {
			t.Fatalf("MethodDirectionOf(%q) = %q,%v，期望 driver_to_board", method, direction, ok)
		}
	}
	if hub.MethodMediaAttachDocument != "media.attach_document" ||
		hub.MethodMediaResolveDocument != "media.resolve_document" ||
		hub.MethodMediaReadDocument != "media.read_document" {
		t.Fatal("文档媒体方法名与冻结值不一致")
	}
}

// TestMediaResolveAndReadDocumentValidate：读面的必填校验；Resolve 支持批量 refs。
func TestMediaResolveAndReadDocumentValidate(t *testing.T) {
	if err := (hub.MediaResolveDocumentParams{SessionID: "s1", Refs: []string{"document:1"}}).Validate(); err != nil {
		t.Fatalf("resolve 合法参数报错：%v", err)
	}
	if err := (hub.MediaResolveDocumentParams{SessionID: "s1"}).Validate(); err == nil {
		t.Fatal("resolve 缺 refs 必须报错")
	}
	if err := (hub.MediaReadDocumentParams{SessionID: "s1", Ref: "document:1"}).Validate(); err != nil {
		t.Fatalf("read 合法参数报错：%v", err)
	}
	if err := (hub.MediaReadDocumentParams{SessionID: "s1"}).Validate(); err == nil {
		t.Fatal("read 缺 ref 必须报错")
	}
}

// TestComposerDocumentDataJSON：读回的字节按 base64 走 JSON（与图片读面同一口径）。
func TestComposerDocumentDataJSON(t *testing.T) {
	data := dto.ComposerDocumentData{Ref: "document:1", MimeType: "application/pdf", Data: []byte("PK\x03\x04")}
	encoded, err := json.Marshal(data)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(encoded), `"data":"UEsDBA=="`) {
		t.Fatalf("ComposerDocumentData.Data 必须 base64：%s", encoded)
	}
	var back dto.ComposerDocumentData
	if err := json.Unmarshal(encoded, &back); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(back, data) {
		t.Fatalf("ComposerDocumentData 往返 = %+v", back)
	}
}
