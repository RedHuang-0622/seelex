package main

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func fakeInstall(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	bin := filepath.Join(home, "bin")
	if err := os.MkdirAll(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{exeName("omc"), exeName("OMEdit")} {
		if err := os.WriteFile(filepath.Join(bin, name), []byte("stub"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	return home
}

// D2：首次使用没有配置时，应探测到安装路径并写回 local.yaml。
func TestProbeWritesLocalConfig(t *testing.T) {
	home := fakeInstall(t)
	cfgPath := filepath.Join(t.TempDir(), "mbd-studio.local.yaml")
	t.Setenv("SEELEX_MBD_CONFIG", cfgPath)
	t.Setenv("OPENMODELICAHOME", home)

	cfg, err := load()
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if cfg.InstallPath != home {
		t.Fatalf("install path = %q, want %q", cfg.InstallPath, home)
	}
	if cfg.MCPPort != 3000 {
		t.Fatalf("default port = %d, want 3000", cfg.MCPPort)
	}
	if len(cfg.Tools) != len(DefaultTools) {
		t.Fatalf("default tools = %d, want %d", len(cfg.Tools), len(DefaultTools))
	}
	raw, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatalf("config not written: %v", err)
	}
	if !strings.Contains(string(raw), "install_path:") {
		t.Fatalf("written config missing install_path:\n%s", raw)
	}

	// 用户手改后，第二次加载不得覆盖。
	edited := "install_path: " + strconv.Quote(home+"-edited") + "\n"
	if err := os.WriteFile(cfgPath, []byte(edited), 0o644); err != nil {
		t.Fatal(err)
	}
	again, err := load()
	if err != nil {
		t.Fatalf("reload: %v", err)
	}
	if again.InstallPath != home+"-edited" {
		t.Fatalf("reload overwrote user edit: %q", again.InstallPath)
	}
}

// 探测全部失败时必须显式报错并指出 install_path，而不是静默使用空配置。
func TestProbeFailsLoudly(t *testing.T) {
	cfgPath := filepath.Join(t.TempDir(), "mbd-studio.local.yaml")
	t.Setenv("SEELEX_MBD_CONFIG", cfgPath)
	t.Setenv("OPENMODELICAHOME", "")

	env := probeEnv{
		GOOS:     "linux",
		Getenv:   func(string) string { return "" },
		LookPath: func(string) (string, error) { return "", os.ErrNotExist },
		Glob:     func(string) ([]string, error) { return nil, nil },
		Stat:     func(string) error { return os.ErrNotExist },
	}
	if _, err := env.probe(); err == nil {
		t.Fatal("probe with no candidates must fail")
	}

	if _, err := load(); err == nil {
		t.Fatal("load must fail when nothing is detected")
	} else if !strings.Contains(err.Error(), "install_path") {
		t.Fatalf("error should point at install_path, got: %v", err)
	}
	if _, err := os.Stat(cfgPath); !os.IsNotExist(err) {
		t.Fatalf("failed probe must not create a config file")
	}
}

func TestProbeValidatesToolchain(t *testing.T) {
	// 目录存在但缺 bin/omc → 不接受。
	empty := t.TempDir()
	env := probeEnv{
		GOOS: "linux",
		Getenv: func(key string) string {
			if key == "OPENMODELICAHOME" {
				return empty
			}
			return ""
		},
		LookPath: func(string) (string, error) { return "", os.ErrNotExist },
		Glob:     func(string) ([]string, error) { return nil, nil },
		Stat:     func(string) error { return os.ErrNotExist },
	}
	if _, err := env.probe(); err == nil {
		t.Fatal("candidate without bin/omc must be rejected")
	}
}

func TestReadConfigFillsDerivedPaths(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "mbd-studio.local.yaml")
	if err := os.WriteFile(path, []byte("install_path: /opt/openmodelica\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, err := readConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.OmcExe != filepath.Join("/opt/openmodelica", "bin", exeName("omc")) {
		t.Fatalf("omc_exe = %q", cfg.OmcExe)
	}
	if cfg.OutputDir == "" {
		t.Fatal("output_dir default missing")
	}
	if len(cfg.Tools) != len(DefaultTools) {
		t.Fatalf("tools default = %v", cfg.Tools)
	}
}

// 只有 CAD 配置（没装 OpenModelica）也是合法配置：合并插件里两个依赖互不连坐。
func TestReadConfigAcceptsCADOnly(t *testing.T) {
	path := filepath.Join(t.TempDir(), "mbd-studio.local.yaml")
	body := "freecad_mcp: 'C:\\tools\\freecad-mcp.exe'\n"
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, err := readConfig(path)
	if err != nil {
		t.Fatalf("CAD-only config must be accepted: %v", err)
	}
	if cfg.InstallPath != "" {
		t.Fatalf("install_path should stay empty, got %q", cfg.InstallPath)
	}
	if len(cfg.FreeCADArgs) != 2 || cfg.FreeCADArgs[0] != "--mode" {
		t.Fatalf("freecad_args default = %v", cfg.FreeCADArgs)
	}
}
