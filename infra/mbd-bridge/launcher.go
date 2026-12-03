package main

import (
	"fmt"
	"os"
	"os/exec"
	"strings"
)

// runFreeCAD hands stdio to the external FreeCAD MCP process. There is no
// protocol work here on purpose: freecad-mcp already speaks MCP over stdio, the
// bridge only adds discovery + the "missing dependency" story.
func runFreeCAD() {
	cfg, err := load()
	if err != nil {
		stub(freecadHint(err.Error()))
		return
	}
	if cfg.FreeCADMCP == "" {
		stub(freecadHint("mbd-studio.local.yaml 未配置 freecad_mcp"))
		return
	}
	if info, statErr := os.Stat(cfg.FreeCADMCP); statErr != nil || info.IsDir() {
		stub(freecadHint(fmt.Sprintf("freecad_mcp 指向的文件不可用: %s", cfg.FreeCADMCP)))
		return
	}
	// freecad-mcp starts happily and then dies on the first XML-RPC call when
	// FreeCAD is not running — with no MCP handshake at all, which would make the
	// client's attach time out and roll back the whole plugin. Probe first.
	if err := preflightFreeCAD(cfg); err != nil {
		stub(freecadHint(err.Error()))
		return
	}

	cmd := exec.Command(cfg.FreeCADMCP, cfg.FreeCADArgs...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	cmd.Env = freecadEnv(cfg.FreeCADEnv)
	cmd.Dir = strings.TrimSpace(cfg.InstallPath)

	if err := cmd.Run(); err != nil {
		// The process existed but could not serve: degrade rather than abort the
		// plugin, and leave the reason on stderr for whoever reads the logs.
		fmt.Fprintf(os.Stderr, "[mbd-bridge] freecad-mcp exited: %v\n", err)
	}
}

// freecadEnv keeps the environment the old plugin.md declared, unless the user
// already overrode it.
func freecadEnv(extra []string) []string {
	env := os.Environ()
	have := map[string]bool{}
	for _, kv := range env {
		if key, _, ok := strings.Cut(kv, "="); ok {
			have[strings.ToUpper(key)] = true
		}
	}
	defaults := []string{"PYTHONIOENCODING=utf-8", "FREECAD_TIMEOUT_MS=120000"}
	for _, kv := range append(defaults, extra...) {
		key, _, _ := strings.Cut(kv, "=")
		if have[strings.ToUpper(key)] {
			continue
		}
		env = append(env, kv)
	}
	return env
}

func freecadHint(reason string) string {
	return "结构面（FreeCAD MCP）不可用：" + reason +
		"\nCAD 仍可走 cad-batch + FreeCADCmd（bash），见 $cad-batch。" +
		"\n在 mbd-studio.local.yaml 里把 freecad_mcp 指向 freecad-mcp 可执行文件即可启用交互式 CAD。"
}
