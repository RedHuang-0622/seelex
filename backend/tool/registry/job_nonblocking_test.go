package registry

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestBgManageWaitMSIsChildOnlyAndBTReturnsImmediately(t *testing.T) {
	props, ok := jobOutputSchema()["properties"].(map[string]interface{})
	if !ok {
		t.Fatalf("jobOutputSchema missing properties")
	}
	if _, exists := props["wait_ms"]; !exists {
		t.Fatal("job_output schema must expose wait_ms for child sessions")
	}
	if !strings.Contains(jobOutputDescription(), "child sessions") {
		t.Fatalf("wait_ms 必须只对下级会话声明: %q", jobOutputDescription())
	}

	router := asyncTestRouter(t, true)
	ctx := asyncTestCtx(t.TempDir(), "sess-nonblock")
	ack := dispatchForTest(t, router, ctx, "sleep 30")
	t.Cleanup(func() {
		_, _ = manageForTest(t, router, ctx, "kill", ack.Handle)
		if run, ok := router.async.snapshot(ack.Handle); ok {
			select {
			case <-run.done:
			case <-time.After(15 * time.Second):
			}
		}
	})

	start := time.Now()
	raw, err := router.scopedJobManage(ctx, `{"op":"fetch","handle":"`+ack.Handle+`","wait_ms":30000}`)
	elapsed := time.Since(start)
	if err != nil {
		t.Fatalf("job_* fetch failed: %v", err)
	}
	if elapsed > 1*time.Second {
		t.Fatalf("job_* fetch blocked for %v; must return immediately without waiting", elapsed)
	}
	var payload asyncPayload
	if err := json.Unmarshal([]byte(raw), &payload); err != nil {
		t.Fatalf("unmarshal payload: %v", err)
	}
	if payload.State != asyncStateRunning {
		t.Fatalf("state = %q, want running", payload.State)
	}
}

func TestJobOutputRunningBTWithWaitMSReturnsNonPollingHint(t *testing.T) {
	desc := jobOutputDescription()
	for _, want := range []string{"wait_ms", "child sessions", "bt-*", "job.finished"} {
		if !strings.Contains(desc, want) {
			t.Fatalf("jobOutputDescription missing %q: %q", want, desc)
		}
	}
	if !strings.Contains(strings.ToLower(desc), "do not poll") {
		t.Fatalf("jobOutputDescription must warn not to poll bt-*: %q", desc)
	}
	props, ok := jobOutputSchema()["properties"].(map[string]interface{})
	if !ok {
		t.Fatalf("jobOutputSchema missing properties")
	}
	waitProp, ok := props["wait_ms"].(map[string]interface{})
	if !ok {
		t.Fatalf("jobOutputSchema missing wait_ms property")
	}
	waitDesc, _ := waitProp["description"].(string)
	if !strings.Contains(waitDesc, "bt-*") || !strings.Contains(waitDesc, "job.finished") {
		t.Fatalf("wait_ms schema description must clarify bt-* ignores wait_ms and uses job.finished backfill: %q", waitDesc)
	}
	bgDesc := bashBgDescription()
	if !strings.Contains(strings.ToLower(bgDesc), "do not poll") || !strings.Contains(bgDesc, "job.finished") {
		t.Fatalf("bashBgDescription must warn not to poll bt-* and mention job.finished backfill: %q", bgDesc)
	}

	router := asyncTestRouter(t, true)
	ctx := asyncTestCtx(t.TempDir(), "sess-nonblock-hint")
	ack := dispatchForTest(t, router, ctx, "sleep 30")
	t.Cleanup(func() {
		_, _ = manageForTest(t, router, ctx, "kill", ack.Handle)
		if run, ok := router.async.snapshot(ack.Handle); ok {
			select {
			case <-run.done:
			case <-time.After(15 * time.Second):
			}
		}
	})

	start := time.Now()
	raw, err := router.scopedJobOutput(ctx, `{"consume":true,"handle":"`+ack.Handle+`","wait_ms":30000}`)
	elapsed := time.Since(start)
	if err != nil {
		t.Fatalf("scopedJobOutput failed: %v", err)
	}
	if elapsed > 1*time.Second {
		t.Fatalf("scopedJobOutput blocked for %v; bt-* must return immediately", elapsed)
	}
	var payload asyncPayload
	if err := json.Unmarshal([]byte(raw), &payload); err != nil {
		t.Fatalf("unmarshal payload: %v", err)
	}
	if payload.State != asyncStateRunning {
		t.Fatalf("state = %q, want running", payload.State)
	}
	if strings.Contains(payload.Hint, "需要结果就再调一次") {
		t.Fatalf("running bt-* hint must NOT tell model to poll again: %q", payload.Hint)
	}
	for _, want := range []string{"wait_ms", "bt-*", "job.finished"} {
		if !strings.Contains(payload.Hint, want) {
			t.Fatalf("running bt-* hint missing %q: %q", want, payload.Hint)
		}
	}
}

func TestBashBgSubprocessReceivesImmediateEOFOnStdin(t *testing.T) {
	router := asyncTestRouter(t, true)
	ctx := asyncTestCtx(t.TempDir(), "sess-stdin-eof")
	cmd := "cat"
	if strings.Contains(strings.ToLower(ResolveShellFact().Name), "powershell") {
		cmd = "[Console]::In.ReadToEnd()"
	}
	ack := dispatchForTest(t, router, ctx, cmd)

	run, ok := router.async.snapshot(ack.Handle)
	if !ok {
		t.Fatalf("missing run for %s", ack.Handle)
	}
	select {
	case <-run.done:
	case <-time.After(8 * time.Second):
		_, _ = manageForTest(t, router, ctx, "kill", ack.Handle)
		t.Fatal("background process reading stdin hung instead of receiving immediate EOF")
	}
	snap, ok := router.async.snapshot(ack.Handle)
	if !ok {
		t.Fatalf("snapshot missing after done")
	}
	if snap.state != asyncStateDone {
		t.Fatalf("state = %q, want done (exit=%d)", snap.state, snap.exit)
	}
}
