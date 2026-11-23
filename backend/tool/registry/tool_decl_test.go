package registry

import (
	"context"
	"strings"
	"testing"

	frameworktools "github.com/RedHuang-0622/Seele/tools"
	"github.com/RedHuang-0622/Seele/tools/permission/defaultpolicy"
	"github.com/RedHuang-0622/Seele/types"
)

// declProbeProvider 是一个只有工具名的运行时 provider（模拟 MCP：名字在装配
// 期才存在，静态表无法预先登记）。
type declProbeProvider struct {
	name  string
	tools []string
}

func (p declProbeProvider) ProviderName() string { return p.name }

func (p declProbeProvider) Tools() []frameworktools.ToolEntry {
	entries := make([]frameworktools.ToolEntry, 0, len(p.tools))
	for _, name := range p.tools {
		entries = append(entries, frameworktools.ToolEntry{
			Definition: types.Tool{
				Type:     "function",
				Function: types.ToolFunction{Name: name},
			},
			Handler: frameworktools.HandlerFunc(func(context.Context, string) (string, error) { return "", nil }),
		})
	}
	return entries
}

// TestDynamicProviderGetsConservativeDecl 钉住 MCP 适配路径（权限 v2 S1）：
// 运行时 provider 的工具必须经 DeclareProviderTools 拿到保守声明（Proc /
// Dangerous），而不是"没声明就算了"。登记后启动校验必须通过。
func TestDynamicProviderGetsConservativeDecl(t *testing.T) {
	state := &RegistryState{Registry: frameworktools.NewRegistry()}
	provider := declProbeProvider{name: "mcp-probe", tools: []string{"mcp__probe__do"}}

	declared := state.DeclareProviderTools(provider)
	if len(declared) != 1 || declared[0] != "mcp__probe__do" {
		t.Fatalf("新登记的动态工具 = %v，want [mcp__probe__do]", declared)
	}
	if err := state.Registry.Register(provider); err != nil {
		t.Fatal(err)
	}

	decl, ok := state.ToolDecl("mcp__probe__do")
	if !ok {
		t.Fatal("动态工具必须有声明")
	}
	if decl.Effect != defaultpolicy.Proc || decl.Risk != defaultpolicy.Dangerous {
		t.Fatalf("动态工具必须保守收窄为 Proc/Dangerous，实际 %#v", decl)
	}
	if err := state.ValidateToolDeclarations(); err != nil {
		t.Fatalf("已登记保守声明的动态工具不应让启动校验失败：%v", err)
	}
}

// TestStaticDeclWinsOverDynamic 钉住单一事实源：静态表已覆盖的名字走静态声明，
// 不写动态叠加层（否则两处会漂移）。
func TestStaticDeclWinsOverDynamic(t *testing.T) {
	state := &RegistryState{Registry: frameworktools.NewRegistry()}
	decl, created := state.DeclareDynamicTool("read_file")
	if created {
		t.Fatal("read_file 已有静态声明，不得再写动态叠加层")
	}
	if decl.Effect != defaultpolicy.FSRead {
		t.Fatalf("read_file 的声明必须来自静态表（FSRead），实际 %#v", decl)
	}
}

// TestUndeclaredRegisteredProviderFailsValidation 钉住 fail-closed：
// 绕过适配器直接注册的运行时 provider 会让启动校验失败并点名工具。
func TestUndeclaredRegisteredProviderFailsValidation(t *testing.T) {
	state := &RegistryState{Registry: frameworktools.NewRegistry()}
	provider := declProbeProvider{name: "mcp-raw", tools: []string{"mcp__raw__act"}}
	if err := state.Registry.Register(provider); err != nil {
		t.Fatal(err)
	}
	err := state.ValidateToolDeclarations()
	if err == nil {
		t.Fatal("绕过适配器注册的动态工具必须让启动校验失败")
	}
	if !strings.Contains(err.Error(), "mcp__raw__act") {
		t.Fatalf("错误必须点名工具，实际：%v", err)
	}
}
