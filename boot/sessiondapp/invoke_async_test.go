package sessiondapp

import (
	"encoding/json"
	"testing"

	apphub "github.com/RedHuang-0622/seelex/application/hub"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
)

// TestAsyncInvokeMethodOnlyWorkspaceRead 钉住异步派发面：只有 workspace.read
// 脱离帧循环（git 扫描/日志/改动是秒级只读 IO），写方法与回合投递必须保持同步。
func TestAsyncInvokeMethodOnlyWorkspaceRead(t *testing.T) {
	if !asyncInvokeMethod(apphub.UnitMethodWorkspaceRead) {
		t.Fatalf("workspace.read 必须异步派发（不能挡住 host.deliver/下一次切换）")
	}
	for _, method := range []string{
		"host.deliver",
		"session.snapshot",
		"workspace.write",
		apphub.UnitMethodAccountSelect,
		"",
	} {
		if asyncInvokeMethod(method) {
			t.Fatalf("%q 不得异步派发：写/回合路径仍要保序", method)
		}
	}
}

func TestWorkspaceWriteReadOnlyOpClassification(t *testing.T) {
	for _, op := range []string{
		contracthub.WorkspaceWriteOpTree,
		contracthub.WorkspaceWriteOpCount,
		contracthub.WorkspaceWriteOpFile,
	} {
		raw, _ := json.Marshal(contracthub.WorkspaceWriteParams{SessionID: "s", Op: op})
		if !workspaceWriteIsReadOnlyOp(raw) {
			t.Fatalf("workspace.write(%s) should be classified as read-only", op)
		}
	}
	for _, op := range []string{
		contracthub.WorkspaceWriteOpCreate,
		contracthub.WorkspaceWriteOpBind,
		contracthub.WorkspaceWriteOpUnbind,
		contracthub.WorkspaceWriteOpWriteFile,
		contracthub.WorkspaceWriteOpCreateBatch,
	} {
		raw, _ := json.Marshal(contracthub.WorkspaceWriteParams{SessionID: "s", Op: op})
		if workspaceWriteIsReadOnlyOp(raw) {
			t.Fatalf("workspace.write(%s) must stay serialized on the write worker", op)
		}
	}
}
