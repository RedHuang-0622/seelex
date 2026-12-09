package dto

// composer_document_test.go —— 文档格式表与 MIME 反查的漂移门禁。
//
// 为什么需要它：文档落盘要求 name + mime 同时在场，格式身份却由 documentFormatsBy*
// 两张表判定。如果桥面 / 媒体层各自再写一份"格式 → MIME"表，csv 的规范 MIME
// （text/csv 还是 application/csv）迟早会在两处漂移。规范 MIME 只允许一个实现：
// DocumentMIMETypeOf。

import "testing"

func TestDocumentMIMETypeOfMatchesFormatTables(t *testing.T) {
	// 1) 每个格式都必须有规范 MIME，且该 MIME 能反查回同一格式。
	seen := map[DocumentFormat]bool{}
	for _, format := range documentFormatsByExtension {
		if seen[format] {
			continue
		}
		seen[format] = true
		canonical := DocumentMIMETypeOf(format)
		if canonical == "" {
			t.Fatalf("格式 %q 没有规范 MIME", format)
		}
		back, ok := documentFormatsByMIME[canonical]
		if !ok || back != format {
			t.Fatalf("格式 %q 的规范 MIME %q 反查 = %q/%v, want %q", format, canonical, back, ok, format)
		}
	}

	// 2) 正向表里的每个别名 MIME，其格式的规范 MIME 也必须反查回同一格式
	//（application/csv 与 text/csv 都可以收，但规范值只能是其中一个）。
	for mime, format := range documentFormatsByMIME {
		canonical := DocumentMIMETypeOf(format)
		back, ok := documentFormatsByMIME[canonical]
		if !ok || back != format {
			t.Fatalf("MIME %q 的格式 %q 规范 MIME %q 反查 = %q/%v", mime, format, canonical, back, ok)
		}
	}

	// 3) 未知格式返回空串（调用方据此报"不支持"，不猜一个 MIME）。
	for _, unknown := range []DocumentFormat{"", "exe", "doc"} {
		if got := DocumentMIMETypeOf(unknown); got != "" {
			t.Fatalf("未知格式 %q 的 MIME = %q, want 空串", unknown, got)
		}
	}
}
