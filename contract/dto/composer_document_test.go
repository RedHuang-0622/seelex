package dto

// composer_document_test.go —— 文档身份表与 MIME 反查的漂移门禁。
//
// 为什么需要它：文档落盘要求 name + mime 同时在场，身份却由 documentFormatsBy*
// 两张表判定。如果桥面 / 媒体层各自再写一份「身份 → MIME」表，csv 的规范 MIME
// （text/csv 还是 application/csv）迟早会在两处漂移。规范 MIME 只允许一个实现：
// DocumentMIMETypeOf。
//
// 2026-12-11 口径变化：身份不再决定「收不收」，只决定徽标与落盘扩展名/MIME。
// 因此不要求每个身份都能从 MIME 反查回来（text/plain 同时覆盖 txt / code，
// application/octet-stream 覆盖 other）；要求的只有两条：
//  1. 身份一族（能给出规范扩展名的那些）必须能反查回自己；
//  2. **任何**身份都必须给出一个非空 MIME（落盘硬要求），未知身份不许返回空串。

import "testing"

func TestDocumentMIMETypeOfMatchesFormatTables(t *testing.T) {
	// 1) 能给出规范扩展名的一族：规范 MIME 必须能反查回同一身份。
	for _, format := range []DocumentFormat{
		DocumentFormatXLSX,
		DocumentFormatDOCX,
		DocumentFormatPPTX,
		DocumentFormatPDF,
		DocumentFormatCSV,
		DocumentFormatTXT,
		DocumentFormatMD,
	} {
		canonical := DocumentMIMETypeOf(format)
		if canonical == "" {
			t.Fatalf("身份 %q 没有规范 MIME", format)
		}
		back, ok := documentFormatsByMIME[canonical]
		if !ok || back != format {
			t.Fatalf("身份 %q 的规范 MIME %q 反查 = %q/%v, want %q", format, canonical, back, ok, format)
		}
		if DocumentExtensionOf(format) != string(format) {
			t.Fatalf("身份 %q 的规范扩展名 = %q", format, DocumentExtensionOf(format))
		}
	}

	// 2) 正向表里的每个别名 MIME，其身份的规范 MIME 也必须存在于表里
	//（application/csv 与 text/csv 都可以收，但规范值只能是其中一个）。
	for mime, format := range documentFormatsByMIME {
		canonical := DocumentMIMETypeOf(format)
		if _, ok := documentFormatsByMIME[canonical]; !ok {
			t.Fatalf("MIME %q 的身份 %q 规范 MIME %q 不在表里", mime, format, canonical)
		}
	}

	// 3) code / other 没有规范扩展名（保留原扩展名），但必须有 MIME。
	if got := DocumentExtensionOf(DocumentFormatCode); got != "" {
		t.Fatalf("code 不得改写扩展名，实际 %q", got)
	}
	if got := DocumentExtensionOf(DocumentFormatOther); got != "" {
		t.Fatalf("other 不得改写扩展名，实际 %q", got)
	}
	if got := DocumentMIMETypeOf(DocumentFormatCode); got != "text/plain" {
		t.Fatalf("code 的兜底 MIME = %q, want text/plain", got)
	}

	// 4) 未知身份给 octet-stream，不返回空串（落盘必须有 MIME，缺了也不能拒收）。
	for _, unknown := range []DocumentFormat{"", "exe", "doc"} {
		if got := DocumentMIMETypeOf(unknown); got != "application/octet-stream" {
			t.Fatalf("未知身份 %q 的 MIME = %q, want application/octet-stream", unknown, got)
		}
	}
}

// TestDocumentFormatsByExtensionTableSanity 钉住扩展名表的自洽：小写、不带点、
// 且每一族的身份都在已知取值里（防止手误打出一个永远匹配不上的键）。
func TestDocumentFormatsByExtensionTableSanity(t *testing.T) {
	known := map[DocumentFormat]bool{
		DocumentFormatXLSX: true, DocumentFormatDOCX: true, DocumentFormatPPTX: true,
		DocumentFormatPDF: true, DocumentFormatCSV: true, DocumentFormatTXT: true,
		DocumentFormatMD: true, DocumentFormatCode: true, DocumentFormatOther: true,
	}
	for ext, format := range documentFormatsByExtension {
		if ext == "" || ext[0] == '.' {
			t.Fatalf("扩展名键 %q 必须小写且不带点", ext)
		}
		if !known[format] {
			t.Fatalf("扩展名 %q 映射到未知身份 %q", ext, format)
		}
	}
	// md 与代码文件必须在这张表里（否则它们会落到 Other，徽标与落盘名都不对）。
	for _, ext := range []string{"md", "markdown", "go", "ts", "tsx", "py", "rs", "json", "yaml"} {
		if _, ok := documentFormatsByExtension[ext]; !ok {
			t.Fatalf("扩展名 %q 必须是已知身份", ext)
		}
	}
}
