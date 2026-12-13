package e2e

import (
	"context"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	toolreg "github.com/RedHuang-0622/seelex/backend/tool/registry"
	"github.com/RedHuang-0622/seelex/boot/shared"
)

// 本文件是 docs/2026-12-12-child-session-management/plan.md §5.2「新增 lint 与结构门禁」
// 的落点，每条门禁带阴性对照（先证明判据会红，再拿它守仓库）。

const (
	// pointerJudgmentChainName 是会话指针管辖权判定链的函数名（全仓唯一）。
	pointerJudgmentChainName = "AuthorizePointerOp"
	// pointerKernelDir 是指针核所在的目录（相对仓库根）：状态与操作词表、
	// Normalize、FoldPointers 与判定链的唯一实现。
	pointerKernelDir = "store/pointer"
)

// pointerJudgmentChainViolation 是判据本体：func AuthorizePointerOp 在 root 下的
// Go 源文件里恰好有一处顶层定义，且落在指针核目录。返回空串表示合规，否则返回
// 人可读的违规说明。只认顶层自由函数：方法与调用点都不算定义。
func pointerJudgmentChainViolation(root string, paths []string) string {
	var found []string
	for _, path := range paths {
		parsed, err := parser.ParseFile(token.NewFileSet(), path, nil, 0)
		if err != nil {
			continue
		}
		for _, decl := range parsed.Decls {
			function, ok := decl.(*ast.FuncDecl)
			if !ok || function.Recv != nil || function.Name.Name != pointerJudgmentChainName {
				continue
			}
			rel, err := filepath.Rel(root, path)
			if err != nil {
				continue
			}
			found = append(found, filepath.ToSlash(rel))
		}
	}
	sort.Strings(found)
	if len(found) != 1 {
		return "func " + pointerJudgmentChainName + " 必须只有一处定义，实测 " +
			strconv.Itoa(len(found)) + " 处：" + strings.Join(found, ", ")
	}
	if filepath.ToSlash(filepath.Dir(found[0])) != pointerKernelDir {
		return "func " + pointerJudgmentChainName + " 的唯一实现必须位于 " + pointerKernelDir +
			"，实测位于 " + found[0]
	}
	return ""
}

// TestPointerJudgmentChainIsSingle 钉判据（plan §5.2 第 1 条）：
// AuthorizePointerOp 的函数定义全仓只有一处，且在指针核 store/pointer。
func TestPointerJudgmentChainIsSingle(t *testing.T) {
	if violation := pointerJudgmentChainViolation(repoRoot(), repoGoSourceFiles(t)); violation != "" {
		t.Errorf("%s\n同一条判定链不许有第二份（AGENTS §8.3、plan §0「一条判定链」）："+
			"Dot 会话指针与会话指针共用指针核这一份。", violation)
	}
}

// TestPointerJudgmentChainDetectorCatchesCopies 是阴性对照：证明上面那条门禁的判据
// 真的会红——零处（只剩调用点）、两处、一处但在别的包，三种形状都必须被点名；
// 合规形状（指针核一处定义 + 调用点）必须放行。
func TestPointerJudgmentChainDetectorCatchesCopies(t *testing.T) {
	const definition = "package sample\n\nfunc " + pointerJudgmentChainName + "() error { return nil }\n"
	const call = "package sample\n\nfunc use() error { return " + pointerJudgmentChainName + "() }\n"
	cases := []struct {
		name    string
		files   map[string]string // 相对路径 → 源码
		wantBad bool
	}{
		{
			name:    "zero-definitions-only-call-sites",
			files:   map[string]string{"store/dot/pointer_store.go": call},
			wantBad: true,
		},
		{
			name: "single-definition-in-kernel",
			files: map[string]string{
				pointerKernelDir + "/pointer.go":  definition,
				"store/dot/pointer_store.go":      call,
				"boot/hubapp/hub_dot_sessions.go": call,
			},
			wantBad: false,
		},
		{
			name: "kernel-plus-copy",
			files: map[string]string{
				pointerKernelDir + "/pointer.go": definition,
				"store/dot/pointer.go":           definition,
			},
			wantBad: true,
		},
		{
			name:    "single-definition-outside-kernel",
			files:   map[string]string{"store/dot/pointer.go": definition},
			wantBad: true,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			var paths []string
			for rel, source := range tc.files {
				path := filepath.Join(root, filepath.FromSlash(rel))
				if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, []byte(source), 0o600); err != nil {
					t.Fatal(err)
				}
				paths = append(paths, path)
			}
			violation := pointerJudgmentChainViolation(root, paths)
			if tc.wantBad && violation == "" {
				t.Fatalf("判据漏报：这组文件应当被判定为违规")
			}
			if !tc.wantBad && violation != "" {
				t.Fatalf("判据误报：合规形状被判为违规：%s", violation)
			}
		})
	}
}

// ============================================================================
// §5.2 第 2 条：TestChildToolsFollowRoleAssembly
// RegisterChildSessionTools 为真的角色装配后恰含六个工具；其余角色不装配下级会话工具。
// ============================================================================

type gateStubChildSessions struct{}

func (gateStubChildSessions) Spawn(context.Context, toolreg.SpawnRequest) (toolreg.ChildSession, error) {
	return toolreg.ChildSession{}, nil
}
func (gateStubChildSessions) Send(context.Context, string, string) error { return nil }
func (gateStubChildSessions) List(context.Context) ([]toolreg.ChildSession, error) {
	return nil, nil
}
func (gateStubChildSessions) Output(context.Context, string, time.Duration) (toolreg.ChildSessionOutput, error) {
	return toolreg.ChildSessionOutput{}, nil
}
func (gateStubChildSessions) Stop(context.Context, string) error  { return nil }
func (gateStubChildSessions) Close(context.Context, string) error { return nil }

func assembleRoleChildTools(table shared.RoleAssembly) map[string]bool {
	registered := map[string]bool{}
	deps := toolreg.Deps{
		RegisterTool: func(name, _ string, _ map[string]interface{}, _ func(context.Context, string) (string, error)) {
			registered[name] = true
		},
		AsyncExecEnabled:          true,
		RegisterChildSessionTools: table.RegisterChildSessionTools,
	}
	if table.RegisterChildSessionTools {
		deps.ChildSessions = gateStubChildSessions{}
	}
	router := toolreg.NewRouter(deps)
	if table.RegisterChildSessionTools {
		router.RegisterJobVerbTools()
		router.RegisterChildSessionTools()
	}
	return registered
}

func childToolsRoleViolation(tables []shared.RoleAssembly) string {
	wantSix := []string{"session_spawn", "job_list", "job_output", "job_send", "job_kill", "job_close"}
	for _, table := range tables {
		tools := assembleRoleChildTools(table)
		if table.RegisterChildSessionTools {
			if table.NestingGate {
				return "角色 " + table.Role + " 同时开启 RegisterChildSessionTools 与 NestingGate"
			}
			for _, name := range wantSix {
				if !tools[name] {
					return "角色 " + table.Role + " 装配后缺少工具 " + name
				}
			}
			if len(tools) != len(wantSix) {
				return "角色 " + table.Role + " 装配的工具数应恰为 6，实得 " + strconv.Itoa(len(tools))
			}
		} else {
			for _, name := range wantSix {
				if tools[name] {
					return "角色 " + table.Role + " 关闭了 RegisterChildSessionTools，却注册了 " + name
				}
			}
		}
	}
	return ""
}

// TestChildToolsFollowRoleAssembly 钉判据（plan §5.2 第 2 条）。
func TestChildToolsFollowRoleAssembly(t *testing.T) {
	var tables []shared.RoleAssembly
	for _, role := range shared.RoleAssemblyRoles() {
		table, ok := shared.RoleAssemblyFor(role)
		if !ok {
			t.Fatalf("RoleAssemblyFor(%q) 返回 false", role)
		}
		tables = append(tables, table)
	}
	if violation := childToolsRoleViolation(tables); violation != "" {
		t.Fatal(violation)
	}
}

// TestChildToolsFollowRoleAssemblyNegativeControl 阴性对照：嵌套闸门与下级工具同时打开必红。
func TestChildToolsFollowRoleAssemblyNegativeControl(t *testing.T) {
	bad := []shared.RoleAssembly{{Role: "subsession", NestingGate: true, RegisterChildSessionTools: true}}
	if v := childToolsRoleViolation(bad); v == "" {
		t.Fatal("判据漏报：NestingGate=true 且 RegisterChildSessionTools=true 应判违规")
	}
}

// ============================================================================
// §5.2 第 3 条：TestJobContractHasOneTable
// backend/tool/registry 源码里不再有跨表拒绝子代理句柄的判据。
// ============================================================================

func jobContractOneTableViolation(root string, paths []string) string {
	forbiddenLiterals := map[string]bool{
		"bs-":                true,
		"bteam-":             true,
		"subagents_kill":     true,
		"subagents_close":    true,
		"subagents_dispatch": true,
	}
	for _, path := range paths {
		rel, err := filepath.Rel(root, path)
		if err != nil {
			continue
		}
		slash := filepath.ToSlash(rel)
		if !strings.HasPrefix(slash, "backend/tool/registry/") || strings.HasSuffix(slash, "_test.go") {
			continue
		}
		if filepath.Base(slash) == "job_subagent.go" {
			return "发现已退役的旧子代理作业表文件：" + slash
		}
		parsed, parseErr := parser.ParseFile(token.NewFileSet(), path, nil, 0)
		if parseErr != nil {
			continue
		}
		var hit string
		ast.Inspect(parsed, func(n ast.Node) bool {
			lit, ok := n.(*ast.BasicLit)
			if !ok || lit.Kind != token.STRING {
				return true
			}
			unquoted, uerr := strconv.Unquote(lit.Value)
			if uerr != nil {
				return true
			}
			for forbidden := range forbiddenLiterals {
				if unquoted == forbidden || strings.Contains(unquoted, forbidden) {
					hit = forbidden
					return false
				}
			}
			return true
		})
		if hit != "" {
			return slash + " 仍残留跨表拒绝/旧子代理字面量：" + strconv.Quote(hit)
		}
	}
	return ""
}

// TestJobContractHasOneTable 钉判据（plan §5.2 第 3 条）。
func TestJobContractHasOneTable(t *testing.T) {
	if violation := jobContractOneTableViolation(repoRoot(), repoGoSourceFiles(t)); violation != "" {
		t.Fatal(violation)
	}
}

// TestJobContractHasOneTableNegativeControl 阴性对照。
func TestJobContractHasOneTableNegativeControl(t *testing.T) {
	root := t.TempDir()
	badFile := filepath.Join(root, "backend", "tool", "registry", "job_verbs.go")
	if err := os.MkdirAll(filepath.Dir(badFile), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(badFile, []byte("package registry\nvar x = \"bs-\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if v := jobContractOneTableViolation(root, []string{badFile}); v == "" {
		t.Fatal("判据漏报：registry 源码中重新引入 \"bs-\" 跨表字面量应判违规")
	}
}

// ============================================================================
// §5.2 第 6 条：TestHubWritesNoSessionContent
// application/hub 与 boot/hubapp 不直接写任何会话目录内容头（关闭时拓扑表回写与
// D11 显式 fork 落盘除外）。
// ============================================================================

func hubWritesNoSessionContentViolation(root string, paths []string) string {
	forbiddenCalls := []string{
		"UpdateGuide(",
		"WriteHead(",
		"AppendMessage(",
		"WriteTranscript(",
		"WriteSubsessionRecord(",
	}
	for _, path := range paths {
		rel, err := filepath.Rel(root, path)
		if err != nil {
			continue
		}
		slash := filepath.ToSlash(rel)
		if !strings.HasPrefix(slash, "application/hub/") && !strings.HasPrefix(slash, "boot/hubapp/") {
			continue
		}
		raw, readErr := os.ReadFile(path)
		if readErr != nil {
			continue
		}
		content := string(raw)
		for _, call := range forbiddenCalls {
			if strings.Contains(content, call) {
				return slash + " 直接调用会话内容写接口 " + call + "（违反 hub 不写会话内容纪律）"
			}
		}
	}
	return ""
}

// TestHubWritesNoSessionContent 钉判据（plan §5.2 第 6 条）。
func TestHubWritesNoSessionContent(t *testing.T) {
	if violation := hubWritesNoSessionContentViolation(repoRoot(), repoGoSourceFiles(t)); violation != "" {
		t.Fatal(violation)
	}
}

// TestHubWritesNoSessionContentNegativeControl 阴性对照。
func TestHubWritesNoSessionContentNegativeControl(t *testing.T) {
	root := t.TempDir()
	badFile := filepath.Join(root, "application", "hub", "server", "bad_write.go")
	if err := os.MkdirAll(filepath.Dir(badFile), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(badFile, []byte("package server\nfunc f() { _ = UpdateGuide() }\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if v := hubWritesNoSessionContentViolation(root, []string{badFile}); v == "" {
		t.Fatal("判据漏报：hub 源码直接调用 UpdateGuide 应判违规")
	}
}

// ============================================================================
// §5.2 第 8 条：TestMilestonesLiveInTheTopologyTable
// 里程碑类型定义只出现在拓扑表/契约/窄端口包里；goal_milestone 不依赖任何计划前置。
// ============================================================================

func milestonesTopologyViolation(root string, paths []string) string {
	allowedDirs := map[string]bool{
		"contract/dto":          true,
		"store/sessiontopology": true,
		"backend/tool/registry": true,
	}
	foundTool := false
	for _, path := range paths {
		rel, err := filepath.Rel(root, path)
		if err != nil {
			continue
		}
		slash := filepath.ToSlash(rel)
		dir := filepath.ToSlash(filepath.Dir(slash))
		parsed, parseErr := parser.ParseFile(token.NewFileSet(), path, nil, 0)
		if parseErr != nil {
			continue
		}
		for _, decl := range parsed.Decls {
			gen, ok := decl.(*ast.GenDecl)
			if !ok || gen.Tok != token.TYPE {
				continue
			}
			for _, spec := range gen.Specs {
				ts, ok := spec.(*ast.TypeSpec)
				if !ok {
					continue
				}
				if _, isInterface := ts.Type.(*ast.InterfaceType); isInterface {
					continue
				}
				if ast.IsExported(ts.Name.Name) && strings.Contains(ts.Name.Name, "Milestone") && !allowedDirs[dir] {
					return "里程碑类型 " + ts.Name.Name + " 定义在允许目录之外：" + slash
				}
			}
		}
		if slash == "backend/tool/registry/milestones.go" {
			foundTool = true
			for _, imp := range parsed.Imports {
				if strings.Contains(imp.Path.Value, "teamwork") {
					return slash + " 不得 import teamwork 包"
				}
			}
			var badRef string
			ast.Inspect(parsed, func(n ast.Node) bool {
				ident, ok := n.(*ast.Ident)
				if ok && strings.Contains(strings.ToLower(ident.Name), "teamwork") {
					badRef = ident.Name
					return false
				}
				return true
			})
			if badRef != "" {
				return slash + " 不得引用 teamwork 标识符：" + badRef
			}
		}
	}
	if !foundTool {
		return "缺少 backend/tool/registry/milestones.go（goal_milestone 注册单点）"
	}
	return ""
}

// TestMilestonesLiveInTheTopologyTable 钉判据（plan §5.2 第 8 条）。
func TestMilestonesLiveInTheTopologyTable(t *testing.T) {
	if violation := milestonesTopologyViolation(repoRoot(), repoGoSourceFiles(t)); violation != "" {
		t.Fatal(violation)
	}
}

// TestMilestonesLiveInTheTopologyTableNegativeControl 阴性对照。
func TestMilestonesLiveInTheTopologyTableNegativeControl(t *testing.T) {
	root := t.TempDir()
	toolFile := filepath.Join(root, "backend", "tool", "registry", "milestones.go")
	badFile := filepath.Join(root, "application", "goal", "extra_milestone.go")
	for _, f := range []struct {
		p, s string
	}{
		{toolFile, "package registry\n"},
		{badFile, "package goal\ntype RogueMilestone struct{}\n"},
	} {
		if err := os.MkdirAll(filepath.Dir(f.p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(f.p, []byte(f.s), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if v := milestonesTopologyViolation(root, []string{toolFile, badFile}); v == "" {
		t.Fatal("判据漏报：在非拓扑表/契约目录定义 Milestone 类型应判违规")
	}
}

// ============================================================================
// §5.2 第 9 条：TestPendingStatusIsDerivedFromGraph
// pending 只由图索引推导；Residency.Reasons 不再由进程内子会话计数产出 subsession_alive。
// ============================================================================

func pendingDerivedFromGraphViolation(residencySrc, lineageSrc string) string {
	// 1. 解析 residency.go 的 Reasons 方法，确认其体内不再出现 BusyReasonSubsessionAlive。
	parsed, err := parser.ParseFile(token.NewFileSet(), "residency.go", residencySrc, 0)
	if err != nil {
		return "解析 residency.go 失败：" + err.Error()
	}
	foundReasons := false
	for _, decl := range parsed.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || fn.Name.Name != "Reasons" {
			continue
		}
		foundReasons = true
		var bad bool
		ast.Inspect(fn.Body, func(n ast.Node) bool {
			sel, ok := n.(*ast.SelectorExpr)
			if ok && sel.Sel.Name == "BusyReasonSubsessionAlive" {
				bad = true
				return false
			}
			return true
		})
		if bad {
			return "Residency.Reasons 仍在产出 BusyReasonSubsessionAlive（必须改为由 hub 图索引推导）"
		}
	}
	if !foundReasons {
		return "residency.go 中未找到 Reasons 方法"
	}
	// 2. 确认 lineage_sources.go 的 runningChildrenOf 通过图索引 ChildrenOf 推导。
	if !strings.Contains(lineageSrc, "func (s *Server) runningChildrenOf(") ||
		!strings.Contains(lineageSrc, "Graph.ChildrenOf(") {
		return "lineage_sources.go 必须通过 Graph.ChildrenOf 推导 runningChildrenOf"
	}
	return ""
}

// TestPendingStatusIsDerivedFromGraph 钉判据（plan §5.2 第 9 条）。
func TestPendingStatusIsDerivedFromGraph(t *testing.T) {
	residencyPath := filepath.Join(repoRoot(), "application", "hub", "units", "sessionunit", "residency.go")
	lineagePath := filepath.Join(repoRoot(), "application", "hub", "server", "lineage_sources.go")
	resRaw, err := os.ReadFile(residencyPath)
	if err != nil {
		t.Fatalf("读取 %s 失败：%v", residencyPath, err)
	}
	linRaw, err := os.ReadFile(lineagePath)
	if err != nil {
		t.Fatalf("读取 %s 失败：%v", lineagePath, err)
	}
	if violation := pendingDerivedFromGraphViolation(string(resRaw), string(linRaw)); violation != "" {
		t.Fatal(violation)
	}
}

// TestPendingStatusIsDerivedFromGraphNegativeControl 阴性对照：Residency.Reasons 若恢复
// 产出 BusyReasonSubsessionAlive，门禁必须变红。
func TestPendingStatusIsDerivedFromGraphNegativeControl(t *testing.T) {
	const badResidency = `package sessionunit
func (r *Residency) Reasons() {
	_ = contracthub.BusyReasonSubsessionAlive
}
`
	const goodLineage = `package server
func (s *Server) runningChildrenOf(id string) []string {
	_ = s.opts.Graph.ChildrenOf(id)
	return nil
}
`
	if v := pendingDerivedFromGraphViolation(badResidency, goodLineage); v == "" {
		t.Fatal("判据漏报：Residency.Reasons 产出 BusyReasonSubsessionAlive 应判违规")
	}
}

// ============================================================================
// §5.2 第 4 条：TestSessiondDoesNotSpawnChildren
// boot/sessiondapp 生产代码不再有起 seelex-sessiond 子进程的派生器，也不向 hub 发
// host.subsession.spawn 等已退役子会话协议方法。
// ============================================================================

func sessiondDoesNotSpawnChildrenViolation(root string, paths []string) string {
	forbiddenMethods := []string{
		"host.subsession.spawn",
		"host.subsession.spawned",
		"host.subsession.progress",
		"host.subsession.reclaim",
		"execution.subagent_detail",
	}
	for _, path := range paths {
		rel, err := filepath.Rel(root, path)
		if err != nil {
			continue
		}
		slash := filepath.ToSlash(rel)
		if !strings.HasPrefix(slash, "boot/sessiondapp/") || strings.HasSuffix(slash, "_test.go") {
			continue
		}
		parsed, parseErr := parser.ParseFile(token.NewFileSet(), path, nil, 0)
		if parseErr != nil {
			continue
		}
		for _, imp := range parsed.Imports {
			if imp.Path.Value == `"os/exec"` {
				return slash + " 不得 import os/exec（sessiond 不再派生子进程）"
			}
		}
		var hit string
		ast.Inspect(parsed, func(n ast.Node) bool {
			lit, ok := n.(*ast.BasicLit)
			if !ok || lit.Kind != token.STRING {
				return true
			}
			unquoted, uerr := strconv.Unquote(lit.Value)
			if uerr != nil {
				return true
			}
			if unquoted == "seelex-sessiond" || unquoted == "seelex-sessiond.exe" {
				hit = unquoted
				return false
			}
			for _, forbidden := range forbiddenMethods {
				if strings.Contains(unquoted, forbidden) {
					hit = forbidden
					return false
				}
			}
			return true
		})
		if hit != "" {
			return slash + " 仍残留子会话派生/旧协议字面量：" + strconv.Quote(hit)
		}
	}
	return ""
}

// TestSessiondDoesNotSpawnChildren 钉判据（plan §5.2 第 4 条）。
func TestSessiondDoesNotSpawnChildren(t *testing.T) {
	if violation := sessiondDoesNotSpawnChildrenViolation(repoRoot(), repoGoSourceFiles(t)); violation != "" {
		t.Fatal(violation)
	}
}

// TestSessiondDoesNotSpawnChildrenNegativeControl 阴性对照。
func TestSessiondDoesNotSpawnChildrenNegativeControl(t *testing.T) {
	cases := []struct {
		name string
		src  string
	}{
		{
			name: "imports-os-exec",
			src:  "package sessiondapp\nimport _ \"os/exec\"\n",
		},
		{
			name: "references-seelex-sessiond",
			src:  "package sessiondapp\nvar bin = \"seelex-sessiond\"\n",
		},
		{
			name: "sends-host-subsession-spawn",
			src:  "package sessiondapp\nvar m = \"host.subsession.spawn\"\n",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			badFile := filepath.Join(root, "boot", "sessiondapp", "bad_spawn.go")
			if err := os.MkdirAll(filepath.Dir(badFile), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(badFile, []byte(tc.src), 0o600); err != nil {
				t.Fatal(err)
			}
			if v := sessiondDoesNotSpawnChildrenViolation(root, []string{badFile}); v == "" {
				t.Fatalf("判据漏报：%s 应判违规", tc.name)
			}
		})
	}
}

// ============================================================================
// §5.2 第 7 条：TestTeamworkIsGone
// backend/multiagent/teamwork 与 store/teamwork 目录不存在；
// AssembleTeamwork 字段已从 boot/shared/role_assembly.go 删除。
// ============================================================================

func teamworkIsGoneViolation(root string, roleAssemblyPath string) string {
	for _, dir := range []string{"backend/multiagent/teamwork", "store/teamwork"} {
		if info, err := os.Stat(filepath.Join(root, filepath.FromSlash(dir))); err == nil && info.IsDir() {
			return dir + " 目录仍然存在：teamwork 整包已下线，不得保留空壳或转发目录"
		}
	}
	parsed, err := parser.ParseFile(token.NewFileSet(), roleAssemblyPath, nil, 0)
	if err != nil {
		return "解析 " + roleAssemblyPath + " 失败：" + err.Error()
	}
	for _, decl := range parsed.Decls {
		gen, ok := decl.(*ast.GenDecl)
		if !ok || gen.Tok != token.TYPE {
			continue
		}
		for _, spec := range gen.Specs {
			ts, ok := spec.(*ast.TypeSpec)
			if !ok || ts.Name.Name != "RoleAssembly" {
				continue
			}
			st, ok := ts.Type.(*ast.StructType)
			if !ok || st.Fields == nil {
				continue
			}
			for _, field := range st.Fields.List {
				for _, name := range field.Names {
					if name.Name == "AssembleTeamwork" {
						return "boot/shared/role_assembly.go 的 RoleAssembly 仍包含 AssembleTeamwork 字段"
					}
				}
			}
		}
	}
	return ""
}

// TestTeamworkIsGone 钉判据（plan §5.2 第 7 条）。
func TestTeamworkIsGone(t *testing.T) {
	root := repoRoot()
	roleAssemblyPath := filepath.Join(root, "boot", "shared", "role_assembly.go")
	if violation := teamworkIsGoneViolation(root, roleAssemblyPath); violation != "" {
		t.Fatal(violation)
	}
	if _, ok := reflect.TypeOf(shared.RoleAssembly{}).FieldByName("AssembleTeamwork"); ok {
		t.Fatal("shared.RoleAssembly 仍包含 AssembleTeamwork 反射字段")
	}
}

// TestTeamworkIsGoneNegativeControl 阴性对照：任一目录存在或装配表复现 AssembleTeamwork 均必红。
func TestTeamworkIsGoneNegativeControl(t *testing.T) {
	cases := []struct {
		name      string
		createDir string
		roleSrc   string
	}{
		{
			name:      "backend-multiagent-teamwork-exists",
			createDir: "backend/multiagent/teamwork",
			roleSrc:   "package shared\ntype RoleAssembly struct { Role string }\n",
		},
		{
			name:      "store-teamwork-exists",
			createDir: "store/teamwork",
			roleSrc:   "package shared\ntype RoleAssembly struct { Role string }\n",
		},
		{
			name:    "assemble-teamwork-field-exists",
			roleSrc: "package shared\ntype RoleAssembly struct { AssembleTeamwork bool }\n",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			if tc.createDir != "" {
				if err := os.MkdirAll(filepath.Join(root, filepath.FromSlash(tc.createDir)), 0o700); err != nil {
					t.Fatal(err)
				}
			}
			rolePath := filepath.Join(root, "boot", "shared", "role_assembly.go")
			if err := os.MkdirAll(filepath.Dir(rolePath), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(rolePath, []byte(tc.roleSrc), 0o600); err != nil {
				t.Fatal(err)
			}
			if v := teamworkIsGoneViolation(root, rolePath); v == "" {
				t.Fatalf("判据漏报：%s 应判违规", tc.name)
			}
		})
	}
}

// ============================================================================
// §5.2 第 5 条：TestRetiredDispatchSymbolsDoNotGrow
// 登记 subagents_dispatch、bs-、bteam-、SubAgentTree、runtime.subagent_tree，
// 在非测试 Go 源码里零引用（只降不升）。
// ============================================================================

var retiredDispatchPatterns = []struct {
	marker  string
	cap     int
	pattern *regexp.Regexp
}{
	{marker: "subagents_dispatch", cap: 0, pattern: regexp.MustCompile(`\bsubagents_dispatch\b`)},
	{marker: "bs-", cap: 0, pattern: regexp.MustCompile(`\bbs-`)},
	{marker: "bteam-", cap: 0, pattern: regexp.MustCompile(`\bbteam-`)},
	{marker: "runtime.subagent_tree", cap: 0, pattern: regexp.MustCompile(`runtime\.subagent_tree|\bsubagent_tree\b`)},
}

func countRetiredDispatchSymbols(root string, paths []string) map[string][]string {
	hits := make(map[string][]string, len(retiredDispatchPatterns)+1)
	for _, path := range paths {
		rel, err := filepath.Rel(root, path)
		if err != nil {
			continue
		}
		slash := filepath.ToSlash(rel)
		if strings.HasSuffix(slash, "_test.go") || strings.HasPrefix(slash, "e2e/") {
			continue
		}
		parsed, parseErr := parser.ParseFile(token.NewFileSet(), path, nil, 0)
		if parseErr != nil {
			continue
		}
		ast.Inspect(parsed, func(n ast.Node) bool {
			switch node := n.(type) {
			case *ast.Ident:
				if node.Name == "SubAgentTree" {
					hits["SubAgentTree"] = append(hits["SubAgentTree"], slash)
				}
			case *ast.BasicLit:
				if node.Kind != token.STRING {
					return true
				}
				unquoted, uerr := strconv.Unquote(node.Value)
				if uerr != nil {
					return true
				}
				for _, entry := range retiredDispatchPatterns {
					if entry.pattern.MatchString(unquoted) {
						hits[entry.marker] = append(hits[entry.marker], slash)
					}
				}
			}
			return true
		})
	}
	return hits
}

func retiredDispatchSymbolsViolation(root string, paths []string) string {
	hits := countRetiredDispatchSymbols(root, paths)
	var violations []string
	check := func(marker string, capLimit int) {
		found := hits[marker]
		if len(found) > capLimit {
			violations = append(violations, fmt.Sprintf("%q 出现 %d 次（上限 %d）：%s",
				marker, len(found), capLimit, strings.Join(found, ", ")))
		}
	}
	check("SubAgentTree", 0)
	for _, entry := range retiredDispatchPatterns {
		check(entry.marker, entry.cap)
	}
	return strings.Join(violations, "\n")
}

// TestRetiredDispatchSymbolsDoNotGrow 钉判据（plan §5.2 第 5 条）。
func TestRetiredDispatchSymbolsDoNotGrow(t *testing.T) {
	if violation := retiredDispatchSymbolsViolation(repoRoot(), repoGoSourceFiles(t)); violation != "" {
		t.Fatal(violation)
	}
}

// TestRetiredDispatchSymbolsDoNotGrowNegativeControl 阴性对照：重新引入任一退役符号必红。
func TestRetiredDispatchSymbolsDoNotGrowNegativeControl(t *testing.T) {
	cases := []struct {
		name string
		src  string
	}{
		{name: "subagents_dispatch", src: "package p\nvar x = \"subagents_dispatch\"\n"},
		{name: "bs-prefix", src: "package p\nvar x = \"bs-1\"\n"},
		{name: "bteam-prefix", src: "package p\nvar x = \"bteam-7\"\n"},
		{name: "SubAgentTree", src: "package p\ntype S struct{ SubAgentTree []int }\n"},
		{name: "runtime.subagent_tree", src: "package p\nvar x = \"runtime.subagent_tree\"\n"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			badFile := filepath.Join(root, "application", "bad.go")
			if err := os.MkdirAll(filepath.Dir(badFile), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(badFile, []byte(tc.src), 0o600); err != nil {
				t.Fatal(err)
			}
			if v := retiredDispatchSymbolsViolation(root, []string{badFile}); v == "" {
				t.Fatalf("判据漏报：%s 应判违规", tc.name)
			}
		})
	}
}
