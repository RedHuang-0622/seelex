package gui

// composer_drop_test.go —— Wails 原生拖放路径桥面的红/绿用例。
//
// 判据只有桥面这一段：路径必须是绝对路径、普通文件（目录 / 符号链接 / 设备都不收）、
// 扩展名在白名单里；读到的字节交给与 HTML5 完全相同的媒体面（AttachUserImage /
// AttachUserDocument），不新开第二条落盘链。

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/RedHuang-0622/seelex/contract/dto"
)

func newComposerDropBridge(t *testing.T) (*Bridge, *fakeComposerMedia) {
	t.Helper()
	fake := newFakeApplication()
	deps := fake.deps()
	composer := &fakeComposerMedia{}
	deps.Composer = composer
	bridge, err := NewBridge(deps, Options{})
	if err != nil {
		t.Fatal(err)
	}
	return bridge, composer
}

// TestAttachComposerPathRejectsDirectory 钉住"拖进来一个文件夹"必须显式失败，
// 且不落到媒体面（不能把目录当成零字节文件收下）。
func TestAttachComposerPathRejectsDirectory(t *testing.T) {
	bridge, composer := newComposerDropBridge(t)
	if _, err := bridge.AttachComposerPath("sess-a", t.TempDir()); err == nil {
		t.Fatal("目录必须被拒绝")
	} else if !strings.Contains(err.Error(), "文件夹") {
		t.Fatalf("目录错误缺少人话: %v", err)
	}
	if len(composer.attached) != 0 || len(composer.attachedDocuments) != 0 {
		t.Fatal("目录不该落到媒体面")
	}
}

// TestAttachComposerPathRejectsRelativeAndMissing 钉住"越界 / 不存在"两条路径：
// 相对路径（含 .. 逃逸）与不存在的文件都必须在打开之前失败。
func TestAttachComposerPathRejectsRelativeAndMissing(t *testing.T) {
	bridge, composer := newComposerDropBridge(t)
	if _, err := bridge.AttachComposerPath("sess-a", filepath.Join("..", "escape.png")); err == nil {
		t.Fatal("相对路径必须被拒绝")
	} else if !strings.Contains(err.Error(), "绝对路径") {
		t.Fatalf("相对路径错误缺少人话: %v", err)
	}
	missing := filepath.Join(t.TempDir(), "missing.png")
	if _, err := bridge.AttachComposerPath("sess-a", missing); err == nil {
		t.Fatal("不存在的路径必须被拒绝")
	}
	if len(composer.attached) != 0 || len(composer.attachedDocuments) != 0 {
		t.Fatal("非法路径不该落到媒体面")
	}
}

// TestAttachComposerPathAcceptsAnyExtension 是本轮缺陷的桥面回归判据：
// 不再有扩展名白名单——陌生扩展名（含 .exe）、md、代码文件都照收；
// 拒绝面只剩"目录 / 符号链接 / 空文件 / 超过硬线"。旧实现会回
// 「不支持的文件格式：dto: unsupported document format」。
func TestAttachComposerPathAcceptsAnyExtension(t *testing.T) {
	bridge, composer := newComposerDropBridge(t)
	cases := []struct{ name, payload string }{
		{"子代理-生命周期与派发.md", "# 标题\n"},
		{"main.go", "package main\n"},
		{"payload.exe", "MZ\x90\x00payload"},
		{"无扩展名", "plain text\n"},
	}
	for _, tc := range cases {
		path := filepath.Join(t.TempDir(), tc.name)
		if err := os.WriteFile(path, []byte(tc.payload), 0o644); err != nil {
			t.Fatal(err)
		}
		attachment, err := bridge.AttachComposerPath("sess-a", path)
		if err != nil {
			t.Fatalf("%s 必须被收下: %v", tc.name, err)
		}
		if attachment.Kind != "document" || attachment.Ref == "" {
			t.Fatalf("%s 附件结果 = %+v", tc.name, attachment)
		}
	}
	if len(composer.attachedDocuments) != len(cases) {
		t.Fatalf("文档面收到 %d 次, want %d", len(composer.attachedDocuments), len(cases))
	}
	// md 的 MIME 按契约身份归一（不是嗅探值）。
	if got := composer.attachedDocuments[0].MimeType; got != "text/markdown" {
		t.Fatalf("md 的 MIME = %q, want text/markdown", got)
	}
}

// TestAttachComposerPathAttachesImageBytes 钉住图片路径：桥面当场读字节，
// 按文件头认 image/png，再交给 AttachUserImage（与 HTML5 同一条落盘链）。
func TestAttachComposerPathAttachesImageBytes(t *testing.T) {
	bridge, composer := newComposerDropBridge(t)
	payload := append([]byte{0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a}, []byte("png-body")...)
	path := filepath.Join(t.TempDir(), "shot.png")
	if err := os.WriteFile(path, payload, 0o644); err != nil {
		t.Fatal(err)
	}
	attachment, err := bridge.AttachComposerPath("sess-a", path)
	if err != nil {
		t.Fatalf("AttachComposerPath: %v", err)
	}
	if attachment.Kind != "image" || attachment.Ref == "" {
		t.Fatalf("附件结果 = %+v", attachment)
	}
	if len(composer.attached) != 1 {
		t.Fatalf("媒体面收到 %d 次图片附件, want 1", len(composer.attached))
	}
	request := composer.attached[0]
	if request.SessionID != "sess-a" || request.Name != "shot.png" || request.MimeType != "image/png" {
		t.Fatalf("参数没原样透传: %+v", request)
	}
	if string(request.Data) != string(payload) {
		t.Fatalf("字节没原样透传: %d bytes", len(request.Data))
	}
}

// TestAttachComposerPathAttachesDocumentBytes 钉住文档路径：pdf 走文档面，
// MIME 由桥面归一后交给 AttachUserDocument（字节不内联进消息，只留 ref）。
func TestAttachComposerPathAttachesDocumentBytes(t *testing.T) {
	bridge, composer := newComposerDropBridge(t)
	payload := []byte("%PDF-1.4\n% seelex path drop\n")
	path := filepath.Join(t.TempDir(), "report.pdf")
	if err := os.WriteFile(path, payload, 0o644); err != nil {
		t.Fatal(err)
	}
	attachment, err := bridge.AttachComposerPath("sess-a", path)
	if err != nil {
		t.Fatalf("AttachComposerPath: %v", err)
	}
	if attachment.Kind != "document" || attachment.MimeType != "application/pdf" || attachment.Ref == "" {
		t.Fatalf("附件结果 = %+v", attachment)
	}
	if len(composer.attachedDocuments) != 1 || len(composer.attached) != 0 {
		t.Fatalf("文档不该走图片面: images=%d documents=%d", len(composer.attached), len(composer.attachedDocuments))
	}
	request := composer.attachedDocuments[0]
	if request.SessionID != "sess-a" || request.Name != "report.pdf" || request.MimeType != "application/pdf" {
		t.Fatalf("参数没原样透传: %+v", request)
	}
	if request.Kind != "document" || string(request.Data) != string(payload) {
		t.Fatalf("种类/字节没原样透传: %+v", request)
	}
}

// TestAttachComposerPathAttachesCSVAndTXT 钉住"原生路径与文件选择器同一份格式判据"：
// csv / txt 在 dto.DocumentFormatOf 里是合法文档，原生拖入不得另立一张扩展名表拒绝。
// 探针 MIME（csv 会被嗅探成 text/plain）不是权威身份，不能参与格式判据。
func TestAttachComposerPathAttachesCSVAndTXT(t *testing.T) {
	bridge, composer := newComposerDropBridge(t)
	cases := []struct {
		name    string
		payload string
		mime    string
	}{
		{"table.csv", "a,b\n1,2\n", "text/csv"},
		{"notes.txt", "hello\n", "text/plain"},
	}
	for _, tc := range cases {
		path := filepath.Join(t.TempDir(), tc.name)
		if err := os.WriteFile(path, []byte(tc.payload), 0o644); err != nil {
			t.Fatal(err)
		}
		attachment, err := bridge.AttachComposerPath("sess-a", path)
		if err != nil {
			t.Fatalf("%s: AttachComposerPath: %v", tc.name, err)
		}
		if attachment.Kind != "document" || attachment.MimeType != tc.mime || attachment.Name != tc.name {
			t.Fatalf("%s: 附件结果 = %+v", tc.name, attachment)
		}
	}
	if len(composer.attachedDocuments) != len(cases) {
		t.Fatalf("文档面收到 %d 次, want %d", len(composer.attachedDocuments), len(cases))
	}
	for index, tc := range cases {
		request := composer.attachedDocuments[index]
		if request.MimeType != tc.mime || request.Kind != "document" || string(request.Data) != tc.payload {
			t.Fatalf("%s: 文档请求 = %+v", tc.name, request)
		}
	}
}

// TestInspectComposerPathReturnsDedupeFacts 钉住去重所需的三个事实：
// 名字、字节数、修改时间（毫秒），以及分类结果（图片 / 文档）。
func TestInspectComposerPathReturnsDedupeFacts(t *testing.T) {
	bridge, _ := newComposerDropBridge(t)
	payload := append([]byte{0xff, 0xd8, 0xff, 0xe0}, []byte("jpeg-body")...)
	path := filepath.Join(t.TempDir(), "photo.jpg")
	if err := os.WriteFile(path, payload, 0o644); err != nil {
		t.Fatal(err)
	}
	info, err := bridge.InspectComposerPath(path)
	if err != nil {
		t.Fatalf("InspectComposerPath: %v", err)
	}
	if info.Name != "photo.jpg" || info.Bytes != int64(len(payload)) || info.ModifiedMs <= 0 {
		t.Fatalf("去重事实 = %+v", info)
	}
	if info.Kind != "image" || info.MimeType != "image/jpeg" {
		t.Fatalf("分类 = %+v", info)
	}
}

// TestInspectComposerPathCapsDocumentsAtHardLine 钉住"以大小为主"的口径：
// 硬线（与官网文档 100 MiB 档同值，composerDocumentHardLimit → dto.ComposerDocumentMaxBytes）
// 是两条入口共用的唯一拒绝线；软线（32 MiB）只提示、不拦。
func TestInspectComposerPathCapsDocumentsAtHardLine(t *testing.T) {
	dir := t.TempDir()
	makeSized := func(name string, size int64) string {
		t.Helper()
		path := filepath.Join(dir, name)
		file, err := os.Create(path)
		if err != nil {
			t.Fatal(err)
		}
		if err := file.Truncate(size); err != nil {
			_ = file.Close()
			t.Fatal(err)
		}
		if err := file.Close(); err != nil {
			t.Fatal(err)
		}
		return path
	}

	// 正好硬线：收。
	if _, err := inspectComposerPath(makeSized("edge.docx", int64(composerDocumentHardLimit))); err != nil {
		t.Fatalf("恰好等于硬线的文档应被收下: %v", err)
	}
	// 硬线 + 1：拒，且点名上限。
	_, err := inspectComposerPath(makeSized("big.docx", int64(composerDocumentHardLimit)+1))
	if err == nil || !strings.Contains(err.Error(), "上限") {
		t.Fatalf("超过硬线的文档必须被拒: %v", err)
	}

	// 超过软线但远低于硬线：照收，并带上软线提示。
	softEdge := filepath.Join(dir, "soft.md")
	if err := os.WriteFile(softEdge, make([]byte, dto.ComposerDocumentSoftLimitBytes+1), 0o644); err != nil {
		t.Fatal(err)
	}
	info, err := inspectComposerPath(softEdge)
	if err != nil {
		t.Fatalf("超过软线不该拒绝: %v", err)
	}
	if !strings.Contains(info.sizeNotice, "软线") {
		t.Fatalf("超过软线必须带提示，实际 %q", info.sizeNotice)
	}
	// 未超过软线时没有提示。
	if _, err := inspectComposerPath(makeSized("small.md", 1024)); err != nil {
		t.Fatalf("小文件应被收下: %v", err)
	}
}
