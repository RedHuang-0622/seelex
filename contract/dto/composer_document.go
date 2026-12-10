package dto

import (
	"fmt"
	"path/filepath"
	"strings"
)

// composer_document.go —— 输入框文档附件的跨层形状。
//
// 收哪些文件、各自多大，由**大小**决定，不由扩展名决定（2026-12-11 口径）：
//
//   - **不再有"格式不受支持"这条判据**。md、代码文件、以及任何不在老朋友名单里的
//     文件都照收——拖进一份 `子代理-生命周期与派发.md` 却被"支持 xlsx/docx/pptx/pdf/
//     csv/txt"挡掉，是把"我没列出来的名字"当成"不能读"，与真实能力不符（DeepSeek
//     官网的纯文本档明确包含 txt / md / csv / json / 代码文件）。
//   - **软线**（ComposerDocumentSoftLimitBytes = 32 MiB）只提示、不拒绝；
//   - **硬线**（ComposerDocumentMaxBytes = 100 MiB）是唯一的硬拦截，与官网单文件
//     上限的最宽一档对齐。
//
// 格式身份（DocumentFormat）因此降级为**展示与 MIME 归一用**的标签：它决定 chip 上的
// 徽标、落盘扩展名与规范 MIME，**不参与"收不收"**。任何调用方都不得再写一份"能收
// 哪些格式"的白名单（AGENTS.md §8）。
//
// 与 composer_image.go 的关系：上传链路复用同一套**分片机制**（upload_id / offset /
// finish，单帧 512 KiB），但形状与方法名是**独立**的一份。二进制为什么是 []byte 而不是
// base64：base64 是渲染层到桥面这一段 wire 编码；桥面解码后领域只认字节。
//
// 官网核对（api-docs.deepseek.com，2026-12-11 复核，见 docs/2026-12-03-document-io/
// contract-freeze.md §1.2）：
//   - 图片 JPEG/PNG/GIF/WebP：Files API 单图 64 MiB，内联 base64/URL 32 MiB；
//   - PDF/Word/PowerPoint：单文件 100 MiB，页数 1000，上传 120 秒；
//   - 纯文本（txt/md/csv/json/代码文件等）、表格（XLSX/XLS）、电子书（EPUB/MOBI）：
//     原文件 32 MiB，文本内容 8 MiB，不计费；
//   - 单个请求最多引用 20 个文档，文档文字合计 8 MiB；文件名最长 512 字节。

const (
	// ComposerDocumentKind 是文档附件的唯一种类字面量。上传参数、落盘结果与
	// 消息引用都用它区分"这是文档"。
	ComposerDocumentKind = "document"

	// ComposerDocumentSoftLimitBytes 是**软线**：单份文件超过它只提示（前端 toast
	// 与 ComposerDocument.SizeNotice），照常收下、照常落盘。
	//
	// 取 32 MiB 的原因：官网把纯文本 / 表格 / 电子书这一档的单文件上限定在 32 MiB，
	// 而 md、代码文件正落在这一档——超过这条线的文件大多会在模型侧被截断或拒收，
	// 值得提示；但"值得提示"不等于"本地该拦"。
	ComposerDocumentSoftLimitBytes = 32 << 20

	// ComposerDocumentMaxBytes 是**硬线**：唯一的硬拦截，与官网文档单文件上限
	// （PDF/Word/PowerPoint 100 MiB）同值。超过它是"文件太大"，不是"格式不对"。
	ComposerDocumentMaxBytes = 100 << 20

	// ComposerDocumentTextContentMaxBytes 是官网对"单请求文档文字合计"的上限
	// （8 MiB）。本地不据此拒绝任何文件（它约束的是请求装配，不是摄入），
	// 只作为软线文案里的依据常量。
	ComposerDocumentTextContentMaxBytes = 8 << 20

	// ComposerDocumentChunkBytes 是单帧 hub.invoke 载荷上限，与图片分片一致。
	ComposerDocumentChunkBytes = 512 << 10
)

// DocumentFormat 是文档的**展示/归一**身份（小写扩展名口径）。
//
// 它不再是"能否收下"的判据：DocumentFormatOf 对任何文件都返回一个身份，
// 认不出的落到 DocumentFormatOther。落盘侧（backend/tool/io/media 的
// user_document.go）只消费这里判出的身份，不另写白名单。
type DocumentFormat string

const (
	DocumentFormatXLSX DocumentFormat = "xlsx"
	DocumentFormatDOCX DocumentFormat = "docx"
	DocumentFormatPPTX DocumentFormat = "pptx"
	DocumentFormatPDF  DocumentFormat = "pdf"
	DocumentFormatCSV  DocumentFormat = "csv"
	DocumentFormatTXT  DocumentFormat = "txt"
	// DocumentFormatMD 是 Markdown（官网纯文本档的一员，必须可直接读取）。
	DocumentFormatMD DocumentFormat = "md"
	// DocumentFormatCode 是代码/配置/结构化文本（go/js/ts/py/rs/json/yaml/…）。
	DocumentFormatCode DocumentFormat = "code"
	// DocumentFormatOther 是"不属于上述任何一族"的文件。它**不是拒绝**，
	// 只是没有更贴切的标签：落盘保留原扩展名，MIME 用上报值或 octet-stream。
	DocumentFormatOther DocumentFormat = "other"
)

// DocumentFormatSpec 是格式判定的结果：身份 + 两条大小线。
//
// 两条线放在同一份结果里，避免调用方自己再查一张"格式 → 上限"表。
type DocumentFormatSpec struct {
	Format    DocumentFormat
	SoftBytes int
	MaxBytes  int
}

// SizeNotice 是软线的**唯一**文案实现：未超过软线时返回空串。
//
// 调用方（媒体域、桥面、前端）只消费这句话，不各自拼"文件偏大"的措辞——
// 措辞里带着官网依据，抄第二份迟早与官网脱节。
func (s DocumentFormatSpec) SizeNotice(size int) string {
	if size <= 0 || size <= s.SoftBytes {
		return ""
	}
	if s.textFamily() {
		return fmt.Sprintf(
			"文件 %s 超过软线 %s（官网：纯文本/表格/电子书单文件 %s、文本内容 %s），已照常收下；模型侧可能截断或拒收",
			humanBytes(size), humanBytes(s.SoftBytes), humanBytes(s.SoftBytes), humanBytes(ComposerDocumentTextContentMaxBytes),
		)
	}
	return fmt.Sprintf(
		"文件 %s 超过软线 %s（官网：此类文档单文件 %s、文本内容合计 %s），已照常收下；模型侧可能截断",
		humanBytes(size), humanBytes(s.SoftBytes), humanBytes(s.MaxBytes), humanBytes(ComposerDocumentTextContentMaxBytes),
	)
}

// TooLarge 判硬线：超过即拒（唯一的按大小拒绝）。
func (s DocumentFormatSpec) TooLarge(size int) bool { return size > s.MaxBytes }

// textFamily 判该身份属于官网的"纯文本 / 表格 / 电子书"那一档（软线文案用）。
func (s DocumentFormatSpec) textFamily() bool {
	switch s.Format {
	case DocumentFormatXLSX, DocumentFormatCSV, DocumentFormatTXT, DocumentFormatMD, DocumentFormatCode, DocumentFormatOther:
		return true
	}
	return false
}

// ComposerDocumentRequest 是一次「把用户附上的文档挂进会话」的请求。
type ComposerDocumentRequest struct {
	// SessionID 是收下这份文档的会话：文档属于会话，不读"当前视图会话"。
	SessionID string `json:"session_id"`
	// Name 是原始文件名，用于展示、扩展名归一与落盘名；不是路径，落盘前由
	// 存储侧净化。
	Name string `json:"name"`
	// MimeType 是浏览器/宿主上报的 MIME。判据只在扩展名缺席时参考它；
	// 为空时由 DocumentMIMETypeOf 按身份兜底，**不构成拒绝理由**。
	MimeType string `json:"mime_type"`
	// Kind 固定为 ComposerDocumentKind。
	Kind string `json:"kind"`
	// Data 是文档原文，json:"-"：整份文件不过 wire，按 ComposerDocumentChunkBytes
	// 分片上传。
	Data []byte `json:"-"`
}

// ComposerDocument 是一份**已落盘**的会话文档，也是前端手里的凭据：
//   - Ref 用于去重、随消息引用与读回字节（路径不回渲染层）；
//   - Name/Bytes/Kind 用于对话区文档卡的展示文字；
//   - SizeNotice 是软线提示（空 = 未超过软线），只用于提示，不改变"已收下"。
type ComposerDocument struct {
	Ref      string `json:"ref"`
	Name     string `json:"name"`
	MimeType string `json:"mime_type"`
	Bytes    int    `json:"bytes"`
	Kind     string `json:"kind"`
	// SizeNotice 是软线提示文案（见 DocumentFormatSpec.SizeNotice）。空串不落键：
	// 绝大多数文件低于软线，凭据里不该多出一个恒空字段。
	SizeNotice string `json:"size_notice,omitempty"`
}

// ComposerDocumentData 是一份已落盘会话文档的字节载荷（读通道）。
type ComposerDocumentData struct {
	Ref      string `json:"ref"`
	MimeType string `json:"mime_type"`
	Data     []byte `json:"data"`
}

// documentFormatsByExtension 是扩展名 → 展示身份的**唯一**映射。
//
// 未知扩展名**不报错**：落到 DocumentFormatOther。因此这张表可以随时补条目，
// 补不上也不影响"能不能收"。
var documentFormatsByExtension = map[string]DocumentFormat{
	"xlsx":     DocumentFormatXLSX,
	"docx":     DocumentFormatDOCX,
	"pptx":     DocumentFormatPPTX,
	"pdf":      DocumentFormatPDF,
	"csv":      DocumentFormatCSV,
	"txt":      DocumentFormatTXT,
	"md":       DocumentFormatMD,
	"markdown": DocumentFormatMD,
	"mdx":      DocumentFormatMD,

	// 代码 / 配置 / 结构化文本：官网纯文本档明确包含"代码文件"。
	"go":      DocumentFormatCode,
	"js":      DocumentFormatCode,
	"mjs":     DocumentFormatCode,
	"cjs":     DocumentFormatCode,
	"jsx":     DocumentFormatCode,
	"ts":      DocumentFormatCode,
	"tsx":     DocumentFormatCode,
	"py":      DocumentFormatCode,
	"rb":      DocumentFormatCode,
	"php":     DocumentFormatCode,
	"java":    DocumentFormatCode,
	"kt":      DocumentFormatCode,
	"kts":     DocumentFormatCode,
	"scala":   DocumentFormatCode,
	"groovy":  DocumentFormatCode,
	"c":       DocumentFormatCode,
	"h":       DocumentFormatCode,
	"cc":      DocumentFormatCode,
	"cpp":     DocumentFormatCode,
	"cxx":     DocumentFormatCode,
	"hpp":     DocumentFormatCode,
	"hh":      DocumentFormatCode,
	"cs":      DocumentFormatCode,
	"rs":      DocumentFormatCode,
	"swift":   DocumentFormatCode,
	"m":       DocumentFormatCode,
	"mm":      DocumentFormatCode,
	"dart":    DocumentFormatCode,
	"lua":     DocumentFormatCode,
	"pl":      DocumentFormatCode,
	"r":       DocumentFormatCode,
	"jl":      DocumentFormatCode,
	"ex":      DocumentFormatCode,
	"exs":     DocumentFormatCode,
	"erl":     DocumentFormatCode,
	"hs":      DocumentFormatCode,
	"clj":     DocumentFormatCode,
	"vue":     DocumentFormatCode,
	"svelte":  DocumentFormatCode,
	"sql":     DocumentFormatCode,
	"sh":      DocumentFormatCode,
	"bash":    DocumentFormatCode,
	"zsh":     DocumentFormatCode,
	"ps1":     DocumentFormatCode,
	"bat":     DocumentFormatCode,
	"cmd":     DocumentFormatCode,
	"json":    DocumentFormatCode,
	"jsonc":   DocumentFormatCode,
	"jsonl":   DocumentFormatCode,
	"ndjson":  DocumentFormatCode,
	"yaml":    DocumentFormatCode,
	"yml":     DocumentFormatCode,
	"toml":    DocumentFormatCode,
	"ini":     DocumentFormatCode,
	"cfg":     DocumentFormatCode,
	"conf":    DocumentFormatCode,
	"env":     DocumentFormatCode,
	"xml":     DocumentFormatCode,
	"html":    DocumentFormatCode,
	"htm":     DocumentFormatCode,
	"css":     DocumentFormatCode,
	"scss":    DocumentFormatCode,
	"less":    DocumentFormatCode,
	"graphql": DocumentFormatCode,
	"proto":   DocumentFormatCode,
	"tex":     DocumentFormatCode,
	"diff":    DocumentFormatCode,
	"patch":   DocumentFormatCode,
}

// documentFormatsByMIME 是 MIME → 展示身份的映射（**只在扩展名缺席时**参考）。
//
// text/plain 归 TXT 而不是 MD/CODE：同一个 MIME 覆盖三种纯文本，扩展名才是更细的
// 线索；没有扩展名时给一个保守的纯文本身份就够了（身份只影响徽标与落盘扩展名）。
var documentFormatsByMIME = map[string]DocumentFormat{
	"application/vnd.openxmlformats-officedocument.spreadsheetml.sheet":         DocumentFormatXLSX,
	"application/vnd.openxmlformats-officedocument.wordprocessingml.document":   DocumentFormatDOCX,
	"application/vnd.openxmlformats-officedocument.presentationml.presentation": DocumentFormatPPTX,
	"application/pdf":          DocumentFormatPDF,
	"text/csv":                 DocumentFormatCSV,
	"application/csv":          DocumentFormatCSV,
	"text/plain":               DocumentFormatTXT,
	"text/markdown":            DocumentFormatMD,
	"text/x-markdown":          DocumentFormatMD,
	"application/json":         DocumentFormatCode,
	"text/json":                DocumentFormatCode,
	"application/x-ndjson":     DocumentFormatCode,
	"application/javascript":   DocumentFormatCode,
	"text/javascript":          DocumentFormatCode,
	"application/x-javascript": DocumentFormatCode,
	"application/typescript":   DocumentFormatCode,
	"application/x-yaml":       DocumentFormatCode,
	"text/yaml":                DocumentFormatCode,
	"application/yaml":         DocumentFormatCode,
	"application/toml":         DocumentFormatCode,
	"application/xml":          DocumentFormatCode,
	"text/xml":                 DocumentFormatCode,
	"text/html":                DocumentFormatCode,
	"text/css":                 DocumentFormatCode,
	"application/sql":          DocumentFormatCode,
	"application/x-sh":         DocumentFormatCode,
}

// DocumentMIMETypeOf 返回一种文档身份的**规范 MIME**（落盘用）。
//
// 它是"身份 → MIME"的唯一实现：文档落盘要求 name + mime 同时在场，而身份由
// DocumentFormatOf 判定；桥面 / 媒体层都不许再各写一份反查表。CSV 有
// text/csv 与 application/csv 两个可接受别名，规范值固定取 text/csv。
//
// DocumentFormatOther 给 application/octet-stream（未知即不猜）：调用方若手里有
// 上报 MIME 或文件头嗅探值，应优先用它，这里只是"必须有个 MIME 才能落盘"的兜底。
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
	case DocumentFormatMD:
		return "text/markdown"
	case DocumentFormatCode:
		return "text/plain"
	default:
		return "application/octet-stream"
	}
}

// DocumentExtensionOf 返回该身份**归一后的落盘扩展名**；空串 = 保留原扩展名。
//
// "保留原扩展名"只发生在 Other / Code 一族：把 `main.go` 落成 `main.code` 会让
// 系统默认查看器认不出程序，也会让用户看不出自己传的是什么。
func DocumentExtensionOf(format DocumentFormat) string {
	switch format {
	case DocumentFormatXLSX, DocumentFormatDOCX, DocumentFormatPPTX, DocumentFormatPDF,
		DocumentFormatCSV, DocumentFormatTXT, DocumentFormatMD:
		return string(format)
	default:
		return ""
	}
}

// DocumentFormatOf 判一份文件的展示身份与两条大小线。
//
// 判据顺序：扩展名优先；扩展名缺席（或认不出）时看 MIME；两者都不认识则
// **落到 DocumentFormatOther**——不返回错误、不拒绝（这是本轮口径的核心：
// 扩展名不是拒绝理由，改名伪装也不拦，真正的类型由模型侧按文件内容判）。
//
// 扩展名与 MIME 指向不同身份时**以扩展名为准**（用户手选的文件名是他的意图），
// 不再像旧实现那样显式拒绝：把 pdf 改名成 .xlsx 的人得到的是"按表格收下"，
// 而不是一句"扩展名与 MIME 不一致"——后者对 md / 代码文件是纯误伤。
func DocumentFormatOf(name, mimeType string) DocumentFormatSpec {
	ext := strings.TrimPrefix(strings.ToLower(filepath.Ext(strings.TrimSpace(name))), ".")
	if format, ok := documentFormatsByExtension[ext]; ok {
		return documentFormatSpec(format)
	}
	if format, ok := documentFormatsByMIME[normalizeDocumentMIME(mimeType)]; ok {
		return documentFormatSpec(format)
	}
	return documentFormatSpec(DocumentFormatOther)
}

// normalizeDocumentMIME 去掉 MIME 参数（charset 等）与大小写差异。
func normalizeDocumentMIME(mimeType string) string {
	value := strings.TrimSpace(mimeType)
	if semicolon := strings.IndexByte(value, ';'); semicolon >= 0 {
		value = value[:semicolon]
	}
	return strings.ToLower(strings.TrimSpace(value))
}

// documentFormatSpec 是"身份 → 两条大小线"的唯一换算点。
//
// 两条线对所有身份同值：软线 32 MiB（提示）、硬线 100 MiB（拒绝）。身份只改变
// 提示措辞（见 SizeNotice），不改变任何一条阈值——这正是"限制以大小为主，
// 不以格式为主"的机器表达。
func documentFormatSpec(format DocumentFormat) DocumentFormatSpec {
	return DocumentFormatSpec{
		Format:    format,
		SoftBytes: ComposerDocumentSoftLimitBytes,
		MaxBytes:  ComposerDocumentMaxBytes,
	}
}

// humanBytes 把字节数写成人话（只服务软线文案，MiB 精度足够）。
func humanBytes(size int) string {
	if size <= 0 {
		return "0 B"
	}
	if size < 1<<20 {
		return fmt.Sprintf("%d KiB", (size+(1<<10)-1)/(1<<10))
	}
	return fmt.Sprintf("%d MiB", (size+(1<<20)-1)/(1<<20))
}
