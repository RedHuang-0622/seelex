package sessiondapp

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	appassembly "github.com/RedHuang-0622/seelex/application/assembly"
	"github.com/RedHuang-0622/seelex/boot/shared"
	storesession "github.com/RedHuang-0622/seelex/store/session"
)

func seedMinimalPluginRoot(t *testing.T) {
	t.Helper()
	root := filepath.Join(t.TempDir(), "plugins")
	defDir := filepath.Join(root, "default")
	if err := os.MkdirAll(defDir, 0o755); err != nil {
		t.Fatal(err)
	}
	manifest := "---\nname: default\ndescription: minimal test plugin\n---\n"
	if err := os.WriteFile(filepath.Join(defDir, "plugin.md"), []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("SEELEX_PLUGINS", root)
}

func loadKnownReadbackGapTools(t *testing.T) map[string]bool {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("..", "..", "e2e", "testdata", "known_readback_gaps.json"))
	if err != nil {
		t.Fatalf("read known_readback_gaps.json: %v", err)
	}
	var ledger struct {
		Gaps []struct {
			Tool string `json:"tool"`
		} `json:"gaps"`
	}
	if err := json.Unmarshal(raw, &ledger); err != nil {
		t.Fatalf("decode known_readback_gaps.json: %v", err)
	}
	out := make(map[string]bool, len(ledger.Gaps))
	for _, g := range ledger.Gaps {
		out[g.Tool] = true
	}
	return out
}

// TestDotStewardWhitelistHasNoDeadEntries 是 D1a 的直接判据：
// memory_* 四条死条目已从白名单删除；白名单其余每一名必须在 dot 生产注册表中存在
// （Q4 裁决暂不补注册的 5 个回读工具除外，它们受 known_readback_gaps.json 反孤立台账约束）。
func TestDotStewardWhitelistHasNoDeadEntries(t *testing.T) {
	whitelist := DotStewardToolWhitelist()
	for _, dead := range []string{"memory_write", "memory_read", "memory_search", "memory_delete"} {
		if _, ok := whitelist[dead]; ok {
			t.Errorf("Dot 白名单仍含死条目 %q（D1a / Q4：memory 走 dream 落盘，不是 LLM 工具面）", dead)
		}
	}
	if _, ok := whitelist["web_search"]; ok {
		t.Errorf("Dot 白名单不得包含 web_search（Q3：Dot 剔除，WorkerAgent 保留）")
	}

	// 跑一次真实 dot-session 装配 + registerDotTools，核对白名单每名都在真注册表或回读台账内。
	seedMinimalPluginRoot(t)
	dataRoot := t.TempDir()
	storePath := filepath.Join(dataRoot, "sessions")
	if err := os.MkdirAll(storePath, 0o755); err != nil {
		t.Fatal(err)
	}
	dotTable, ok := shared.RoleAssemblyFor(shared.SessiondRoleDotSession)
	if !ok {
		t.Fatal("missing dot-session role assembly")
	}
	assembly, err := runSessionAssemblyWithScope(storePath, "s-dot-whitelist", "", storesession.SessionScope("s-dot-whitelist"), dotTable)
	if err != nil {
		t.Fatalf("runSessionAssemblyWithScope(dot): %v", err)
	}
	defer assembly.Close()

	app := &SessiondApp{
		opts: SessiondOptions{Role: shared.SessiondRoleDotSession, StorePath: storePath, SessionID: "s-dot-whitelist", Out: &bytes.Buffer{}, ErrOut: &bytes.Buffer{}},
		role: dotTable,
		wiring: TeammateWiring{
			Dot: DotIdentity{ID: "dot-1", Name: "atlas"},
		},
	}
	app.registerDotTools(assembly)

	registered := map[string]bool{}
	for _, tool := range assembly.Runtime.AllTools() {
		registered[tool.Name] = true
	}
	readbackGaps := loadKnownReadbackGapTools(t)
	for name := range whitelist {
		if !registered[name] && !readbackGaps[name] {
			t.Errorf("Dot 白名单条目 %q 既不在 dot 生产注册表中，也不在 known_readback_gaps.json 台账中（死条目）", name)
		}
	}
	for _, forbidden := range dotStewardForbiddenTools {
		if registered[forbidden] {
			t.Errorf("Dot 生产注册表出现禁运工程工具 %q（E4：白名单外连定义都不应存在）", forbidden)
		}
	}
	if registered["web_search"] {
		t.Errorf("Dot 生产注册表出现 web_search（Q3：Dot 必须剔除）")
	}
}

// TestDotSessionDoesNotInstallSubsessionSpawner 是 D4 的判据：
// dot-session 不装配本地 subsession spawner。
func TestDotSessionDoesNotInstallSubsessionSpawner(t *testing.T) {
	t.Setenv("SEELEX_SESSIOND_BIN", os.Args[0])
	var out, errOut bytes.Buffer
	dotTable, ok := shared.RoleAssemblyFor(shared.SessiondRoleDotSession)
	if !ok {
		t.Fatal("missing dot-session role assembly")
	}
	app := &SessiondApp{
		opts: SessiondOptions{Version: "test", Role: shared.SessiondRoleDotSession, Out: &out, ErrOut: &errOut},
		role: dotTable,
	}
	install := &fakeSpawnerInstall{}
	spawner := app.attachSubsessionSpawner(install, nil)
	if spawner != nil || install.installed != nil {
		t.Fatalf("dot-session 不应装配本地 subsession spawner（D4）：spawner=%v installed=%v", spawner, install.installed)
	}
}

// TestDotSessionDoesNotAssembleTeamworkBackend 与 TestDotSessionDoesNotActivateDefaultPlugin 是 D5 的判据。
func TestDotSessionDoesNotAssembleTeamworkBackend(t *testing.T) {
	dotTable, ok := shared.RoleAssemblyFor(shared.SessiondRoleDotSession)
	if !ok {
		t.Fatal("missing dot-session role assembly")
	}
	if dotTable.AssembleTeamwork {
		t.Fatalf("dot-session 装配表 AssembleTeamwork=true（D5：Dot 不应装 teamwork 后端）")
	}
	seedMinimalPluginRoot(t)
	dataRoot := t.TempDir()
	storePath := filepath.Join(dataRoot, "sessions")
	if err := os.MkdirAll(storePath, 0o755); err != nil {
		t.Fatal(err)
	}
	assembly, err := runSessionAssemblyWithScope(storePath, "s-dot-teamwork", "", storesession.SessionScope("s-dot-teamwork"), dotTable)
	if err != nil {
		t.Fatalf("runSessionAssemblyWithScope(dot): %v", err)
	}
	defer assembly.Close()
	for _, tool := range assembly.Runtime.AllTools() {
		if strings.HasPrefix(tool.Name, "team_") || tool.Name == "jobs_manage" {
			t.Errorf("dot-session 注册表不应出现 teamwork 工具 %q", tool.Name)
		}
	}
}

func TestDotSessionDoesNotActivateDefaultPlugin(t *testing.T) {
	dotTable, ok := shared.RoleAssemblyFor(shared.SessiondRoleDotSession)
	if !ok {
		t.Fatal("missing dot-session role assembly")
	}
	if dotTable.ActivateDefaultPlugin {
		t.Fatalf("dot-session 装配表 ActivateDefaultPlugin=true（D5：Dot 不应激活默认插件）")
	}
	seedMinimalPluginRoot(t)
	dataRoot := t.TempDir()
	storePath := filepath.Join(dataRoot, "sessions")
	if err := os.MkdirAll(storePath, 0o755); err != nil {
		t.Fatal(err)
	}
	assembly, err := runSessionAssemblyWithScope(storePath, "s-dot-plugin", "", storesession.SessionScope("s-dot-plugin"), dotTable)
	if err != nil {
		t.Fatalf("runSessionAssemblyWithScope(dot): %v", err)
	}
	defer assembly.Close()
	if assembly.Plugins != nil {
		if active, ok := assembly.Plugins.Current(); ok {
			t.Fatalf("dot-session 不应激活默认插件，实际激活了 %q", active.Name)
		}
	}
}

// TestDotTrimmedInvocationsFailExplicitly 是 D11 / E5 的判据：
// dot 装配表裁掉的方法被调用时必须返回显式 NotProvided 错误，不许静默成功。
func TestDotTrimmedInvocationsFailExplicitly(t *testing.T) {
	dotTable, ok := shared.RoleAssemblyFor(shared.SessiondRoleDotSession)
	if !ok {
		t.Fatal("missing dot-session role assembly")
	}
	raw := make(map[string]InvokeHandler)
	for _, m := range shared.ProtocolInvokeMethods() {
		raw[m] = func(context.Context, json.RawMessage) (any, error) { return "ok", nil }
	}
	filtered := applyRoleInvokeTable(raw, dotTable)
	for _, trimmed := range []string{"goal.pause", "goal.continue", "workspace.write", "work_item.write", "schedule.edit", "session.fork"} {
		handler, exists := filtered[trimmed]
		if !exists {
			t.Fatalf("被裁方法 %q 应注册 NotProvided 处理器，不应缺失", trimmed)
		}
		_, err := handler(context.Background(), nil)
		if err == nil || !strings.Contains(err.Error(), "本宿主角色不提供") {
			t.Errorf("被裁方法 %q 未返回显式 NotProvided 错误：got %v", trimmed, err)
		}
	}
}

// TestSettingsBroadcastReachesEveryRegisteredHost 是 D6 的判据：
// settings.apply / settings.snapshot 是无条件广播面，三张角色装配表必须全部保留。
func TestSettingsBroadcastReachesEveryRegisteredHost(t *testing.T) {
	for _, role := range shared.RoleAssemblyRoles() {
		table, ok := shared.RoleAssemblyFor(role)
		if !ok {
			t.Fatalf("missing role %q", role)
		}
		have := map[string]bool{}
		for _, m := range table.Methods {
			have[m] = true
		}
		for _, required := range []string{"settings.apply", "settings.snapshot"} {
			if !have[required] {
				t.Errorf("角色 %q 缺失无条件广播方法 %q（D6）", role, required)
			}
		}
	}
}

// TestSubsessionDoesNotAssembleDream 是 D1c / Q4 的判据：
// dream 与 memory 是除 subsession 外所有角色都需要的；subsession 不装配 dream 命令面，
// 调用 /dream 时必须显式报错（ErrCapabilityNotProvided），不许静默成功。
func TestSubsessionDoesNotAssembleDream(t *testing.T) {
	subTable, ok := shared.RoleAssemblyFor(shared.SessiondRoleSubsession)
	if !ok {
		t.Fatal("missing subsession role assembly")
	}
	if subTable.AssembleDream {
		t.Fatalf("subsession 装配表 AssembleDream=true（D1c / Q4：subsession 不应装配 dream）")
	}
	for _, wantDreamRole := range []string{shared.SessiondRoleSession, shared.SessiondRoleDotSession} {
		tbl, ok := shared.RoleAssemblyFor(wantDreamRole)
		if !ok || !tbl.AssembleDream {
			t.Errorf("角色 %q 必须保留 AssembleDream=true（Q4）", wantDreamRole)
		}
	}
	seedMinimalPluginRoot(t)
	dataRoot := t.TempDir()
	storePath := filepath.Join(dataRoot, "sessions")
	if err := os.MkdirAll(storePath, 0o755); err != nil {
		t.Fatal(err)
	}
	assembly, err := runSessionAssemblyWithScope(storePath, "s-sub-dream", "", storesession.SubsessionScope("s-sub-dream", true), subTable)
	if err != nil {
		t.Fatalf("runSessionAssemblyWithScope(subsession): %v", err)
	}
	defer assembly.Close()
	err = appassembly.ComponentsFor(assembly.Application).Conversation.Input.Dispatch(context.Background(), "/dream")
	if err == nil {
		t.Fatalf("subsession 调用 /dream 必须显式返回错误（D1c / E5），实际 nil")
	} else if !strings.Contains(err.Error(), "本宿主角色不提供") {
		t.Fatalf("subsession 调用 /dream 必须返回 ErrCapabilityNotProvided，实际 %v", err)
	}
}
