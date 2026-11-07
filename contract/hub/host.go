package hub

import (
	"encoding/json"
	"fmt"
)

// HostRegisterParams is the single wire shape for host.register.
type HostRegisterParams struct {
	UPID      UPID                `json:"upid"`
	ProjectID string              `json:"project_id,omitempty"`
	Parent    *SubsessionIdentity `json:"parent,omitempty"`
}

// Validate checks the host identity and optional parent identity.
func (p HostRegisterParams) Validate() error {
	if err := p.UPID.Validate(); err != nil {
		return fmt.Errorf("hub: host.register params: %w", err)
	}
	if p.Parent != nil && !p.Parent.IsZero() {
		if err := p.Parent.Validate(); err != nil {
			return fmt.Errorf("hub: host.register parent: %w", err)
		}
	}
	return nil
}

// HostRegisterResult is the single wire shape for a host.register reply.
type HostRegisterResult struct {
	Lease               Lease           `json:"lease"`
	Registered          bool            `json:"registered"`
	EpochAssigned       bool            `json:"epoch_assigned"`
	PreviousEpoch       uint64          `json:"previous_epoch,omitempty"`
	Takeover            bool            `json:"takeover,omitempty"`
	InterruptedTurns    []string        `json:"interrupted_turns,omitempty"`
	LeaseTTLMS          int64           `json:"lease_ttl_ms"`
	HeartbeatIntervalMS int64           `json:"heartbeat_interval_ms"`
	ServerTime          string          `json:"server_time"`
	SettingsVersion     uint64          `json:"settings_version,omitempty"`
	Settings            json.RawMessage `json:"settings,omitempty"`
}

// Validate checks a granted lease when registration succeeded.
func (r HostRegisterResult) Validate() error {
	if !r.Registered {
		return nil
	}
	if err := r.Lease.Validate(); err != nil {
		return fmt.Errorf("hub: host.register result: %w", err)
	}
	return nil
}

// HostHeartbeatParams is the single wire shape for host.heartbeat.
type HostHeartbeatParams struct {
	UPID        UPID     `json:"upid"`
	BusyReasons []string `json:"busy_reasons,omitempty"`
	Phase       string   `json:"phase,omitempty"`
}

// Validate checks the writer identity and optional status vocabulary.
func (p HostHeartbeatParams) Validate() error {
	if err := p.UPID.Validate(); err != nil {
		return fmt.Errorf("hub: host.heartbeat params: %w", err)
	}
	for _, reason := range p.BusyReasons {
		if !BusyReason(reason).IsKnown() {
			return fmt.Errorf("hub: host.heartbeat busy reason %q: %w", reason, ErrUnknownBusyReason)
		}
	}
	if p.Phase != "" && !IsKnownHostPhase(p.Phase) {
		return fmt.Errorf("hub: host.heartbeat phase %q: %w", p.Phase, ErrUnknownHostPhase)
	}
	return nil
}

// HostHeartbeatResult is the single wire shape for a host.heartbeat reply.
type HostHeartbeatResult struct {
	Lease               Lease  `json:"lease"`
	LeaseTTLMS          int64  `json:"lease_ttl_ms"`
	HeartbeatIntervalMS int64  `json:"heartbeat_interval_ms"`
	ServerTime          string `json:"server_time"`
}

// Validate checks that a successful heartbeat renewed a valid lease.
func (r HostHeartbeatResult) Validate() error {
	if err := r.Lease.Validate(); err != nil {
		return fmt.Errorf("hub: host.heartbeat result: %w", err)
	}
	return nil
}
