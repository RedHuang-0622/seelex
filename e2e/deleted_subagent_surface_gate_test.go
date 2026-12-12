package e2e

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// deleted_subagent_surface_gate_test.go —— B10a 退役面零引用门禁（2026-12-13）。
//
// 判据（先红后绿）：
//  1. 旧子代理工具面、fork 执行编排、派发端口在生产源码里零引用；
//  2. `backend/tool/fork`、`application/workstream` 目录与
//     `internal/host/workstream_ports.go` 文件不存在；
//  3. `bs-*` 子代理作业句柄命名不再被生产代码铸出或消费。
//
// 扫描范围刻意排除：
//   - `_test.go`：测试可以保留历史名，直到随实现一起删除；
//   - `contract/`、`store/`：本批禁止触碰的冻结层（其中的兼容常量与注释由后续批次处理）；
//   - `e2e/`：本文件自身要写出这些标识符；
//   - `docs/`、`gui/`、`tui/`：文档与前端另有批次。
//
// `bteam-*` 不在此门禁内：teamwork 整包要到 B10b 才删除，本批只删 subagent 面。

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

	skipDirs := map[string]bool{
		filepath.Join(root, ".git"):                  true,
		filepath.Join(root, "contract"):              true,
		filepath.Join(root, "store"):                 true,
		filepath.Join(root, "e2e"):                   true,
		filepath.Join(root, "backend", "multiagent"): true, // teamwork/subagent 整包留到 B10b 删除
		filepath.Join(root, "docs"):                  true,
		filepath.Join(root, "gui"):                   true,
		filepath.Join(root, "tui"):                   true,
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
