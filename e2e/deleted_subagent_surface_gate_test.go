package e2e

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// deleted_subagent_surface_gate_test.go —— B10a/B10b 退役面零引用门禁（2026-12-13）。
//
// 判据（先红后绿）：
//  1. 旧子代理工具面、fork 执行编排、派发端口在生产源码里零引用；
//  2. `backend/tool/fork`、`application/workstream` 目录与
//     `internal/host/workstream_ports.go` 文件不存在；
//  3. `bs-*` 子代理作业句柄命名不再被生产代码铸出或消费；
//  4. B10b：`backend/multiagent/**`、`backend/tool/node` 整目录不存在（旧
//     agent-team 进程内执行面整体下线）；
//  5. B10b：进程内子代理树/恢复/fork/策略与 teamwork 执行面标识符在
//     backend/application/boot/internal/kernel 生产源码里零引用。
//
// 扫描范围刻意排除：
//   - `_test.go`：测试可以保留历史名，直到随实现一起删除；
//   - `contract/`、`store/`：冻结层（wire 类型与存储兼容常量由 B10c/B10d 处理）；
//   - `e2e/`：本文件自身要写出这些标识符；
//   - `docs/`、`gui/`、`tui/`：文档与前端另有批次。
//
// `bteam-*` 不在此门禁内：teamwork 的 wire 面要到 B10c/B10d 才删除。

var deletedSubagentMarkers = []string{
	"subagents_dispatch",
	"subagents_list",
	"subagents_output",
	"subagents_send",
	"subagents_settle",
	"subagents_kill",
	"subagents_close",
	"subagent_dispatch",
	"subagent_message",
	"subagent_context",
	"subagent_items",
	"subagent_accept",
	"subagent_fail",
	"subagent_recover",
	"workstream",
	// B10b：进程内子代理树/恢复/fork/策略与 teamwork 执行面。
	"NodeSessionConversation",
	"NodeContextSnapshot",
	"NodeToolResult",
	"NodeWorktreeInfoFor",
	"SubscribeSubagentLive",
	"SubagentLiveHistoryPage",
	"SubAgentTree",
	"SubagentTreeEvents",
	"ClearSubagentTree",
	"RestoreSubagentAnchors",
	"SubagentAnchorScheduler",
	"ListSubagentRecovery",
	"ResumeInterruptedSubagents",
	"ResumeSubagent",
	"ForkSubagents",
	"SetSubagentParentRepairer",
	"DrainSubagentContexts",
	"SetSubagentPolicy",
	"TeamworkBackend",
	"goal_plan",
}

var deletedAgentTeamDirs = []string{
	"backend/multiagent",
	"backend/tool/node",
}

var subagentHandleNamespace = regexp.MustCompile(`\bbs-[0-9]`)

var deletedSubagentMarkerPatterns = func() []*regexp.Regexp {
	patterns := make([]*regexp.Regexp, 0, len(deletedSubagentMarkers))
	for _, marker := range deletedSubagentMarkers {
		patterns = append(patterns, regexp.MustCompile(`\b`+regexp.QuoteMeta(marker)+`\b`))
	}
	return patterns
}()

func TestDeletedSubagentSurfaceIsGone(t *testing.T) {
	root := repoRoot()

	for _, dir := range []string{"backend/tool/fork", "application/workstream"} {
		if info, err := os.Stat(filepath.Join(root, filepath.FromSlash(dir))); err == nil && info.IsDir() {
			t.Errorf("%s 目录仍然存在：B10a 已删除该实现，不得保留空壳或转发层", dir)
		}
	}
	if info, err := os.Stat(filepath.Join(root, "internal", "host", "workstream_ports.go")); err == nil && !info.IsDir() {
		t.Errorf("internal/host/workstream_ports.go 仍然存在：派发端口已随 workstream 一起删除")
	}
	for _, dir := range deletedAgentTeamDirs {
		if info, err := os.Stat(filepath.Join(root, filepath.FromSlash(dir))); err == nil && info.IsDir() {
			t.Errorf("%s 目录仍然存在：B10b 已删除旧 agent-team 进程内执行面，不得保留空壳或转发层", dir)
		}
	}

	skipDirs := map[string]bool{
		filepath.Join(root, ".git"):     true,
		filepath.Join(root, "contract"): true,
		filepath.Join(root, "store"):    true,
		filepath.Join(root, "e2e"):      true,
		filepath.Join(root, "docs"):     true,
		filepath.Join(root, "gui"):      true,
		filepath.Join(root, "tui"):      true,
	}
	scanRoots := []string{"backend", "application", "boot", "internal", "kernel"}

	for _, scanRoot := range scanRoots {
		dir := filepath.Join(root, scanRoot)
		err := filepath.Walk(dir, func(path string, info os.FileInfo, walkErr error) error {
			if walkErr != nil {
				return walkErr
			}
			if info.IsDir() {
				if skipDirs[path] {
					return filepath.SkipDir
				}
				return nil
			}
			if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return nil
			}
			raw, readErr := os.ReadFile(path)
			if readErr != nil {
				return readErr
			}
			text := string(raw)
			relative, _ := filepath.Rel(root, path)
			for index, pattern := range deletedSubagentMarkerPatterns {
				if pattern.MatchString(text) {
					t.Errorf("%s 仍引用已退役标识符 %q：B10a 要求生产源码零引用", filepath.ToSlash(relative), deletedSubagentMarkers[index])
				}
			}
			if subagentHandleNamespace.MatchString(text) {
				t.Errorf("%s 仍在铸出/消费 bs-* 子代理作业句柄：该作业表随 subagents_* 工具一起退役", filepath.ToSlash(relative))
			}
			return nil
		})
		if err != nil {
			t.Fatalf("扫描 %s: %v", scanRoot, err)
		}
	}
}

// ============================================================================
// B10e：store/workunit 与 backend/workunit 退役执行面/记录存储零引用门禁
// ============================================================================

var b10eDeletedFiles = []string{
	"store/workunit/store.go",
	"store/workunit/session_store.go",
	"store/workunit/subsession.go",
	"store/workunit_roots.go",
	"backend/workunit/lifecycle.go",
	"backend/workunit/merge_retry.go",
	"backend/workunit/recovery.go",
	"backend/workunit/session.go",
	"store/stack_subagent_test.go",
}

var b10eRetiredStoreWorkunitMarkers = []string{
	"UnitRecord",
	"SubsessionStamp",
	"ErrNotFound",
	"SessionStore",
	"NewSessionStore",
	"SessionRootResolver",
	"NewWriter",
	"MarkTerminal",
}

var b10eRetiredBackendWorkunitMarkers = []string{
	"KindTeammate",
	"NormalizeKind",
	"AtTeamClose",
	"SceneFace",
	"UnitFace",
	"RecordFace",
	"Lifecycle",
	"NewHost",
	"SubsessionSpawner",
	"SubsessionLivenessPort",
	"SubsessionSpawnRequest",
	"SubsessionReadback",
	"SessionLedger",
	"RecoveryStrategy",
	"RestoreUnits",
	"ResumeNotes",
	"RecoveryNote",
	"UnitReader",
	"ProgressOf",
	"EncodeStages",
	"DecodeStages",
}

var b10eRetiredStoreRootMarkers = []string{
	"WorkUnitSessionRoots",
	"NewWorkUnitSessionRoots",
	"registerSubagent",
	"updateSubagentStatus",
	"readSubagents",
	"newSubagentSession",
}

var b10eRetiredSessiondMarkers = []string{
	"WorkUnits",
	"openWorkUnitSessionStore",
	"KindTeammate",
}

func compileWordMarkers(markers []string) []*regexp.Regexp {
	patterns := make([]*regexp.Regexp, 0, len(markers))
	for _, marker := range markers {
		patterns = append(patterns, regexp.MustCompile(`\b`+regexp.QuoteMeta(marker)+`\b`))
	}
	return patterns
}

var (
	b10eStoreWorkunitPatterns   = compileWordMarkers(b10eRetiredStoreWorkunitMarkers)
	b10eBackendWorkunitPatterns = compileWordMarkers(b10eRetiredBackendWorkunitMarkers)
	b10eStoreRootPatterns       = compileWordMarkers(b10eRetiredStoreRootMarkers)
	b10eSessiondPatterns        = compileWordMarkers(b10eRetiredSessiondMarkers)
)

func retiredWorkunitExecutionSurfaceViolations(root string) []string {
	var violations []string
	for _, rel := range b10eDeletedFiles {
		if info, err := os.Stat(filepath.Join(root, filepath.FromSlash(rel))); err == nil && !info.IsDir() {
			violations = append(violations, rel+" 仍然存在：B10e 要求删除该旧执行面/单元记录文件")
		}
	}

	scanDir := func(relDir string, markers []string, patterns []*regexp.Regexp, forbiddenImports []string) {
		dir := filepath.Join(root, filepath.FromSlash(relDir))
		entries, err := os.ReadDir(dir)
		if err != nil {
			if os.IsNotExist(err) {
				return
			}
			violations = append(violations, "读取 "+relDir+" 失败："+err.Error())
			return
		}
		for _, entry := range entries {
			name := entry.Name()
			if entry.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
				continue
			}
			raw, readErr := os.ReadFile(filepath.Join(dir, name))
			if readErr != nil {
				violations = append(violations, "读取 "+relDir+"/"+name+" 失败："+readErr.Error())
				continue
			}
			text := string(raw)
			relPath := relDir + "/" + name
			for _, imp := range forbiddenImports {
				if strings.Contains(text, `"`+imp+`"`) {
					violations = append(violations, relPath+" 仍 import 已解耦包 "+imp)
				}
			}
			for i, pattern := range patterns {
				if pattern.MatchString(text) {
					violations = append(violations, relPath+" 仍引用退役执行面符号 "+markers[i])
				}
			}
		}
	}

	scanDir("store/workunit", b10eRetiredStoreWorkunitMarkers, b10eStoreWorkunitPatterns, []string{
		"github.com/RedHuang-0622/seelex/store/root",
		"github.com/RedHuang-0622/Seele/types",
	})
	scanDir("backend/workunit", b10eRetiredBackendWorkunitMarkers, b10eBackendWorkunitPatterns, []string{
		"github.com/RedHuang-0622/seelex/store/workunit",
		"github.com/RedHuang-0622/seelex/contract/dto",
	})
	scanDir("store", b10eRetiredStoreRootMarkers, b10eStoreRootPatterns, nil)
	scanDir("boot/sessiondapp", b10eRetiredSessiondMarkers, b10eSessiondPatterns, []string{
		"github.com/RedHuang-0622/seelex/store/workunit",
	})

	return violations
}

// TestRetiredWorkunitExecutionSurfaceIsGone 钉住 B10e 判据：
// store/workunit、backend/workunit、store 根包与 boot/sessiondapp 中仅服务
// 旧执行面/单元记录存储的接口、实现与文件全部归零。
func TestRetiredWorkunitExecutionSurfaceIsGone(t *testing.T) {
	if violations := retiredWorkunitExecutionSurfaceViolations(repoRoot()); len(violations) > 0 {
		t.Fatal(strings.Join(violations, "\n"))
	}
}

// TestRetiredWorkunitExecutionSurfaceNegativeControl 阴性对照：
// 证明 B10e 门禁能捕获残留文件、已解耦 import 与退役符号。
func TestRetiredWorkunitExecutionSurfaceNegativeControl(t *testing.T) {
	cases := []struct {
		name    string
		relPath string
		content string
	}{
		{
			name:    "deleted-file-reappears",
			relPath: "store/workunit/store.go",
			content: "package workunit\n",
		},
		{
			name:    "store-workunit-retired-symbol",
			relPath: "store/workunit/record.go",
			content: "package workunit\ntype UnitRecord struct{}\n",
		},
		{
			name:    "backend-workunit-imports-store-workunit",
			relPath: "backend/workunit/progress.go",
			content: "package workunit\nimport _ \"github.com/RedHuang-0622/seelex/store/workunit\"\n",
		},
		{
			name:    "backend-workunit-retired-symbol",
			relPath: "backend/workunit/ports.go",
			content: "package workunit\ntype SubsessionSpawner interface{}\n",
		},
		{
			name:    "store-root-retired-symbol",
			relPath: "store/fork_store.go",
			content: "package store\nfunc (s *storeEngine) registerSubagent() {}\n",
		},
		{
			name:    "sessiondapp-imports-store-workunit",
			relPath: "boot/sessiondapp/runtime.go",
			content: "package sessiondapp\nimport _ \"github.com/RedHuang-0622/seelex/store/workunit\"\n",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			target := filepath.Join(root, filepath.FromSlash(tc.relPath))
			if err := os.MkdirAll(filepath.Dir(target), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(target, []byte(tc.content), 0o600); err != nil {
				t.Fatal(err)
			}
			if v := retiredWorkunitExecutionSurfaceViolations(root); len(v) == 0 {
				t.Fatalf("判据漏报：%s 应判违规", tc.name)
			}
		})
	}
}
