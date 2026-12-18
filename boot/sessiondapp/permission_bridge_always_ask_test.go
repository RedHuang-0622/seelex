package sessiondapp_test

// permission_bridge_always_ask_test.go —— 权限门桥接器的 AlwaysAsk 判据：
// 声明表里 AlwaysAsk=true 的工具（im_send 等真正对外/不可逆动作）在 full 自动放行
// 开启时仍必须开卡等用户决议；普通工具（write_file）的 AlwaysAsk=false 仍按 full
// 自动放行。
//
// 2026-12-18 用户裁决「出网搜索本质不用 ask」：web_search 退出 AlwaysAsk 名单——
// 它是只读检索（Net + Routine），full 档直接放行、**不开卡**（对照用例见文末）。

import (
	"context"
	"testing"
	"time"

	toolspermission "github.com/RedHuang-0622/Seele/tools/permission"

	"github.com/RedHuang-0622/seelex/backend/limit/approval"
	"github.com/RedHuang-0622/seelex/boot"
	contract "github.com/RedHuang-0622/seelex/contract"
)

func TestPermissionBridgeAlwaysAskStillOpensCardUnderFullAccess(t *testing.T) {
	broker := approval.NewApprovalBroker(nil)
	defer broker.Shutdown()
	broker.SetPermissionAutoApprovalFor("sess-always", true)
	handler := boot.NewPermissionBridge(broker)

	request := toolspermission.ApprovalRequest{
		ID:        "approval-im-send",
		ToolName:  "im_send",
		Arguments: `{"channel":"general","message":"example"}`,
		Preview:   "im_send: example",
		Risk:      "low",
		SessionID: "sess-always",
		Timeout:   2 * time.Second,
		Options: []toolspermission.ApproveOption{
			{Key: "allow", Label: "同意"},
			{Key: "deny", Label: "拒绝"},
		},
	}

	type outcome struct {
		response *toolspermission.ApprovalResponse
		err      error
	}
	done := make(chan outcome, 1)
	go func() {
		response, err := handler(&toolspermission.ApprovalContext{
			Context: context.Background(),
			Request: request,
		})
		done <- outcome{response: response, err: err}
	}()

	// full 自动放行开启时 im_send（真正对外/不可逆的 AlwaysAsk）仍必须出现在待批
	// 集合里（而不是立即 allow）。
	waitForBrokerPending(t, broker, request.ID, 2*time.Second)
	select {
	case result := <-done:
		t.Fatalf("im_send 在 full 下被自动放行：response=%+v err=%v", result.response, result.err)
	default:
	}
	if err := broker.Resolve(request.ID, contract.ApprovalDecision{OptionID: "allow"}); err != nil {
		t.Fatalf("Resolve(im_send): %v", err)
	}
	select {
	case result := <-done:
		if result.err != nil {
			t.Fatalf("桥接器返回错误：%v", result.err)
		}
		if result.response.Choice != "allow" {
			t.Fatalf("im_send 回执 Choice = %q", result.response.Choice)
		}
	case <-time.After(time.Second):
		t.Fatal("im_send 待批在 resolve 后未返回")
	}

	// 对照：write_file 不在 AlwaysAsk 声明里，full 下仍自动放行、不开卡。
	normal := toolspermission.ApprovalRequest{
		ID:        "approval-write-file",
		ToolName:  "write_file",
		Arguments: `{"path":"notes.txt","content":"hi"}`,
		Preview:   "write_file notes.txt",
		Risk:      "low",
		SessionID: "sess-always",
		Timeout:   2 * time.Second,
		Options: []toolspermission.ApproveOption{
			{Key: "allow", Label: "同意"},
			{Key: "deny", Label: "拒绝"},
		},
	}
	response, err := handler(&toolspermission.ApprovalContext{
		Context: context.Background(),
		Request: normal,
	})
	if err != nil {
		t.Fatalf("write_file 在 full 下应自动放行，却返回错误：%v", err)
	}
	if response.Choice != "allow" {
		t.Fatalf("write_file 在 full 下回执 Choice = %q, want allow", response.Choice)
	}
	if pending := broker.PendingBySession("sess-always"); len(pending) != 0 {
		t.Fatalf("write_file 不应开卡，待批集合=%d", len(pending))
	}
}

// TestPermissionBridgeWebSearchAutoApprovedUnderFullAccess：web_search 不再带
// AlwaysAsk（2026-12-18 裁决「出网搜索本质不用 ask」）→ 桥接器查表填
// AlwaysAsk=false → full 自动放行分支命中 → 直接 allow、**不开卡**。
//
// 这条用例钉住"声明表删掉标记 → 审批面不再开卡"这条链真的被消费到了
// （否则删标记只会让 web_search 走到另一条分支，而没人知道它还开不开卡）。
func TestPermissionBridgeWebSearchAutoApprovedUnderFullAccess(t *testing.T) {
	broker := approval.NewApprovalBroker(nil)
	defer broker.Shutdown()
	broker.SetPermissionAutoApprovalFor("sess-websearch", true)
	handler := boot.NewPermissionBridge(broker)

	request := toolspermission.ApprovalRequest{
		ID:        "approval-web-search",
		ToolName:  "web_search",
		Arguments: `{"query":"example query"}`,
		Preview:   "web_search: example query",
		Risk:      "low",
		SessionID: "sess-websearch",
		Timeout:   2 * time.Second,
		Options: []toolspermission.ApproveOption{
			{Key: "allow", Label: "同意"},
			{Key: "deny", Label: "拒绝"},
		},
	}

	response, err := handler(&toolspermission.ApprovalContext{
		Context: context.Background(),
		Request: request,
	})
	if err != nil {
		t.Fatalf("web_search 在 full 下应自动放行，却返回错误：%v", err)
	}
	if response.Choice != "allow" {
		t.Fatalf("web_search 在 full 下回执 Choice = %q, want allow", response.Choice)
	}
	if pending := broker.PendingBySession("sess-websearch"); len(pending) != 0 {
		t.Fatalf("web_search 在 full 下不得开卡，待批集合=%d", len(pending))
	}
}
