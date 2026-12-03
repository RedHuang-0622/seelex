package main

import (
	"fmt"
	"net"
	"os"
	"strconv"
	"strings"
	"time"
)

const freecadXMLRPCPort = 9875

// preflightFreeCAD checks the one dependency freecad-mcp cannot survive without.
//
// In xmlrpc mode freecad-mcp connects to a running FreeCAD on localhost:9875
// before answering any MCP request. Without it the child prints a Python
// traceback and exits, so the MCP client never completes `initialize` — which
// for a plugin means "attach failed, roll back everything", including modelling.
// Refusing up front turns that into a degraded-but-alive tool surface.
func preflightFreeCAD(cfg Config) error {
	if !usesXMLRPC(cfg.FreeCADArgs) {
		return nil
	}
	port := xmlrpcPort(cfg.FreeCADEnv)
	address := fmt.Sprintf("127.0.0.1:%d", port)
	conn, err := net.DialTimeout("tcp", address, 1500*time.Millisecond)
	if err != nil {
		return fmt.Errorf("FreeCAD 未运行（XML-RPC %s 不可达）：先启动 FreeCAD 再重新激活插件", address)
	}
	_ = conn.Close()
	return nil
}

func usesXMLRPC(args []string) bool {
	for i, arg := range args {
		switch {
		case arg == "--mode" && i+1 < len(args):
			return strings.EqualFold(args[i+1], "xmlrpc")
		case strings.HasPrefix(arg, "--mode="):
			return strings.EqualFold(strings.TrimPrefix(arg, "--mode="), "xmlrpc")
		}
	}
	return false
}

// xmlrpcPort reads the port freecad-mcp will talk to; env wins so unusual
// setups can point the probe at the right place.
func xmlrpcPort(env []string) int {
	for _, kv := range env {
		key, value, ok := strings.Cut(kv, "=")
		if !ok || !strings.EqualFold(strings.TrimSpace(key), "FREECAD_XMLRPC_PORT") {
			continue
		}
		if port, err := strconv.Atoi(strings.TrimSpace(value)); err == nil && port > 0 {
			return port
		}
	}
	if raw := strings.TrimSpace(os.Getenv("FREECAD_XMLRPC_PORT")); raw != "" {
		if port, err := strconv.Atoi(raw); err == nil && port > 0 {
			return port
		}
	}
	return freecadXMLRPCPort
}
