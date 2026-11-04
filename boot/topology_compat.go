package boot

import "github.com/RedHuang-0622/seelex/boot/shared"

type Topology = shared.Topology

const (
	TopologyMono  = shared.TopologyMono
	TopologySplit = shared.TopologySplit
)

var (
	ParseTopology   = shared.ParseTopology
	ResolveTopology = shared.ResolveTopology
)
