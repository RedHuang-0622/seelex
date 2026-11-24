package dream

import (
	"context"
	"sort"
	"strings"
	"time"

	"github.com/RedHuang-0622/seelex/contract/dto"
)

const (
	defaultLeaseTTL          = 10 * time.Minute
	defaultMaxSessionsPerRun = 5
	hardMaxSessionsPerRun    = 20
)

// GateResult 表示四道短路门禁的完整判定与上下文。
type GateResult struct {
	Decision   dto.DreamGateDecision
	State      DreamState
	Lease      *Lease
	Digests    []SessionDigest
	WindowHash string
}

// Gate 实现 G1(开关+冷却) → G2(忙闲+空闲) → G3(信号+去重+幂等) → G4(租约锁) 短路门禁。
type Gate struct {
	sessions SessionSource
	store    DreamStore
	now      func() time.Time
}

// NewGate 构造四道短路门禁评估器。
func NewGate(sessions SessionSource, store DreamStore, now func() time.Time) *Gate {
	if now == nil {
		now = func() time.Time { return time.Now().UTC() }
	}
	return &Gate{
		sessions: sessions,
		store:    store,
		now:      now,
	}
}

// Evaluate 按 G1 → G2 → G3 → G4 顺序短路评估。
// manual 触发仅跳过 G1 和 G2，仍必须通过 G3 和 G4；只读检查时传 acquireLease=false。
func (g *Gate) Evaluate(
	ctx context.Context,
	target Target,
	trigger dto.DreamTrigger,
	cfg dto.DreamConfig,
	runID string,
	acquireLease bool,
) (GateResult, error) {
	state, err := g.store.LoadState(target.BaseDir, target.Scope)
	if err != nil {
		return GateResult{}, err
	}
	now := g.now().UTC()

	// G1: 开关 + 冷却（manual 跳过）
	if trigger != dto.DreamTriggerManual {
		if !cfg.Enabled {
			return GateResult{
				Decision: dto.DreamGateDecision{Allow: false, Reason: dto.DreamGateDisabled},
				State:    state,
			}, nil
		}
		if cfg.Cooldown > 0 && !state.LastSuccessAt.IsZero() {
			eligibleAt := state.LastSuccessAt.Add(cfg.Cooldown)
			if now.Before(eligibleAt) {
				return GateResult{
					Decision: dto.DreamGateDecision{
						Allow:          false,
						Reason:         dto.DreamGateWaitingCooldown,
						NextEligibleAt: eligibleAt,
					},
					State: state,
				}, nil
			}
		}
	}

	// G2: 忙闲 + 空闲阈值（manual 跳过）
	if trigger != dto.DreamTriggerManual {
		activeCount, lastActivity, err := g.sessions.HasActiveOrPending(ctx, target)
		if err != nil {
			return GateResult{}, err
		}
		if activeCount > 0 {
			return GateResult{
				Decision: dto.DreamGateDecision{Allow: false, Reason: dto.DreamGateScopeBusy},
				State:    state,
			}, nil
		}
		if cfg.IdleThreshold > 0 && !lastActivity.IsZero() {
			eligibleAt := lastActivity.Add(cfg.IdleThreshold)
			if now.Before(eligibleAt) {
				return GateResult{
					Decision: dto.DreamGateDecision{
						Allow:          false,
						Reason:         dto.DreamGateWaitingIdle,
						NextEligibleAt: eligibleAt,
					},
					State: state,
				}, nil
			}
		}
	}

	// G3: 合格会话数 + 排除 session_kind=="dream" + WindowHash 幂等
	candidates, err := g.sessions.ListCandidates(ctx, target)
	if err != nil {
		return GateResult{}, err
	}
	eligible := filterAndSortCandidates(candidates)
	maxSessions := normalizeMaxSessions(cfg.MaxSessionsPerRun)
	if len(eligible) > maxSessions {
		eligible = eligible[:maxSessions]
	}

	allDigests := make([]SessionDigest, 0, len(eligible))
	pendingDigests := make([]SessionDigest, 0, len(eligible))
	pendingUserTurns := 0

	for _, meta := range eligible {
		transcript, err := g.sessions.ReadTranscript(ctx, target, meta.SessionID)
		if err != nil {
			return GateResult{}, err
		}
		digest, err := ExtractSessionDigest(transcript, cfg.MaxSessionTokens)
		if err != nil {
			return GateResult{}, err
		}
		if digest.DigestText == "" {
			continue
		}
		allDigests = append(allDigests, digest)

		mark, seen := state.ProcessedSessions[meta.SessionID]
		if !seen || mark.HeadSeq < meta.HeadSeq || mark.ContentHash != digest.ContentHash {
			pendingDigests = append(pendingDigests, digest)
			pendingUserTurns += digest.UserTurns
		}
	}

	windowHash := ComputeWindowHash(allDigests)
	if windowHash != "" && windowHash == state.LastWindowHash {
		return GateResult{
			Decision: dto.DreamGateDecision{
				Allow:           false,
				Reason:          dto.DreamGateWindowAlreadyProcessed,
				PendingSessions: 0,
			},
			State:      state,
			WindowHash: windowHash,
		}, nil
	}

	if len(pendingDigests) == 0 {
		return GateResult{
			Decision: dto.DreamGateDecision{
				Allow:           false,
				Reason:          dto.DreamGateInsufficientSignal,
				PendingSessions: 0,
			},
			State:      state,
			WindowHash: windowHash,
		}, nil
	}

	if trigger != dto.DreamTriggerManual {
		if (cfg.MinSessions > 0 && len(pendingDigests) < cfg.MinSessions) ||
			(cfg.MinUserTurns > 0 && pendingUserTurns < cfg.MinUserTurns) {
			return GateResult{
				Decision: dto.DreamGateDecision{
					Allow:           false,
					Reason:          dto.DreamGateInsufficientSignal,
					PendingSessions: len(pendingDigests),
				},
				State:      state,
				WindowHash: windowHash,
			}, nil
		}
	}

	// G4: 排他租约锁（任何 trigger 都不可跳过）
	var acquiredLease *Lease
	if acquireLease {
		lease, ok, err := g.store.TryAcquireLease(target.BaseDir, target.Scope, runID, defaultLeaseTTL)
		if err != nil {
			return GateResult{}, err
		}
		if !ok {
			return GateResult{
				Decision: dto.DreamGateDecision{
					Allow:           false,
					Reason:          dto.DreamGateLeaseHeld,
					PendingSessions: len(pendingDigests),
				},
				State:      state,
				WindowHash: windowHash,
			}, nil
		}
		acquiredLease = &lease
	}

	return GateResult{
		Decision: dto.DreamGateDecision{
			Allow:           true,
			Reason:          dto.DreamGateAllow,
			PendingSessions: len(pendingDigests),
		},
		State:      state,
		Lease:      acquiredLease,
		Digests:    pendingDigests,
		WindowHash: windowHash,
	}, nil
}

func filterAndSortCandidates(candidates []SessionMeta) []SessionMeta {
	out := make([]SessionMeta, 0, len(candidates))
	for _, c := range candidates {
		if strings.TrimSpace(c.SessionID) == "" || c.HeadSeq == 0 {
			continue
		}
		if strings.EqualFold(strings.TrimSpace(c.SessionKind), "dream") {
			continue
		}
		out = append(out, c)
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].UpdatedAt.Equal(out[j].UpdatedAt) {
			return out[i].UpdatedAt.After(out[j].UpdatedAt)
		}
		return out[i].SessionID < out[j].SessionID
	})
	return out
}

func normalizeMaxSessions(v int) int {
	if v <= 0 {
		return defaultMaxSessionsPerRun
	}
	if v > hardMaxSessionsPerRun {
		return hardMaxSessionsPerRun
	}
	return v
}
