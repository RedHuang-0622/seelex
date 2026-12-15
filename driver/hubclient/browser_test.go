package hubclient

import (
	"context"
	"encoding/json"
	"testing"

	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
)

func TestBrowserResolveHandoffCarriesSessionID(t *testing.T) {
	for _, decision := range []string{"resume", "abort"} {
		t.Run(decision, func(t *testing.T) {
			seen := make(chan contracthub.BrowserActionParams, 1)
			client := newUnitReplyRig(t, 0, func(hub *unitReplyHub, frame contracthub.Frame) bool {
				if frame.Method != contracthub.MethodBrowserAction {
					return false
				}
				var params contracthub.BrowserActionParams
				if err := json.Unmarshal(frame.Params, &params); err != nil {
					t.Errorf("decode browser.action params: %v", err)
					return false
				}
				seen <- params
				hub.reply(frame.ID, contracthub.BrowserActionResult{})
				return true
			})

			if err := client.BrowserResolveHandoff(context.Background(), "sess-real", "req-1", decision); err != nil {
				t.Fatalf("BrowserResolveHandoff: %v", err)
			}
			select {
			case params := <-seen:
				if params.Action != contracthub.BrowserActionHandoff {
					t.Fatalf("action = %q, want %q", params.Action, contracthub.BrowserActionHandoff)
				}
				if params.SessionID != "sess-real" {
					t.Fatalf("session_id = %q, want sess-real（handoff 必须带会话号才能路由到会话宿主）", params.SessionID)
				}
				if params.RequestID != "req-1" || params.Decision != decision {
					t.Fatalf("params = %+v", params)
				}
			default:
				t.Fatal("browser.action 请求未到达板子")
			}
		})
	}
}
