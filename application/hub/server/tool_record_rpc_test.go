package server

import (
	"testing"
	"time"

	apphub "github.com/RedHuang-0622/seelex/application/hub"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
	protocol "github.com/RedHuang-0622/seelex/contract/protocol"
)

func TestP1ReadRoutesReachRegisteredHost(t *testing.T) {
	h := newHarness(t)
	const sessionID = "s-p1-route"
	mustPut(t, h.index, contracthub.SessionEntry{SessionID: sessionID, State: contracthub.SessionStateDormant})
	driver := h.dialAndHello()
	host := h.dialAndHello()
	mustRegister(t, host, hostRun(sessionID, 0, fixedNow.Add(-time.Minute)))

	cases := []struct {
		method     string
		unitMethod string
		params     any
		result     any
	}{
		{
			method: contracthub.MethodToolRecordBoard, unitMethod: apphub.UnitMethodToolRecordBoard,
			params: contracthub.ToolRecordParams{SessionID: sessionID, Op: contracthub.ToolRecordOpEnabled},
			result: contracthub.ToolRecordResult{Enabled: true},
		},
		{
			method: contracthub.MethodReferenceResult, unitMethod: apphub.UnitMethodReferenceResult,
			params: contracthub.ReferenceToolResultParams{SessionID: sessionID, ResultRef: "ref-1", Limit: 4},
			result: protocol.ToolResultPage{ResultRef: "ref-1"},
		},
		{
			method: contracthub.MethodRoleSessionRead, unitMethod: apphub.UnitMethodRoleSessionRead,
			params: contracthub.RoleSessionReadParams{MainSessionID: sessionID, RoleName: "impl"},
			result: map[string]any{"role_session_id": "role-1", "role_name": "impl"},
		},
	}
	for _, tc := range cases {
		seen := make(chan string, 1)
		go func(tc struct {
			method     string
			unitMethod string
			params     any
			result     any
		}) {
			frame, err := host.next(5 * time.Second)
			if err != nil {
				seen <- "read:" + err.Error()
				return
			}
			var invoke contracthub.HostInvokeParams
			_ = frame.DecodeParams(&invoke)
			seen <- invoke.Method
			resultFrame, resultErr := contracthub.NewResultFrame(frame.ID, tc.result)
			if resultErr == nil {
				_ = host.writer.WriteFrame(resultFrame)
			}
		}(tc)
		reply := driver.request(tc.method, tc.params)
		if reply.Failed() {
			t.Fatalf("%s rejected: %+v", tc.method, reply.Error)
		}
		if got := <-seen; got != tc.unitMethod {
			t.Fatalf("%s host.invoke method = %q, want %q", tc.method, got, tc.unitMethod)
		}
	}
}

func TestP1ReadWithoutHostIsExplicit(t *testing.T) {
	h := newHarness(t)
	// 会话先入索引：本判据问的是"会话存在但没活宿主"（不存在的那条走
	// SESSION_NOT_FOUND，见 TestPromptOptimizeUnknownSessionIsSessionNotFound）。
	mustPut(t, h.index, contracthub.SessionEntry{SessionID: "s-absent", State: contracthub.SessionStateDormant})
	driver := h.dialAndHello()
	reply := driver.request(contracthub.MethodReferenceResult, contracthub.ReferenceToolResultParams{
		SessionID: "s-absent", ResultRef: "ref-1",
	})
	expectCode(t, reply, contracthub.ErrCodeHostUnreachable)
}
