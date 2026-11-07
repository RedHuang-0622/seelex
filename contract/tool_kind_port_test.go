package contract_test

// tool_kind_port_test.go — 钉住「工具类别判据端口」的可选能力语义：
// RuntimePort 实现了 ToolKindOf ⇒ ToolKindOfFor 返回该判据函数；没实现（或 nil）⇒
// 返回 nil，投影侧 Kind 回退空串。判据本体唯一落在 backend/tool/registry，
// contract 只携带端口，不复制判据。

import (
	"testing"

	"github.com/RedHuang-0622/seelex/contract"
)

// fakeKindRuntime 是只实现 ToolKindOf 能力的假 Runtime（其余方法 nil 内嵌）。
type fakeKindRuntime struct {
	contract.RuntimePort
}

func (fakeKindRuntime) ToolKindOf(toolName string) string {
	if toolName == "bash" {
		return "bash"
	}
	return ""
}

func TestToolKindOfForReturnsEngineCriterion(t *testing.T) {
	if contract.ToolKindOfFor(nil) != nil {
		t.Fatal("nil runtime 应返回 nil（能力未装配）")
	}
	plain := struct{ contract.RuntimePort }{}
	if contract.ToolKindOfFor(plain) != nil {
		t.Fatal("未实现 ToolKindOf 的 runtime 应返回 nil")
	}
	kindOf := contract.ToolKindOfFor(fakeKindRuntime{})
	if kindOf == nil {
		t.Fatal("实现了 ToolKindOf 的 runtime 应给出判据函数")
	}
	if got := kindOf("bash"); got != "bash" {
		t.Fatalf("判据函数应来自 runtime 实现，得到 %q", got)
	}
}
