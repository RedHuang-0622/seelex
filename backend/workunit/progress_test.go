package workunit

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func TestClipPreviewNormalizesAndTruncatesByRune(t *testing.T) {
	if got := ClipPreview("  a\n\tb\r\nc  "); got != "a b c" {
		t.Fatalf("ClipPreview whitespace = %q, want %q", got, "a b c")
	}
	long := strings.Repeat("中", StagePreviewLimit+10)
	got := ClipPreview(long)
	if !utf8.ValidString(got) {
		t.Fatalf("ClipPreview produced invalid UTF-8: %q", got)
	}
	if runes := len([]rune(got)); runes != StagePreviewLimit+1 {
		t.Fatalf("ClipPreview rune len = %d, want %d", runes, StagePreviewLimit+1)
	}
	if !strings.HasSuffix(got, "…") {
		t.Fatalf("ClipPreview truncated output must end with ellipsis: %q", got)
	}
}
