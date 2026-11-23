package policy

import (
	"strings"
	"testing"

	"github.com/RedHuang-0622/Seele/tools/permission/defaultpolicy"
)

// TestToolDeclTableIsWellFormed 钉住声明表本体（权限 v2 S1）：
// 一行一族、名字不重复、每份 Decl 都是上游封闭词表里的合法值。
//
// 为什么必须钉：声明是判定的输入，`Decl.Valid()` 不合法时上游 Judge 会 deny——
// 那是运行期才发现，而这里是装配前的结构门禁。
func TestToolDeclTableIsWellFormed(t *testing.T) {
	seen := map[string]string{}
	for _, row := range AllToolDeclRows() {
		if row.Package == "" {
			t.Errorf("声明行缺少 Package（供按包 review）: %v", row.Tools)
		}
		if len(row.Tools) == 0 {
			t.Errorf("声明行 %q 没有任何工具名", row.Package)
		}
		if !row.Decl.Valid() {
			t.Errorf("声明行 %q 的 Decl 不合法（Effect=%d Risk=%d PathArgs=%v）："+
				"Effect 必须非空且只含已定义位，Risk 必须在三档词表内",
				row.Package, row.Decl.Effect, row.Decl.Risk, row.Decl.PathArgs)
		}
		for _, name := range row.Tools {
			if name == "" {
				t.Errorf("声明行 %q 含空工具名", row.Package)
				continue
			}
			if prev, ok := seen[name]; ok {
				t.Errorf("工具 %q 被声明了两次（%q 与 %q）：声明表必须一份", name, prev, row.Package)
			}
			seen[name] = row.Package
		}
	}
	if len(seen) == 0 {
		t.Fatal("声明表为空：装配期每个工具都会失败，用例本身也失效")
	}
}

// TestDeclaredToolsAreRouted 钉住"声明表与路由组表同源"：
// 声明表里的每个静态工具都必须能被路由到一个组——否则它有了 Effect/Risk
// 却没有执行面归属，v2 的路由与判定会在两处各说一套。
func TestDeclaredToolsAreRouted(t *testing.T) {
	groups := DefaultPermissionGroupList()
	for _, name := range DeclaredToolNames() {
		if _, ok := RoutePermissionGroup(groups, name); !ok {
			t.Errorf("工具 %q 在声明表里，但路由组表里没有它：声明与路由必须同源", name)
		}
	}
}

// TestEveryRoutedToolNameIsDeclared 是上一条的反向：路由组表里的每个精确工具名
// 都必须在声明表里。两条合起来 = 声明与路由是同一批名字，不会出现"能路由但没有
// Effect/Risk"（v2 判定读不到事实）或"有声明但没有执行面"。
func TestEveryRoutedToolNameIsDeclared(t *testing.T) {
	for _, group := range DefaultPermissionGroupList() {
		for _, name := range group.Match {
			if strings.Contains(name, "*") {
				continue
			}
			if _, ok := LookupToolDecl(name); !ok {
				t.Errorf("路由组 %q 的工具 %q 没有 defaultpolicy.Decl：声明与路由必须同源", group.Name, name)
			}
		}
	}
}

// TestDynamicToolDeclIsConservative 钉住动态工具的保守口径：
// 宿主不知道 MCP / 插件工具真正碰什么，必须按最坏情况收窄。
func TestDynamicToolDeclIsConservative(t *testing.T) {
	decl := DynamicToolDecl()
	if !decl.Valid() {
		t.Fatalf("动态保守声明必须合法，实际 %#v", decl)
	}
	if decl.Effect&defaultpolicy.Proc == 0 {
		t.Errorf("动态工具必须要求 Proc 能力（可能拉起子进程），实际 Effect=%d", decl.Effect)
	}
	if decl.Risk < defaultpolicy.Dangerous {
		t.Errorf("动态工具至少按 Dangerous 定级，实际 Risk=%d", decl.Risk)
	}
}

// TestLookupToolDeclReturnsCopy 钉住读面不泄露表本体：调用方改 PathArgs
// 不得污染下一次查表。
func TestLookupToolDeclReturnsCopy(t *testing.T) {
	decl, ok := LookupToolDecl("read_file")
	if !ok {
		t.Fatal("read_file 必须有声明")
	}
	if len(decl.PathArgs) == 0 {
		t.Fatal("read_file 必须声明 PathArgs")
	}
	decl.PathArgs[0] = "tampered"

	again, ok := LookupToolDecl("read_file")
	if !ok {
		t.Fatal("read_file 必须有声明")
	}
	if again.PathArgs[0] != "path" {
		t.Fatalf("查表返回值必须与表本体解耦，实际 PathArgs=%v", again.PathArgs)
	}
}
