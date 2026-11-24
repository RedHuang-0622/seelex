package dto

import "time"

// DreamTrigger 表示 Dream 记忆巩固的触发来源（封闭词表）。
type DreamTrigger string

const (
	// DreamTriggerManual 表示用户显式触发（如 /dream）。
	DreamTriggerManual DreamTrigger = "manual"
	// DreamTriggerScheduled 表示后台定时巡检触发。
	DreamTriggerScheduled DreamTrigger = "scheduled"
	// DreamTriggerIdleAuto 表示空闲自动检测触发。
	DreamTriggerIdleAuto DreamTrigger = "idle_auto"
)

// DreamGateReason 表示 Dream 门禁的裁决原因（封闭词表）。
const (
	DreamGateAllow                  = ""
	DreamGateDisabled               = "disabled"
	DreamGateWaitingCooldown        = "waiting_cooldown"
	DreamGateScopeBusy              = "scope_busy"
	DreamGateWaitingIdle            = "waiting_idle"
	DreamGateInsufficientSignal     = "insufficient_signal"
	DreamGateWindowAlreadyProcessed = "window_already_processed"
	DreamGateLeaseHeld              = "lease_held"
)

// DreamConfig 是 Dream 离线记忆巩固的运行参数。
type DreamConfig struct {
	Enabled           bool          `json:"enabled"`
	Cooldown          time.Duration `json:"cooldown"`
	IdleThreshold     time.Duration `json:"idle_threshold"`
	MinSessions       int           `json:"min_sessions"`
	MinUserTurns      int           `json:"min_user_turns"`
	MaxSessionsPerRun int           `json:"max_sessions_per_run"`
	MaxCalls          int           `json:"max_calls"`
	MaxInputTokens    int           `json:"max_input_tokens"`
	MaxSessionTokens  int           `json:"max_session_tokens"`
	AccountOverride   string        `json:"account_override,omitempty"`
}

// DefaultDreamConfig 返回 Dream 的安全默认配置（默认关闭，带预算与信号上限）。
func DefaultDreamConfig() DreamConfig {
	return DreamConfig{
		Enabled:           false,
		Cooldown:          24 * time.Hour,
		IdleThreshold:     15 * time.Minute,
		MinSessions:       5,
		MinUserTurns:      20,
		MaxSessionsPerRun: 5,
		MaxCalls:          8,
		MaxInputTokens:    120_000,
		MaxSessionTokens:  8_000,
	}
}

// DreamGateDecision 表示四道短路门禁的判定结果。
type DreamGateDecision struct {
	Allow           bool      `json:"allow"`
	Reason          string    `json:"reason,omitempty"`
	PendingSessions int       `json:"pending_sessions"`
	NextEligibleAt  time.Time `json:"next_eligible_at,omitempty"`
}

// DreamSkipItem 记录在归并或校验阶段被跳过的候选记忆及原因。
type DreamSkipItem struct {
	ID     string `json:"id"`
	Title  string `json:"title,omitempty"`
	Reason string `json:"reason"`
}

// DreamRunReport 记录单次 Dream 巩固周期的完整执行结果。
type DreamRunReport struct {
	DreamID    string          `json:"dream_id"`
	Scope      string          `json:"scope"`
	Trigger    DreamTrigger    `json:"trigger"`
	WindowHash string          `json:"window_hash"`
	Sessions   []string        `json:"sessions,omitempty"`
	Partial    bool            `json:"partial"`
	Added      []string        `json:"added,omitempty"`
	Updated    []string        `json:"updated,omitempty"`
	Inbox      []string        `json:"inbox,omitempty"`
	Removed    []string        `json:"removed,omitempty"`
	Skipped    []DreamSkipItem `json:"skipped,omitempty"`
	UsedCalls  int             `json:"used_calls"`
	UsedTokens int             `json:"used_tokens"`
	DurationMS int64           `json:"duration_ms"`
	ReportPath string          `json:"report_path,omitempty"`
	Rollbacked bool            `json:"rollbacked"`
	StartedAt  time.Time       `json:"started_at,omitempty"`
	FinishedAt time.Time       `json:"finished_at,omitempty"`
}

// DreamRollbackResult 记录按 DreamID 整批回滚后的账本与渲染结果。
type DreamRollbackResult struct {
	DreamID       string `json:"dream_id"`
	Scope         string `json:"scope"`
	Restored      int    `json:"restored"`
	Removed       int    `json:"removed"`
	MarkdownBytes int    `json:"markdown_bytes"`
	LedgerPath    string `json:"ledger_path,omitempty"`
	MarkdownPath  string `json:"markdown_path,omitempty"`
}

// DreamEvent 表示向前端或调度观测面发送的 Dream 生命周期事件。
type DreamEvent struct {
	Kind      string          `json:"kind"`
	DreamID   string          `json:"dream_id,omitempty"`
	Scope     string          `json:"scope"`
	Trigger   DreamTrigger    `json:"trigger,omitempty"`
	Message   string          `json:"message,omitempty"`
	Report    *DreamRunReport `json:"report,omitempty"`
	Timestamp time.Time       `json:"timestamp"`
}
