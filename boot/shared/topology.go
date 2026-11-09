package shared

import (
	"fmt"
	"strings"
)

// Topology is the frontend/engine placement mode.
type Topology string

const (
	TopologyMono  Topology = "mono"
	TopologySplit Topology = "split"
)

// ParseTopology parses only the literal -topology value.
func ParseTopology(value string) (Topology, error) {
	switch Topology(strings.ToLower(strings.TrimSpace(value))) {
	case "", TopologyMono:
		return TopologyMono, nil
	case TopologySplit:
		return TopologySplit, nil
	default:
		return "", fmt.Errorf("拓扑形态 %q 不在词表内（只接受 mono|split）", value)
	}
}

// ResolveTopology applies the frontend-specific default only when the flag was
// not explicitly supplied. gui 与 tui 一样缺省 split（2026-11-07 用户裁决：解耦
// 形态是本机主形态，裸拉 exe / 双击不得再落单体；-topology=mono 逃生口保留）；
// headless / backend 维持 mono 缺省（无人值守/宿主装配表语义不变）。
func ResolveTopology(raw, frontend string, explicit bool) (Topology, error) {
	topology, err := ParseTopology(raw)
	if err != nil {
		return "", err
	}
	if explicit {
		return topology, nil
	}
	frontend = strings.TrimSpace(frontend)
	if strings.EqualFold(frontend, "tui") || strings.EqualFold(frontend, "gui") {
		return TopologySplit, nil
	}
	return topology, nil
}
