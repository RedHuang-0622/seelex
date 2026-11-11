package assemble

// runtime_tool_kind_test.go — 钉住「Runtime 满足 contract 的工具→权限组目录端口」：
// Runtime.ToolPermissionGroups 的判据唯一落在 backend/limit/policy 的路由组表
// （RoutePermissionGroup，LMRW），本包不复制任何名字判断；未分封名不在目录。

import (
	"testing"
)

func TestRuntimeToolPermissionGroupsRoutesByPermissionTable(t *testing.T) {
	runtime := newTestRuntime(t)
	defer runtime.Shutdown()

	catalog := runtime.ToolPermissionGroups()
	if catalog == nil {
		t.Fatal("目录不应为 nil（判据在路由组表，读数恒可得）")
	}
	// 组表精确名的最终归属（LMRW：ssh 声明名被后置 ro/rw 覆盖）。
	want := map[string]string{
		"read_file":       "ro",
		"web_search":      "ro",
		"edit_file":       "rw",
		"todo_done":       "rw",
		"bash":            "bash",
		"computer_click":  "rw_desktop",
		"task_complete":   "ctl",
		"switch_plugin":   "adm",
		"compact_context": "rw_session",
	}
	for name, group := range want {
		if got := catalog[name]; got != group {
			t.Fatalf("catalog[%s] = %q, want %q（判据 = 权限路由组表）", name, got, group)
		}
	}
	for _, name := range []string{"definitely_not_a_tool", "some_server__some_tool"} {
		if group, ok := catalog[name]; ok {
			t.Fatalf("未分封名 %q 不应在目录（得到 %q）", name, group)
		}
	}
}
