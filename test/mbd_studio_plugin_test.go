package test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/RedHuang-0622/seelex/backend/engine/plugin"
	"github.com/RedHuang-0622/seelex/internal/pluginstest"
)

// MBD Studio 是"建模 + CAD"的合并插件：两个能力各由一个 stdio MCP server 提供，
// 且都由插件自带的桥接二进制拉起。这条守门钉住三件事：
//  1. 两个 server 都在（缺一个就少一条能力面）；
//  2. command 是插件根相对路径（绝对路径不可移植，见 plugins/README.md）；
//  3. 加载器把两个命令都解析到插件根内，且指向同一个桥接二进制。
func TestMBDStudioPluginDeclaresBothServers(t *testing.T) {
	pluginstest.SkipIfMissing(t)
	root := filepath.Join("plugins", "mbd-studio")
	raw, err := os.ReadFile(filepath.Join(root, "plugin.md"))
	if err != nil {
		t.Fatalf("MBD 插件未落盘: %v", err)
	}
	body := string(raw)
	if !strings.Contains(body, "mcp_servers:") {
		t.Fatal("plugin.md 必须声明 mcp_servers，否则桥接程序不会被拉起")
	}
	if !strings.Contains(body, "command: ./bin/mbd-bridge") {
		t.Fatal("manifest 必须写插件根相对命令 ./bin/mbd-bridge")
	}
	// 只检查 front matter：正文里的配置示例出现 Windows 路径是正常的。
	if strings.Contains(frontMatter(body), `C:\`) {
		t.Fatal("manifest front matter 不得写开发机绝对路径")
	}

	loaded, err := plugin.NewLoader("plugins").LoadAll()
	if err != nil {
		t.Fatalf("load plugins: %v", err)
	}
	rootAbs, err := filepath.Abs(root)
	if err != nil {
		t.Fatal(err)
	}

	var found bool
	for _, p := range loaded {
		if p.Name != "mbd-studio" {
			continue
		}
		found = true
		if len(p.MCPServers) != 2 {
			t.Fatalf("mbd-studio 应声明 2 个 MCP server（model + cad），实际 %d", len(p.MCPServers))
		}
		modes := map[string]bool{}
		for _, server := range p.MCPServers {
			if server.Transport != "stdio" {
				t.Fatalf("%s: transport = %q, want stdio", server.Name, server.Transport)
			}
			if !filepath.IsAbs(server.Command) {
				t.Fatalf("%s: 加载后 command 应已解析为绝对路径，实际 %q", server.Name, server.Command)
			}
			if !strings.HasPrefix(strings.ToLower(server.Command), strings.ToLower(rootAbs)) {
				t.Fatalf("%s: command 解析到了插件根之外: %q", server.Name, server.Command)
			}
			if !strings.Contains(server.Command, "mbd-bridge") {
				t.Fatalf("%s: command 应指向 mbd-bridge，实际 %q", server.Name, server.Command)
			}
			if len(server.Args) == 0 {
				t.Fatalf("%s: 必须用首个参数选择模式（omedit/freecad）", server.Name)
			}
			modes[server.Args[0]] = true
		}
		if !modes["omedit"] || !modes["freecad"] {
			t.Fatalf("两个模式必须都在: %v", modes)
		}
	}
	if !found {
		t.Fatal("加载器没有读到 mbd-studio 插件")
	}
}

// 合并后两个能力族的 Skill 都必须可装载：agent 靠它们知道怎么用工具、怎么做校验。
func TestMBDStudioSkillsLoad(t *testing.T) {
	pluginstest.SkipIfMissing(t)
	loaded, err := plugin.NewLoader("plugins").LoadAll()
	if err != nil {
		t.Fatalf("load plugins: %v", err)
	}
	for _, p := range loaded {
		if p.Name != "mbd-studio" {
			continue
		}
		names := map[string]bool{}
		for _, skill := range p.Skills {
			names[skill.Name] = true
		}
		if !names["modelica"] {
			t.Fatalf("缺少 modelica 技能: %v", names)
		}
		if !names["cad-core"] {
			t.Fatalf("缺少 cad-core 技能: %v", names)
		}
		return
	}
	t.Fatal("mbd-studio 插件未加载")
}

// frontMatter 截出 plugin.md 的 YAML 段（首个 --- 到第二个 --- 之间）。
func frontMatter(body string) string {
	lines := strings.Split(body, "\n")
	for i := 1; i < len(lines); i++ {
		if strings.TrimSpace(lines[i]) == "---" {
			return strings.Join(lines[:i], "\n")
		}
	}
	return body
}
