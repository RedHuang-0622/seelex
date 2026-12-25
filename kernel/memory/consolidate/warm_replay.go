package consolidate

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/RedHuang-0622/seelex/contract/dto"
	"github.com/RedHuang-0622/seelex/contract/hub"
	"github.com/RedHuang-0622/seelex/store/memory"
)

const (
	defaultConflictCandidateLimit = 12
	defaultReplayMaxOutputTokens  = 2048
)

// ConsolidationTask 是投递至分区队列（project:<pid> / dot:<dot_id>）的收敛任务载荷。
type ConsolidationTask struct {
	ProjectID        string
	BaseDir          string
	WorkDir          string
	Scope            string
	DotID            string
	SessionID        string
	LeftLine         uint64
	RightLine        uint64
	TokenEstimate    int
	ExpireAt         time.Time
	DeltaText        string
	ReplaySnapshot   []byte
	SourceKind       dto.MemorySourceKind
	WorkerDeliveries []hub.MemoryWorkerDelivery
	AccountOverride  string
	EnqueuedAt       time.Time
}

// PromotionCandidate 是 L1 收敛时同次产出的 L2 全局通则升格候选。
type PromotionCandidate struct {
	ID         string            `json:"id"`
	Kind       string            `json:"kind,omitempty"`
	Confidence string            `json:"confidence,omitempty"`
	Salience   float64           `json:"salience,omitempty"`
	Title      string            `json:"title"`
	Body       string            `json:"body"`
	Tags       []string          `json:"tags,omitempty"`
	Evidence   []memory.Evidence `json:"evidence,omitempty"`
	SourceRef  string            `json:"source_ref,omitempty"`
	ProjectID  string            `json:"project_id,omitempty"`
	SessionID  string            `json:"session_id,omitempty"`
}

// ExtractionPlan 是单次热缓存重放或降级摘要提取的 JSON 输出结构。
type ExtractionPlan struct {
	L1Ops            []CRUDOp             `json:"l1_ops"`
	GlobalPromotions []PromotionCandidate `json:"global_promotions"`
}

// ProjectTaskResult 是单次项目 L1 收敛的完整输出：
// 包含审计报告、待送入 L2 FIFO 的全局升格候选、被修订/删除条目 ID，
// 以及供受权 Dot 消费的只读 L1 增量交付摘要（不含 Worker 原文）。
type ProjectTaskResult struct {
	Report           dto.MemoryConsolidationReport
	GlobalPromotions []PromotionCandidate
	ModifiedIDs      []string
	WorkerDelivery   *hub.MemoryWorkerDelivery
}

// ConsolidatorOption 是 Consolidator 的可选配置项。
type ConsolidatorOption func(*Consolidator)

// WithClock 注入自定义时钟（默认 RealClock）。
func WithClock(clock Clock) ConsolidatorOption {
	return func(c *Consolidator) {
		if clock != nil {
			c.clock = clock
		}
	}
}

// WithPathChecker 注入相对路径存在性校验器（默认 OSPathChecker）。
func WithPathChecker(checker PathChecker) ConsolidatorOption {
	return func(c *Consolidator) {
		if checker != nil {
			c.checker = checker
		}
	}
}

// WithUpperRefNotifier 注入跨层 refs 标脏通知器。
func WithUpperRefNotifier(notifier UpperRefNotifier) ConsolidatorOption {
	return func(c *Consolidator) {
		c.notifier = notifier
	}
}

// WithSystemPromptBuilder 注入自定义系统提示词构造器（组合根可接 promptassets.MemoryConsolidate）。
func WithSystemPromptBuilder(fn func(scope string, sourceKind dto.MemorySourceKind, now time.Time) string) ConsolidatorOption {
	return func(c *Consolidator) {
		if fn != nil {
			c.systemPromptFn = fn
		}
	}
}

// WithIDGenerator 注入自定义 consolidation_id 生成器（测试可用于确定性断言）。
func WithIDGenerator(fn func(now time.Time) string) ConsolidatorOption {
	return func(c *Consolidator) {
		if fn != nil {
			c.idGen = fn
		}
	}
}

// Consolidator 编排项目 L1 热缓存前缀重放收敛流程。
type Consolidator struct {
	ledger         LedgerPort
	replayer       WarmReplayPort
	checker        PathChecker
	notifier       UpperRefNotifier
	clock          Clock
	cfg            dto.MemoryConsolidationConfig
	systemPromptFn func(scope string, sourceKind dto.MemorySourceKind, now time.Time) string
	idGen          func(now time.Time) string
}

// NewConsolidator 构造项目 L1 记忆收敛器。
func NewConsolidator(
	ledger LedgerPort,
	replayer WarmReplayPort,
	cfg dto.MemoryConsolidationConfig,
	opts ...ConsolidatorOption,
) *Consolidator {
	if ledger == nil {
		ledger = DefaultLedgerAdapter{}
	}
	if cfg.CacheTTL <= 0 {
		cfg = dto.DefaultMemoryConsolidationConfig()
	}
	c := &Consolidator{
		ledger:   ledger,
		replayer: replayer,
		checker:  OSPathChecker{},
		clock:    RealClock{},
		cfg:      cfg,
		systemPromptFn: func(scope string, sourceKind dto.MemorySourceKind, now time.Time) string {
			return fmt.Sprintf(
				"You are Seelex's asynchronous memory consolidator for scope=%s (source=%s). Today is %s. "+
					"Output STRICT JSON object with l1_ops (add/update/revise/delete) and global_promotions.",
				scope, sourceKind, now.UTC().Format("2006-01-02"),
			)
		},
		idGen: func(now time.Time) string {
			return fmt.Sprintf("cons-%s-%d", now.UTC().Format("20060102-150405"), now.UTC().UnixNano()%1_000_000)
		},
	}
	for _, opt := range opts {
		if opt != nil {
			opt(c)
		}
	}
	return c
}

// RunProjectTask 执行一次项目 L1 异步记忆收敛：
//  1. 读取并半格水位 left_cursors[session_id]，若 right_line <= left_line 则幂等跳过；
//  2. 使用 2-adic 梅森素数位图召回最小冲突候选集（最多 12 条）；
//  3. 发起单次无状态前缀重放（ReplaySnapshot 非空走热缓存，否则降级增量摘要），同次产出 L1 CRUD + L2 升格候选；
//  4. 执行纯 Go 确定性裁决（SecretGuard / observed>inferred / 局部修订保区间 / SB 序键 / ACT-R 冷归档）；
//  5. OS 文件锁内原子提交 ApplyBatchWithCursors（并半格 max 推进左指针）；
//  6. 若有旧条目被改写/删除，顺着 refs 标脏上层 L2/Dot 条目；
//  7. 返回审计报告、L2 升格候选与供 Dot 消费的只读 L1 增量摘要。
func (c *Consolidator) RunProjectTask(ctx context.Context, task ConsolidationTask) (ProjectTaskResult, error) {
	if c.replayer == nil {
		return ProjectTaskResult{}, errors.New("consolidate: warm replay port must not be nil")
	}
	scope := strings.TrimSpace(task.Scope)
	if scope == "" {
		scope = memory.ScopeProject
	}
	sourceKind := task.SourceKind
	if sourceKind == "" {
		sourceKind = dto.MemorySourceSession
	}
	startedAt := c.clock.Now().UTC()
	consolidationID := c.idGen(startedAt)

	memState, idx, err := c.ledger.LoadWithIndex(task.BaseDir, scope)
	if err != nil {
		return ProjectTaskResult{}, err
	}
	scopeState, err := c.ledger.LoadScopeState(task.BaseDir, scope)
	if err != nil {
		return ProjectTaskResult{}, err
	}

	leftLine := scopeState.LeftCursors[task.SessionID]
	if task.RightLine > 0 && task.RightLine <= leftLine {
		return ProjectTaskResult{
			Report: dto.MemoryConsolidationReport{
				ConsolidationID: consolidationID,
				Scope:           scope,
				ProjectID:       task.ProjectID,
				SessionID:       task.SessionID,
				SourceKind:      sourceKind,
				LineFrom:        leftLine,
				LineTo:          task.RightLine,
				SkippedReason:   "no_delta",
				StartedAt:       startedAt,
				FinishedAt:      c.clock.Now().UTC(),
			},
		}, nil
	}

	// 2-adic 梅森素数位图召回最小冲突候选集（最多 12 条）。
	var conflictCandidates []memory.Entry
	if idx != nil && len(idx.Entries) > 0 {
		mask := memory.ComputeTermMask(task.DeltaText)
		conflictCandidates = idx.QueryByMask(0, math.MaxUint64, mask, defaultConflictCandidateLimit)
	}

	degradedToDelta := len(task.ReplaySnapshot) == 0
	account := strings.TrimSpace(task.AccountOverride)
	if account == "" {
		account = c.cfg.AccountOverride
	}

	req := WarmReplayRequest{
		Scope:              scope,
		ProjectID:          task.ProjectID,
		SessionID:          task.SessionID,
		SourceKind:         sourceKind,
		SystemPrompt:       c.systemPromptFn(scope, sourceKind, startedAt),
		UserPrompt:         buildConsolidationUserPrompt(scope, startedAt, conflictCandidates, task.DeltaText, degradedToDelta),
		ReplaySnapshot:     task.ReplaySnapshot,
		DeltaText:          task.DeltaText,
		ConflictCandidates: conflictCandidates,
		MaxTokens:          defaultReplayMaxOutputTokens,
		Account:            account,
	}

	resp, err := c.replayer.Replay(ctx, req)
	if err != nil {
		return ProjectTaskResult{}, err
	}

	plan, err := parseExtractionPlan(resp.Text)
	if err != nil {
		return ProjectTaskResult{}, err
	}

	eventFrom := leftLine
	if task.LeftLine > eventFrom {
		eventFrom = task.LeftLine
	}
	actx := ArbiterContext{
		Scope:           scope,
		WorkDir:         task.WorkDir,
		ProjectID:       task.ProjectID,
		SessionID:       task.SessionID,
		ConsolidationID: consolidationID,
		SourceKind:      sourceKind,
		SourceRef: dto.MemorySourceRef{
			SessionID: task.SessionID,
			EventFrom: eventFrom,
			EventTo:   task.RightLine,
		},
		Now:         startedAt,
		CapacityCap: memory.MaxEntries,
		ACTRDecay:   c.cfg.ACTRDecay,
	}

	arbPlan := ArbitrateCRUDOps(plan.L1Ops, memState.Entries, idx, actx, c.checker)

	var incomingCursors map[string]uint64
	if strings.TrimSpace(task.SessionID) != "" && task.RightLine > 0 {
		incomingCursors = map[string]uint64{task.SessionID: task.RightLine}
	}

	if len(arbPlan.Changes) > 0 || len(incomingCursors) > 0 {
		if _, _, err := c.ledger.ApplyBatchWithCursors(ctx, task.BaseDir, scope, arbPlan.Changes, incomingCursors); err != nil {
			return ProjectTaskResult{}, err
		}
	}

	var markedRecheck []string
	if len(arbPlan.ModifiedIDs) > 0 && c.notifier != nil {
		markedRecheck, err = c.notifier.NotifyRefsModified(ctx, task.ProjectID, arbPlan.ModifiedIDs)
		if err != nil {
			return ProjectTaskResult{}, err
		}
	}

	promotions := filterAndEnrichPromotions(plan.GlobalPromotions, task.ProjectID, task.SessionID, arbPlan)
	promotedIDs := make([]string, 0, len(promotions))
	for _, p := range promotions {
		promotedIDs = append(promotedIDs, p.ID)
	}

	finishedAt := c.clock.Now().UTC()
	usedTokens := resp.InputTokens + resp.OutputTokens
	if usedTokens <= 0 {
		usedTokens = task.TokenEstimate
	}

	report := dto.MemoryConsolidationReport{
		ConsolidationID: consolidationID,
		Scope:           scope,
		ProjectID:       task.ProjectID,
		SessionID:       task.SessionID,
		SourceKind:      sourceKind,
		LineFrom:        eventFrom,
		LineTo:          task.RightLine,
		WarmCacheHit:    resp.WarmCacheHit && !degradedToDelta,
		DegradedToDelta: degradedToDelta,
		Added:           arbPlan.AddedIDs,
		Updated:         arbPlan.UpdatedIDs,
		Removed:         arbPlan.RemovedIDs,
		PromotedL2:      promotedIDs,
		MarkedRecheck:   markedRecheck,
		Skipped:         arbPlan.Skipped,
		UsedTokens:      usedTokens,
		DurationMS:      finishedAt.Sub(startedAt).Milliseconds(),
		StartedAt:       startedAt,
		FinishedAt:      finishedAt,
	}

	if err := c.ledger.AppendReport(ctx, task.BaseDir, scope, report); err != nil {
		return ProjectTaskResult{}, err
	}

	delivery := buildWorkerDelivery(task, arbPlan)

	return ProjectTaskResult{
		Report:           report,
		GlobalPromotions: promotions,
		ModifiedIDs:      arbPlan.ModifiedIDs,
		WorkerDelivery:   delivery,
	}, nil
}

func buildConsolidationUserPrompt(
	scope string,
	now time.Time,
	candidates []memory.Entry,
	deltaText string,
	degraded bool,
) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Scope: %s\nToday: %s\n", scope, now.UTC().Format("2006-01-02"))
	if degraded {
		b.WriteString("Mode: delta_digest_fallback\n")
	} else {
		b.WriteString("Mode: warm_prefix_replay\n")
	}
	b.WriteString("\nConflict Candidates:\n")
	if len(candidates) == 0 {
		b.WriteString("(none)\n")
	} else {
		for _, e := range candidates {
			fmt.Fprintf(&b, "- id=%s range=[%d..%d] kind=%s confidence=%s title=%s | body=%s\n",
				e.ID, e.LineFrom, e.LineTo, e.Kind, e.Confidence, e.Title, e.Body)
		}
	}
	if trimmed := strings.TrimSpace(deltaText); trimmed != "" {
		b.WriteString("\nDelta:\n")
		b.WriteString(trimmed)
		b.WriteByte('\n')
	}
	return b.String()
}

func parseExtractionPlan(raw string) (ExtractionPlan, error) {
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
		return ExtractionPlan{}, nil
	}
	var plan ExtractionPlan
	if err := json.Unmarshal([]byte(trimmed), &plan); err != nil {
		return ExtractionPlan{}, fmt.Errorf("consolidate: decode extraction plan json: %w", err)
	}
	return plan, nil
}

func filterAndEnrichPromotions(
	raw []PromotionCandidate,
	projectID, sessionID string,
	arbPlan ArbiterPlan,
) []PromotionCandidate {
	if len(raw) == 0 {
		return nil
	}
	// 默认关联本轮首条新增或更新的 L1 条目 ID 作为跨层溯源锚点。
	defaultAnchor := ""
	if len(arbPlan.AddedIDs) > 0 {
		defaultAnchor = arbPlan.AddedIDs[0]
	} else if len(arbPlan.UpdatedIDs) > 0 {
		defaultAnchor = arbPlan.UpdatedIDs[0]
	}

	out := make([]PromotionCandidate, 0, len(raw))
	seen := make(map[string]struct{}, len(raw))
	for _, item := range raw {
		id, err := memory.NormalizeID(item.ID)
		if err != nil {
			continue
		}
		if _, dup := seen[id]; dup {
			continue
		}
		ev := sanitizeEvidence(item.Evidence)
		if len(ev) == 0 {
			continue
		}
		if hasSecretInCandidate(item.Title, item.Body, ev) {
			continue
		}
		// L2 全局升格只接受高置信 observed 规律。
		if normalizeConfidence(item.Confidence) != memory.ConfidenceObserved {
			continue
		}
		title := trimToBytes(strings.TrimSpace(item.Title), memory.MaxTitleBytes)
		body := trimToBytes(strings.TrimSpace(item.Body), memory.MaxBodyBytes)
		if title == "" || body == "" {
			continue
		}

		srcRef := strings.TrimSpace(item.SourceRef)
		if srcRef == "" && strings.TrimSpace(projectID) != "" {
			anchor := id
			if defaultAnchor != "" {
				anchor = defaultAnchor
			}
			srcRef = fmt.Sprintf("project:%s:%s", strings.TrimSpace(projectID), anchor)
		}

		seen[id] = struct{}{}
		out = append(out, PromotionCandidate{
			ID:         id,
			Kind:       normalizeKind(item.Kind),
			Confidence: memory.ConfidenceObserved,
			Salience:   item.Salience,
			Title:      title,
			Body:       body,
			Tags:       sanitizeTags(item.Tags),
			Evidence:   ev,
			SourceRef:  srcRef,
			ProjectID:  projectID,
			SessionID:  sessionID,
		})
	}
	return out
}

func buildWorkerDelivery(task ConsolidationTask, arbPlan ArbiterPlan) *hub.MemoryWorkerDelivery {
	if len(arbPlan.Changes) == 0 {
		return nil
	}
	entryIDs := make([]string, 0, len(arbPlan.Changes))
	var summaryParts []string
	var minFrom, maxTo uint64
	for _, ch := range arbPlan.Changes {
		entryIDs = append(entryIDs, ch.ID)
		if ch.LineFrom > 0 && (minFrom == 0 || ch.LineFrom < minFrom) {
			minFrom = ch.LineFrom
		}
		if ch.LineTo > maxTo {
			maxTo = ch.LineTo
		}
		if ch.Action != memory.ActionRemove && ch.Title != "" {
			summaryParts = append(summaryParts, fmt.Sprintf("[%s] %s: %s", ch.ID, ch.Title, ch.Body))
		}
	}
	return &hub.MemoryWorkerDelivery{
		ProjectID: task.ProjectID,
		SessionID: task.SessionID,
		LineFrom:  minFrom,
		LineTo:    maxTo,
		Summary:   strings.Join(summaryParts, "\n"),
		EntryIDs:  entryIDs,
	}
}
