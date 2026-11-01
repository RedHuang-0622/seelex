package hub

import (
	"context"
	"sort"
	"sync"
	"time"

	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
)

// 内存实现骨架：只保证端口语义（冲突显式失败、返回副本、顺序稳定），
// 不实现淘汰/扇出/持久化。P0 的用途是让驱动与宿主的用例先跑起来。

// MemoryIndex 是 SessionIndex 的内存实现。
type MemoryIndex struct {
	mu      sync.RWMutex
	entries map[string]contracthub.SessionEntry
}

// NewMemoryIndex 创建空的会话索引。
func NewMemoryIndex() *MemoryIndex {
	return &MemoryIndex{entries: make(map[string]contracthub.SessionEntry)}
}

var _ SessionIndex = (*MemoryIndex)(nil)

// Put 校验后写入（同 ID 覆盖）。
func (m *MemoryIndex) Put(ctx context.Context, entry contracthub.SessionEntry) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := entry.Validate(); err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.entries == nil {
		m.entries = make(map[string]contracthub.SessionEntry)
	}
	m.entries[entry.SessionID] = entry.Clone()
	return nil
}

// Get 读一行（返回副本）。
func (m *MemoryIndex) Get(ctx context.Context, sessionID string) (contracthub.SessionEntry, error) {
	if err := ctx.Err(); err != nil {
		return contracthub.SessionEntry{}, err
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	entry, ok := m.entries[sessionID]
	if !ok {
		return contracthub.SessionEntry{}, ErrSessionNotFound
	}
	return entry.Clone(), nil
}

// Remove 删除一行（不存在不算错：索引是派生数据）。
func (m *MemoryIndex) Remove(ctx context.Context, sessionID string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.entries, sessionID)
	return nil
}

// List 按 SessionID 升序返回全部行。
func (m *MemoryIndex) List(ctx context.Context) ([]contracthub.SessionEntry, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	entries := make([]contracthub.SessionEntry, 0, len(m.entries))
	for _, entry := range m.entries {
		entries = append(entries, entry.Clone())
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].SessionID < entries[j].SessionID })
	return entries, nil
}

// MemoryLeases 是 LeaseArbiter 的内存实现（epoch 持久化不在这里）。
type MemoryLeases struct {
	mu     sync.Mutex
	leases map[string]contracthub.Lease
	// Now 可注入，便于测试到期与接管；nil 时用 time.Now。
	Now func() time.Time
}

// NewMemoryLeases 创建空的租约表。
func NewMemoryLeases() *MemoryLeases {
	return &MemoryLeases{leases: make(map[string]contracthub.Lease)}
}

var _ LeaseArbiter = (*MemoryLeases)(nil)

func (m *MemoryLeases) now() time.Time {
	if m.Now != nil {
		return m.Now()
	}
	return time.Now()
}

// Acquire 抢占写权：同 UPID 幂等续约、他人持有报 ErrLeaseHeld（带当前持有者）、
// 旧 epoch 报 ErrLeaseStale。
func (m *MemoryLeases) Acquire(ctx context.Context, candidate contracthub.Lease) (contracthub.Lease, error) {
	if err := ctx.Err(); err != nil {
		return contracthub.Lease{}, err
	}
	if err := candidate.Validate(); err != nil {
		return contracthub.Lease{}, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.leases == nil {
		m.leases = make(map[string]contracthub.Lease)
	}
	current, held := m.leases[candidate.SessionID]
	switch {
	case !held:
	case current.Holds(candidate.UPID):
		m.leases[candidate.SessionID] = candidate
		return candidate, nil
	case !current.Expired(m.now()):
		return current, ErrLeaseHeld
	case candidate.Epoch <= current.Epoch:
		return current, ErrLeaseStale
	}
	m.leases[candidate.SessionID] = candidate
	return candidate, nil
}

// Renew 延长自己的租约；不是当前写者一律拒绝。
func (m *MemoryLeases) Renew(ctx context.Context, upid contracthub.UPID, expiresAt time.Time) (contracthub.Lease, error) {
	if err := ctx.Err(); err != nil {
		return contracthub.Lease{}, err
	}
	if expiresAt.IsZero() {
		return contracthub.Lease{}, contracthub.ErrMissingExpiresAt
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	current, held := m.leases[upid.SessionID]
	if !held {
		return contracthub.Lease{}, ErrLeaseNotFound
	}
	if !current.Holds(upid) {
		return current, ErrLeaseStale
	}
	current.ExpiresAt = expiresAt
	m.leases[upid.SessionID] = current
	return current, nil
}

// Release 交还写权（只有当前写者能交；旧 epoch 报 ErrLeaseStale）。
func (m *MemoryLeases) Release(ctx context.Context, upid contracthub.UPID) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	current, held := m.leases[upid.SessionID]
	if !held {
		return ErrLeaseNotFound
	}
	if !current.Holds(upid) {
		return ErrLeaseStale
	}
	delete(m.leases, upid.SessionID)
	return nil
}

// Current 返回该会话当前的租约（无租约报 ErrLeaseNotFound）。
func (m *MemoryLeases) Current(ctx context.Context, sessionID string) (contracthub.Lease, error) {
	if err := ctx.Err(); err != nil {
		return contracthub.Lease{}, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	current, held := m.leases[sessionID]
	if !held {
		return contracthub.Lease{}, ErrLeaseNotFound
	}
	return current, nil
}

// MemoryObservers 是 ObserverRegistry 的内存实现。
type MemoryObservers struct {
	mu           sync.Mutex
	observations map[string]contracthub.Observation
}

// NewMemoryObservers 创建空的观察者表。
func NewMemoryObservers() *MemoryObservers {
	return &MemoryObservers{observations: make(map[string]contracthub.Observation)}
}

var _ ObserverRegistry = (*MemoryObservers)(nil)

// Register 登记观察者（同 ID 重复登记显式失败，不静默覆盖游标）。
func (m *MemoryObservers) Register(ctx context.Context, observation contracthub.Observation) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := observation.Validate(); err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.observations == nil {
		m.observations = make(map[string]contracthub.Observation)
	}
	if _, exists := m.observations[observation.ObserverID]; exists {
		return ErrObserverExists
	}
	stored := observation.Clone()
	if stored.Cursors == nil {
		stored.Cursors = make(map[string]uint64)
	}
	m.observations[observation.ObserverID] = stored
	return nil
}

// Get 读一条登记（返回副本）。
func (m *MemoryObservers) Get(ctx context.Context, observerID string) (contracthub.Observation, error) {
	if err := ctx.Err(); err != nil {
		return contracthub.Observation{}, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	observation, ok := m.observations[observerID]
	if !ok {
		return contracthub.Observation{}, ErrObserverNotFound
	}
	return observation.Clone(), nil
}

// Ack 推进游标：只允许前进（乱序旧 ack 不会把游标退回去）。
func (m *MemoryObservers) Ack(ctx context.Context, observerID string, cursors map[string]uint64) (contracthub.Observation, error) {
	if err := ctx.Err(); err != nil {
		return contracthub.Observation{}, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	observation, ok := m.observations[observerID]
	if !ok {
		return contracthub.Observation{}, ErrObserverNotFound
	}
	if observation.Cursors == nil {
		observation.Cursors = make(map[string]uint64, len(cursors))
	}
	for sessionID, seq := range cursors {
		if seq > observation.Cursors[sessionID] {
			observation.Cursors[sessionID] = seq
		}
	}
	m.observations[observerID] = observation
	return observation.Clone(), nil
}

// Unregister 注销观察者。
func (m *MemoryObservers) Unregister(ctx context.Context, observerID string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.observations[observerID]; !ok {
		return ErrObserverNotFound
	}
	delete(m.observations, observerID)
	return nil
}

// List 按 ObserverID 升序返回全部登记。
func (m *MemoryObservers) List(ctx context.Context) ([]contracthub.Observation, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	observations := make([]contracthub.Observation, 0, len(m.observations))
	for _, observation := range m.observations {
		observations = append(observations, observation.Clone())
	}
	sort.Slice(observations, func(i, j int) bool { return observations[i].ObserverID < observations[j].ObserverID })
	return observations, nil
}

// MemoryDirectory 是 HostDirectory 的内存实现。
type MemoryDirectory struct {
	mu    sync.RWMutex
	hosts map[string]contracthub.UPID
}

// NewMemoryDirectory 创建空的路由表。
func NewMemoryDirectory() *MemoryDirectory {
	return &MemoryDirectory{hosts: make(map[string]contracthub.UPID)}
}

var _ HostDirectory = (*MemoryDirectory)(nil)

// Bind 绑定会话 → 宿主（同 UPID 幂等；不同 UPID 显式失败并保持原绑定）。
func (m *MemoryDirectory) Bind(ctx context.Context, upid contracthub.UPID) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := upid.Validate(); err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.hosts == nil {
		m.hosts = make(map[string]contracthub.UPID)
	}
	if existing, ok := m.hosts[upid.SessionID]; ok && !existing.Equal(upid) {
		return ErrHostConflict
	}
	m.hosts[upid.SessionID] = upid.Normalize()
	return nil
}

// Unbind 解除绑定（只有当前绑定的 UPID 能解；旧 epoch 报 ErrLeaseStale）。
func (m *MemoryDirectory) Unbind(ctx context.Context, upid contracthub.UPID) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	existing, ok := m.hosts[upid.SessionID]
	if !ok {
		return ErrHostNotBound
	}
	if !existing.Equal(upid) {
		return ErrLeaseStale
	}
	delete(m.hosts, upid.SessionID)
	return nil
}

// Lookup 查会话当前宿主。
func (m *MemoryDirectory) Lookup(ctx context.Context, sessionID string) (contracthub.UPID, error) {
	if err := ctx.Err(); err != nil {
		return contracthub.UPID{}, err
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	upid, ok := m.hosts[sessionID]
	if !ok {
		return contracthub.UPID{}, ErrHostNotBound
	}
	return upid, nil
}

// List 按 SessionID 升序返回全部绑定。
func (m *MemoryDirectory) List(ctx context.Context) ([]contracthub.UPID, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	sessionIDs := make([]string, 0, len(m.hosts))
	for sessionID := range m.hosts {
		sessionIDs = append(sessionIDs, sessionID)
	}
	sort.Strings(sessionIDs)
	upids := make([]contracthub.UPID, 0, len(sessionIDs))
	for _, sessionID := range sessionIDs {
		upids = append(upids, m.hosts[sessionID])
	}
	return upids, nil
}
