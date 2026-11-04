package hub

import "time"

// Lease timing is part of the host/board contract: the board returns these
// values on register and heartbeat so the host does not carry a second copy.
const (
	// LeaseTTL is the interval after which an unrefreshed writer lease expires.
	LeaseTTL = 30 * time.Second
	// HeartbeatInterval is the host renewal cadence (one third of LeaseTTL).
	HeartbeatInterval = LeaseTTL / 3
)
