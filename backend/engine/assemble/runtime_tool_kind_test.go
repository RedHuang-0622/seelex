package assemble

// runtime_tool_kind_test.go — 钉住「Runtime 满足 contract 的工具类别判据端口」：
// Runtime.ToolKindOf 只是 backend/tool/registry.KindOf（唯一判据）的同身份委托，
// 本包不复制任何前缀判断；未知名回空串。

import (
	"testing"

	toolreg "github.com/RedHuang-0622/seelex/backend/tool/registry"
)

func TestRuntimeToolKindOfDelegatesToRegistryCriterion(t *testing.T) {
	runtime := newTestRuntime(t)
	defer runtime.Shutdown()

	if got, want := runtime.ToolKindOf("read_file"), toolreg.KindOf("read_file"); got != want || want != "read" {
		t.Fatalf("Runtime.ToolKindOf(read_file) = %q, want 判据给的 %q", got, want)
	}
	if got, want := runtime.ToolKindOf("bash"), toolreg.KindOf("bash"); got != want || want != "bash" {
		t.Fatalf("Runtime.ToolKindOf(bash) = %q, want 判据给的 %q", got, want)
	}
	if got := runtime.ToolKindOf("definitely_not_a_tool"); got != "" {
		t.Fatalf("未知名应回空串，得到 %q", got)
	}
}
