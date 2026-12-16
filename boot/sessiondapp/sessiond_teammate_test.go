package sessiondapp

// sessiond_teammate_test.go — subsession 装配面（wi-p2-sub）的验收判据。
//
// 这些用例只碰**产品缝**，不碰假的替身：
//   - 权限面用真的 `toolreg.PermissionGate`（`policy.DefaultPermissionConfig()`）；
//   - 装配面用真的 `assemble.PluginFaceJudgementFor` + `visibility.Manager`；
//   - 组合用真的 `toolreg.Policy.Filter`（引擎装的就是它）。
// 因此"工具面 ⊆ 权限面"是**集合断言**，不是看日志。

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	toolspermission "github.com/RedHuang-0622/Seele/tools/permission"
	"github.com/RedHuang-0622/Seele/tools/permission/defaultpolicy"
	"github.com/RedHuang-0622/Seele/types"

	assemble "github.com/RedHuang-0622/seelex/backend/engine/assemble"
	"github.com/RedHuang-0622/seelex/backend/engine/plugin/visibility"
	"github.com/RedHuang-0622/seelex/backend/engine/skill"
	"github.com/RedHuang-0622/seelex/backend/limit/policy"
	toolreg "github.com/RedHuang-0622/seelex/backend/tool/registry"
)

// fakeAssembler 是"按会话装配插件"的最小实现：转发到既有原语
// `toolreg.WithRolePlugins`——正是 `Runtime.WithPluginAssembly` 的那一行
// （backend/engine/assemble/runtime_plugin.go）。用替身而不是真 Runtime 的理由：
// Runtime 的装配要账号配置（`NewRuntime` 空账号直接报错），而这里要验的是
// "ctx 上的装配集合如何收窄工具面"，与账号无关。
type fakeAssembler struct{}

func (fakeAssembler) WithPluginAssembly(ctx context.Context, plugins []string) context.Context {
	if ctx == nil || len(plugins) == 0 {
		return ctx
	}
	return toolreg.WithRolePlugins(ctx, plugins)
}

// teammateFaceTools 是抽样工具清单（真实工具名，覆盖 ro / rw / rw_session /
// ctl / adm 五个路由组）。
func teammateFaceTools() []types.Tool {
	names := []string{
		"read_file", "grep_search", "glob", "todo_status",
		"write_file", "edit_file", "bash", "bash_bg",
		"compact_context", "computer_click",
		"task_complete", "subagents_dispatch",
		"switch_plugin",
	}
	tools := make([]types.Tool, 0, len(names))
	for _, name := range names {
		tools = append(tools, types.Tool{Type: "function", Function: types.ToolFunction{Name: name}})
	}
	return tools
}

// productionGate 造一个真的权限门（只读/读写档按 ctx 里的员工身份解析）。
func productionGate(t *testing.T) *toolreg.PermissionGate {
	t.Helper()
	gate := &toolreg.PermissionGate{SessionFromContext: toolspermission.SessionIDFromContext}
	gate.Set(policy.DefaultPermissionConfig(), nil)
	return gate
}

// visibleNames 把工具面折成排序后的名字（集合断言的可读形式）。
func visibleNames(tools []types.Tool) []string {
	names := make([]string, 0, len(tools))
	for _, tool := range tools {
		names = append(names, tool.Function.Name)
	}
	sort.Strings(names)
	return names
}

func nameSet(tools []types.Tool) map[string]bool {
	set := make(map[string]bool, len(tools))
	for _, tool := range tools {
		set[tool.Function.Name] = true
	}
	return set
}

// TestTeammateToolFaceNeverExceedsToolsPolicy 是判据 1：
// 同一 `--plugin=backend` 下，`--tools-policy=readonly` 的 teammate 实际拿到的
// 工具面 **⊆** 只读面（用工具清单集合断言）；而且插件里**声明了**写工具也不得把
// 它放回来（插件永不放宽权限）。
func TestTeammateToolFaceNeverExceedsToolsPolicy(t *testing.T) {
	wiring, err := resolveTeammateWiring(SessiondOptions{
		Role: SessiondRoleSubsession, Kind: SessiondKindTeammate,
		ParentUPID: "upid-parent", RoleName: "impl",
		ToolsPolicy: ToolsPolicyReadOnly,
		Plugins:     []string{"backend"},
	})
	if err != nil {
		t.Fatalf("resolveTeammateWiring: %v", err)
	}

	// 插件 backend：能力包里**故意**声明了写工具与执行工具（反例）。
	defs := visibility.NewManager()
	if err := defs.Define("backend", "后端能力包",
		[]string{"read_file", "grep_search", "glob", "write_file", "bash", "bash_bg"}, nil); err != nil {
		t.Fatalf("Define: %v", err)
	}
	judgement := assemble.PluginFaceJudgementFor(defs, wiring.Plugins)
	if judgement.Faulted || len(judgement.Defs) != 1 {
		t.Fatalf("装配面裁决失灵：%+v", judgement)
	}

	ctx := wiring.turnContext(context.Background(), fakeAssembler{})
	if got := toolreg.RolePluginsFromContext(ctx); len(got) != 1 || got[0] != "backend" {
		t.Fatalf("ctx 上的装配集合 = %v，want [backend]", got)
	}

	gate := productionGate(t)
	all := teammateFaceTools()
	permissionFace := toolreg.NewPolicy(toolreg.PolicyDeps{
		ToolFace: gate.ToolFaceForContext,
	}).Filter(ctx, all)
	assembled := toolreg.NewPolicy(toolreg.PolicyDeps{
		ToolFace: gate.ToolFaceForContext,
		// 与 Runtime 的 PolicyDeps.PluginFace 逐字同形：
		// `r.pluginFaceJudgement(toolreg.RolePluginsFromContext(ctx)).Face(tools)`
		PluginFace: func(_ context.Context, tools []types.Tool) []types.Tool {
			return judgement.Face(tools)
		},
	}).Filter(ctx, all)

	permitted := nameSet(permissionFace)
	for name := range nameSet(assembled) {
		if !permitted[name] {
			t.Fatalf("装配后的工具面越过了权限面：%q 在 %v 里，却不在只读面 %v 里",
				name, visibleNames(assembled), visibleNames(permissionFace))
		}
	}
	// 只读面确实收窄了（否则上面那条断言是空的）。
	if permitted["write_file"] {
		t.Fatalf("只读员工的面上不该有 write_file：%v", visibleNames(permissionFace))
	}
	// 反例：插件声明了 write_file / bash，装配后仍然拿不到。
	visible := nameSet(assembled)
	for _, denied := range []string{"write_file", "bash", "bash_bg"} {
		if visible[denied] {
			t.Fatalf("插件声明 %q 也不得越过 --tools-policy=readonly：%v", denied, visibleNames(assembled))
		}
	}
	if len(assembled) == 0 {
		t.Fatal("装配面为空：插件面收窄不该把只读簇也吃掉")
	}
}

// TestTeammateSkillCatalogInjection 是判据 2：空装配不注入目录（字节逐字不变），
// 给了装配就注入技能目录段（与角色回合同一个渲染函数）。
func TestTeammateSkillCatalogInjection(t *testing.T) {
	registry := skill.NewRegistry()
	registry.SetPluginSkills("backend", []skill.Skill{
		{Name: "impl", Description: "按工单落地代码"},
	})

	if got := assemble.TeammateSystemPrompt("BASE PROMPT", registry, nil); got != "BASE PROMPT" {
		t.Fatalf("空装配不该改动提示词字节：%q", got)
	}
	withCatalog := assemble.TeammateSystemPrompt("BASE PROMPT", registry, []string{"backend"})
	if !strings.HasPrefix(withCatalog, "BASE PROMPT") {
		t.Fatalf("目录段只能追加，不能改写基座：%q", withCatalog)
	}
	if !strings.Contains(withCatalog, "impl") {
		t.Fatalf("目录段里应列出装配集合的技能：%q", withCatalog)
	}
	if !strings.Contains(withCatalog, "cannot switch plugins") {
		t.Fatalf("目录段应带员工面纠正那一行：%q", withCatalog)
	}
	// 同一个渲染口径也要经 wiring 生效（boot 的装配路径）。
	wiring, err := resolveTeammateWiring(SessiondOptions{
		Role: SessiondRoleSubsession, Kind: SessiondKindTeammate,
		ParentUPID: "upid-parent", RoleName: "impl", Plugins: []string{"backend"},
	})
	if err != nil {
		t.Fatalf("resolveTeammateWiring: %v", err)
	}
	wiring.SystemPrompt = "BASE PROMPT"
	if got := wiring.systemPrompt(registry); got != withCatalog {
		t.Fatalf("wiring.systemPrompt 与 assemble.TeammateSystemPrompt 不是同一份口径：\n%q\n%q", got, withCatalog)
	}
}

// TestSpecReadThenDeletedAndHashInFirstEvent 是判据 3：读完文件不存在，
// 会话首事件（装配回执）里能查到 spec_hash。
func TestSpecReadThenDeletedAndHashInFirstEvent(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "spec.json")
	raw := []byte(`{
	  "role_name": "impl",
	  "tools_policy": "readonly",
	  "plugins": ["backend"],
	  "system_prompt": "你是 impl",
	  "permission_groups": {"rw": 3},
	  "site": {"worktree": "` + filepath.ToSlash(dir) + `", "retain_days": 7},
	  "execution": {"surface": "hub", "parent_upid": "upid-parent"}
	}`)
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatalf("写 spec: %v", err)
	}
	sum := sha256.Sum256(raw)
	wantHash := SpecHashPrefix + hex.EncodeToString(sum[:])

	spec, hash, err := LoadTeammateSpec(path)
	if err != nil {
		t.Fatalf("LoadTeammateSpec: %v", err)
	}
	if hash != wantHash {
		t.Fatalf("spec_hash = %s, want %s", hash, wantHash)
	}
	if _, statErr := os.Stat(path); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("--spec 读完必须删掉（D21）：stat err = %v", statErr)
	}
	if spec.RoleName != "impl" || spec.Execution.ParentUPID != "upid-parent" {
		t.Fatalf("spec 解析结果不对：%+v", spec)
	}

	wiring := wiringFromSpec(spec)
	wiring.SpecHash = hash
	wiring.FromSpec = true
	if err := validateTeammateWiring(&wiring); err != nil {
		t.Fatalf("validateTeammateWiring: %v", err)
	}
	payload := wiring.firstEventPayload(SessiondRoleSubsession, SessiondKindTeammate)
	if payload["spec_hash"] != wantHash {
		t.Fatalf("会话首事件缺 spec_hash：%v", payload)
	}
	// 无头放行留痕（不新增契约字段，落在同一条既有事实里）：这一轮按什么判。
	// 缺这一格，首事件只说"装了什么"、不说"按什么判"——事后没人能证明这一轮是
	// 零审批卡放行的，也读不出沙箱档收窄到哪一档。
	//
	// 这里**不再有 approval_policy 一格**（2026-12-07 用户裁决："派出的工单下面审批
	// 挡位直接干掉不用，跟着权限档来"）：审批不是旋钮，留痕只报沙箱那一格。
	if _, written := payload["approval_policy"]; written {
		t.Fatalf("会话首事件不该再有 approval_policy（审批跟着权限档走，不是独立旋钮）：%v", payload["approval_policy"])
	}
	// 沙箱档取自派工单（同一份映射）：spec 的 tools_policy=readonly → read_only。
	if payload["mandate_sandbox"] != string(defaultpolicy.SandboxReadOnly) {
		t.Fatalf("会话首事件缺有效沙箱档（readonly 派工单 → read_only）：%v", payload)
	}
	encoded, err := json.Marshal(payload)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	// 贴事件 JSON 字段（验收要的就是这一格）。
	t.Logf("会话首事件 payload = %s", encoded)
	// 提示词正文**不进**事件：首事件是一条可核对的事实，不是 spec 的第二份副本。
	if strings.Contains(string(encoded), "你是 impl") {
		t.Fatalf("首事件不该带提示词正文：%s", encoded)
	}
}

// TestParentCapReachesSpecWiringAndFirstEvent 钉住父子封顶的**搬运与留痕**：
//
//	spec.execution.parent_cap（父会话的权限档，四模式 id）→ wiringFromSpec →
//	  TeammateWiring.ParentCap → turnContext（WithDelegatedExecution 第三格）
//	  → 判定面在 knobsFor 解档并应用；
//	会话首事件只报**沙箱那一格**（mandate_sandbox，封顶之后的），与判定口径同源
//	  （toolreg.DelegatedMandateAudit），非空时另落一条 parent_cap 事实——"谁把这一轮
//	  封到了这一档"可核对；
//	**approval_policy 这一格已删**（裁决：审批挡位直接干掉不用，跟着权限档来）。
func TestParentCapReachesSpecWiringAndFirstEvent(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "spec.json")
	// 父会话的权限档 = plan（read_only × high）+ readwrite 派工单：封顶后沙箱被父档
	// 封到 read_only（"子不得被抬得比父高"）。approval 不是旋钮，首事件也不再落它。
	parentCap := string(defaultpolicy.ModePlan)
	raw := []byte(`{
	  "role_name": "impl",
	  "tools_policy": "readwrite",
	  "execution": {"surface": "hub", "parent_upid": "upid-parent", "parent_cap": "` + parentCap + `"}
	}`)
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatalf("写 spec: %v", err)
	}
	spec, _, err := LoadTeammateSpec(path)
	if err != nil {
		t.Fatalf("LoadTeammateSpec: %v", err)
	}
	if spec.Execution.ParentCap != parentCap {
		t.Fatalf("spec 解析丢了 execution.parent_cap：%+v", spec.Execution)
	}
	wiring := wiringFromSpec(spec)
	if wiring.ParentCap != parentCap {
		t.Fatalf("wiringFromSpec 丢了父会话的权限档：ParentCap=%q，want %q", wiring.ParentCap, parentCap)
	}
	if err := validateTeammateWiring(&wiring); err != nil {
		t.Fatalf("validateTeammateWiring: %v", err)
	}

	payload := wiring.firstEventPayload(SessiondRoleSubsession, SessiondKindTeammate)
	audit := toolreg.DelegatedMandateAudit(wiring.ToolsPolicy, wiring.ParentCap)
	if payload["mandate_sandbox"] != audit {
		t.Fatalf("会话首事件的 mandate_sandbox=%v 与判定口径 %q 不同源：留痕会骗人",
			payload["mandate_sandbox"], audit)
	}
	if payload["mandate_sandbox"] != string(defaultpolicy.SandboxReadOnly) {
		t.Fatalf("封顶后沙箱档 = %v，want read_only（父档 plan 把它封到只读）", payload["mandate_sandbox"])
	}
	if payload["parent_cap"] != parentCap {
		t.Fatalf("会话首事件缺父会话的权限档 parent_cap：%v", payload["parent_cap"])
	}
	// 审批不是旋钮：这一格已从留痕里删除（2026-12-07 用户裁决："派出的工单下面审批
	// 挡位直接干掉不用，跟着权限档来"）。它回来了就是旧的两旋钮口径回归。
	if _, written := payload["approval_policy"]; written {
		t.Fatalf("首事件不该再有 approval_policy（审批跟着父档走，不是一个独立旋钮）：%v", payload["approval_policy"])
	}

	// 不设上限（父是主会话 / Dot master 全权，或旧 spec）：沙箱回到请求档，且不写
	// parent_cap 这一格——常规路径的留痕不多一格。
	plain := TeammateWiring{RoleName: "impl", ToolsPolicy: ToolsPolicyReadWrite}
	plainPayload := plain.firstEventPayload(SessiondRoleSubsession, SessiondKindTeammate)
	if plainPayload["mandate_sandbox"] != string(defaultpolicy.SandboxWorkspaceWrite) {
		t.Fatalf("不设上限时沙箱档应取请求档 workspace_write，实得 %v", plainPayload["mandate_sandbox"])
	}
	if _, written := plainPayload["parent_cap"]; written {
		t.Fatalf("不设上限时不写 parent_cap（常规路径留痕不变）：%v", plainPayload["parent_cap"])
	}
}

// TestSpecRejectsUnknownFieldAndKeepsFile 钉住"拼错的键不会被静默忽略"。
func TestSpecRejectsUnknownFieldAndKeepsFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "spec.json")
	if err := os.WriteFile(path, []byte(`{"role_name":"impl","tool_policy":"readwrite"}`), 0o600); err != nil {
		t.Fatalf("写 spec: %v", err)
	}
	if _, _, err := LoadTeammateSpec(path); err == nil {
		t.Fatal("未声明字段 tool_policy 应显式拒绝")
	}
	if _, statErr := os.Stat(path); statErr != nil {
		t.Fatalf("解析失败时保留文件（便于修正）：%v", statErr)
	}
}

// TestOwnerOnlyProblem 钉住 0600 判据本身（纯函数，与平台无关）。
func TestOwnerOnlyProblem(t *testing.T) {
	if OwnerOnlyProblem(0o600) != "" {
		t.Fatal("0600 应通过")
	}
	// 判据是"组/其他人没有任何位"（⊆ 0600 的窄化也算通过：0400/0700 都不给外人）。
	for _, perm := range []os.FileMode{0o400, 0o700} {
		if OwnerOnlyProblem(perm) != "" {
			t.Fatalf("%04o 比 0600 更窄，应通过", perm)
		}
	}
	for _, perm := range []os.FileMode{0o644, 0o640, 0o604, 0o666, 0o660} {
		if OwnerOnlyProblem(perm) == "" {
			t.Fatalf("%04o 不该通过 0600 判据", perm)
		}
	}
}

// TestSubsessionRequiresParentUPID 是判据 4 的前半：缺 --parent-upid 拒绝启动。
func TestSubsessionRequiresParentUPID(t *testing.T) {
	_, err := RunSessiond(SessiondOptions{
		Version: "test", Role: SessiondRoleSubsession,
		Kind: SessiondKindTeammate, RoleName: "impl",
	})
	if err == nil || !strings.Contains(err.Error(), "--parent-upid") {
		t.Fatalf("缺 --parent-upid 应显式拒绝，err = %v", err)
	}
}

// TestSubsessionNestingRefused 是判据 4 的后半：subsession 不得再嵌套。
func TestSubsessionNestingRefused(t *testing.T) {
	t.Setenv(subsessionDepthEnv, "1")
	_, err := RunSessiond(SessiondOptions{
		Version: "test", Role: SessiondRoleSubsession,
		Kind: SessiondKindTeammate, RoleName: "impl", ParentUPID: "upid-parent",
	})
	if err == nil || !strings.Contains(err.Error(), "不得再嵌套") {
		t.Fatalf("subsession 再嵌套应显式拒绝，err = %v", err)
	}
}

// TestSpecWinsOverFlagsWithWarning 是判据 5：--spec 与单参数同时给，
// 以 --spec 为准且 stderr 有明确告警（逐个列名，不静默合并）。
func TestSpecWinsOverFlagsWithWarning(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "spec.json")
	raw := `{"role_name":"impl","tools_policy":"readwrite","plugins":["backend"],` +
		`"execution":{"parent_upid":"upid-parent","session_id":"sess-sub"}}`
	if err := os.WriteFile(path, []byte(raw), 0o600); err != nil {
		t.Fatalf("写 spec: %v", err)
	}
	var out, errOut strings.Builder
	app, err := RunSessiond(SessiondOptions{
		Version: "test", Role: SessiondRoleSubsession,
		Kind: SessiondKindTeammate, RoleName: "ignored-by-spec",
		ToolsPolicy: ToolsPolicyReadOnly, Plugins: []string{"hardware"},
		SpecPath: path, StorePath: filepath.Join(dir, "sessions"),
		SessionID: "", Out: &out, ErrOut: &errOut,
	})
	if err != nil {
		t.Fatalf("RunSessiond: %v", err)
	}
	if app.wiring.ToolsPolicy != ToolsPolicyReadWrite {
		t.Fatalf("装配面应来自 spec（readwrite），实际 %q", app.wiring.ToolsPolicy)
	}
	if app.wiring.RoleName != "impl" {
		t.Fatalf("角色名应来自 spec（impl），实际 %q", app.wiring.RoleName)
	}
	if len(app.wiring.Plugins) != 1 || app.wiring.Plugins[0] != "backend" {
		t.Fatalf("插件清单应来自 spec（backend），实际 %v", app.wiring.Plugins)
	}
	if app.opts.SessionID != "sess-sub" || app.opts.ParentUPID != "upid-parent" {
		t.Fatalf("spec 带来的会话/父身份没合并进参数：%+v", app.opts)
	}
	stderr := errOut.String()
	if !strings.Contains(stderr, "以 --spec 为准") {
		t.Fatalf("stderr 必须有明确告警，实际 %q", stderr)
	}
	for _, flag := range []string{"--plugin", "--role-name", "--tools-policy"} {
		if strings.Contains(stderr, flag) {
			continue
		}
		// --role-name 不是"装配参数"（它只补空），不要求出现在被忽略清单里。
		if flag == "--role-name" {
			continue
		}
		t.Fatalf("告警应逐个列名（缺 %s）：%q", flag, stderr)
	}
	if _, statErr := os.Stat(path); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("spec 读完即删：stat err = %v", statErr)
	}
}

// TestTeammateWiringRejectsNonAssignableToolsPolicy：full 不是可分配口径。
func TestTeammateWiringRejectsNonAssignableToolsPolicy(t *testing.T) {
	_, err := resolveTeammateWiring(SessiondOptions{
		Role: SessiondRoleSubsession, Kind: SessiondKindTeammate,
		ParentUPID: "upid-parent", RoleName: "impl", ToolsPolicy: "full",
	})
	if err == nil || !strings.Contains(err.Error(), "readonly|readwrite") {
		t.Fatalf("full 应被拒绝（它是继承宿主，不是可分配档），err = %v", err)
	}
}

// TestTeammatePluginsRejectDuplicatesAndOverflow：插件清单走 dto.NormalizePlugins
// 那一份口径（重复/超限显式拒绝，不静默去重/截断）。
func TestTeammatePluginsRejectDuplicatesAndOverflow(t *testing.T) {
	_, err := resolveTeammateWiring(SessiondOptions{
		Role: SessiondRoleSubsession, Kind: SessiondKindTeammate,
		ParentUPID: "upid-parent", RoleName: "impl",
		Plugins: []string{"backend", "backend"},
	})
	if err == nil || !strings.Contains(err.Error(), "重复") {
		t.Fatalf("重复插件应显式拒绝，err = %v", err)
	}
	_, err = resolveTeammateWiring(SessiondOptions{
		Role: SessiondRoleSubsession, Kind: SessiondKindTeammate,
		ParentUPID: "upid-parent", RoleName: "impl",
		Plugins: []string{"a", "b", "c", "d"},
	})
	if err == nil || !strings.Contains(err.Error(), "上限") {
		t.Fatalf("超限插件应显式拒绝，err = %v", err)
	}
}

func TestResolveTeammateWiringAllowsHubChildWithoutProfile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "child-spec.json")
	raw := `{"tools_policy":"readonly","execution":{"surface":"hub","session_id":"child-1","parent_upid":"parent-1|e1|p1|2026-12-13T00:00:00Z"}}`
	if err := os.WriteFile(path, []byte(raw), 0o600); err != nil {
		t.Fatalf("write spec: %v", err)
	}
	wiring, err := resolveTeammateWiring(SessiondOptions{
		Role:       SessiondRoleSubsession,
		Kind:       SessiondKindSubagent,
		ParentUPID: "parent-1|e1|p1|2026-12-13T00:00:00Z",
		SessionID:  "child-1",
		SpecPath:   path,
	})
	if err != nil {
		t.Fatalf("hub child spec without profile should succeed, got: %v", err)
	}
	if wiring.ToolsPolicy != ToolsPolicyReadOnly {
		t.Fatalf("ToolsPolicy = %q, want %q", wiring.ToolsPolicy, ToolsPolicyReadOnly)
	}
	if wiring.IsZero() {
		t.Fatal("hub child wiring should not be zero")
	}
}
