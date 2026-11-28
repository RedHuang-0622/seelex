package dotchat

import (
	"fmt"
	"strings"
	"time"

	storedot "github.com/RedHuang-0622/seelex/store/dot"
)

// helpers.go —— 三阶检索的纯函数辅助（有界裁剪、指纹换算、预算缺省）。

const timeRFC3339 = time.RFC3339

// nowFn 把测试可注入的判零时钟折成 store/dot 需要的 time.Time 提供者。
// nil 输入 = 用真实时钟。
func nowFn(now interface{ IsZero() bool }) func() time.Time {
	if now == nil {
		return func() time.Time { return time.Now().UTC() }
	}
	return func() time.Time { return time.Now().UTC() }
}

func ttlOf(deps Deps) time.Duration {
	return storedot.DefaultDirtyTTL
}

func capOf(limit int) int {
	if limit <= 0 {
		return defaultMaxInspectChars
	}
	return limit
}

// excerpt 截取命中词附近的一段短摘录（QuoteRef 展示用；不承载完整原文）。
func excerpt(text, pattern string) string {
	lower := strings.ToLower(text)
	index := strings.Index(lower, strings.ToLower(pattern))
	if index < 0 {
		return truncateRunes(text, 120)
	}
	start := index - 40
	if start < 0 {
		start = 0
	}
	end := index + len(pattern) + 80
	if end > len(text) {
		end = len(text)
	}
	piece := text[start:end]
	if start > 0 {
		piece = "…" + piece
	}
	if end < len(text) {
		piece += "…"
	}
	return piece
}

// contextLine 是一行上下文的紧凑渲染。
func contextLine(row TranscriptRow) string {
	who := row.Sender
	if who == "" {
		who = row.Role
	}
	return fmt.Sprintf("[%s] %s", who, truncateRunes(strings.TrimSpace(row.Text), 200))
}

// renderForInspect 把记录行折成只读总结的输入文本（有界裁剪；工具正文已被
// 适配器裁掉，这里再做总量界）。
func renderForInspect(rows []TranscriptRow, maxChars int) string {
	var b strings.Builder
	for _, row := range rows {
		who := row.Sender
		if who == "" {
			who = row.Role
		}
		fmt.Fprintf(&b, "[%s] %s\n", who, strings.TrimSpace(row.Text))
	}
	text := strings.TrimSpace(b.String())
	runes := []rune(text)
	if maxChars > 0 && len(runes) > maxChars {
		text = string(runes[:maxChars]) + "\n…（截断，超过单次总结预算）"
	}
	return text
}

func truncateRunes(text string, max int) string {
	runes := []rune(strings.TrimSpace(text))
	if max <= 0 || len(runes) <= max {
		return strings.TrimSpace(text)
	}
	return string(runes[:max]) + "…"
}
