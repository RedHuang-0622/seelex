package dotsessiondapp

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/RedHuang-0622/seelex/boot/sessiondapp"
	"github.com/RedHuang-0622/seelex/boot/shared"
)

func writeDotTestPlugin(t *testing.T, root, name, description, skill string) {
	t.Helper()
	dir := filepath.Join(root, name)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	manifest := "---\nschema_version: 1\nname: " + name + "\ndescription: " + description + "\n---\n# " + name + "\n"
	if err := os.WriteFile(filepath.Join(dir, "plugin.md"), []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}
	if skill != "" {
		skillDir := filepath.Join(dir, skill)
		if err := os.MkdirAll(skillDir, 0o755); err != nil {
			t.Fatal(err)
		}
		body := "---\ndescription: " + skill + " desc\n---\n\n# " + skill + "\n"
		if err := os.WriteFile(filepath.Join(skillDir, "SKILL.md"), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// TestDotStewardCanListInstalledPlugins 钉住 Dot 纯管家可读已安装插件目录：
// plugins_list 复用共享注册函数、进入白名单，物理拔手后仍可见并能返回目录
// （name/description/include/exclude/skills/mcp_servers）。
func TestDotStewardCanListInstalledPlugins(t *testing.T) {
	pluginsRoot := t.TempDir()
	writeDotTestPlugin(t, pluginsRoot, "default", "默认插件", "goal")
	writeDotTestPlugin(t, pluginsRoot, "software-engineering", "软件工程能力包", "code-reviewer")
	t.Setenv("SEELEX_PLUGINS", pluginsRoot)

	if _, ok := sessiondapp.DotStewardToolWhitelist()["plugins_list"]; !ok {
		t.Fatal("Dot 管家白名单必须包含 plugins_list")
	}

	dataRoot := t.TempDir()
	storePath := filepath.Join(dataRoot, "sessions")
	if err := os.MkdirAll(storePath, 0o755); err != nil {
		t.Fatal(err)
	}
	ledger := newDotLedgerChildSessions(dotLedgerConfig{
		dotID: "dot-1", sessionID: "s-dot", workspaceID: "proj-a", dataRoot: dataRoot,
		link: newLedgerFakeLink(nil).link,
	})
	assembly, err := sessiondapp.RunRoleAssembly(storePath, "s-dot", shared.SessiondRoleDotSession,
		sessiondapp.DotChildSessionPorts{Children: ledger})
	if err != nil {
		t.Fatalf("dot-session 真实装配失败: %v", err)
	}
	defer assembly.Close()
	sessiondapp.ApplyDotStewardToolWhitelist(assembly, io.Discard)

	visible := map[string]bool{}
	for _, tool := range assembly.Runtime.AllTools() {
		visible[tool.Name] = true
	}
	if !visible["plugins_list"] {
		t.Fatalf("白名单物理拔手后 plugins_list 必须仍在工具面：%v", visible)
	}

	raw, err := assembly.Runtime.Agent().DirectDispatch(context.Background(), "plugins_list", `{}`)
	if err != nil {
		t.Fatalf("plugins_list: %v", err)
	}
	var views []struct {
		Name        string   `json:"name"`
		Description string   `json:"description"`
		Include     []string `json:"include"`
		Exclude     []string `json:"exclude"`
		Skills      []string `json:"skills"`
		MCPServers  []string `json:"mcp_servers"`
	}
	if err := json.Unmarshal([]byte(raw), &views); err != nil {
		t.Fatalf("decode plugins_list %q: %v", raw, err)
	}
	got := map[string]bool{}
	for _, view := range views {
		got[view.Name] = true
		if view.Name == "software-engineering" {
			if view.Description != "软件工程能力包" || strings.Join(view.Skills, ",") != "code-reviewer" {
				t.Fatalf("插件目录投影缺字段：%+v", view)
			}
		}
	}
	for _, want := range []string{"default", "software-engineering"} {
		if !got[want] {
			t.Fatalf("plugins_list 缺已装插件 %q：%s", want, raw)
		}
	}
}
