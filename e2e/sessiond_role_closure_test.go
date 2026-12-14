package e2e

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

const (
	sessiondEntryPkg    = "./infra/sessiond"
	dotSessiondEntryPkg = "./infra/dot-sessiond"
)

func seelexDepsSet(t *testing.T, pkg string) map[string]struct{} {
	t.Helper()
	deps := goListDependencies(t, pkg)
	set := make(map[string]struct{}, len(deps))
	for _, dep := range deps {
		if strings.HasPrefix(dep, seelexModulePrefix) {
			set[dep] = struct{}{}
		}
	}
	return set
}

// TestDotClosureExcludesEngineeringToolPackages 是 D9 的链接级判据：
// infra/dot-sessiond 的 go list -deps 不得链接工程工具包（computer / search / websearch / schedule / agentprofile）。
func TestDotClosureExcludesEngineeringToolPackages(t *testing.T) {
	dotDeps := seelexDepsSet(t, dotSessiondEntryPkg)
	forbidden := []string{
		"github.com/RedHuang-0622/seelex/backend/tool/computer",
		"github.com/RedHuang-0622/seelex/backend/tool/search",
		"github.com/RedHuang-0622/seelex/backend/tool/websearch",
		"github.com/RedHuang-0622/seelex/backend/tool/schedule",
		"github.com/RedHuang-0622/seelex/backend/engine/agentprofile",
	}
	for _, pkg := range forbidden {
		if _, ok := dotDeps[pkg]; ok {
			t.Errorf("dot-sessiond 闭包仍链接工程包 %s（D9：裁剪未到链接级）", pkg)
		}
	}
}

// TestDotSessiondClosureIsStrictlySmallerThanSessiond 是 D2 / E2 的链接级判据：
// 两入口的 Seelex 闭包必须出现对称差，且 dot-sessiond 的 Seelex 闭包包数严格小于 sessiond。
func TestDotSessiondClosureIsStrictlySmallerThanSessiond(t *testing.T) {
	sessiondDeps := seelexDepsSet(t, sessiondEntryPkg)
	dotDeps := seelexDepsSet(t, dotSessiondEntryPkg)

	var onlySessiond, onlyDot []string
	for pkg := range sessiondDeps {
		if _, ok := dotDeps[pkg]; !ok {
			onlySessiond = append(onlySessiond, pkg)
		}
	}
	for pkg := range dotDeps {
		if _, ok := sessiondDeps[pkg]; !ok {
			onlyDot = append(onlyDot, pkg)
		}
	}
	sort.Strings(onlySessiond)
	sort.Strings(onlyDot)
	t.Logf("seelex closure: sessiond=%d, dot-sessiond=%d", len(sessiondDeps), len(dotDeps))
	t.Logf("only-in-sessiond (%d): %v", len(onlySessiond), onlySessiond)
	t.Logf("only-in-dot (%d): %v", len(onlyDot), onlyDot)

	if len(onlySessiond) <= 1 {
		t.Errorf("only-in-sessiond 仅有 %d 个包（除入口自身外无工程包差异）：%v", len(onlySessiond), onlySessiond)
	}
	if len(onlyDot) <= 1 {
		t.Errorf("only-in-dot 仅有 %d 个包（除入口自身外无 dot 专属包差异）：%v", len(onlyDot), onlyDot)
	}
	if len(dotDeps) >= len(sessiondDeps) {
		t.Errorf("dot-sessiond Seelex 闭包包数 %d 未严格小于 sessiond %d", len(dotDeps), len(sessiondDeps))
	}
}

// TestDotClosureYAMLAndGrpcAreRoleInvariant 是 D10 的反承诺守卫：
// 钉住 yaml.v3 在两入口中同时存在（角色无关），并确认 grpc 在两入口中同样保持角色无关
// （2026-12-15 复核：双入口均已不再引入 google.golang.org/grpc，维持对称一致）。
func TestDotClosureYAMLAndGrpcAreRoleInvariant(t *testing.T) {
	hasGRPCByEntry := make(map[string]bool, 2)
	for _, entry := range []string{sessiondEntryPkg, dotSessiondEntryPkg} {
		deps := goListDependencies(t, entry)
		var hasYAML, hasGRPC bool
		for _, dep := range deps {
			if strings.Contains(dep, "yaml.v3") {
				hasYAML = true
			}
			if strings.HasPrefix(dep, "google.golang.org/grpc") {
				hasGRPC = true
			}
		}
		if !hasYAML {
			t.Errorf("%s 闭包不再含 yaml.v3（D10 反承诺前提已变，需复核）", entry)
		}
		hasGRPCByEntry[entry] = hasGRPC
	}
	if hasGRPCByEntry[sessiondEntryPkg] != hasGRPCByEntry[dotSessiondEntryPkg] {
		t.Errorf("google.golang.org/grpc 在双入口中不再角色无关：sessiond=%v dot-sessiond=%v",
			hasGRPCByEntry[sessiondEntryPkg], hasGRPCByEntry[dotSessiondEntryPkg])
	}
}

// TestHubInvokeHasNoSessionTypeFilter 是 D11 的反承诺守卫：
// 钉住 application/hub/server 的 invoke 路由没有任何按宿主角色/会话类型的过滤，
// 因此宿主侧必须对被裁方法显式返回 NotProvided，不得指望 hub 兜底。
func TestHubInvokeHasNoSessionTypeFilter(t *testing.T) {
	root := repositoryRoot(t)
	hostInvoke := readText(t, filepath.Join(root, "application", "hub", "server", "host_invoke.go"))
	for _, token := range []string{"RoleDotSession", "dot-session", "SessiondRole", "hostRole"} {
		if strings.Contains(hostInvoke, token) {
			t.Errorf("host_invoke.go 出现了角色过滤词 %q：D11 假设已失效，必须重评 plan §2.4.6", token)
		}
	}
}

// TestKnownReadbackGapsLedger 是 D1b 的台账 + 反孤立门禁：
// Q4 裁决 read_tool_result 等 5 个回读工具暂不补注册，台账必须存在、非空、覆盖 5 名且证据文件真实存在。
func TestKnownReadbackGapsLedger(t *testing.T) {
	root := repositoryRoot(t)
	ledgerPath := filepath.Join(root, "e2e", "testdata", "known_readback_gaps.json")
	raw, err := os.ReadFile(ledgerPath)
	if err != nil {
		t.Fatalf("读取回读工具缺口台账失败（D1b）：%v", err)
	}
	var ledger struct {
		Decision string `json:"decision"`
		Gaps     []struct {
			Tool     string   `json:"tool"`
			Evidence []string `json:"evidence"`
		} `json:"gaps"`
	}
	if err := json.Unmarshal(raw, &ledger); err != nil {
		t.Fatalf("解析 %s 失败：%v", ledgerPath, err)
	}
	if strings.TrimSpace(ledger.Decision) == "" {
		t.Errorf("台账缺少 decision 字段")
	}
	wantTools := map[string]bool{
		"read_tool_result":     false,
		"read_plan":            false,
		"read_compressed_turn": false,
		"search_history":       false,
		"compact_context":      false,
	}
	for _, gap := range ledger.Gaps {
		if _, ok := wantTools[gap.Tool]; ok {
			wantTools[gap.Tool] = true
		}
		if len(gap.Evidence) == 0 {
			t.Errorf("台账条目 %q 缺少 evidence", gap.Tool)
		}
		for _, ev := range gap.Evidence {
			filePart := strings.SplitN(ev, ":", 2)[0]
			if _, statErr := os.Stat(filepath.Join(root, filepath.FromSlash(filePart))); statErr != nil {
				t.Errorf("台账条目 %q 的证据文件 %q 不存在（反孤立）：%v", gap.Tool, filePart, statErr)
			}
		}
	}
	for tool, seen := range wantTools {
		if !seen {
			t.Errorf("台账漏登记回读工具 %q", tool)
		}
	}
}
