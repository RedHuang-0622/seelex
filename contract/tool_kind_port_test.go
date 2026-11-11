package contract_test

// tool_kind_port_test.go — 钉住「工具→权限组目录端口」的可选能力语义：
// RuntimePort 实现了 ToolPermissionGroups ⇒ ToolPermissionGroupsFor 返回该目录；
// 没实现（或 nil）⇒ 返回 nil，投影侧目录缺省、前端整块回退默认图标。判据本体
// 唯一落在 backend/limit/policy 的路由组表，contract 只携带端口，不复制判据。

import (
	"testing"

	"github.com/RedHuang-0622/seelex/contract"
)

// fakeGroupsRuntime 是只实现 ToolPermissionGroups 能力的假 Runtime（其余方法 nil 内嵌）。
type fakeGroupsRuntime struct {
	contract.RuntimePort
}

func (fakeGroupsRuntime) ToolPermissionGroups() map[string]string {
	return map[string]string{"bash": "bash", "edit_file": "rw"}
}

func TestToolPermissionGroupsForReturnsEngineCatalog(t *testing.T) {
	if contract.ToolPermissionGroupsFor(nil) != nil {
		t.Fatal("nil runtime 应返回 nil（能力未装配）")
	}
	plain := struct{ contract.RuntimePort }{}
	if contract.ToolPermissionGroupsFor(plain) != nil {
		t.Fatal("未实现 ToolPermissionGroups 的 runtime 应返回 nil")
	}
	catalog := contract.ToolPermissionGroupsFor(fakeGroupsRuntime{})
	if catalog == nil {
		t.Fatal("实现了 ToolPermissionGroups 的 runtime 应给出目录")
	}
	if got := catalog["edit_file"]; got != "rw" {
		t.Fatalf("目录读数应来自 runtime 实现，catalog[edit_file] = %q", got)
	}
}
