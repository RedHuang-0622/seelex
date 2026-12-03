package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"gopkg.in/yaml.v3"
)

// DefaultTools is the curated tool surface. OMEdit exposes 35 tools whose
// schemas total ~26 KB; that is a permanent context tax for every turn, and
// the extra tools (shape drawing, placement tweaks) are not what an agent
// needs to build or tune a model.
var DefaultTools = []string{
	"activeModel",
	"getSourceCode",
	"setSourceCode",
	"setElementModifierValue",
	"listComponents",
	"listComponentParameters",
	"simulate",
	"resimulate",
	"plot",
	"classDiagram",
}

// Config is the plugin-local configuration. It lives next to plugin.md so the
// plugin stays self-contained; it is generated on first use and never shipped.
type Config struct {
	InstallPath string   `yaml:"install_path"`
	OmcExe      string   `yaml:"omc_exe"`
	OMeditExe   string   `yaml:"omedit_exe"`
	MCPPort     int      `yaml:"mcp_port"`
	LaunchModel string   `yaml:"launch_model"`
	OutputDir   string   `yaml:"output_dir"`
	Tools       []string `yaml:"tools"`

	// CAD side: the FreeCAD MCP server is an external process we only launch.
	FreeCADMCP  string   `yaml:"freecad_mcp"`
	FreeCADArgs []string `yaml:"freecad_args"`
	FreeCADEnv  []string `yaml:"freecad_env"`

	path string `yaml:"-"`
}

// configFileName is derived from the plugin directory name so renaming the
// plugin does not leave a dead config file behind.
func configFileName() string {
	exe, err := os.Executable()
	if err != nil {
		return "mbd-studio.local.yaml"
	}
	// <plugin>/bin/mbd-bridge -> <plugin>
	return filepath.Base(filepath.Dir(filepath.Dir(exe))) + ".local.yaml"
}

// configPath resolves <plugin>/<plugin>.local.yaml, or the explicit override
// (used by tests and by users who keep config elsewhere).
func configPath() (string, error) {
	if override := strings.TrimSpace(os.Getenv("SEELEX_MBD_CONFIG")); override != "" {
		return override, nil
	}
	exe, err := os.Executable()
	if err != nil {
		return "", fmt.Errorf("locate bridge executable: %w", err)
	}
	pluginRoot := filepath.Dir(filepath.Dir(exe))
	return filepath.Join(pluginRoot, configFileName()), nil
}

// load returns the config, probing and persisting one on first use.
func load() (Config, error) {
	path, err := configPath()
	if err != nil {
		return Config{}, err
	}
	if cfg, err := readConfig(path); err == nil {
		return cfg, nil
	} else if !os.IsNotExist(err) {
		return Config{}, err
	}

	cfg, err := systemProbeEnv().probe()
	if err != nil {
		return Config{}, fmt.Errorf(
			"no OpenModelica configuration at %s and auto-detection failed: %w\n"+
				"create the file with an install_path pointing at your OpenModelica directory",
			path, err)
	}
	cfg.path = path
	if err := writeConfig(path, cfg); err != nil {
		return Config{}, fmt.Errorf("write %s: %w", path, err)
	}
	return cfg, nil
}

func readConfig(path string) (Config, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return Config{}, err
	}
	var cfg Config
	if err := yaml.Unmarshal(raw, &cfg); err != nil {
		return Config{}, fmt.Errorf("parse %s: %w", path, err)
	}
	cfg.path = path
	cfg.applyDefaults()
	return cfg, nil
}

func (c *Config) applyDefaults() {
	if c.MCPPort == 0 {
		c.MCPPort = 3000
	}
	if len(c.Tools) == 0 {
		c.Tools = append([]string(nil), DefaultTools...)
	}
	c.InstallPath = strings.TrimRight(strings.TrimSpace(c.InstallPath), `\/`)
	if c.OmcExe == "" && c.InstallPath != "" {
		c.OmcExe = filepath.Join(c.InstallPath, "bin", exeName("omc"))
	}
	if c.OMeditExe == "" && c.InstallPath != "" {
		c.OMeditExe = filepath.Join(c.InstallPath, "bin", exeName("OMEdit"))
	}
	if strings.TrimSpace(c.OutputDir) == "" {
		c.OutputDir = filepath.Join(os.TempDir(), "seelex-omedit")
	}
	c.FreeCADMCP = strings.TrimSpace(c.FreeCADMCP)
	if c.FreeCADMCP != "" && len(c.FreeCADArgs) == 0 {
		c.FreeCADArgs = []string{"--mode", "xmlrpc"}
	}
}

func writeConfig(path string, cfg Config) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	body := renderConfig(cfg)
	return os.WriteFile(path, []byte(body), 0o644)
}

// renderConfig writes a commented template: the file is meant to be edited by
// hand when detection picks the wrong install.
func renderConfig(cfg Config) string {
	var b strings.Builder
	b.WriteString("# MBD Studio 插件本机配置（首次使用自动生成，可手工修改）\n")
	b.WriteString("# 修改后重启 Seelex 或重新激活本插件生效。\n\n")
	b.WriteString("# ── 建模面：OpenModelica ──\n")
	fmt.Fprintf(&b, "install_path: %q\n", cfg.InstallPath)
	if cfg.OmcExe != "" {
		fmt.Fprintf(&b, "omc_exe: %q\n", cfg.OmcExe)
	}
	if cfg.OMeditExe != "" {
		fmt.Fprintf(&b, "omedit_exe: %q\n", cfg.OMeditExe)
	}
	fmt.Fprintf(&b, "mcp_port: %d\n", cfg.MCPPort)
	if cfg.LaunchModel != "" {
		fmt.Fprintf(&b, "launch_model: %q\n", cfg.LaunchModel)
	}
	fmt.Fprintf(&b, "output_dir: %q\n", cfg.OutputDir)
	b.WriteString("\n# tools 留空表示使用内置白名单（10 个建模工具）\n")
	if len(cfg.Tools) > 0 {
		b.WriteString("tools:\n")
		for _, t := range cfg.Tools {
			fmt.Fprintf(&b, "  - %s\n", t)
		}
	}

	b.WriteString("\n# ── 结构面：FreeCAD MCP（留空则 cad server 退化为空工具面）──\n")
	if cfg.FreeCADMCP == "" {
		b.WriteString("# freecad_mcp: 'C:\\Users\\me\\anaconda3\\Scripts\\freecad-mcp.exe'\n")
	} else {
		fmt.Fprintf(&b, "freecad_mcp: %q\n", cfg.FreeCADMCP)
	}
	if len(cfg.FreeCADArgs) > 0 {
		b.WriteString("freecad_args:\n")
		for _, a := range cfg.FreeCADArgs {
			fmt.Fprintf(&b, "  - %s\n", a)
		}
	}
	return b.String()
}
