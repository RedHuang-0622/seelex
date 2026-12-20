package sessiondapp

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/RedHuang-0622/seelex/boot/shared"
)

// sessiond_worker_plugin_test.go —— Worker 运行时插件选择的装配判据：
// 启动时按 spec.worker_plugin 激活唯一插件，目录/技能/skill_activate 候选/工具面与
// 选中的 activePlugin 同源；插件缺失显式失败不静默回退。

func writeWorkerTestPlugin(t *testing.T, root, name, include, skill string) {
	t.Helper()
	dir := filepath.Join(root, name)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	manifest := "---\nschema_version: 1\nname: " + name + "\ndescription: " + name + " plugin\n"
	if include != "" {
		manifest += "include: [" + include + "]\n"
	}
	manifest += "---\n# " + name + "\n"
	if err := os.WriteFile(filepath.Join(dir, "plugin.md"), []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}
	if skill != "" {
		skillDir := filepath.Join(dir, skill)
		if err := os.MkdirAll(skillDir, 0o755); err != nil {
			t.Fatal(err)
		}
		body := "---\ndescription: " + skill + " desc\n---\n\n" + skill + " instructions\n"
		if err := os.WriteFile(filepath.Join(skillDir, "SKILL.md"), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func writeWorkerTestPluginsRoot(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	writeWorkerTestPlugin(t, root, "default", "", "default-skill")
	writeWorkerTestPlugin(t, root, "alpha", "get_time", "alpha-skill")
	writeWorkerTestPlugin(t, root, "beta", "read_file", "beta-skill")
	return root
}

// assembleWorkerWithPlugin 走生产装配函数（与 Serve 同一份 runSessionAssemblyWithPlugin）
// 装配一个 Worker 宿主，账号指向不可达 localhost（本用例不发模型请求）。
func assembleWorkerWithPlugin(t *testing.T, sessionID, workerPlugin string) (*SessionAssembly, error) {
	t.Helper()
	pluginsRoot := writeWorkerTestPluginsRoot(t)
	t.Setenv("SEELEX_PLUGINS", pluginsRoot)
	cwd := t.TempDir()
	t.Chdir(cwd)
	if err := os.MkdirAll(filepath.Join(cwd, "config"), 0o755); err != nil {
		t.Fatal(err)
	}
	accounts := "roles:\n  agent:\n    - model: test-model\n      base_url: http://127.0.0.1:1\n      api_key: test-key\n"
	if err := os.WriteFile(filepath.Join(cwd, "config", "accounts.yaml"), []byte(accounts), 0o600); err != nil {
		t.Fatal(err)
	}
	table, ok := shared.RoleAssemblyFor(shared.SessiondRoleWorker)
	if !ok {
		t.Fatal("worker 角色未登记装配表")
	}
	dataRoot := t.TempDir()
	return runSessionAssemblyWithPlugin(
		filepath.Join(dataRoot, "sessions"), sessionID, "", nil, table, nil, nil, childSessionPorts{}, workerPlugin,
	)
}

// TestWorkerSessiondActivatesSelectedPlugin 钉住 Worker 启动时在默认插件基线之后
// 激活所选插件：Plugin Manager 当前插件、Runtime visibility active、Skill Registry
// activePlugin 全部是同一个生效插件；旧/空选择按 default 激活。
func TestWorkerSessiondActivatesSelectedPlugin(t *testing.T) {
	t.Run("explicit alpha", func(t *testing.T) {
		assembly, err := assembleWorkerWithPlugin(t, "worker-alpha", "alpha")
		if err != nil {
			t.Fatalf("worker 装配失败: %v", err)
		}
		defer assembly.Close()
		current, ok := assembly.Plugins.Current()
		if !ok || current.Name != "alpha" {
			t.Fatalf("Plugin Manager 当前插件 = %+v (ok=%v)，want alpha", current, ok)
		}
		if got := assembly.Runtime.ActivePlugin(); got != "alpha" {
			t.Fatalf("Runtime.ActivePlugin() = %q，want alpha（visibility 未切）", got)
		}
		var names []string
		for _, item := range assembly.Skills.All() {
			names = append(names, item.Name)
		}
		sort.Strings(names)
		if len(names) != 1 || names[0] != "alpha-skill" {
			t.Fatalf("skill.Registry 当前候选 = %v，want [alpha-skill]（activePlugin 未切）", names)
		}
		if _, ok := assembly.Skills.Get("beta-skill"); ok {
			t.Fatal("beta 插件技能不应出现在 alpha Worker 的技能表里")
		}
	})

	t.Run("default", func(t *testing.T) {
		assembly, err := assembleWorkerWithPlugin(t, "worker-default", "")
		if err != nil {
			t.Fatalf("worker 装配失败: %v", err)
		}
		defer assembly.Close()
		if got := assembly.Runtime.ActivePlugin(); got != "default" {
			t.Fatalf("空选择应激活 default，实得 %q", got)
		}
		if _, ok := assembly.Skills.Get("default-skill"); !ok {
			t.Fatal("default Worker 应看到 default 插件技能")
		}
		if _, ok := assembly.Skills.Get("alpha-skill"); ok {
			t.Fatal("default Worker 不应看到 alpha 插件技能")
		}
	})
}

// TestWorkerCatalogAndSkillActivateUseSelectedPlugin 钉住目录/候选/工具面同源：
// system prompt 技能目录、skill_activate 候选与工具面 include 全部属于所选插件。
func TestWorkerCatalogAndSkillActivateUseSelectedPlugin(t *testing.T) {
	assembly, err := assembleWorkerWithPlugin(t, "worker-catalog", "alpha")
	if err != nil {
		t.Fatalf("worker 装配失败: %v", err)
	}
	defer assembly.Close()

	wiring := TeammateWiring{
		RoleName: "backend-coding", ToolsPolicy: "readwrite",
		WorkerPlugin: "alpha", Plugins: []string{"alpha"},
		SystemPrompt: "后端工程子代理角色提示词",
	}
	app := &SessiondApp{
		opts:   SessiondOptions{SessionID: "worker-catalog", Out: io.Discard, ErrOut: io.Discard},
		wiring: wiring,
	}
	if err := app.applyTeammateWiring(assembly); err != nil {
		t.Fatalf("applyTeammateWiring: %v", err)
	}
	prompt := wiring.systemPrompt(assembly.Skills)
	if !strings.Contains(prompt, "alpha-skill") {
		t.Fatalf("Worker system prompt 技能目录缺 alpha-skill：%q", prompt)
	}
	for _, forbidden := range []string{"beta-skill", "default-skill"} {
		if strings.Contains(prompt, forbidden) {
			t.Fatalf("Worker system prompt 混入其它插件技能 %q：%q", forbidden, prompt)
		}
	}

	// skill_activate 候选表来自同一份 activePlugin：beta 未知、available 只列 alpha。
	rt := newSkillActivateTestRuntime(t)
	registerSkillActivateForTest(t, rt, assembly.Skills)
	raw, err := rt.Agent().DirectDispatch(context.Background(), "skill_activate", `{"name":"beta-skill"}`)
	if err != nil {
		t.Fatalf("skill_activate(beta-skill): %v", err)
	}
	var unknown struct {
		Status    string   `json:"status"`
		Available []string `json:"available"`
	}
	if err := json.Unmarshal([]byte(raw), &unknown); err != nil {
		t.Fatalf("decode unknown skill reply %q: %v", raw, err)
	}
	if unknown.Status != "unknown_skill" || strings.Join(unknown.Available, ",") != "alpha-skill" {
		t.Fatalf("skill_activate 候选未限定所选插件：%+v (raw=%s)", unknown, raw)
	}
	raw, err = rt.Agent().DirectDispatch(context.Background(), "skill_activate", `{"name":"alpha-skill"}`)
	if err != nil {
		t.Fatalf("skill_activate(alpha-skill): %v", err)
	}
	var activated struct {
		Status string `json:"status"`
		Skill  string `json:"skill"`
	}
	if err := json.Unmarshal([]byte(raw), &activated); err != nil {
		t.Fatalf("decode activated reply %q: %v", raw, err)
	}
	if activated.Status != "activated" || activated.Skill != "alpha-skill" {
		t.Fatalf("所选插件技能应可激活：%+v (raw=%s)", activated, raw)
	}

	// 工具面按所选插件 include（alpha: [get_time]）收窄：写/终端/插件管理工具不可见。
	visible := map[string]bool{}
	for _, tool := range assembly.Runtime.VisibleTools(context.Background()) {
		visible[tool.Name] = true
	}
	if !visible["get_time"] {
		t.Fatalf("alpha include 的 get_time 应可见：%v", visible)
	}
	for _, hidden := range []string{"read_file", "write_file", "bash", "plugins_list"} {
		if visible[hidden] {
			t.Fatalf("所选插件 include 之外的工具 %q 不应可见：%v", hidden, visible)
		}
	}
}

// TestWorkerStartupFailsExplicitlyOnMissingPlugin 钉住插件不存在时启动显式失败：
// 不静默回退 default，错误点名缺失插件。
func TestWorkerStartupFailsExplicitlyOnMissingPlugin(t *testing.T) {
	start := time.Now()
	assembly, err := assembleWorkerWithPlugin(t, "worker-ghost", "ghost")
	if err == nil {
		assembly.Close()
		t.Fatal("worker 选定插件不存在时启动必须失败（不得静默回退 default）")
	}
	if !strings.Contains(err.Error(), "ghost") || !strings.Contains(err.Error(), "未定义") {
		t.Fatalf("启动失败必须点名缺失插件与已装列表：%v", err)
	}
	if time.Since(start) > 30*time.Second {
		t.Fatalf("失败路径耗时异常：%s", time.Since(start))
	}
}
