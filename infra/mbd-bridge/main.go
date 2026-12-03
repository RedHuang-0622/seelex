// Command mbd-bridge is the transport adapter shipped inside plugins/mbd-studio.
//
// Two modes, selected by the first argument (see plugin.md):
//
//	mbd-bridge omedit    stdio ⇄ OMEdit's Streamable-HTTP MCP
//	mbd-bridge freecad   passthrough to the configured freecad-mcp process
//
// Both modes degrade to an empty tool surface instead of failing to start:
// plugin activation is all-or-nothing (one failed attach rolls back the whole
// plugin), so a missing host application must not take the other capability down.
package main

import (
	"fmt"
	"os"
	"time"
)

const readyTimeout = 30 * time.Second

func main() {
	mode := "omedit"
	if len(os.Args) > 1 {
		mode = os.Args[1]
	}
	switch mode {
	case "omedit":
		runOMEdit()
	case "freecad":
		runFreeCAD()
	default:
		fail(fmt.Errorf("unknown mode %q (want omedit or freecad)", mode))
	}
}

// runOMEdit proxies the modelling side. Any startup problem becomes an empty
// tool surface carrying an explanatory `instructions` field.
func runOMEdit() {
	cfg, err := load()
	if err != nil {
		stub(err.Error() + "\n建模面不可用：请检查 mbd-studio.local.yaml 的 install_path。")
		return
	}
	if cfg.InstallPath == "" {
		stub("建模面不可用：mbd-studio.local.yaml 未配置 OpenModelica 的 install_path。")
		return
	}
	if err := ensureReady(cfg, readyTimeout); err != nil {
		stub("建模面不可用：" + err.Error())
		return
	}
	if err := newProxy(cfg).serve(os.Stdin, os.Stdout); err != nil {
		fail(err)
	}
}

// stub serves an empty MCP tool list and exits when the client closes stdin.
func stub(instructions string) {
	if err := serveStub(os.Stdin, os.Stdout, instructions); err != nil {
		fail(err)
	}
}

func fail(err error) {
	fmt.Fprintf(os.Stderr, "[mbd-bridge] %v\n", err)
	os.Exit(1)
}
