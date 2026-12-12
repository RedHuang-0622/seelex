package dotsessiondapp

import (
	"bytes"
	"context"
	"github.com/RedHuang-0622/seelex/boot/sessiondapp"
	"github.com/RedHuang-0622/seelex/boot/shared"
	"os"
	"path/filepath"
	"strings"
	"testing"

	frameworktools "github.com/RedHuang-0622/Seele/tools"
	toolreg "github.com/RedHuang-0622/seelex/backend/tool/registry"
	"github.com/RedHuang-0622/seelex/internal/pluginstest"
	storedot "github.com/RedHuang-0622/seelex/store/dot"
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
// B7（plan §4.9 / §6.5 裁决 4、6、16）后 job_list / job_output / job_kill /
// job_close 属于管家与 agent 共用的**下级会话作业面**（端口实现是派工账本），
// 不再随 bash 族一起禁运；它们不是代码执行工具。
var dotStewardForbiddenTools = []string{
	"read_file", "write_file", "edit_file",
	"bash", "bash_bg", "read_batch",
	"glob", "grep_search",
	"computer_click", "computer_type", "computer_screenshot",
	"subagents_dispatch", "subagents_list", "subagents_output", "subagents_send",
	"subagents_settle", "subagents_kill", "subagents_close", "subagent_dispatch",
	"project_refresh", "show_files", "taskadd",
}

func TestDotSessiondProcessIsolationAndCodeToolStripping(t *testing.T) {
	// ① 角色面：--role=dot-session + Dot master spec 是合法装配。
	specDir := t.TempDir()
	specPath := filepath.Join(specDir, "dot-spec.json")
	if err := os.WriteFile(specPath, []byte(`{
	  "role_name": "atlas",
	  "plugins": ["atlas"],
	  "system_prompt": "你是 atlas，纯聊天管家",
	  "execution": {"surface": "hub", "session_id": "s-dot-1"},
	  "dot": {"id": "dot-1", "name": "atlas"}
	}`), 0o600); err != nil {
		t.Fatal(err)
	}
	app, err := sessiondapp.RunSessiond(sessiondapp.SessiondOptions{
		Version: "test", Role: shared.SessiondRoleDotSession, SpecPath: specPath,
		Out: &bytes.Buffer{}, ErrOut: &bytes.Buffer{},
	})
	if err != nil {
		t.Fatalf("--role=dot-session 的 master spec 应被接受: %v", err)
	}
	_ = app.Shutdown()

	// ② 白名单判据：管家白名单零禁运工具。
	whitelist := sessiondapp.DotStewardToolWhitelist()
	for _, name := range dotStewardForbiddenTools {
		if _, ok := whitelist[name]; ok {
			t.Fatalf("Dot 管家白名单混入禁运工具 %q（Dot 本体不看代码/不跑命令）", name)
		}
	}
	for _, required := range []string{"im_send", "media_parse", "get_time", "ask_approve"} {
		if _, ok := whitelist[required]; !ok {
			t.Fatalf("Dot 管家白名单缺基础管家工具 %q", required)
		}
	}

	// ③ 物理拔手原语：真实注册表上执行白名单保留后，禁运工具连定义都不存在。
	state := &toolreg.RegistryState{Registry: frameworktools.NewRegistry()}
	for _, name := range append(append([]string{}, dotStewardForbiddenTools...),
		"im_send", "media_parse", "get_time") {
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
	if !remaining["im_send"] || !remaining["get_time"] {
		t.Fatalf("物理拔手误删管家工具：im_send=%v get_time=%v（removed=%v）",
			remaining["im_send"], remaining["get_time"], removed)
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

	// ⑤ 禁运非内联 provider 门禁：subagents_* 不在纯管家白名单中，且 applyDotStewardToolWhitelist 显式卸载 seele_jobs。
	if _, ok := whitelist["subagents_list"]; ok {
		t.Fatalf("Dot 管家白名单不得包含 subagents_* 管理动词")
	}
}

// TestDotSessionStewardToolsVisibleWithDomainPlugin 是纯管家工具可见性的结构门禁：
// 当 Dot 绑定领域插件（如 software-engineering，其 include 列表仅含代码/终端工具）且
// 宿主全局也可能激活该插件时，经过完整 dot-session 装配（applyTeammateWiring →
// registerDotTools → applyDotStewardToolWhitelist → dotTurnContext）后：
//  1. 管家工具（dot_roster / dot_task_board / dot_dispatch_workers / memory_* / get_time）全部可见；
//  2. 代码/终端/团队作业工具（read_file / write_file / bash / subagents_*）全部不可见；
//  3. dispatchKeyAnchorFromContext 在 GUI 路径下能定位聊天会话与提交身份。
func TestDotSessionStewardToolsVisibleWithDomainPlugin(t *testing.T) {
	pluginstest.SkipIfMissing(t)
	t.Setenv("SEELEX_PLUGINS", filepath.Join("..", "..", "plugins"))
	dataRoot := t.TempDir()
	storePath := filepath.Join(dataRoot, "sessions")
	if err := os.MkdirAll(storePath, 0o755); err != nil {
		t.Fatal(err)
	}
	const dotID = "dot-gate"
	const sessionID = "s-dot-gate"
	assembly, err := sessiondapp.RunSessionAssembly(storePath, sessionID, "")
	if err != nil {
		t.Fatalf("RunSessionAssembly: %v", err)
	}
	defer assembly.Close()

	// 刻意激活 software-engineering 模拟宿主全局默认工程插件场景。
	if assembly.Plugins != nil {
		_ = assembly.Plugins.Activate(context.Background(), "software-engineering")
	}

	registerDotRosterTool(assembly.Runtime, storedot.New(), dataRoot)
	registerDotDispatchTools(assembly.Runtime, newDispatchCaptureLink().link)
	sessiondapp.ApplyDotStewardToolWhitelist(assembly, &bytes.Buffer{})

	// dot-session 回合不传工程插件做工具面相交（turnPlugins=nil）。
	turnCtx := sessiondapp.DotTurnContext(context.Background(), dotID, sessionID, assembly.Runtime, nil)
	turnCtx = sessiondapp.WithTurnClientMsgIDs(turnCtx, "cmsg-gate-1")

	visible := map[string]bool{}
	for _, tool := range assembly.Runtime.VisibleTools(turnCtx) {
		visible[tool.Name] = true
	}
	for _, required := range []string{"dot_roster", "dot_task_board", "dot_dispatch_workers", "dot_cancel_dispatch", "dot_resume_worker", "get_time"} {
		if !visible[required] {
			t.Fatalf("dot-session 绑定 software-engineering 后管家工具 %q 被错误隐藏（visible=%v）", required, visible)
		}
	}
	for _, forbidden := range []string{"read_file", "write_file", "edit_file", "bash", "grep_search", "glob", "subagents_list"} {
		if visible[forbidden] {
			t.Fatalf("dot-session 仍暴露禁运工程工具 %q", forbidden)
		}
	}
	keySess, keyMsg := dispatchKeyAnchorFromContext(turnCtx)
	if keySess != sessionID || keyMsg != "cmsg-gate-1" {
		t.Fatalf("GUI 路径派发锚点缺失：session=%q msg=%q", keySess, keyMsg)
	}
}
