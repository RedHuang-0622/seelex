package gui

// headless 的 SetPermissionProfile 分派用例（P1-2）：它是 chip / TUI 命令之外的第三个
// 运行期切档入口（脚本化/自动化）。分派有实现但无用例时，参数错误路径与"是否真的
// 到达 policy owner"都没人钉。

import (
	"strings"
	"testing"
)

func TestHeadlessSetPermissionProfileDispatch(t *testing.T) {
	owners := newHeadlessTestOwners()
	base := newHeadlessTestServer(t, owners.deps)

	result := headlessRPC(t, base, "SetPermissionProfile", "full")
	if !result.OK {
		t.Fatalf("SetPermissionProfile failed: %s", result.Error)
	}
	if owners.policy.selectedProfile != "full" {
		t.Fatalf("selectedProfile = %q, want full（分派未到达 policy owner）", owners.policy.selectedProfile)
	}

	if result := headlessRPC(t, base, "SetPermissionProfile"); result.OK || !strings.Contains(result.Error, "缺少参数") {
		t.Fatalf("SetPermissionProfile without args should fail, got ok=%v error=%q", result.OK, result.Error)
	}
	if owners.policy.selectedProfile != "full" {
		t.Fatalf("参数错误不得改变档位：%q", owners.policy.selectedProfile)
	}
}
