package hubclient

// document_test.go —— 驱动侧文档分片客户端的判据（v31）。
//
// 现场是一台内存双工的"板子"，只应答 hello / media.attach_document /
// media.resolve_document / media.read_document。判据要证明：
//
//  1. 文档按 dto.ComposerDocumentChunkBytes 切片，offset 连续、只有最后一帧
//     finish=true，宿主回执里的 UploadID 被校验；
//  2. finish 帧取回 ComposerDocument（非 finish 帧不得被当成完成）；
//  3. 本地先按 dto.DocumentFormatOf 的上限拒绝超限文档（不把 40 MiB 先传上去）。

import (
	"context"
	"encoding/json"
	"net"
	"testing"
	"time"

	"github.com/RedHuang-0622/seelex/contract/dto"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
	"github.com/RedHuang-0622/seelex/driver/port"
)

var _ port.ComposerDocumentActions = (*Client)(nil)

const docTestDocxMIME = "application/vnd.openxmlformats-officedocument.wordprocessingml.document"

type documentHub struct {
	reader *contracthub.FrameReader
	writer *contracthub.FrameWriter
	chunks chan contracthub.MediaAttachDocumentParams
}

func newDocumentRig(t *testing.T) (*Client, *documentHub) {
	t.Helper()
	hubConn, clientConn := net.Pipe()
	hub := &documentHub{
		reader: contracthub.NewFrameReader(hubConn),
		writer: contracthub.NewFrameWriter(hubConn),
		chunks: make(chan contracthub.MediaAttachDocumentParams, 16),
	}
	go func() {
		for {
			frame, err := hub.reader.ReadFrame()
			if err != nil {
				return
			}
			switch frame.Method {
			case contracthub.MethodHello:
				hub.reply(t, frame.ID, map[string]any{
					"hub":           contracthub.HubUPID{},
					"proto_version": contracthub.ProtoVersion,
					"server_time":   time.Now().UTC().Format(time.RFC3339),
				})
			case contracthub.MethodMediaAttachDocument:
				var params contracthub.MediaAttachDocumentParams
				if err := frame.DecodeParams(&params); err != nil {
					t.Errorf("板子解析 attach_document 参数: %v", err)
					return
				}
				hub.chunks <- params
				result := contracthub.MediaAttachDocumentResult{UploadID: params.UploadID}
				if params.Finish {
					result.Document = &dto.ComposerDocument{
						Ref: "doc:uploaded", Name: params.Name, MimeType: params.MimeType,
						Bytes: len(params.Data), Kind: dto.ComposerDocumentKind,
					}
				}
				hub.reply(t, frame.ID, result)
			case contracthub.MethodMediaResolveDocument:
				hub.reply(t, frame.ID, []dto.ComposerDocument{{Ref: "doc:uploaded", Name: "报告.docx"}})
			case contracthub.MethodMediaReadDocument:
				hub.reply(t, frame.ID, dto.ComposerDocumentData{Ref: "doc:uploaded", Data: []byte("PK")})
			default:
				t.Errorf("文档板子收到未备好的方法 %q", frame.Method)
				return
			}
		}
	}()
	client, err := Dial(Options{
		Link:        Link{Read: clientConn, Write: clientConn, Close: func() error { return clientConn.Close() }},
		InstallID:   "document-test-install",
		DriverID:    "seelex-document-test",
		Kind:        "gui",
		CallTimeout: 5 * time.Second,
	})
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}
	t.Cleanup(func() { _ = client.Close() })
	return client, hub
}

func (hub *documentHub) reply(t *testing.T, frameID string, result any) {
	t.Helper()
	payload, err := json.Marshal(result)
	if err != nil {
		t.Errorf("编回执: %v", err)
		return
	}
	_ = hub.writer.WriteFrame(contracthub.Frame{ID: frameID, Result: payload})
}

func TestAttachUserDocumentForChunksAndReturnsDocument(t *testing.T) {
	client, hub := newDocumentRig(t)

	data := make([]byte, dto.ComposerDocumentChunkBytes*2+128)
	for i := range data {
		data[i] = byte(i % 251)
	}
	document, err := client.AttachUserDocumentFor(context.Background(), dto.ComposerDocumentRequest{
		SessionID: "sess-doc", Name: "季度报告.docx", MimeType: docTestDocxMIME,
		Kind: dto.ComposerDocumentKind, Data: data,
	})
	if err != nil {
		t.Fatalf("AttachUserDocumentFor: %v", err)
	}
	if document.Ref != "doc:uploaded" || document.Kind != dto.ComposerDocumentKind {
		t.Fatalf("document = %+v", document)
	}

	var offsets []int
	var finishes []bool
	for i := 0; i < 3; i++ {
		select {
		case params := <-hub.chunks:
			offsets = append(offsets, params.Offset)
			finishes = append(finishes, params.Finish)
			if params.SessionID != "sess-doc" || params.Kind != dto.ComposerDocumentKind {
				t.Fatalf("chunk %d params = %+v", i, params)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("只收到 %d 帧分片", i)
		}
	}
	want := []int{0, dto.ComposerDocumentChunkBytes, dto.ComposerDocumentChunkBytes * 2}
	for i := range want {
		if offsets[i] != want[i] {
			t.Fatalf("offsets = %v, want %v", offsets, want)
		}
		if finishes[i] != (i == 2) {
			t.Fatalf("finish flags = %v，只有最后一帧允许 finish", finishes)
		}
	}
}

func TestAttachUserDocumentForRejectsOversizedDocumentLocally(t *testing.T) {
	client, hub := newDocumentRig(t)

	// 硬线 100 MiB：本地先拒，不把近百 MiB 先传上去。
	data := make([]byte, dto.ComposerDocumentMaxBytes+1)
	_, err := client.AttachUserDocumentFor(context.Background(), dto.ComposerDocumentRequest{
		SessionID: "sess-doc", Name: "大文档.md",
		MimeType: "text/markdown",
		Kind:     dto.ComposerDocumentKind, Data: data,
	})
	if err == nil {
		t.Fatal("超过硬线的文档必须显式失败")
	}
	select {
	case params := <-hub.chunks:
		t.Fatalf("超限文档不该上线，收到 %+v", params)
	default:
	}
}

// TestAttachUserDocumentForAcceptsMarkdownAndCode 钉住本轮缺陷：md / 代码文件在
// 驱动侧也不许被格式挡掉（旧实现会回 "dto: unsupported document format"）。
func TestAttachUserDocumentForAcceptsMarkdownAndCode(t *testing.T) {
	for _, tc := range []struct{ name, mime string }{
		{"子代理-生命周期与派发.md", ""},
		{"main.go", ""},
		{"payload.exe", "application/octet-stream"},
	} {
		client, _ := newDocumentRig(t)
		if _, err := client.AttachUserDocumentFor(context.Background(), dto.ComposerDocumentRequest{
			SessionID: "sess-doc", Name: tc.name, MimeType: tc.mime,
			Kind: dto.ComposerDocumentKind, Data: []byte("# 内容"),
		}); err != nil {
			t.Fatalf("%q (%q) 必须能上传：%v", tc.name, tc.mime, err)
		}
	}
}

func TestDocumentReadsRoundTrip(t *testing.T) {
	client, _ := newDocumentRig(t)
	documents, err := client.ResolveUserDocumentsFor(context.Background(), "sess-doc", []string{"doc:uploaded"})
	if err != nil || len(documents) != 1 || documents[0].Ref != "doc:uploaded" {
		t.Fatalf("ResolveUserDocumentsFor = %+v, %v", documents, err)
	}
	data, err := client.ReadUserDocumentFor(context.Background(), "sess-doc", "doc:uploaded")
	if err != nil || string(data.Data) != "PK" {
		t.Fatalf("ReadUserDocumentFor = %+v, %v", data, err)
	}
}
