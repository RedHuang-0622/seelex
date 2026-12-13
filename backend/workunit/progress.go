package workunit

// progress.go — 阶段预览有界裁剪的唯一实现（供 `internal/telemetry` 复用）。

import "strings"

// StagePreviewLimit 是一条打点的预览字符上限（按 rune 计）。
const StagePreviewLimit = 240

// ClipPreview 把一段正文压成有界的一行（按 rune 裁，避免切断多字节字符）。
func ClipPreview(text string) string {
	flat := strings.Join(strings.Fields(text), " ")
	if runes := []rune(flat); len(runes) > StagePreviewLimit {
		return string(runes[:StagePreviewLimit]) + "…"
	}
	return flat
}
