package application_test

import (
	"encoding/json"
	"go/ast"
	"go/build"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"testing"

	"github.com/RedHuang-0622/seelex/application"
)

// applicationBudget 是 Application 结构的可审计预算。预算只允许下调；
// 方法集与直接依赖白名单分开保存，避免“删一个、加一个”的净零漂移。
//
// 2026-11-08 例外登记（assembly_production_line_limit 6813→6820，下调里程碑见下）：
// +4 行来自未提交的上下文用量面板工作（context_usage_view_port.go 等），
// +3 行来自 split 身份贯通的契约必需参数（assembly/host_turn.go 的 clientMsgIDs）。
// 回收里程碑：context_usage_view_port.go 归并进 viewstate 领域包、host_turn 注释
// 进一步收紧时，本预算必须随之下调——归零命令：go test ./application/ -run TestApplicationArchitectureBudget。
//
// 2026-12-03 例外登记（assembly_production_line_limit 6856→6898）：急停语义重构
// 新增用户可见能力（队列两阶段 + 子代理暂停）。判据已下沉到
// application/conversation/stop.go，装配层只保留一个导出入口（Service.StopTurnFor）、
// 一份 StopApplication 装配与一行读数；再回收需要 StopTurnFor 的会话解析也搬进
// 会话域（视图会话解析下沉后，本预算必须随之下调）。
//
// 2026-12-04 例外登记（assembly_production_line_limit 6898→7000，用户裁决放宽）：
// 当前实际 6904 行，超出的 6 行来自 service_assembler_applications.go 的在途改动。
// 口径复核：本预算统计的是 application/assembly **整包生产 Go 文件行数之和**
// （productionSize 遍历目录求和），不是单文件上限——单文件拆分仍由 MEMORY.md
// 「单文件 >500 行且职责混合」的判据约束，不因本预算放宽而放松。
// 回收里程碑：装配层继续下沉时本预算必须随之下调——归零命令：
// go test ./application/ -run TestApplicationArchitectureBudget。
//
// 2026-12-09 显式登记（ServiceMethodCount 5→6，方法集 +SessionInputIndex）：
// 该方法是 session.input_index（v32 分屏导航读面）的 Service 入口，装配实现在
// assembly/service_assembler_session_query.go；登记即“显式更新预算”，不是放宽——
// 其它方法一个不动，后续删除该方法时必须同步删掉 testdata/service_methods.txt
// 的对应行并下调 ServiceMethodCount。
//
// 2026-12-11 例外登记（assembly_production_file_limit 52→53，
// assembly_production_line_limit 7000→7128，assembly_component_field_limit 66→67，
// assembly_test_line_limit / assembly_all_test_line_limit 93→150）：
// 会话状态点（未读 / 模型原因失败）的 F4 后端把注入面与投影集中到
// assembly/service_session_status.go（新增 1 个生产文件、当前实测 7128 行），
// 并由 serviceComponents 新增 sessionStatus 一字段；同批新增的
// service_session_status_test.go 把装配层测试实测推到 150 行。
// 预算按实测值顶格登记、无余量。
// 回收里程碑：该投影下沉进 viewstate/sessionstatus 领域包后，本预算必须随之下调——
// 归零命令：go test ./application/ -run TestApplicationArchitectureBudget。
//
// 2026-12-27 例外登记（assembly_production_line_limit 7128→7157，
// assembly_test_line_limit / assembly_all_test_line_limit 150→290，v0.2.0 实测顶格无余量）：
// commit 95fb1510 在 host_turn.go 新增 startHostTurnWhenIdle（避免后台回合与 host.deliver
// 并发误报 ErrHostTurnBusy）、在 command.go 新增 resolveMemoryCommand（/memory 回退兼容
// 旧 DreamCommand），并新增 command_test.go（140 行）。
// 回收里程碑：将 startHostTurnWhenIdle 与 command 回归测试随职责下沉后同步下调。
type applicationBudget struct {
	ServiceMethodCount                  int      `json:"service_method_count"`
	AssemblyInternalDependencyLimit     int      `json:"assembly_internal_dependency_limit"`
	AssemblyProductionFileLimit         int      `json:"assembly_production_file_limit"`
	AssemblyProductionLineLimit         int      `json:"assembly_production_line_limit"`
	AssemblyComponentFieldLimit         int      `json:"assembly_component_field_limit"`
	AssemblyCapabilityAssertionLimit    int      `json:"assembly_capability_assertion_limit"`
	AssemblyTestFileLimit               int      `json:"assembly_test_file_limit"`
	AssemblyTestLineLimit               int      `json:"assembly_test_line_limit"`
	AssemblyAllTestFileLimit            int      `json:"assembly_all_test_file_limit"`
	AssemblyAllTestLineLimit            int      `json:"assembly_all_test_line_limit"`
	AllowedAssemblyInternalDependencies []string `json:"allowed_assembly_internal_dependencies"`
}

func TestApplicationArchitectureBudget(t *testing.T) {
	applicationDir := sourceApplicationDir(t)
	var budget applicationBudget
	readJSON(t, filepath.Join(applicationDir, "testdata", "application_budget.json"), &budget)

	wantMethods := readLines(t, filepath.Join(applicationDir, "testdata", "service_methods.txt"))
	gotMethods := exportedServiceMethods()
	bothEmpty := len(gotMethods) == 0 && len(wantMethods) == 0
	if !bothEmpty && !reflect.DeepEqual(gotMethods, wantMethods) {
		t.Fatalf("Service 公开方法集漂移（必须显式更新预算；允许减少，不允许静默新增）:\n got=%v\nwant=%v", gotMethods, wantMethods)
	}
	if len(gotMethods) != budget.ServiceMethodCount {
		t.Fatalf("Service 方法预算 = %d，实际 = %d", budget.ServiceMethodCount, len(gotMethods))
	}

	gotDeps := directInternalDependencies(t, filepath.Join(applicationDir, "assembly"))
	if len(gotDeps) > budget.AssemblyInternalDependencyLimit {
		t.Fatalf("application/assembly 直接内部依赖 = %d，预算 = %d:\n%s",
			len(gotDeps), budget.AssemblyInternalDependencyLimit, strings.Join(gotDeps, "\n"))
	}
	allowed := make(map[string]bool, len(budget.AllowedAssemblyInternalDependencies))
	for _, dependency := range budget.AllowedAssemblyInternalDependencies {
		allowed[dependency] = true
	}
	for _, dependency := range gotDeps {
		if !allowed[dependency] {
			t.Fatalf("application/assembly 新增未登记的直接内部依赖：%s", dependency)
		}
	}

	productionFiles, productionLines := productionSize(t, filepath.Join(applicationDir, "assembly"))
	if productionFiles > budget.AssemblyProductionFileLimit {
		t.Fatalf("application/assembly 生产 Go 文件 = %d，预算 = %d：包提取必须减少或显式收紧预算",
			productionFiles, budget.AssemblyProductionFileLimit)
	}
	if productionLines > budget.AssemblyProductionLineLimit {
		t.Fatalf("application/assembly 生产代码 = %d 行，预算 = %d：装配层规模只能保持或收紧",
			productionLines, budget.AssemblyProductionLineLimit)
	}

	componentFields := serviceComponentFieldCount(t, filepath.Join(applicationDir, "assembly"))
	if componentFields > budget.AssemblyComponentFieldLimit {
		t.Fatalf("serviceComponents 字段 = %d，预算 = %d：组件图只能保持或收紧",
			componentFields, budget.AssemblyComponentFieldLimit)
	}

	assertions := capabilityAssertionLocations(t, filepath.Join(applicationDir, "assembly"))
	if len(assertions) > budget.AssemblyCapabilityAssertionLimit {
		t.Fatalf("application/assembly 类型断言 = %d，预算 = %d：可选断言把能力缺失降级成静默回退，只许下降:\n%s",
			len(assertions), budget.AssemblyCapabilityAssertionLimit, strings.Join(assertions, "\n"))
	}

	testFiles, testLines := testSize(t, filepath.Join(applicationDir, "assembly"))
	allTestFiles, allTestLines := allTestSize(t, filepath.Join(applicationDir, "assembly"))
	t.Logf(
		"assembly budget metrics: production=%d files/%d lines, default-tests=%d files/%d lines, all-tests=%d files/%d lines, components=%d, assertions=%d",
		productionFiles, productionLines, testFiles, testLines,
		allTestFiles, allTestLines, componentFields, len(assertions),
	)
	if testFiles > budget.AssemblyTestFileLimit {
		t.Fatalf("application/assembly 测试 Go 文件 = %d，预算 = %d：测试应合并或迁 owner 包",
			testFiles, budget.AssemblyTestFileLimit)
	}
	if testLines > budget.AssemblyTestLineLimit {
		t.Fatalf("application/assembly 测试代码 = %d 行，预算 = %d：测试规模只能保持或收紧",
			testLines, budget.AssemblyTestLineLimit)
	}
	if allTestFiles > budget.AssemblyAllTestFileLimit {
		t.Fatalf("application/assembly 全部测试 Go 文件（含 extended）= %d，预算 = %d：测试目录密度只能下降",
			allTestFiles, budget.AssemblyAllTestFileLimit)
	}
	if allTestLines > budget.AssemblyAllTestLineLimit {
		t.Fatalf("application/assembly 全部测试代码（含 extended）= %d 行，预算 = %d：测试目录密度只能下降",
			allTestLines, budget.AssemblyAllTestLineLimit)
	}
}

func sourceApplicationDir(t *testing.T) string {
	t.Helper()
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("无法定位预算测试源码")
	}
	return filepath.Dir(file)
}

func readJSON(t *testing.T, path string, target any) {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("读取 %s: %v", path, err)
	}
	if err := json.Unmarshal(raw, target); err != nil {
		t.Fatalf("解析 %s: %v", path, err)
	}
}

func readLines(t *testing.T, path string) []string {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("读取 %s: %v", path, err)
	}
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" {
		return []string{}
	}
	lines := strings.Split(trimmed, "\n")
	for index := range lines {
		lines[index] = strings.TrimSpace(lines[index])
	}
	sort.Strings(lines)
	return lines
}

func exportedServiceMethods() []string {
	serviceType := reflect.TypeOf((*application.Service)(nil))
	names := make([]string, 0, serviceType.NumMethod())
	for index := 0; index < serviceType.NumMethod(); index++ {
		names = append(names, serviceType.Method(index).Name)
	}
	sort.Strings(names)
	return names
}

func directInternalDependencies(t *testing.T, packageDir string) []string {
	t.Helper()
	entries, err := os.ReadDir(packageDir)
	if err != nil {
		t.Fatalf("读取 %s: %v", packageDir, err)
	}
	dependencies := make(map[string]bool)
	fileSet := token.NewFileSet()
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(fileSet, filepath.Join(packageDir, name), nil, parser.ImportsOnly)
		if err != nil {
			t.Fatalf("解析 %s: %v", name, err)
		}
		for _, imported := range file.Imports {
			path, err := strconv.Unquote(imported.Path.Value)
			if err != nil {
				t.Fatalf("解析 %s 的 import %s: %v", name, imported.Path.Value, err)
			}
			if isApplicationInternalDependency(path) {
				dependencies[path] = true
			}
		}
	}
	result := make([]string, 0, len(dependencies))
	for dependency := range dependencies {
		result = append(result, dependency)
	}
	sort.Strings(result)
	return result
}

func isApplicationInternalDependency(path string) bool {
	const prefix = "github.com/RedHuang-0622/seelex/"
	if !strings.HasPrefix(path, prefix) {
		return false
	}
	relative := strings.TrimPrefix(path, prefix)
	return relative == "store" ||
		strings.HasPrefix(relative, "store/") ||
		strings.HasPrefix(relative, "backend/") ||
		strings.HasPrefix(relative, "middle/")
}

func productionSize(t *testing.T, packageDir string) (files, lines int) {
	t.Helper()
	entries, err := os.ReadDir(packageDir)
	if err != nil {
		t.Fatalf("读取 %s: %v", packageDir, err)
	}
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		files++
		raw, err := os.ReadFile(filepath.Join(packageDir, name))
		if err != nil {
			t.Fatalf("读取 %s: %v", name, err)
		}
		lines += sourceLineCount(raw)
	}
	return files, lines
}

func testSize(t *testing.T, packageDir string) (files, lines int) {
	t.Helper()
	entries, err := os.ReadDir(packageDir)
	if err != nil {
		t.Fatalf("读取 %s: %v", packageDir, err)
	}
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || !strings.HasSuffix(name, "_test.go") {
			continue
		}
		matched, err := build.Default.MatchFile(packageDir, name)
		if err != nil {
			t.Fatalf("匹配默认测试构建约束 %s: %v", name, err)
		}
		if !matched {
			continue
		}
		files++
		raw, err := os.ReadFile(filepath.Join(packageDir, name))
		if err != nil {
			t.Fatalf("读取 %s: %v", name, err)
		}
		lines += sourceLineCount(raw)
	}
	return files, lines
}

func allTestSize(t *testing.T, packageDir string) (files, lines int) {
	t.Helper()
	entries, err := os.ReadDir(packageDir)
	if err != nil {
		t.Fatalf("读取 %s: %v", packageDir, err)
	}
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || !strings.HasSuffix(name, "_test.go") {
			continue
		}
		files++
		raw, err := os.ReadFile(filepath.Join(packageDir, name))
		if err != nil {
			t.Fatalf("读取 %s: %v", name, err)
		}
		lines += sourceLineCount(raw)
	}
	return files, lines
}

func serviceComponentFieldCount(t *testing.T, packageDir string) int {
	t.Helper()
	file, err := parser.ParseFile(
		token.NewFileSet(),
		filepath.Join(packageDir, "service_components.go"),
		nil,
		0,
	)
	if err != nil {
		t.Fatalf("解析 serviceComponents: %v", err)
	}
	for _, declaration := range file.Decls {
		general, ok := declaration.(*ast.GenDecl)
		if !ok || general.Tok != token.TYPE {
			continue
		}
		for _, specification := range general.Specs {
			typeSpec, ok := specification.(*ast.TypeSpec)
			if !ok || typeSpec.Name.Name != "serviceComponents" {
				continue
			}
			structure, ok := typeSpec.Type.(*ast.StructType)
			if !ok {
				t.Fatal("serviceComponents is not a struct")
			}
			count := 0
			for _, field := range structure.Fields.List {
				count += len(field.Names)
			}
			return count
		}
	}
	t.Fatal("serviceComponents type not found")
	return 0
}

// capabilityAssertionLocations 列出 application/assembly 生产代码里的全部类型断言
// （file:line）。这类断言把"能力缺失"降级成静默回退，因此数量只允许下降。
func capabilityAssertionLocations(t *testing.T, packageDir string) []string {
	t.Helper()
	entries, err := os.ReadDir(packageDir)
	if err != nil {
		t.Fatalf("读取 %s: %v", packageDir, err)
	}
	fileSet := token.NewFileSet()
	locations := make([]string, 0, 8)
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(fileSet, filepath.Join(packageDir, name), nil, 0)
		if err != nil {
			t.Fatalf("解析 %s: %v", name, err)
		}
		ast.Inspect(file, func(node ast.Node) bool {
			if _, ok := node.(*ast.TypeAssertExpr); !ok {
				return true
			}
			locations = append(locations, name+":"+strconv.Itoa(fileSet.Position(node.Pos()).Line))
			return true
		})
	}
	sort.Strings(locations)
	return locations
}

func sourceLineCount(raw []byte) int {
	if len(raw) == 0 {
		return 0
	}
	lines := strings.Count(string(raw), "\n")
	if raw[len(raw)-1] != '\n' {
		lines++
	}
	return lines
}

func TestQueryImplementationsAvoidSharedWriteLockAndServiceField(t *testing.T) {
	applicationDir := sourceApplicationDir(t)
	queries := []struct {
		path     string
		typeName string
	}{
		{
			path:     filepath.Join(applicationDir, "session", "query", "application.go"),
			typeName: "Application",
		},
		{
			path:     filepath.Join(applicationDir, "history", "application.go"),
			typeName: "Application",
		},
	}
	for _, query := range queries {
		file, err := parser.ParseFile(token.NewFileSet(), query.path, nil, 0)
		if err != nil {
			t.Fatalf("解析查询实现 %s: %v", query.path, err)
		}
		ast.Inspect(file, func(node ast.Node) bool {
			selector, ok := node.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			identifier, ok := selector.X.(*ast.Ident)
			if ok && identifier.Name == "ViewMu" && selector.Sel.Name == "Lock" {
				t.Errorf("%s 在查询路径获取了共享写锁 ViewMu.Lock", filepath.Base(query.path))
			}
			return true
		})
		ast.Inspect(file, func(node ast.Node) bool {
			declaration, ok := node.(*ast.TypeSpec)
			if !ok || declaration.Name.Name != query.typeName {
				return true
			}
			structure, ok := declaration.Type.(*ast.StructType)
			if !ok {
				return true
			}
			for _, field := range structure.Fields.List {
				ast.Inspect(field.Type, func(nested ast.Node) bool {
					identifier, ok := nested.(*ast.Ident)
					if ok && identifier.Name == "Service" {
						t.Errorf("%s 持有完整 Service 门面", declaration.Name.Name)
					}
					return true
				})
			}
			return true
		})
	}
}
