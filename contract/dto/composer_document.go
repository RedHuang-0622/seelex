package dto

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"
)

// composer_document.go —— 输入框文档附件（xlsx/docx/pptx/pdf/csv/txt）的跨层形状。
//
// 与 composer_image.go 的关系：上传链路复用同一套**分片机制**（upload_id /
// offset / finish，单帧 512 KiB），但形状与方法名是**独立**的一份。为什么不把
// Width/Height 一类的图片字段塞进同一个结构：附件种类不同、上限不同、落盘后的
// 消费方也不同（图片挂随图队列，文档进解析任务），合成一个"万能附件"会让
// "什么算一条文档"出现第二份判据（AGENTS.md §8）。
//
// 二进制为什么是 []byte 而不是 base64：base64 是渲染层到桥面这一段 wire 编码；
// 桥面解码后领域只认字节。上传请求的 Data 因此是 json:"-"，字节按分片走
// hub 帧，不整份落 JSON。
//
// 冻结清单与错误语义见 docs/2026-12-03-document-io/contract-freeze.md。

const (
	// ComposerDocumentKind 是文档附件的唯一种类字面量。上传参数、落盘结果与
	// 消息引用都用它区分"这是文档"；新增种类必须同步升协议版本。
	ComposerDocumentKind = "document"

	// ComposerDocumentMaxBytes 是单份**文档**（docx/pptx/pdf）的摄入上限。
	// 与 ComposerImageMaxBytes 各自独立：图片 5 MiB，文档按 DeepSeek 聊天的
	// 分层口径（文档 100 MiB / 表格与纯文本 32 MiB）。
	ComposerDocumentMaxBytes = 100 << 20
	// ComposerDocumentSpreadsheetMaxBytes 是表格/纯文本（xlsx/csv/txt）的
	// 摄入上限。xlsx 与 csv 同属表格面，txt 与它们共用同一档。
	ComposerDocumentSpreadsheetMaxBytes = 32 << 20
	// ComposerDocumentChunkBytes 是单帧 hub.invoke 载荷上限，与图片分片一致。
	ComposerDocumentChunkBytes = 512 << 10
)

// ErrDocumentFormatUnsupported 是"不认的文档格式"的哨兵错误。调用方据此
// 把上传判死并把人话原因回给渲染层；不要把它降级成"先收下再猜"。
var ErrDocumentFormatUnsupported = errors.New("dto: unsupported document format")

// DocumentFormat 是输入框接受的文档格式（小写扩展名口径）。
// 落盘侧（backend/tool/io/media 的 user_document.go）只消费这里判出的格式，
// 不另写"能收哪些格式"的白名单；office 的打开/转换归 plugins/office，
// 模型侧文档工具族已于 2026-12-03 删除（Seelex 不做 office 预览/CRUD）。
type DocumentFormat string

const (
	DocumentFormatXLSX DocumentFormat = "xlsx"
	DocumentFormatDOCX DocumentFormat = "docx"
	DocumentFormatPPTX DocumentFormat = "pptx"
	DocumentFormatPDF  DocumentFormat = "pdf"
	DocumentFormatCSV  DocumentFormat = "csv"
	DocumentFormatTXT  DocumentFormat = "txt"
)

// DocumentFormatSpec 是格式判据的结果：格式 + 该格式的单份摄入上限。
// 上限放在同一份结果里，避免调用方自己再查一张"格式 → 上限"表。
type DocumentFormatSpec struct {
	Format   DocumentFormat
	MaxBytes int
}

// ComposerDocumentRequest 是一次「把用户附上的文档挂进会话」的请求。
type ComposerDocumentRequest struct {
	// SessionID 是收下这份文档的会话：文档属于会话，不读"当前视图会话"。
	SessionID string `json:"session_id"`
	// Name 是原始文件名，用于展示、格式判据与落盘名；不是路径，落盘前由
	// 存储侧净化。
	Name string `json:"name"`
	// MimeType 是浏览器/宿主上报的 MIME；只有与扩展名一致或扩展名缺席时
	// 才作为判据（见 DocumentFormatOf）。
	MimeType string `json:"mime_type"`
	// Kind 固定为 ComposerDocumentKind。
	Kind string `json:"kind"`
	// Data 是文档原文，json:"-"：整份文件不过 wire，按 ComposerDocumentChunkBytes
	// 分片上传。
	Data []byte `json:"-"`
}

// ComposerDocument 是一份**已落盘**的会话文档，也是前端手里的凭据：
//   - Ref 用于去重、随消息引用与读回字节（路径不回渲染层）；
//   - Name/Bytes/Kind 用于对话区文档卡的展示文字。
type ComposerDocument struct {
	Ref      string `json:"ref"`
	Name     string `json:"name"`
	MimeType string `json:"mime_type"`
	Bytes    int    `json:"bytes"`
	Kind     string `json:"kind"`
}

// ComposerDocumentData 是一份已落盘会话文档的字节载荷。
//
// 它是**读**通道（渲染层/后续预览按 (session, ref) 取回字节，Data 经 JSON
// 编码为 base64），不是新的存储通道：落盘、配额与归属仍只有文档媒体分区
// 那一份实现。
type ComposerDocumentData struct {
	Ref      string `json:"ref"`
	MimeType string `json:"mime_type"`
	Data     []byte `json:"data"`
}

// documentFormatsByExtension 是扩展名 → 格式的唯一映射。
var documentFormatsByExtension = map[string]DocumentFormat{
	"xlsx": DocumentFormatXLSX,
	"docx": DocumentFormatDOCX,
	"pptx": DocumentFormatPPTX,
	"pdf":  DocumentFormatPDF,
	"csv":  DocumentFormatCSV,
	"txt":  DocumentFormatTXT,
}

// documentFormatsByMIME 是 MIME → 格式的唯一映射。只收明确的文档 MIME；
// application/octet-stream 之类通用值不构成格式身份，交给扩展名判。
var documentFormatsByMIME = map[string]DocumentFormat{
	"application/vnd.openxmlformats-officedocument.spreadsheetml.sheet":         DocumentFormatXLSX,
	"application/vnd.openxmlformats-officedocument.wordprocessingml.document":   DocumentFormatDOCX,
	"application/vnd.openxmlformats-officedocument.presentationml.presentation": DocumentFormatPPTX,
	"application/pdf": DocumentFormatPDF,
	"text/csv":        DocumentFormatCSV,
	"application/csv": DocumentFormatCSV,
	"text/plain":      DocumentFormatTXT,
}

// DocumentMIMETypeOf 返回一种文档格式的**规范 MIME**（未知格式返回空串）。
//
// 它是"格式 → MIME"的唯一实现：文档落盘要求 name + mime 同时在场，而格式身份
// 由 DocumentFormatOf 判定；桥面 / 媒体层都不许再各写一份反查表。CSV 有
// text/csv 与 application/csv 两个可接受别名，规范值固定取 text/csv。
func DocumentMIMETypeOf(format DocumentFormat) string {
	switch format {
	case DocumentFormatXLSX:
		return "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet"
	case DocumentFormatDOCX:
		return "application/vnd.openxmlformats-officedocument.wordprocessingml.document"
	case DocumentFormatPPTX:
		return "application/vnd.openxmlformats-officedocument.presentationml.presentation"
	case DocumentFormatPDF:
		return "application/pdf"
	case DocumentFormatCSV:
		return "text/csv"
	case DocumentFormatTXT:
		return "text/plain"
	default:
		return ""
	}
}

// DocumentFormatOf 按文件名与 MIME 判格式，并返回该格式的摄入上限。
//
// 判据顺序：扩展名优先；扩展名缺席时用 MIME；两者都有但指向不同格式时
// **显式拒绝**（把 pdf 改名成 .xlsx 不该被当成表格收下）。都不认得时返回
// ErrDocumentFormatUnsupported，绝不猜。
func DocumentFormatOf(name, mimeType string) (DocumentFormatSpec, error) {
	ext := strings.TrimPrefix(strings.ToLower(filepath.Ext(strings.TrimSpace(name))), ".")
	mime := normalizeDocumentMIME(mimeType)

	extFormat, extOK := documentFormatsByExtension[ext]
	mimeFormat, mimeOK := documentFormatsByMIME[mime]
	switch {
	case extOK && mimeOK && extFormat != mimeFormat:
		return DocumentFormatSpec{}, fmt.Errorf(
			"%w: 文件 %q 的扩展名(%s)与 MIME(%s)不一致",
			ErrDocumentFormatUnsupported, strings.TrimSpace(name), extFormat, mimeFormat,
		)
	case extOK:
		return documentFormatSpec(extFormat), nil
	case mimeOK:
		return documentFormatSpec(mimeFormat), nil
	default:
		return DocumentFormatSpec{}, fmt.Errorf(
			"%w: %q (%s)；支持 xlsx/docx/pptx/pdf/csv/txt",
			ErrDocumentFormatUnsupported, strings.TrimSpace(name), mime,
		)
	}
}

// normalizeDocumentMIME 去掉 MIME 参数（charset 等）与大小写差异。
func normalizeDocumentMIME(mimeType string) string {
	value := strings.TrimSpace(mimeType)
	if semicolon := strings.IndexByte(value, ';'); semicolon >= 0 {
		value = value[:semicolon]
	}
	return strings.ToLower(strings.TrimSpace(value))
}

// documentFormatSpec 是"格式 → 上限"的唯一换算点。
func documentFormatSpec(format DocumentFormat) DocumentFormatSpec {
	maxBytes := ComposerDocumentMaxBytes
	switch format {
	case DocumentFormatXLSX, DocumentFormatCSV, DocumentFormatTXT:
		maxBytes = ComposerDocumentSpreadsheetMaxBytes
	}
	return DocumentFormatSpec{Format: format, MaxBytes: maxBytes}
}
