package contract_test

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

// runtimeAssemblyInventory 冻结 backend/engine/assemble 每个生产文件的迁移归属。
// 新增文件必须先在这里声明它最终属于 runtime 生命周期、能力适配、Application
// process manager 还是 WorkUnit/Teamwork 用例，防止 assemble 继续无界生长。
var runtimeAssemblyInventory = map[string]string{
	"events_unified.go":              "wiring/runtime",
	"review_files.go":                "wiring/runtime",
	"runtime.go":                     "wiring/runtime",
	"runtime_account.go":             "wiring/runtime",
	"runtime_adapters.go":            "wiring/runtime",
	"runtime_async.go":               "wiring/runtime",
	"runtime_build.go":               "wiring/runtime",
	"runtime_bundle.go":              "wiring/runtime",
	"runtime_compaction_index.go":    "wiring/runtime",
	"runtime_context.go":             "wiring/runtime",
	"runtime_deps.go":                "wiring/runtime",
	"runtime_direct_tool.go":         "wiring/runtime",
	"runtime_history.go":             "wiring/runtime",
	"runtime_live_events.go":         "wiring/runtime",
	"runtime_mcp.go":                 "wiring/runtime",
	"runtime_milestones.go":          "wiring/runtime",
	"runtime_permission.go":          "wiring/runtime",
	"runtime_plugin.go":              "wiring/runtime",
	"runtime_plugin_capabilities.go": "wiring/runtime",
	"runtime_plugin_face.go":         "wiring/runtime",
	"runtime_role_prompt.go":         "application/conversation",
	"runtime_schedule.go":            "wiring/runtime",
	"runtime_session.go":             "application/session",
	"runtime_session_release.go":     "application/session",
	"runtime_task.go":                "wiring/runtime",
	"runtime_tool_decl.go":           "wiring/runtime",
	"runtime_tool_epoch.go":          "wiring/runtime",
	"runtime_tools.go":               "wiring/runtime",
	"runtime_visibility.go":          "wiring/runtime",
	"strings.go":                     "wiring/runtime",
}

func TestBM005RuntimeAssemblyProductionFilesAreClassified(t *testing.T) {
	root := repositoryRoot(t)
	var unexpected []string
	for _, relative := range productionGoFiles(t, root) {
		if !strings.HasPrefix(relative, "backend/engine/assemble/") {
			continue
		}
		name := strings.TrimPrefix(relative, "backend/engine/assemble/")
		target, ok := runtimeAssemblyInventory[name]
		if !ok || strings.TrimSpace(target) == "" {
			unexpected = append(unexpected, name)
		}
	}
	sort.Strings(unexpected)
	if len(unexpected) > 0 {
		t.Fatalf("assemble 生产文件未登记迁移归属：\n%s", strings.Join(unexpected, "\n"))
	}
}

func TestBM005DomainPackagesDoNotImportRuntimeAssembly(t *testing.T) {
	root := repositoryRoot(t)
	edges := productionImportEdges(t, root)
	var violations []string
	for _, edge := range append(append([]string(nil), edges.backend...), edges.backendMiddle...) {
		parts := strings.Split(edge, " -> ")
		if len(parts) != 2 || parts[0] == "backend/engine/assemble" {
			continue
		}
		if parts[1] == "backend/engine/assemble" || parts[1] == "wiring/runtime" {
			violations = append(violations, edge)
		}
	}
	sort.Strings(violations)
	if len(violations) > 0 {
		t.Fatalf("领域包反向 import 组合根：\n%s", strings.Join(violations, "\n"))
	}
}

func TestBM005ReviewFilesRegistrationIsOwnedByBoot(t *testing.T) {
	root := repositoryRoot(t)
	read := func(relative string) string {
		t.Helper()
		body, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(relative)))
		if err != nil {
			t.Fatalf("read %s: %v", relative, err)
		}
		return string(body)
	}

	domain := read("backend/tool/review/show_files.go")
	registry := read("boot/sessiondapp/tools.go")
	delegate := read("backend/engine/assemble/review_files.go")
	if !strings.Contains(domain, "func RegisterShowFilesTool(") {
		t.Error("backend/tool/review must own the single ToolRegistrar registration helper")
	}
	// 本用例锁的是「注册归 boot、端口来自 owner 组件」。
	if !strings.Contains(registry, "review.RegisterShowFilesTool(runtime, appassembly.ComponentsFor(app).Admin.Review)") {
		t.Error("boot must call review.RegisterShowFilesTool with the review owner component")
	}
	if strings.Contains(registry, "assemble.RegisterReviewFilesTool(runtime, app)") {
		t.Error("boot still routes show_files registration through the composition package")
	}
	if !strings.Contains(delegate, "review.RegisterShowFilesTool(runtime, port)") {
		t.Error("the legacy assemble path must be a one-line forward to review.RegisterShowFilesTool")
	}
}
