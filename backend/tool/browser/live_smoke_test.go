package browser

import (
	"context"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/RedHuang-0622/seelex/contract/dto"
)

func TestLiveChromeAnthropicEngineering(t *testing.T) {
	if os.Getenv("SEELEX_BROWSER_LIVE_SMOKE") != "1" {
		t.Skip("set SEELEX_BROWSER_LIVE_SMOKE=1 to run live Chrome CDP smoke test")
	}
	if _, err := DetectBrowserExecutable(); err != nil {
		t.Skipf("no Chrome/Edge executable found: %v", err)
	}

	var mu sync.Mutex
	var frames []dto.BrowserProjectionFrame
	mgr := NewManager(t.TempDir(), func(f dto.BrowserProjectionFrame) {
		mu.Lock()
		frames = append(frames, f)
		mu.Unlock()
	})
	defer func() { _ = mgr.Close() }()

	tools := NewTools(Deps{
		Manager:   mgr,
		SessionID: "live-smoke",
	})

	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()

	openOut, err := tools.handleOpen(ctx, `{"url":"https://www.anthropic.com/engineering"}`)
	if err != nil {
		t.Fatalf("browser_open failed: %v", err)
	}
	t.Logf("browser_open => %s", openOut)

	snapOut, err := tools.handleSnapshot(ctx, `{"interactive_only":true}`)
	if err != nil {
		t.Fatalf("browser_snapshot failed: %v", err)
	}
	t.Logf("browser_snapshot (first 500 chars) => %.500s", snapOut)

	readOut, err := tools.handleReadPage(ctx, `{"max_chars":1500}`)
	if err != nil {
		t.Fatalf("browser_read_page failed: %v", err)
	}
	if !strings.Contains(strings.ToLower(readOut), "anthropic") && !strings.Contains(strings.ToLower(readOut), "claude") && !strings.Contains(strings.ToLower(readOut), "engineering") {
		t.Fatalf("unexpected page content: %.400s", readOut)
	}
	t.Logf("browser_read_page (first 600 chars) => %.600s", readOut)

	mu.Lock()
	frameCount := len(frames)
	var hasImage bool
	for _, f := range frames {
		if strings.HasPrefix(f.FrameDataURL, "data:image/jpeg;base64,") {
			hasImage = true
			break
		}
	}
	mu.Unlock()
	if frameCount == 0 || !hasImage {
		t.Fatalf("expected projection frames with JPEG data URL, got count=%d hasImage=%v", frameCount, hasImage)
	}
	t.Logf("emitted %d projection frames with valid screenshot data", frameCount)
}
