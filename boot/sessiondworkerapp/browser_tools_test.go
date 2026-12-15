package sessiondworkerapp

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	assemble "github.com/RedHuang-0622/seelex/backend/engine/assemble"
	"github.com/RedHuang-0622/seelex/backend/limit/overlay"
	"github.com/RedHuang-0622/seelex/backend/tool/browser"
	"github.com/RedHuang-0622/seelex/boot/shared"
	"github.com/RedHuang-0622/seelex/contract/dto"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
)

func TestRegisterBrowserToolsRespectsOverlayAndEnv(t *testing.T) {
	dataRoot := t.TempDir()
	rt, err := assemble.NewRuntime(assemble.RuntimeConfig{})
	if err != nil {
		t.Fatalf("NewRuntime: %v", err)
	}
	defer rt.Shutdown()

	registerBrowserTools(rt, dataRoot, shared.DefaultRoleAssembly())
	registered := map[string]bool{}
	for _, tool := range rt.AllTools() {
		registered[tool.Name] = true
	}
	for _, name := range browser.AllToolNames() {
		if !registered[name] {
			t.Errorf("registerBrowserTools 未注册 %q", name)
		}
	}

	// 通过 runtime-limits.json 关闭 browser_use 后不再注册
	if err := overlay.WriteToolCapabilityEnabled(overlay.Path(dataRoot), dto.ToolCapabilityBrowserUse, false); err != nil {
		t.Fatalf("WriteToolCapabilityEnabled: %v", err)
	}
	disabled, err := assemble.NewRuntime(assemble.RuntimeConfig{})
	if err != nil {
		t.Fatalf("NewRuntime: %v", err)
	}
	defer disabled.Shutdown()
	registerBrowserTools(disabled, dataRoot, shared.DefaultRoleAssembly())
	for _, tool := range disabled.AllTools() {
		if tool.Name == browser.ToolOpen || tool.Name == browser.ToolClick {
			t.Fatalf("overlay 关闭 browser_use 时不应注册 %q", tool.Name)
		}
	}
}

func TestBrowserActionProjectionReadsRealSessionFrame(t *testing.T) {
	mgr := browser.NewManager(t.TempDir(), nil)
	const sid = "s-real-session"
	mgr.Projection().Emit(dto.BrowserProjectionFrame{
		SessionID: sid,
		TabID:     "tab-1",
		URL:       "http://127.0.0.1/smoke",
		State:     dto.BrowserIdle,
	})
	handler := newBrowserActionInvokeHandler(mgr, t.TempDir())
	raw, _ := json.Marshal(contracthub.BrowserActionParams{
		Action:    contracthub.BrowserActionProjection,
		SessionID: sid,
	})
	got, err := handler(context.Background(), raw)
	if err != nil {
		t.Fatalf("projection: %v", err)
	}
	result, ok := got.(contracthub.BrowserActionResult)
	if !ok || result.Frame == nil {
		t.Fatalf("unexpected result: %#v", got)
	}
	if result.Frame.SessionID != sid {
		t.Fatalf("frame.SessionID = %q, want %q", result.Frame.SessionID, sid)
	}
	if result.Frame.URL != "http://127.0.0.1/smoke" || result.Frame.TabID != "tab-1" {
		t.Fatalf("projection 返回空 idle 帧: %+v", *result.Frame)
	}
}

func TestBrowserActionHandoffResumeAndAbort(t *testing.T) {
	for _, tc := range []struct {
		decision string
		want     browser.HandoffDecision
	}{
		{"resume", browser.HandoffResume},
		{"abort", browser.HandoffAbort},
	} {
		t.Run(tc.decision, func(t *testing.T) {
			mgr := browser.NewManager(t.TempDir(), nil)
			handler := newBrowserActionInvokeHandler(mgr, t.TempDir())
			reqID := mgr.Handoff().CreatePending()
			waitCh := make(chan struct {
				decision browser.HandoffDecision
				err      error
			}, 1)
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
			go func() {
				decision, err := mgr.Handoff().Wait(ctx, reqID)
				waitCh <- struct {
					decision browser.HandoffDecision
					err      error
				}{decision, err}
			}()
			// 让 Wait 进入等待（Resolve 会先删除 pending，Wait 必须在删前取到 channel）。
			time.Sleep(20 * time.Millisecond)

			raw, _ := json.Marshal(contracthub.BrowserActionParams{
				Action:    contracthub.BrowserActionHandoff,
				SessionID: "s-real-session",
				RequestID: reqID,
				Decision:  tc.decision,
			})
			if _, err := handler(ctx, raw); err != nil {
				t.Fatalf("handoff %s: %v", tc.decision, err)
			}
			select {
			case got := <-waitCh:
				if got.err != nil {
					t.Fatalf("Wait: %v", got.err)
				}
				if got.decision != tc.want {
					t.Fatalf("decision = %q, want %q", got.decision, tc.want)
				}
			case <-time.After(3 * time.Second):
				t.Fatalf("handoff %s 未唤醒等待方", tc.decision)
			}
		})
	}
}
