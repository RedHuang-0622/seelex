package test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestEventProjectionHasOneParser pins all split frontends to boardview.
func TestEventProjectionHasOneParser(t *testing.T) {
	t.Parallel()
	files := []string{
		"gui/view_stream.go",
		"tui/driver_events.go",
		"headless/driver_deps.go",
	}
	for _, relative := range files {
		raw, err := os.ReadFile(filepath.FromSlash(relative))
		if err != nil {
			t.Fatalf("读 %s: %v", relative, err)
		}
		text := string(raw)
		if !strings.Contains(text, "boardview.EventOfPush(push)") {
			t.Fatalf("%s 没有使用 driver/boardview.EventOfPush；前端不得自行解释 Push", relative)
		}
		if strings.Contains(text, "push.HostEvent()") {
			t.Fatalf("%s 直接解释 HostEvent，绕过唯一投影点", relative)
		}
	}
}
