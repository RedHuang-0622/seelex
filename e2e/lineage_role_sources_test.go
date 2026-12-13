package e2e

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/RedHuang-0622/seelex/boot/shared"
)

// lineage_role_sources_test.go —— plan §4.6 / §4.13 跨表一致性门禁：
// boot/shared 的角色装配表与 application/hub/server/lineage_sources.go 的归属拓扑源一一覆盖，
// 且内核判据文件不出现角色名硬编码（plan §4.6 #1）。

// lineageRoleSourceViolation 检查角色装配表的每个角色都能无歧义归类到 hub 归属判据的某一拓扑源，
// 且 lineage_sources.go 不含角色名字符串字面量。
func lineageRoleSourceViolation(roles []shared.RoleAssembly, lineageSourceContent string) string {
	if len(roles) == 0 {
		return "角色装配表为空"
	}
	// 1. 每个角色必须明确落入三种归属形态之一（不能出现未覆盖的新角色或自相矛盾的开关组合）。
	var hasGraphParent, hasDotSteward, hasSubsession bool
	for _, table := range roles {
		switch {
		case table.RequiresParent:
			if !table.NestingGate || table.RegisterChildSessionTools {
				return "子会话角色 " + table.Role + " 必须启用 NestingGate 且关闭 RegisterChildSessionTools"
			}
			hasSubsession = true
		case table.RejectsParent && table.StewardToolWhitelist:
			if !table.RegisterChildSessionTools {
				return "Dot 管家角色 " + table.Role + " 必须启用 RegisterChildSessionTools"
			}
			hasDotSteward = true
		case table.RejectsParent && !table.StewardToolWhitelist:
			if !table.RegisterChildSessionTools {
				return "顶层工程会话角色 " + table.Role + " 必须启用 RegisterChildSessionTools"
			}
			hasGraphParent = true
		default:
			return "角色 " + table.Role + " 未被任何 hub 归属拓扑源覆盖（RejectsParent/RequiresParent 均未声明）"
		}
	}
	if !hasGraphParent || !hasDotSteward || !hasSubsession {
		return "角色装配表缺少三类归属形态之一（普通顶层 / Dot 管家 / 子会话）"
	}

	// 2. lineage_sources.go 必须同时接通两条拓扑源（会话指针图 + Dot 派工账本）与下级拒绝闸门。
	for _, required := range []string{"Graph.ParentsOf", "DotPointers.Authorize", "if isSub"} {
		if !strings.Contains(lineageSourceContent, required) {
			return "lineage_sources.go 缺少归属判据关键分支：" + required
		}
	}

	// 3. 内核不出现角色名（plan §4.6 #1）：AST 检查所有字符串字面量不含任何已登记角色名。
	parsed, err := parser.ParseFile(token.NewFileSet(), "lineage_sources.go", lineageSourceContent, 0)
	if err != nil {
		return "解析 lineage_sources.go 失败：" + err.Error()
	}
	roleNames := make(map[string]bool, len(roles))
	for _, table := range roles {
		roleNames[table.Role] = true
	}
	var badLiteral string
	ast.Inspect(parsed, func(n ast.Node) bool {
		lit, ok := n.(*ast.BasicLit)
		if !ok || lit.Kind != token.STRING {
			return true
		}
		unquoted, unquoteErr := strconv.Unquote(lit.Value)
		if unquoteErr == nil && roleNames[unquoted] {
			badLiteral = unquoted
			return false
		}
		return true
	})
	if badLiteral != "" {
		return "lineage_sources.go 不得硬编码角色名 " + strconv.Quote(badLiteral) + "（判据只按连接身份与拓扑源分派）"
	}
	return ""
}

// TestLineageSourcesCoverAssemblyRoles 钉住角色装配表与 hub 归属拓扑源的跨表一致性。
func TestLineageSourcesCoverAssemblyRoles(t *testing.T) {
	roleNames := shared.RoleAssemblyRoles()
	tables := make([]shared.RoleAssembly, 0, len(roleNames))
	for _, role := range roleNames {
		table, ok := shared.RoleAssemblyFor(role)
		if !ok {
			t.Fatalf("RoleAssemblyFor(%q) 返回 false", role)
		}
		tables = append(tables, table)
	}
	srcPath := filepath.Join(repoRoot(), "application", "hub", "server", "lineage_sources.go")
	raw, err := os.ReadFile(srcPath)
	if err != nil {
		t.Fatalf("读取 %s 失败：%v", srcPath, err)
	}
	if violation := lineageRoleSourceViolation(tables, string(raw)); violation != "" {
		t.Fatalf("归属拓扑源门禁失败：%s", violation)
	}
}

// TestLineageSourcesCoverAssemblyRolesNegativeControls 阴性对照：证明漏角色、漏拓扑源、
// 以及在 lineage_sources.go 里硬编码角色名都会被门禁拦住。
func TestLineageSourcesCoverAssemblyRolesNegativeControls(t *testing.T) {
	const validSource = `package server
func authorizeHostTurn() {
	if isSub { return }
	_ = s.opts.Graph.ParentsOf("")
	_ = s.opts.DotPointers.Authorize(nil, "", "", "continue")
}
`
	validRoles := []shared.RoleAssembly{
		{Role: "session", RejectsParent: true, RegisterChildSessionTools: true},
		{Role: "dot-session", RejectsParent: true, StewardToolWhitelist: true, RegisterChildSessionTools: true},
		{Role: "subsession", RequiresParent: true, NestingGate: true},
	}
	if v := lineageRoleSourceViolation(validRoles, validSource); v != "" {
		t.Fatalf("合规样本误报：%s", v)
	}

	// 反例 1：新增未分类角色。
	withUnknownRole := append(append([]shared.RoleAssembly(nil), validRoles...), shared.RoleAssembly{Role: "mystery"})
	if v := lineageRoleSourceViolation(withUnknownRole, validSource); v == "" {
		t.Fatal("判据漏报：未覆盖的新角色应触发门禁失败")
	}

	// 反例 2：lineage_sources.go 硬编码角色名。
	withRoleName := validSource + "\nvar _ = \"dot-session\"\n"
	if v := lineageRoleSourceViolation(validRoles, withRoleName); v == "" {
		t.Fatal("判据漏报：lineage_sources.go 硬编码角色名应触发门禁失败")
	}

	// 反例 3：缺少 Dot 派工账本拓扑源。
	missingDotSource := strings.ReplaceAll(validSource, "DotPointers.Authorize", "noop")
	if v := lineageRoleSourceViolation(validRoles, missingDotSource); v == "" {
		t.Fatal("判据漏报：缺少 DotPointers.Authorize 拓扑源应触发门禁失败")
	}
}
