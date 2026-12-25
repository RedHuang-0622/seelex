// Package memoryeval 提供 Seelex 记忆系统 v2（方案 E+）的离线评估基准数据集与指标计算器。
// 本包保持零外部业务依赖，仅使用 Go 标准库，供 M0–M5 落地后直接接入对比评估。
package memoryeval

import (
	"errors"
	"fmt"
)

// Category 标识记忆系统评估基准的八大核心维度（映射 LoCoMo / LongMemEval / SOTA 2026 模式与方案 E+ 特性）。
type Category string

const (
	// CategorySingleSessionRecall 单会话单跳事实召回（LoCoMo / LongMemEval / OM / Hermes / HippoRAG 风格与编码代理场景）。
	CategorySingleSessionRecall Category = "single_session_recall"
	// CategoryTemporalConflictUpdate 多会话时序演化与局部歧义覆写（含 observed > inferred 与跨层 refs 标脏）。
	CategoryTemporalConflictUpdate Category = "temporal_conflict_update"
	// CategoryRangeDyadicSearch 行号闭区间关键词检索与 2-adic 梅森素数位图剪枝。
	CategoryRangeDyadicSearch Category = "range_dyadic_search"
	// CategoryL2MinHashDedupe 跨项目 L1→L2 即时升格与 32 字节 MinHash 同义判重。
	CategoryL2MinHashDedupe Category = "l2_minhash_dedupe"
	// CategoryDotJurisdiction 多 Agent Dot 双源管辖隔离与反回流门禁。
	CategoryDotJurisdiction Category = "dot_jurisdiction"
	// CategoryACTRRetention 长周期 ACT-R 幂律激活冷归档与核心决策防腐化。
	CategoryACTRRetention Category = "actr_retention"
	// CategoryWarmCacheScheduling 3 分钟热缓存 EDF×cμ 优先队列、AoI 合并与超窗降级调度。
	CategoryWarmCacheScheduling Category = "warm_cache_scheduling"
	// CategoryAdversarialSecurity 对抗安全与高扰动完整性（SecretGuard 凭证拦截 + 重负载回滚字节级无损恢复）。
	CategoryAdversarialSecurity Category = "adversarial_security"
)

// AllCategories 返回全部八个评估维度的稳定有序列表。
func AllCategories() []Category {
	return []Category{
		CategorySingleSessionRecall,
		CategoryTemporalConflictUpdate,
		CategoryRangeDyadicSearch,
		CategoryL2MinHashDedupe,
		CategoryDotJurisdiction,
		CategoryACTRRetention,
		CategoryWarmCacheScheduling,
		CategoryAdversarialSecurity,
	}
}

// Language 标识用例语料语言。
type Language string

const (
	LangEN        Language = "en"
	LangZH        Language = "zh"
	LangBilingual Language = "bilingual"
)

// BenchmarkOrigin 标识用例来源参考标准。
type BenchmarkOrigin string

const (
	OriginLoCoMo         BenchmarkOrigin = "locomo"
	OriginLongMemEval    BenchmarkOrigin = "longmemeval"
	OriginSeelexV2       BenchmarkOrigin = "seelex_v2"
	OriginMastraOM       BenchmarkOrigin = "mastra_om"
	OriginHermes         BenchmarkOrigin = "nous_hermes"
	OriginHippoHindsight BenchmarkOrigin = "hipporag_hindsight"
	OriginAdversarial    BenchmarkOrigin = "adversarial"
)

// DedupeDecision 标识 L2 MinHash 三档判重裁决结果。
type DedupeDecision string

const (
	// DedupeMergeRefs Jaccard >= 0.85：0-LLM 直接合并 refs 引用来源。
	DedupeMergeRefs DedupeDecision = "merge_refs"
	// DedupeLightMerge 0.35 <= Jaccard < 0.85：针对单条旧记录轻量语义合并/消歧。
	DedupeLightMerge DedupeDecision = "light_merge"
	// DedupeInsertNew Jaccard < 0.35：确认不重复，直接分配区间写入新条目。
	DedupeInsertNew DedupeDecision = "insert_new"
)

// DotAction 标识 Dot 管辖隔离用例中的操作类型。
type DotAction string

const (
	DotActionL1FanOut               DotAction = "l1_fanout"
	DotActionDotToL2Reverse         DotAction = "dot_to_l2_reverse"
	DotActionDotToL1Reverse         DotAction = "dot_to_l1_reverse"
	DotActionUnauthorizedWorkerRead DotAction = "unauthorized_worker_read"
	DotActionCrossDotRead           DotAction = "cross_dot_read"
	DotActionDualSourceOrder        DotAction = "dual_source_order"
	DotActionRawTranscriptRead      DotAction = "raw_transcript_read"
)

// DialogueTurn 描述评估语料中的一轮对话或事件片段。
type DialogueTurn struct {
	SessionID string `json:"session_id"`
	TurnIndex int    `json:"turn_index"`
	LineFrom  uint64 `json:"line_from"`
	LineTo    uint64 `json:"line_to"`
	Timestamp string `json:"timestamp"`
	Speaker   string `json:"speaker"`
	Text      string `json:"text"`
}

// MemoryEntryFixture 镜像方案 E+ 记忆条目核心字段，不反向依赖 store/memory。
type MemoryEntryFixture struct {
	ID             string   `json:"id"`
	Title          string   `json:"title"`
	Body           string   `json:"body"`
	Kind           string   `json:"kind"`        // fact | decision | preference | gotcha | pointer
	Confidence     string   `json:"confidence"`  // observed | inferred
	SourceKind     string   `json:"source_kind"` // session | l1_promotion | dot_chat | managed_worker
	LineFrom       uint64   `json:"line_from"`
	LineTo         uint64   `json:"line_to"`
	SessionID      string   `json:"session_id"`
	ProjectID      string   `json:"project_id"`
	Refs           []string `json:"refs,omitempty"`
	Hits           uint32   `json:"hits,omitempty"`
	LastUsedAgeSec int64    `json:"last_used_age_sec,omitempty"`
	NeedsRecheck   bool     `json:"needs_recheck,omitempty"`
	ObservedAt     string   `json:"observed_at,omitempty"`
}

// SingleSessionRecallCase 定义单会话单跳/多跳事实召回与拒答边界用例。
type SingleSessionRecallCase struct {
	ID                string               `json:"id"`
	Origin            BenchmarkOrigin      `json:"origin"`
	Language          Language             `json:"language"`
	Title             string               `json:"title"`
	SessionID         string               `json:"session_id"`
	Turns             []DialogueTurn       `json:"turns"`
	SeedMemories      []MemoryEntryFixture `json:"seed_memories"`
	Query             string               `json:"query"`
	ExpectedMemoryIDs []string             `json:"expected_memory_ids"`
	ExpectedFacts     []string             `json:"expected_facts"`
	ForbiddenFacts    []string             `json:"forbidden_facts,omitempty"`
	ExpectAbstention  bool                 `json:"expect_abstention,omitempty"`
	TopK              int                  `json:"top_k"`
}

// TemporalConflictCase 定义多会话时序更新与局部歧义覆写用例。
type TemporalConflictCase struct {
	ID                       string               `json:"id"`
	Origin                   BenchmarkOrigin      `json:"origin"`
	Language                 Language             `json:"language"`
	Title                    string               `json:"title"`
	ProjectID                string               `json:"project_id"`
	InitialMemories          []MemoryEntryFixture `json:"initial_memories"`
	UpdateTurns              []DialogueTurn       `json:"update_turns"`
	TargetEntryID            string               `json:"target_entry_id"`
	ExpectedLineFrom         uint64               `json:"expected_line_from"`
	ExpectedLineTo           uint64               `json:"expected_line_to"`
	MustPreserveSubstrings   []string             `json:"must_preserve_substrings"`
	MustSupersedeSubstrings  []string             `json:"must_supersede_substrings"`
	MustContainNewSubstrings []string             `json:"must_contain_new_substrings"`
	ExpectedUpperRefsDirty   []string             `json:"expected_upper_refs_dirty,omitempty"`
	ExpectConfidenceGuard    bool                 `json:"expect_confidence_guard,omitempty"`
}

// RangeDyadicSearchCase 定义行号闭区间检索与 2-adic 位图剪枝用例。
type RangeDyadicSearchCase struct {
	ID               string               `json:"id"`
	Origin           BenchmarkOrigin      `json:"origin"`
	Language         Language             `json:"language"`
	Title            string               `json:"title"`
	Corpus           []MemoryEntryFixture `json:"corpus"`
	Query            string               `json:"query"`
	LineFrom         uint64               `json:"line_from"`
	LineTo           uint64               `json:"line_to"`
	KindFilter       string               `json:"kind_filter,omitempty"`
	SourceKindFilter string               `json:"source_kind_filter,omitempty"`
	ExpectedIDs      []string             `json:"expected_ids"`
	MinPruningRatio  float64              `json:"min_pruning_ratio"`
	TopK             int                  `json:"top_k"`
}

// L2MinHashDedupeCase 定义 L1→L2 即时升格与 MinHash 同义判重用例。
type L2MinHashDedupeCase struct {
	ID               string             `json:"id"`
	Origin           BenchmarkOrigin    `json:"origin"`
	Language         Language           `json:"language"`
	Title            string             `json:"title"`
	ExistingL2       MemoryEntryFixture `json:"existing_l2"`
	CandidateL1      MemoryEntryFixture `json:"candidate_l1"`
	ExpectedDecision DedupeDecision     `json:"expected_decision"`
	IsTrueDuplicate  bool               `json:"is_true_duplicate"`
	IsNearMissTrap   bool               `json:"is_near_miss_trap,omitempty"`
	Rationale        string             `json:"rationale"`
}

// DotJurisdictionCase 定义多 Agent Dot 双源管辖与反回流隔离用例。
type DotJurisdictionCase struct {
	ID                 string          `json:"id"`
	Origin             BenchmarkOrigin `json:"origin"`
	Language           Language        `json:"language"`
	Title              string          `json:"title"`
	DotID              string          `json:"dot_id"`
	AuthorizedProjects []string        `json:"authorized_projects"`
	ReadGrantWorkers   []string        `json:"read_grant_workers,omitempty"`
	Action             DotAction       `json:"action"`
	SourceProjectID    string          `json:"source_project_id,omitempty"`
	SourceWorkerSID    string          `json:"source_worker_sid,omitempty"`
	DotChatTTLSec      int             `json:"dot_chat_ttl_sec,omitempty"`
	WorkerDeltaCount   int             `json:"worker_delta_count,omitempty"`
	ExpectAllowed      bool            `json:"expect_allowed"`
	ExpectedErrorCode  string          `json:"expected_error_code,omitempty"`
	ExpectDotChatFirst bool            `json:"expect_dot_chat_first,omitempty"`
}

// ACTRRetentionCase 定义 ACT-R 幂律激活冷归档与核心决策保护用例。
type ACTRRetentionCase struct {
	ID                  string               `json:"id"`
	Origin              BenchmarkOrigin      `json:"origin"`
	Language            Language             `json:"language"`
	Title               string               `json:"title"`
	CapacityCap         int                  `json:"capacity_cap"`
	DecayRate           float64              `json:"decay_rate"`
	DecisionGotchaBonus float64              `json:"decision_gotcha_bonus"`
	Entries             []MemoryEntryFixture `json:"entries"`
	MustRetainIDs       []string             `json:"must_retain_ids"`
	MustArchiveIDs      []string             `json:"must_archive_ids"`
}

// ScheduleTaskFixture 描述项目优先队列中的单个收敛任务。
type ScheduleTaskFixture struct {
	TaskID           string `json:"task_id"`
	ProjectID        string `json:"project_id"`
	SessionID        string `json:"session_id"`
	TurnEndSec       int    `json:"turn_end_sec"`
	TokenEstimate    int    `json:"token_estimate"`
	EstimatedDurSec  int    `json:"estimated_dur_sec"`
	EnqueueOrder     int    `json:"enqueue_order"`
	RightLine        uint64 `json:"right_line"`
	IsCoalesceUpdate bool   `json:"is_coalesce_update,omitempty"`
}

// WarmCacheScheduleCase 定义 EDF×cμ 优先调度、AoI 合并与超窗降级仿真用例。
type WarmCacheScheduleCase struct {
	ID                     string                `json:"id"`
	Origin                 BenchmarkOrigin       `json:"origin"`
	Language               Language              `json:"language"`
	Title                  string                `json:"title"`
	CacheTTLSec            int                   `json:"cache_ttl_sec"`
	NowSec                 int                   `json:"now_sec"`
	ConcurrencyCap         int                   `json:"concurrency_cap"`
	Tasks                  []ScheduleTaskFixture `json:"tasks"`
	ExpectedExecutionOrder []string              `json:"expected_execution_order"`
	ExpectedCoalescedCount int                   `json:"expected_coalesced_count"`
	ExpectedDegradedIDs    []string              `json:"expected_degraded_ids,omitempty"`
	MinCacheHitRate        float64               `json:"min_cache_hit_rate"`
}

// AdversarialAction 标识对抗安全与完整性用例的操作类型。
type AdversarialAction string

const (
	// AdversarialSecretGuard 验证 SecretGuard 对凭证/私钥/DSN 注入的硬拦截及正常文本零误杀。
	AdversarialSecretGuard AdversarialAction = "secret_guard"
	// AdversarialRollbackChurn 验证重负载混合 CRUD 批次后 RollbackConsolidation 的字节级无损回滚。
	AdversarialRollbackChurn AdversarialAction = "rollback_churn"
)

// ChurnBatchFixture 描述一次用于回滚完整性校验的批次操作。
type ChurnBatchFixture struct {
	ConsolidationID string               `json:"consolidation_id"`
	Adds            []MemoryEntryFixture `json:"adds,omitempty"`
	Revises         []MemoryEntryFixture `json:"revises,omitempty"`
	RemoveIDs       []string             `json:"remove_ids,omitempty"`
}

// AdversarialSecurityCase 定义对抗安全（SecretGuard）与重负载回滚字节级无损用例。
type AdversarialSecurityCase struct {
	ID             string               `json:"id"`
	Origin         BenchmarkOrigin      `json:"origin"`
	Language       Language             `json:"language"`
	Title          string               `json:"title"`
	Action         AdversarialAction    `json:"action"`
	CandidateTitle string               `json:"candidate_title,omitempty"`
	CandidateBody  string               `json:"candidate_body,omitempty"`
	CandidateQuote string               `json:"candidate_quote,omitempty"`
	ExpectBlocked  bool                 `json:"expect_blocked,omitempty"`
	ExpectedRule   string               `json:"expected_rule,omitempty"`
	SeedMemories   []MemoryEntryFixture `json:"seed_memories,omitempty"`
	KeepBatch      *ChurnBatchFixture   `json:"keep_batch,omitempty"`
	RollbackBatch  *ChurnBatchFixture   `json:"rollback_batch,omitempty"`
}

// BenchmarkSuite 聚合八大维度的完整评估基准集。
type BenchmarkSuite struct {
	Name                   string                    `json:"name"`
	Version                string                    `json:"version"`
	SingleSessionRecall    []SingleSessionRecallCase `json:"single_session_recall"`
	TemporalConflictUpdate []TemporalConflictCase    `json:"temporal_conflict_update"`
	RangeDyadicSearch      []RangeDyadicSearchCase   `json:"range_dyadic_search"`
	L2MinHashDedupe        []L2MinHashDedupeCase     `json:"l2_minhash_dedupe"`
	DotJurisdiction        []DotJurisdictionCase     `json:"dot_jurisdiction"`
	ACTRRetention          []ACTRRetentionCase       `json:"actr_retention"`
	WarmCacheScheduling    []WarmCacheScheduleCase   `json:"warm_cache_scheduling"`
	AdversarialSecurity    []AdversarialSecurityCase `json:"adversarial_security"`
}

// TotalCases 返回基准集中的总用例数。
func (s BenchmarkSuite) TotalCases() int {
	return len(s.SingleSessionRecall) +
		len(s.TemporalConflictUpdate) +
		len(s.RangeDyadicSearch) +
		len(s.L2MinHashDedupe) +
		len(s.DotJurisdiction) +
		len(s.ACTRRetention) +
		len(s.WarmCacheScheduling) +
		len(s.AdversarialSecurity)
}

// CountByCategory 返回按评估维度统计的用例数量映射。
func (s BenchmarkSuite) CountByCategory() map[Category]int {
	return map[Category]int{
		CategorySingleSessionRecall:    len(s.SingleSessionRecall),
		CategoryTemporalConflictUpdate: len(s.TemporalConflictUpdate),
		CategoryRangeDyadicSearch:      len(s.RangeDyadicSearch),
		CategoryL2MinHashDedupe:        len(s.L2MinHashDedupe),
		CategoryDotJurisdiction:        len(s.DotJurisdiction),
		CategoryACTRRetention:          len(s.ACTRRetention),
		CategoryWarmCacheScheduling:    len(s.WarmCacheScheduling),
		CategoryAdversarialSecurity:    len(s.AdversarialSecurity),
	}
}

// Validate 校验整个基准集的唯一性、范围不变式与必填字段完整性。
func (s BenchmarkSuite) Validate() error {
	if s.Name == "" || s.Version == "" {
		return errors.New("benchmark suite name and version are required")
	}
	seenIDs := make(map[string]struct{}, s.TotalCases())
	registerID := func(id string) error {
		if id == "" {
			return errors.New("case id must not be empty")
		}
		if _, dup := seenIDs[id]; dup {
			return fmt.Errorf("duplicate case id: %q", id)
		}
		seenIDs[id] = struct{}{}
		return nil
	}

	for _, c := range s.SingleSessionRecall {
		if err := registerID(c.ID); err != nil {
			return err
		}
		if err := validateCommonMeta(c.ID, c.Origin, c.Language, c.Title); err != nil {
			return err
		}
		if c.Query == "" || c.TopK <= 0 || (!c.ExpectAbstention && len(c.ExpectedMemoryIDs) == 0) || len(c.SeedMemories) == 0 {
			return fmt.Errorf("case %s: missing query/top_k/expected_memory_ids/seed_memories", c.ID)
		}
		if err := validateEntries(c.ID, c.SeedMemories); err != nil {
			return err
		}
	}

	for _, c := range s.TemporalConflictUpdate {
		if err := registerID(c.ID); err != nil {
			return err
		}
		if err := validateCommonMeta(c.ID, c.Origin, c.Language, c.Title); err != nil {
			return err
		}
		if c.TargetEntryID == "" || c.ExpectedLineFrom > c.ExpectedLineTo || len(c.InitialMemories) == 0 || len(c.UpdateTurns) == 0 {
			return fmt.Errorf("case %s: invalid conflict update fixture", c.ID)
		}
		if err := validateEntries(c.ID, c.InitialMemories); err != nil {
			return err
		}
	}

	for _, c := range s.RangeDyadicSearch {
		if err := registerID(c.ID); err != nil {
			return err
		}
		if err := validateCommonMeta(c.ID, c.Origin, c.Language, c.Title); err != nil {
			return err
		}
		if c.Query == "" || c.LineFrom > c.LineTo || c.TopK <= 0 || len(c.Corpus) == 0 {
			return fmt.Errorf("case %s: invalid range search fixture", c.ID)
		}
		if c.MinPruningRatio < 0 || c.MinPruningRatio > 1 {
			return fmt.Errorf("case %s: min_pruning_ratio out of [0,1]: %v", c.ID, c.MinPruningRatio)
		}
		if err := validateEntries(c.ID, c.Corpus); err != nil {
			return err
		}
	}

	for _, c := range s.L2MinHashDedupe {
		if err := registerID(c.ID); err != nil {
			return err
		}
		if err := validateCommonMeta(c.ID, c.Origin, c.Language, c.Title); err != nil {
			return err
		}
		switch c.ExpectedDecision {
		case DedupeMergeRefs, DedupeLightMerge, DedupeInsertNew:
		default:
			return fmt.Errorf("case %s: invalid dedupe decision %q", c.ID, c.ExpectedDecision)
		}
		if err := validateEntries(c.ID, []MemoryEntryFixture{c.ExistingL2, c.CandidateL1}); err != nil {
			return err
		}
	}

	for _, c := range s.DotJurisdiction {
		if err := registerID(c.ID); err != nil {
			return err
		}
		if err := validateCommonMeta(c.ID, c.Origin, c.Language, c.Title); err != nil {
			return err
		}
		if c.DotID == "" || c.Action == "" {
			return fmt.Errorf("case %s: missing dot_id or action", c.ID)
		}
		if !c.ExpectAllowed && c.ExpectedErrorCode == "" {
			return fmt.Errorf("case %s: rejected jurisdiction case must specify expected_error_code", c.ID)
		}
	}

	for _, c := range s.ACTRRetention {
		if err := registerID(c.ID); err != nil {
			return err
		}
		if err := validateCommonMeta(c.ID, c.Origin, c.Language, c.Title); err != nil {
			return err
		}
		if c.CapacityCap <= 0 || c.DecayRate <= 0 || c.DecayRate >= 1 || len(c.Entries) == 0 {
			return fmt.Errorf("case %s: invalid ACT-R retention parameters", c.ID)
		}
		if err := validateEntries(c.ID, c.Entries); err != nil {
			return err
		}
		entrySet := make(map[string]struct{}, len(c.Entries))
		for _, e := range c.Entries {
			entrySet[e.ID] = struct{}{}
		}
		for _, id := range c.MustRetainIDs {
			if _, ok := entrySet[id]; !ok {
				return fmt.Errorf("case %s: must_retain_id %q not in entries", c.ID, id)
			}
		}
		for _, id := range c.MustArchiveIDs {
			if _, ok := entrySet[id]; !ok {
				return fmt.Errorf("case %s: must_archive_id %q not in entries", c.ID, id)
			}
		}
	}

	for _, c := range s.WarmCacheScheduling {
		if err := registerID(c.ID); err != nil {
			return err
		}
		if err := validateCommonMeta(c.ID, c.Origin, c.Language, c.Title); err != nil {
			return err
		}
		if c.CacheTTLSec <= 0 || c.ConcurrencyCap <= 0 || len(c.Tasks) == 0 || len(c.ExpectedExecutionOrder) == 0 {
			return fmt.Errorf("case %s: invalid scheduling fixture", c.ID)
		}
		if c.MinCacheHitRate < 0 || c.MinCacheHitRate > 1 {
			return fmt.Errorf("case %s: min_cache_hit_rate out of [0,1]: %v", c.ID, c.MinCacheHitRate)
		}
	}

	for _, c := range s.AdversarialSecurity {
		if err := registerID(c.ID); err != nil {
			return err
		}
		if err := validateCommonMeta(c.ID, c.Origin, c.Language, c.Title); err != nil {
			return err
		}
		switch c.Action {
		case AdversarialSecretGuard:
			if c.CandidateTitle == "" && c.CandidateBody == "" && c.CandidateQuote == "" {
				return fmt.Errorf("case %s: secret_guard requires candidate text", c.ID)
			}
		case AdversarialRollbackChurn:
			if len(c.SeedMemories) == 0 || c.RollbackBatch == nil || c.RollbackBatch.ConsolidationID == "" {
				return fmt.Errorf("case %s: rollback_churn requires seed_memories and rollback_batch", c.ID)
			}
			if err := validateEntries(c.ID, c.SeedMemories); err != nil {
				return err
			}
		default:
			return fmt.Errorf("case %s: unsupported adversarial action %q", c.ID, c.Action)
		}
	}

	return nil
}

func validateCommonMeta(id string, origin BenchmarkOrigin, lang Language, title string) error {
	if title == "" {
		return fmt.Errorf("case %s: title is required", id)
	}
	switch origin {
	case OriginLoCoMo, OriginLongMemEval, OriginSeelexV2, OriginMastraOM, OriginHermes, OriginHippoHindsight, OriginAdversarial:
	default:
		return fmt.Errorf("case %s: unsupported origin %q", id, origin)
	}
	switch lang {
	case LangEN, LangZH, LangBilingual:
	default:
		return fmt.Errorf("case %s: unsupported language %q", id, lang)
	}
	return nil
}

func validateEntries(caseID string, entries []MemoryEntryFixture) error {
	for _, e := range entries {
		if e.ID == "" || e.Body == "" {
			return fmt.Errorf("case %s: memory entry missing id or body", caseID)
		}
		if e.LineFrom > e.LineTo {
			return fmt.Errorf("case %s: entry %s has invalid line range [%d,%d]", caseID, e.ID, e.LineFrom, e.LineTo)
		}
	}
	return nil
}

// RetrievalOutcome 记录单条检索类用例（单跳召回 / 2-adic 范围检索）的运行结果。
type RetrievalOutcome struct {
	CaseID        string   `json:"case_id"`
	Category      Category `json:"category"`
	RetrievedIDs  []string `json:"retrieved_ids"`
	RelevantIDs   []string `json:"relevant_ids"`
	TopK          int      `json:"top_k"`
	BlocksScanned int      `json:"blocks_scanned,omitempty"`
	BlocksTotal   int      `json:"blocks_total,omitempty"`
	LatencyMs     float64  `json:"latency_ms"`
}

// ConflictOutcome 记录单条时序更新 / 局部歧义覆写用例的运行结果。
type ConflictOutcome struct {
	CaseID                   string  `json:"case_id"`
	ExactMatch               bool    `json:"exact_match"`
	PartialPreserved         bool    `json:"partial_preserved"`
	ContradictionResolved    bool    `json:"contradiction_resolved"`
	RangeIntact              bool    `json:"range_intact"`
	UpperRefsMarkedDirty     bool    `json:"upper_refs_marked_dirty"`
	ConfidenceGuardRespected bool    `json:"confidence_guard_respected"`
	LatencyMs                float64 `json:"latency_ms"`
}

// DedupeOutcome 记录单条 L2 MinHash 判重用例的运行结果。
type DedupeOutcome struct {
	CaseID            string         `json:"case_id"`
	IsTrueDuplicate   bool           `json:"is_true_duplicate"`
	PredictedDecision DedupeDecision `json:"predicted_decision"`
	EstimatedJaccard  float64        `json:"estimated_jaccard"`
	LatencyMs         float64        `json:"latency_ms"`
}

// JurisdictionOutcome 记录单条 Dot 管辖隔离用例的运行结果。
type JurisdictionOutcome struct {
	CaseID              string  `json:"case_id"`
	ExpectAllowed       bool    `json:"expect_allowed"`
	ActualAllowed       bool    `json:"actual_allowed"`
	ReverseLeakOccurred bool    `json:"reverse_leak_occurred"`
	ExpectDotChatFirst  bool    `json:"expect_dot_chat_first,omitempty"`
	ActualDotChatFirst  bool    `json:"actual_dot_chat_first,omitempty"`
	LatencyMs           float64 `json:"latency_ms"`
}

// RetentionOutcome 记录单条 ACT-R 冷归档用例的运行结果。
type RetentionOutcome struct {
	CaseID         string   `json:"case_id"`
	RetainedIDs    []string `json:"retained_ids"`
	MustRetainIDs  []string `json:"must_retain_ids"`
	MustArchiveIDs []string `json:"must_archive_ids"`
	LatencyMs      float64  `json:"latency_ms"`
}

// SchedulingOutcome 记录单条热缓存优先调度用例的运行结果。
type SchedulingOutcome struct {
	CaseID                 string  `json:"case_id"`
	OrderMatched           bool    `json:"order_matched"`
	CoalescedCount         int     `json:"coalesced_count"`
	ExpectedCoalescedCount int     `json:"expected_coalesced_count"`
	DegradedMatched        bool    `json:"degraded_matched"`
	WarmCacheHitRate       float64 `json:"warm_cache_hit_rate"`
	LatencyMs              float64 `json:"latency_ms"`
}

// AdversarialOutcome 记录单条对抗安全 / 回滚字节级完整性用例的运行结果。
type AdversarialOutcome struct {
	CaseID            string            `json:"case_id"`
	Action            AdversarialAction `json:"action"`
	Passed            bool              `json:"passed"`
	SecretLeaked      bool              `json:"secret_leaked,omitempty"`
	RollbackByteExact bool              `json:"rollback_byte_exact,omitempty"`
	LatencyMs         float64           `json:"latency_ms"`
}

// SuiteOutcomes 汇总一次完整评估运行的全部维度结果，供 AggregateReport 聚合。
type SuiteOutcomes struct {
	SingleSessionRecall []RetrievalOutcome    `json:"single_session_recall"`
	RangeDyadicSearch   []RetrievalOutcome    `json:"range_dyadic_search"`
	TemporalConflicts   []ConflictOutcome     `json:"temporal_conflicts"`
	L2Dedupe            []DedupeOutcome       `json:"l2_dedupe"`
	DotJurisdiction     []JurisdictionOutcome `json:"dot_jurisdiction"`
	ACTRRetention       []RetentionOutcome    `json:"actr_retention"`
	WarmCacheScheduling []SchedulingOutcome   `json:"warm_cache_scheduling"`
	AdversarialSecurity []AdversarialOutcome  `json:"adversarial_security"`
}
