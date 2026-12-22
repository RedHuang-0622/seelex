package gui

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	apphub "github.com/RedHuang-0622/seelex/application/hub"
	"github.com/RedHuang-0622/seelex/contract/dto"
)

// TestWebHostViewLeaseRPCAttachAckDetach 钉住 WebHost HTTP RPC 透出的
// ViewAttach / CursorAck / ViewDetach 签名与租约续租/摘边行为（供前端 UIViewLRU 联调）。
func TestWebHostViewLeaseRPCAttachAckDetach(t *testing.T) {
	now := time.Date(2026, 12, 22, 2, 0, 0, 0, time.UTC)
	leases := apphub.NewViewLeaseManager(func() time.Time { return now }, nil)

	fake := newFakeApplication()
	deps := fake.deps()
	deps.ViewLeases = leases
	bridge, err := NewBridge(deps, Options{Title: "ViewLease Test", Version: "test"})
	if err != nil {
		t.Fatalf("NewBridge: %v", err)
	}
	host, err := NewWebHost(bridge, WebOptions{Token: "lease-tok"})
	if err != nil {
		t.Fatalf("NewWebHost: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	bridge.Start(ctx, host.Emit)
	defer bridge.Stop()

	rpc := func(method, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "http://127.0.0.1/api/bridge/"+method, strings.NewReader(body))
		req.Header.Set("X-Seelex-Token", "lease-tok")
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		host.Handler().ServeHTTP(rec, req)
		return rec
	}

	// 1. ViewAttach(nodeID, fromCursor)
	rec := rpc("ViewAttach", `{"args":["s-dot-alpha",5]}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("ViewAttach status=%d body=%s", rec.Code, rec.Body.String())
	}
	var attachResp struct {
		Result dto.ViewLease `json:"result"`
		Error  string        `json:"error"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &attachResp); err != nil || attachResp.Error != "" {
		t.Fatalf("ViewAttach decode=%v resp=%+v", err, attachResp)
	}
	if attachResp.Result.TargetNodeID != "s-dot-alpha" || attachResp.Result.AppliedSeq != 5 || !bridge.ViewLeaseActive("s-dot-alpha") {
		t.Fatalf("ViewAttach unexpected result: %+v", attachResp.Result)
	}

	// 2. CursorAck(nodeID, appliedSeq) 推进游标并续租
	now = now.Add(15 * time.Second)
	rec = rpc("CursorAck", `{"args":["s-dot-alpha",18]}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("CursorAck status=%d body=%s", rec.Code, rec.Body.String())
	}
	var ackResp struct {
		Result dto.ViewLease `json:"result"`
		Error  string        `json:"error"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &ackResp); err != nil || ackResp.Error != "" || ackResp.Result.AppliedSeq != 18 {
		t.Fatalf("CursorAck unexpected: err=%v resp=%+v", err, ackResp)
	}

	// 3. ViewDetach(nodeID) 立即摘边
	rec = rpc("ViewDetach", `{"args":["s-dot-alpha"]}`)
	if rec.Code != http.StatusOK || strings.Contains(rec.Body.String(), `"error":"`) {
		t.Fatalf("ViewDetach failed: status=%d body=%s", rec.Code, rec.Body.String())
	}
	if bridge.ViewLeaseActive("s-dot-alpha") {
		t.Fatal("ViewDetach must deactivate lease")
	}
}
