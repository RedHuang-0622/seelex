package hub

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// 身份校验失败判据（Go 侧 sentinel，不属于线上 13 个协议错误码）。
var (
	ErrMissingSessionID     = errors.New("hub: missing session_id")
	ErrMissingInstallID     = errors.New("hub: missing install_id")
	ErrMissingBootID        = errors.New("hub: missing boot_id")
	ErrMissingStartedAt     = errors.New("hub: missing started_at")
	ErrInvalidPID           = errors.New("hub: invalid pid")
	ErrProtoVersionMismatch = errors.New("hub: proto_version mismatch")
	ErrMissingExpiresAt     = errors.New("hub: missing expires_at")
	ErrLeaseSessionMismatch = errors.New("hub: lease session does not match upid")
	ErrLeaseEpochMismatch   = errors.New("hub: lease epoch does not match upid")
	ErrHubStartedAtZero     = errors.New("hub: hub_upid started_at is zero")
	ErrInvalidUPIDKey       = errors.New("hub: invalid upid key")
)

// UPID 是一次会话运行的唯一身份（决策 D10）：
//
//	{SessionID, Epoch, PID, StartedAt}
//
// 四段缺一不可：SessionID 防串会话；Epoch 防旧宿主复活写进去；PID 便于运维；
// StartedAt 防 PID 复用。**比较与索引必须用结构体（或 Key/Equal），不得只比 PID。**
//
// 索引提示：同一时刻的不同 Location 在 time.Time 上不相等，作 map 键前先
// Normalize()（归一到 UTC），否则同一次运行会被拆成两个键。
type UPID struct {
	SessionID string    `json:"session_id"`
	Epoch     uint64    `json:"epoch"`
	PID       int       `json:"pid"`
	StartedAt time.Time `json:"started_at"`
}

// Normalize 把 StartedAt 归一到 UTC，使 UPID 可安全用作 map 键。
func (u UPID) Normalize() UPID {
	u.StartedAt = u.StartedAt.UTC()
	return u
}

// IsZero 判断是否是未经赋值的空身份。
func (u UPID) IsZero() bool {
	return u.SessionID == "" && u.Epoch == 0 && u.PID == 0 && u.StartedAt.IsZero()
}

// Validate 校验四段均已赋值。Epoch 允许为 0（首个宿主由 store 分配，契约不代管）。
func (u UPID) Validate() error {
	if strings.TrimSpace(u.SessionID) == "" {
		return fmt.Errorf("hub: upid: %w", ErrMissingSessionID)
	}
	if u.PID <= 0 {
		return fmt.Errorf("hub: upid pid=%d: %w", u.PID, ErrInvalidPID)
	}
	if u.StartedAt.IsZero() {
		return fmt.Errorf("hub: upid: %w", ErrMissingStartedAt)
	}
	return nil
}

// Equal 按四段比较（StartedAt 用 Time.Equal，避免 Location/单调时钟干扰）。
func (u UPID) Equal(other UPID) bool {
	return u.SessionID == other.SessionID &&
		u.Epoch == other.Epoch &&
		u.PID == other.PID &&
		u.StartedAt.Equal(other.StartedAt)
}

// Key 是 UPID 的规范化字符串键（UTC + RFC3339Nano），供日志与跨进程索引使用。
func (u UPID) Key() string {
	return u.SessionID + "|e" + strconv.FormatUint(u.Epoch, 10) +
		"|p" + strconv.Itoa(u.PID) +
		"|" + u.StartedAt.UTC().Format(time.RFC3339Nano)
}

// ParseKey parses the canonical four-segment form produced by UPID.Key.
//
// Surrounding whitespace is ignored, but the four segments must remain present
// and independently valid. Parse failure is explicit so callers never guess a
// session ID from a partial identity.
func ParseKey(key string) (UPID, error) {
	trimmed := strings.TrimSpace(key)
	segments := strings.Split(trimmed, "|")
	if len(segments) != 4 {
		return UPID{}, fmt.Errorf("hub: upid key %q: %w", key, ErrInvalidUPIDKey)
	}
	values := make([]string, len(segments))
	for i, segment := range segments {
		values[i] = strings.TrimSpace(segment)
		if values[i] == "" {
			return UPID{}, fmt.Errorf("hub: upid key %q has empty segment: %w", key, ErrInvalidUPIDKey)
		}
	}
	epochText, ok := strings.CutPrefix(values[1], "e")
	if !ok {
		return UPID{}, fmt.Errorf("hub: upid key %q epoch segment: %w", key, ErrInvalidUPIDKey)
	}
	epoch, err := strconv.ParseUint(epochText, 10, 64)
	if err != nil {
		return UPID{}, fmt.Errorf("hub: upid key %q epoch: %w: %v", key, ErrInvalidUPIDKey, err)
	}
	pidText, ok := strings.CutPrefix(values[2], "p")
	if !ok {
		return UPID{}, fmt.Errorf("hub: upid key %q pid segment: %w", key, ErrInvalidUPIDKey)
	}
	pid, err := strconv.Atoi(pidText)
	if err != nil || pid <= 0 {
		return UPID{}, fmt.Errorf("hub: upid key %q pid: %w", key, ErrInvalidUPIDKey)
	}
	startedAt, err := time.Parse(time.RFC3339Nano, values[3])
	if err != nil {
		return UPID{}, fmt.Errorf("hub: upid key %q started_at: %w: %v", key, ErrInvalidUPIDKey, err)
	}
	parsed := UPID{
		SessionID: values[0],
		Epoch:     epoch,
		PID:       pid,
		StartedAt: startedAt.UTC(),
	}
	if err := parsed.Validate(); err != nil {
		return UPID{}, fmt.Errorf("hub: upid key %q: %w: %v", key, ErrInvalidUPIDKey, err)
	}
	return parsed, nil
}

// SessionIDFromKey returns the session ID only when the whole key is valid.
func SessionIDFromKey(key string) (string, bool) {
	parsed, err := ParseKey(key)
	if err != nil {
		return "", false
	}
	return parsed.SessionID, true
}

// String 是展示格式 `<sid8>-e<epoch>-p<pid>-<startedAt>`（设计 §3.4）；
// 只用于人看，判定一律走 Equal / Key。
func (u UPID) String() string {
	return ShortSessionID(u.SessionID) + "-e" + strconv.FormatUint(u.Epoch, 10) +
		"-p" + strconv.Itoa(u.PID) + "-" + u.StartedAt.UTC().Format(time.RFC3339)
}

// ShortSessionID 取会话 ID 前 8 个字符（展示用）。
func ShortSessionID(sessionID string) string {
	if len(sessionID) <= 8 {
		return sessionID
	}
	return sessionID[:8]
}

// HubUPID 是控制板自己的身份（决策 D10）：四段联合唯一 + 协议版本。
//
// 每段挡住一类故障：InstallID → 同机多份安装不抢管子名；PID → 运维可 ps；
// StartedAt → PID 复用；BootID → 机器重启后 PID 恰好相同（pid+启动时间也挡不住）。
type HubUPID struct {
	InstallID    string    `json:"install_id"`
	PID          int       `json:"pid"`
	StartedAt    time.Time `json:"started_at"`
	BootID       string    `json:"boot_id"`
	ProtoVersion int       `json:"proto_version"`
}

// Validate 校验五段；BootID 与 ProtoVersion 缺一即显式拒绝，不静默降级。
func (h HubUPID) Validate() error {
	if strings.TrimSpace(h.InstallID) == "" {
		return fmt.Errorf("hub: hub_upid: %w", ErrMissingInstallID)
	}
	if h.PID <= 0 {
		return fmt.Errorf("hub: hub_upid pid=%d: %w", h.PID, ErrInvalidPID)
	}
	if h.StartedAt.IsZero() {
		return fmt.Errorf("hub: hub_upid: %w", ErrHubStartedAtZero)
	}
	if strings.TrimSpace(h.BootID) == "" {
		return fmt.Errorf("hub: hub_upid: %w", ErrMissingBootID)
	}
	if h.ProtoVersion != ProtoVersion {
		return fmt.Errorf("hub: hub_upid proto_version=%d want %d: %w",
			h.ProtoVersion, ProtoVersion, ErrProtoVersionMismatch)
	}
	return nil
}

// Equal 按五段比较。
func (h HubUPID) Equal(other HubUPID) bool {
	return h.InstallID == other.InstallID &&
		h.PID == other.PID &&
		h.StartedAt.Equal(other.StartedAt) &&
		h.BootID == other.BootID &&
		h.ProtoVersion == other.ProtoVersion
}

// Key 是 HubUPID 的规范化字符串键。
func (h HubUPID) Key() string {
	return h.InstallID + "|p" + strconv.Itoa(h.PID) +
		"|" + h.StartedAt.UTC().Format(time.RFC3339Nano) +
		"|b" + h.BootID + "|v" + strconv.Itoa(h.ProtoVersion)
}

// Lease 是一个会话的写权（决策 D9）。
//
// 不变式：每会话最多一个有效租约；epoch 单调且**持久在 store**（每会话一行原子
// 自增，hub 启动时取 max(store, 内存) 上浮）；双写只靠 lease + epoch（EPOCH_STALE）
// 防护，不靠文件锁（决策 D12）。
type Lease struct {
	SessionID string    `json:"session_id"`
	Epoch     uint64    `json:"epoch"`
	UPID      UPID      `json:"upid"`
	ExpiresAt time.Time `json:"expires_at"`
}

// IsZero 判断是否未持有租约。
func (l Lease) IsZero() bool {
	return l.SessionID == "" && l.Epoch == 0
}

// Validate 校验租约自身一致：会话与 epoch 必须与 UPID 同源，到期时间必须存在。
func (l Lease) Validate() error {
	if strings.TrimSpace(l.SessionID) == "" {
		return fmt.Errorf("hub: lease: %w", ErrMissingSessionID)
	}
	if err := l.UPID.Validate(); err != nil {
		return fmt.Errorf("hub: lease: %w", err)
	}
	if l.UPID.SessionID != l.SessionID {
		return fmt.Errorf("hub: lease session=%q upid.session_id=%q: %w",
			l.SessionID, l.UPID.SessionID, ErrLeaseSessionMismatch)
	}
	if l.UPID.Epoch != l.Epoch {
		return fmt.Errorf("hub: lease epoch=%d upid.epoch=%d: %w",
			l.Epoch, l.UPID.Epoch, ErrLeaseEpochMismatch)
	}
	if l.ExpiresAt.IsZero() {
		return fmt.Errorf("hub: lease: %w", ErrMissingExpiresAt)
	}
	return nil
}

// Expired 判断在给定时刻是否已过期（零值租约视为过期）。
func (l Lease) Expired(now time.Time) bool {
	if l.IsZero() || l.ExpiresAt.IsZero() {
		return true
	}
	return !l.ExpiresAt.After(now)
}

// Holds 判断租约是否正是这条 UPID 的租约（会话 + epoch + 四段全等）。
func (l Lease) Holds(upid UPID) bool {
	return l.SessionID == upid.SessionID && l.Epoch == upid.Epoch && l.UPID.Equal(upid)
}
