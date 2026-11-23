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
	// Pinned 是宿主的**自我钉住**声明（v26 新增，可选；缺省 false = 旧行为）。
	//
	// 为什么宿主要能自报 pinned：Dot 的 master 宿主是常驻会话（plan §6.3），
	// 它从 spec 读到自己是谁的那一刻就注定不进 LRU 驱逐候选——等别人
	// （管理面板 / 驱动）事后补一针 session.pin，注册与 pin 之间有一个
	// "容量满 → sweep 正好扫过"的窗口，宿主可能刚注册就被淘汰。
	// 判据复用既有 PinReasons 记账（写 user_pinned 进索引行），不新增第二份
	// pin 事实源；LRU 判据（Reasons → isEvictable）零改动。
	Pinned bool `json:"pinned,omitempty"`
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
