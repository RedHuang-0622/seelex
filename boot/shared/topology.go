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
// not explicitly supplied.
func ResolveTopology(raw, frontend string, explicit bool) (Topology, error) {
	topology, err := ParseTopology(raw)
	if err != nil {
		return "", err
	}
	if explicit {
		return topology, nil
	}
	if strings.EqualFold(strings.TrimSpace(frontend), "tui") {
		return TopologySplit, nil
	}
	return topology, nil
}
