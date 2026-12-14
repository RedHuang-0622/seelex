package e2e

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"

	"github.com/RedHuang-0622/seelex/boot/shared"
)

// host_invoke_method_coverage_gate_test.go —— 调用面方法**登记完整性**门禁。
//
// 它补的是 TestHostInvocationsMatchRoleAssemblyTable 的另一半：那张门禁只保证
// 「表里声明的方法 ⊆ 协议全集」，而协议全集本身是测试里手写的一份清单——
// 新增一个 UnitMethod 常量时只要忘了同时改表和清单，两边一起漏，门禁仍然绿。
//
// 本门禁的判据不依赖任何手写清单：直接解析 application/hub 顶层的
// `UnitMethod* = "..."` 常量，断言**每一个**常量都被至少一张角色装配表登记。
// 未登记 = 内核的 applyRoleInvokeTable 会把它换成显式失败口
// （"本宿主角色不提供 X（角色装配表未登记）"），线上表现为该能力对所有角色不可用。
//
// 确需"协议里有、但任何角色都不提供"的方法，必须在 exemptHostInvokeMethods 里
// 登记并写明理由与删除里程碑；台账只许收缩。
var exemptHostInvokeMethods = map[string]string{}

// TestEveryUnitMethodIsRegisteredInRoleAssembly 钉住登记完整性。
func TestEveryUnitMethodIsRegisteredInRoleAssembly(t *testing.T) {
	declared := stringSet(shared.ProtocolInvokeMethods())
	var missing []string
	for _, method := range unitMethodConstants(t) {
		if _, ok := declared[method]; ok {
			continue
		}
		if reason, exempt := exemptHostInvokeMethods[method]; exempt {
			t.Logf("豁免 %q：%s", method, reason)
			continue
		}
		missing = append(missing, method)
	}
	sort.Strings(missing)
	for _, method := range missing {
		t.Errorf("单元方法 %q 没有被任何角色装配表登记：applyRoleInvokeTable 会把它换成显式失败口，"+
			"线上表现为「本宿主角色不提供 %s（角色装配表未登记）」。"+
			"在 boot/shared/role_assembly.go 的对应表里登记它，或在 exemptHostInvokeMethods 里写明豁免理由与删除里程碑",
			method, method)
	}
	for method := range exemptHostInvokeMethods {
		if _, ok := declared[method]; ok {
			t.Errorf("豁免台账含陈旧条目 %q：它已被角色装配表登记，请删除该条目", method)
		}
	}
}

// TestExemptHostInvokeMethodsLedgerIsEmpty 钉住台账只许收缩（当前为零条）。
func TestExemptHostInvokeMethodsLedgerIsEmpty(t *testing.T) {
	if len(exemptHostInvokeMethods) != 0 {
		t.Errorf("豁免台账有 %d 条（期望 0）：登记完整性的例外只许收缩", len(exemptHostInvokeMethods))
	}
}

// TestUnitMethodScannerSeesKnownConstants 是判据自检：扫描器必须看得到既有常量
// （扫描写错时这条先红，门禁才不会变成永远绿的空转）。
func TestUnitMethodScannerSeesKnownConstants(t *testing.T) {
	found := stringSet(unitMethodConstants(t))
	for _, method := range []string{"queue.commit", "session.snapshot", "settings.apply", "browser.action"} {
		if _, ok := found[method]; !ok {
			t.Errorf("扫描器没找到单元方法常量 %q：门禁判据失效", method)
		}
	}
}

// unitMethodConstants 解析 application/hub 顶层 .go 文件里的
// `UnitMethod* = "字面量"` 常量（不递归子包：子包里的同名常量是转发声明，不是协议面）。
func unitMethodConstants(t *testing.T) []string {
	t.Helper()
	dir := filepath.Join(repoRoot(), "application", "hub")
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("读取 %s: %v", dir, err)
	}
	var methods []string
	seen := map[string]struct{}{}
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".go") {
			continue
		}
		path := filepath.Join(dir, entry.Name())
		parsed, err := parser.ParseFile(token.NewFileSet(), path, nil, 0)
		if err != nil {
			t.Fatalf("解析 %s: %v", path, err)
		}
		for _, declaration := range parsed.Decls {
			gen, ok := declaration.(*ast.GenDecl)
			if !ok || gen.Tok != token.CONST {
				continue
			}
			for _, spec := range gen.Specs {
				value, ok := spec.(*ast.ValueSpec)
				if !ok {
					continue
				}
				for index, name := range value.Names {
					if !strings.HasPrefix(name.Name, "UnitMethod") || index >= len(value.Values) {
						continue
					}
					literal, ok := value.Values[index].(*ast.BasicLit)
					if !ok || literal.Kind != token.STRING {
						continue
					}
					method, err := strconv.Unquote(literal.Value)
					if err != nil {
						t.Fatalf("%s 的 %s 字面量无法解析: %v", path, name.Name, err)
					}
					if _, duplicate := seen[method]; duplicate {
						continue
					}
					seen[method] = struct{}{}
					methods = append(methods, method)
				}
			}
		}
	}
	if len(methods) == 0 {
		t.Fatal("application/hub 顶层没有扫到任何 UnitMethod 常量：扫描判据失效")
	}
	sort.Strings(methods)
	return methods
}
