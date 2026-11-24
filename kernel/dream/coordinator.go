package dream

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/RedHuang-0622/seelex/contract/dto"
	"github.com/RedHuang-0622/seelex/store/memory"
)

const (
	defaultCompactRowThreshold = 3200
	defaultMaxCalls            = 8
	defaultMaxInputTokens      = 120_000
	defaultMaxOutputTokens     = 2048
)

// Coordinator 编排 Dream 记忆巩固全流程：
// 四道短路门禁 → 预算封顶的 QuickChat 提取 → Go 确定性归并 → 账本落盘与压实 → 报告与水位推进。
type Coordinator struct {
	sessions  SessionSource
	ledger    MemoryLedger
	store     DreamStore
	completer Completer
	checker   PathChecker
	now       func() time.Time
	idGen     func(now time.Time) string
}

// NewCoordinator 构造 Dream 编排协调器。
func NewCoordinator(
	sessions SessionSource,
	ledger MemoryLedger,
	store DreamStore,
	completer Completer,
	checker PathChecker,
) *Coordinator {
	if checker == nil {
		checker = OSPathChecker{}
	}
	return &Coordinator{
		sessions:  sessions,
		ledger:    ledger,
		store:     store,
		completer: completer,
		checker:   checker,
		now:       func() time.Time { return time.Now().UTC() },
		idGen: func(now time.Time) string {
			return "dream-" + now.UTC().Format("20060102-150405")
		},
	}
}

// InspectGate 只读评估四道门禁的前三道（不抢占租约锁），供状态观测使用。
func (c *Coordinator) InspectGate(
	ctx context.Context,
	target Target,
	trigger dto.DreamTrigger,
	cfg dto.DreamConfig,
) (dto.DreamGateDecision, error) {
	gate := NewGate(c.sessions, c.store, c.now)
	res, err := gate.Evaluate(ctx, target, trigger, normalizeConfig(cfg), "", false)
	if err != nil {
		return dto.DreamGateDecision{}, err
	}
	return res.Decision, nil
}

// RunCycle 执行一次完整的 Dream 记忆巩固周期。
func (c *Coordinator) RunCycle(
	ctx context.Context,
	target Target,
	trigger dto.DreamTrigger,
	cfg dto.DreamConfig,
) (dto.DreamRunReport, dto.DreamGateDecision, error) {
	if c.sessions == nil || c.ledger == nil || c.store == nil || c.completer == nil {
		return dto.DreamRunReport{}, dto.DreamGateDecision{}, errors.New("dream: coordinator dependencies must not be nil")
	}
	cfg = normalizeConfig(cfg)
	startedAt := c.now().UTC()
	dreamID := c.idGen(startedAt)

	gate := NewGate(c.sessions, c.store, c.now)
	gateRes, err := gate.Evaluate(ctx, target, trigger, cfg, dreamID, true)
	if err != nil {
		return dto.DreamRunReport{}, dto.DreamGateDecision{}, err
	}
	if !gateRes.Decision.Allow {
		return dto.DreamRunReport{
			Scope:      target.Scope,
			Trigger:    trigger,
			WindowHash: gateRes.WindowHash,
		}, gateRes.Decision, nil
	}
	if gateRes.Lease != nil {
		defer func() {
			_ = c.store.ReleaseLease(*gateRes.Lease)
		}()
	}

	memState, err := c.ledger.Load(target.BaseDir, target.Scope)
	if err != nil {
		return dto.DreamRunReport{}, gateRes.Decision, err
	}

	indexText := formatMemoryIndex(memState.Entries)
	var (
		usedCalls        int
		usedTokens       int
		partial          bool
		allCandidates    []Candidate
		processedDigests []SessionDigest
	)

	for _, digest := range gateRes.Digests {
		if usedCalls >= cfg.MaxCalls {
			partial = true
			break
		}
		if usedTokens > 0 && usedTokens+digest.EstimatedTokens > cfg.MaxInputTokens {
			partial = true
			break
		}

		userPrompt := buildExtractUserPrompt(target.Scope, startedAt, indexText, digest)
		resp, err := c.completer.Complete(ctx, CompletionRequest{
			SystemPrompt: buildExtractSystemPrompt(target.Scope, startedAt),
			UserPrompt:   userPrompt,
			MaxTokens:    defaultMaxOutputTokens,
			Account:      cfg.AccountOverride,
		})
		if err != nil {
			// 首次调用即失败时直接返回错误，不推进任何水位。
			if usedCalls == 0 {
				return dto.DreamRunReport{}, gateRes.Decision, err
			}
			partial = true
			break
		}

		usedCalls++
		inTokens := resp.InputTokens
		if inTokens <= 0 {
			inTokens = digest.EstimatedTokens
		}
		usedTokens += inTokens

		candidates, parseErr := parseCandidatesJSON(resp.Text)
		if parseErr != nil {
			if usedCalls == 1 && len(gateRes.Digests) == 1 {
				return dto.DreamRunReport{}, gateRes.Decision, parseErr
			}
			partial = true
			break
		}

		allCandidates = append(allCandidates, candidates...)
		processedDigests = append(processedDigests, digest)
	}

	plan := MergeCandidates(allCandidates, memState.Entries, target, dreamID, c.checker)

	appliedCount := 0
	for _, ch := range plan.Changes {
		if _, err := c.ledger.Apply(target.BaseDir, ch); err != nil {
			return dto.DreamRunReport{}, gateRes.Decision, err
		}
		appliedCount++
	}

	if memState.Rows+appliedCount > defaultCompactRowThreshold {
		if err := c.ledger.CompactIfNeeded(target.BaseDir, target.Scope, defaultCompactRowThreshold); err != nil {
			return dto.DreamRunReport{}, gateRes.Decision, err
		}
	}

	finishedAt := c.now().UTC()
	sessionIDs := make([]string, 0, len(processedDigests))
	for _, d := range processedDigests {
		sessionIDs = append(sessionIDs, d.SessionID)
	}

	report := dto.DreamRunReport{
		DreamID:    dreamID,
		Scope:      target.Scope,
		Trigger:    trigger,
		WindowHash: gateRes.WindowHash,
		Sessions:   sessionIDs,
		Partial:    partial,
		Added:      plan.AddedIDs,
		Updated:    plan.UpdatedIDs,
		Inbox:      plan.InboxIDs,
		Skipped:    plan.Skipped,
		UsedCalls:  usedCalls,
		UsedTokens: usedTokens,
		DurationMS: finishedAt.Sub(startedAt).Milliseconds(),
		StartedAt:  startedAt,
		FinishedAt: finishedAt,
	}

	_, mdPath, err := c.store.SaveRunReportAtomic(target.BaseDir, target.Scope, report)
	if err != nil {
		return dto.DreamRunReport{}, gateRes.Decision, err
	}
	report.ReportPath = mdPath

	state := gateRes.State
	if state.Scope == "" {
		state.Scope = target.Scope
	}
	if state.ProcessedSessions == nil {
		state.ProcessedSessions = make(map[string]SessionMark, len(processedDigests))
	}
	for _, d := range processedDigests {
		state.ProcessedSessions[d.SessionID] = SessionMark{
			SessionID:   d.SessionID,
			HeadSeq:     d.HeadSeq,
			ContentHash: d.ContentHash,
			ProcessedAt: finishedAt,
			DreamID:     dreamID,
		}
	}
	// 仅当整批完整完成（非 Partial）时推进窗口幂等哈希与冷却基准。
	if !partial && len(processedDigests) > 0 {
		state.LastWindowHash = gateRes.WindowHash
		state.LastSuccessAt = finishedAt
		state.WatermarkTS = finishedAt
	}

	if err := c.store.SaveStateAtomic(target.BaseDir, target.Scope, state); err != nil {
		return dto.DreamRunReport{}, gateRes.Decision, err
	}

	return report, gateRes.Decision, nil
}

func normalizeConfig(cfg dto.DreamConfig) dto.DreamConfig {
	if cfg.MaxCalls <= 0 {
		cfg.MaxCalls = defaultMaxCalls
	}
	if cfg.MaxInputTokens <= 0 {
		cfg.MaxInputTokens = defaultMaxInputTokens
	}
	if cfg.MaxSessionTokens <= 0 {
		cfg.MaxSessionTokens = defaultMaxSessionTokens
	}
	cfg.MaxSessionsPerRun = normalizeMaxSessions(cfg.MaxSessionsPerRun)
	return cfg
}

func formatMemoryIndex(entries []memory.Entry) string {
	if len(entries) == 0 {
		return "(empty)"
	}
	var b strings.Builder
	for _, e := range entries {
		fmt.Fprintf(&b, "- id=%s kind=%s confidence=%s title=%s\n", e.ID, e.Kind, e.Confidence, e.Title)
	}
	return strings.TrimSpace(b.String())
}

func buildExtractSystemPrompt(scope string, now time.Time) string {
	return fmt.Sprintf(
		"You are Seelex's offline memory consolidator for scope=%s. Today is %s. Output STRICT JSON array of memory candidates.",
		scope, now.Format("2006-01-02"),
	)
}

func buildExtractUserPrompt(scope string, now time.Time, indexText string, digest SessionDigest) string {
	return fmt.Sprintf(
		"Scope: %s\nToday: %s\n\nExisting Memory Index:\n%s\n\nSession Digest (%s):\n%s",
		scope, now.Format("2006-01-02"), indexText, digest.SessionID, digest.DigestText,
	)
}

func parseCandidatesJSON(raw string) ([]Candidate, error) {
	trimmed := strings.TrimSpace(raw)
	if strings.HasPrefix(trimmed, "```") {
		if idx := strings.Index(trimmed, "\n"); idx >= 0 {
			trimmed = trimmed[idx+1:]
		}
		if end := strings.LastIndex(trimmed, "```"); end >= 0 {
			trimmed = trimmed[:end]
		}
		trimmed = strings.TrimSpace(trimmed)
	}
	if trimmed == "" {
		return nil, nil
	}
	var candidates []Candidate
	if err := json.Unmarshal([]byte(trimmed), &candidates); err != nil {
		return nil, fmt.Errorf("dream: decode candidates json: %w", err)
	}
	return candidates, nil
}
