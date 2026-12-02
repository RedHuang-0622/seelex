package sessiondapp

import (
	"context"
	"os"
	"strings"
	"testing"

	frameworktools "github.com/RedHuang-0622/Seele/tools"
	toolreg "github.com/RedHuang-0622/seelex/backend/tool/registry"
)

// sessiond_dot_session_test.go —— D8 的判据（docs/arch/dots-v2-session-centric-im.md
// §3.2 D8 / §6 复跑表 / S15 的 M0 部分）：
//
//  1. **角色面**：`--role=dot-session` 是合法装配角色（与 role=session 的 master 形态
//     同一套 spec 校验，但它是独立的进程身份）；
//  2. **白名单判据**：Dot 纯管家的工具白名单里零代码读写/终端工具
//     （read_file / write_file / edit_file / bash 族 / glob / grep_search / computer_*）；
//  3. **物理拔手原语**：白名单过滤作用在**真实注册表**上后，注册表里连这些工具的
//     定义都不存在（不是"注册了但不可见"——可见性收窄防不住 provider 直读）。

// dotStewardForbiddenTools 是"Dot 本体绝不管代码"的禁运清单（S15：100% 不含）。
var dotStewardForbiddenTools = []string{
	"read_file", "write_file", "edit_file",
	"bash", "bash_bg", "read_batch", "bg_manage",
	"glob", "grep_search",
	"computer_click", "computer_type", "computer_screenshot",
	"fork_subagents", "subagent_dispatch",
	"project_refresh", "show_files", "taskadd",
}

func TestDotSessiondProcessIsolationAndCodeToolStripping(t *testing.T) {
	// ① 角色面：--role=dot-session + Dot master spec 是合法装配。
	specPath := writeSpec(t, `{
	  "role_name": "atlas",
	  "plugins": ["atlas"],
	  "system_prompt": "你是 atlas，纯聊天管家",
	  "execution": {"surface": "hub", "session_id": "s-dot-1"},
	  "dot": {"id": "dot-1", "name": "atlas"}
	}`)
	opts := SessiondOptions{Version: "test", Role: SessiondRoleDotSession, SpecPath: specPath}
	wiring, err := resolveTeammateWiring(opts)
	if err != nil {
		t.Fatalf("--role=dot-session 的 master spec 应被接受: %v", err)
	}
	if !wiring.IsMaster() || wiring.Dot.ID != "dot-1" {
		t.Fatalf("dot-session 装配未识别出 Dot 身份：%+v", wiring.Dot)
	}
	normalized, err := normalizeSessiond(mergeTeammateWiring(opts, wiring))
	if err != nil {
		t.Fatalf("--role=dot-session 应通过 normalizeSessiond: %v", err)
	}
	if normalized.Role != SessiondRoleDotSession {
		t.Fatalf("角色被改写：%q", normalized.Role)
	}

	// ② 白名单判据：管家白名单零禁运工具。
	whitelist := DotStewardToolWhitelist()
	for _, name := range dotStewardForbiddenTools {
		if _, ok := whitelist[name]; ok {
			t.Fatalf("Dot 管家白名单混入禁运工具 %q（Dot 本体不看代码/不跑命令）", name)
		}
	}
	for _, required := range []string{"im_send", "media_parse", "memory_write"} {
		if _, ok := whitelist[required]; !ok {
			t.Fatalf("Dot 管家白名单缺基础管家工具 %q", required)
		}
	}

	// ③ 物理拔手原语：真实注册表上执行白名单保留后，禁运工具连定义都不存在。
	state := &toolreg.RegistryState{Registry: frameworktools.NewRegistry()}
	for _, name := range append(append([]string{}, dotStewardForbiddenTools...),
		"im_send", "media_parse", "memory_write", "get_time") {
		state.AddInline(name, "test stub "+name, map[string]interface{}{"type": "object"}, func(_ context.Context, _ string) (string, error) { return "", nil })
	}
	removed := state.RetainInlineTools(func(name string) bool {
		_, ok := whitelist[name]
		return ok
	})
	remaining := map[string]bool{}
	for _, tool := range state.Registry.Tools() {
		remaining[tool.Function.Name] = true
	}
	for _, name := range dotStewardForbiddenTools {
		if remaining[name] {
			t.Fatalf("物理拔手后注册表仍残留 %q（D8：注册面必须零代码工具）", name)
		}
	}
	if !remaining["im_send"] || !remaining["memory_write"] {
		t.Fatalf("物理拔手误删管家工具：im_send=%v memory_write=%v（removed=%v）",
			remaining["im_send"], remaining["memory_write"], removed)
	}

	// ④ 构建产物门禁：seelex-dot-sessiond 是独立第五产物（薄壳入口 ./infra/dot-sessiond）。
	script, err := os.ReadFile("../../scripts/build-dev.sh")
	if err != nil {
		t.Fatalf("读构建脚本: %v", err)
	}
	for _, token := range []string{"seelex-dot-sessiond.exe", "./infra/dot-sessiond"} {
		if !strings.Contains(string(script), token) {
			t.Fatalf("scripts/build-dev.sh 缺少 seelex-dot-sessiond 产物令牌 %q", token)
		}
	}

	// ⑤ 禁运非内联 provider 门禁：jobs_manage 不在纯管家白名单中，且 applyDotStewardToolWhitelist 显式卸载 seele_jobs。
	if _, ok := whitelist["jobs_manage"]; ok {
		t.Fatalf("Dot 管家白名单不得包含 jobs_manage")
	}
}
