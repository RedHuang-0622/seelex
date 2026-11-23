package policy

import (
	"testing"

	"github.com/RedHuang-0622/seelex/contract/dto"
)

// TestExecutionClassCoversAllGroups 钉住：路由组表里每个组都有默认分类。
// 缺组的后果是那组工具按 unknown 判、strict 下全部拒绝——fail closed 但不可用，
// 所以新增组时这里必须先红后绿。
func TestExecutionClassCoversAllGroups(t *testing.T) {
	for _, group := range DefaultPermissionGroupList() {
		if class := ExecutionClassOfGroup(group.Name); class == dto.ExecutionClassUnknown {
			t.Fatalf("路由组 %q 没有默认 ExecutionClass（groupExecutionClasses 缺登记）", group.Name)
		}
	}
}

// TestExecutionClassCoversAllRoutedTools 钉住：组表里每个**精确工具名**都能解析出
// 非 unknown 的分类。这条与 ToolPermissionGroups 的读法同构——凡是"组表点过名的
// 工具"，执行网关都必须知道它的副作用面。
func TestExecutionClassCoversAllRoutedTools(t *testing.T) {
	for _, group := range DefaultPermissionGroupList() {
		for _, pattern := range group.Match {
			name := pattern
			if name == "" || containsStar(name) {
				continue // glob 形态不是具体工具名。
			}
			if class := ExecutionClassForTool(name); class == dto.ExecutionClassUnknown {
				t.Fatalf("工具 %q（组 %s）解析为 unknown：没有组默认也没有工具级例外", name, group.Name)
			}
		}
	}
}

// TestExecutionClassProcessFamily 钉住：进程副作用族落在 process 类——
// 执行网关据此决定"必须经沙箱 provider"。
func TestExecutionClassProcessFamily(t *testing.T) {
	for _, name := range []string{"bash", "bash_bg", "mcp_create", "mcp_load"} {
		if class := ExecutionClassForTool(name); class != dto.ExecutionClassProcess {
			t.Fatalf("%s 应为 process 类，实际 %s", name, class)
		}
	}
}

// TestExecutionClassStrictDenyUnknown 钉住：未分封的动态工具名（MCP/插件注入）
// 解析为 unknown——strict 档的拒绝判据以它为唯一输入。
func TestExecutionClassStrictDenyUnknown(t *testing.T) {
	if class := ExecutionClassForTool("mcp__some_server__some_tool"); class != dto.ExecutionClassUnknown {
		t.Fatalf("未分封的动态工具名应为 unknown，实际 %s", class)
	}
	if class := ExecutionClassForTool(""); class != dto.ExecutionClassUnknown {
		t.Fatalf("空工具名应为 unknown，实际 %s", class)
	}
}

func containsStar(value string) bool {
	for index := 0; index < len(value); index++ {
		if value[index] == '*' {
			return true
		}
	}
	return false
}
