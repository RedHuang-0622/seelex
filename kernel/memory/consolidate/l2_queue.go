package consolidate

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/RedHuang-0622/seelex/contract/dto"
	"github.com/RedHuang-0622/seelex/store/memory"
)

// L2Action 描述 L2 单 FIFO 队列对单条升格候选的判重处置结果。
type L2Action string

const (
	L2ActionZeroLLMDeduped L2Action = "zero_llm_deduped"
	L2ActionLightMerged    L2Action = "light_merged"
	L2ActionDirectAdded    L2Action = "direct_added"
	L2ActionSkippedSecret  L2Action = "skipped_secret"
)

// L2ProcessOutcome 是单条 L2 升格候选的处理回执。
type L2ProcessOutcome struct {
	Action       L2Action
	TargetID     string
	MinHashScore float64
}

// L2DedupeStats 统计 L2 单 FIFO 队列的三档 MinHash 判重命中数。
type L2DedupeStats struct {
	TotalCandidates uint64
	ZeroLLMDeduped  uint64
	LightMerged     uint64
	DirectAdded     uint64
}

// ToDTO 转换为契约层 dto.MemoryL2DedupeStats。
func (s L2DedupeStats) ToDTO() dto.MemoryL2DedupeStats {
	return dto.MemoryL2DedupeStats{
		TotalCandidates: s.TotalCandidates,
		MergedRefOnly:   s.ZeroLLMDeduped,
		MergedSemantic:  s.LightMerged,
		InsertedFresh:   s.DirectAdded,
	}
}

// GlobalFIFOQueue 实现 L2 全局记忆的单 FIFO 串行收敛队列（零打回活锁）
// 与 32 字节 MinHash 三档同义判重：
//   - >= 0.85：0-LLM 直接 AppendRefOnly 合并引用来源；
//   - [0.35, 0.85)：轻量语义合并；
//   - < 0.35：确定不重复，直接写入。
type GlobalFIFOQueue struct {
	dataRoot      string
	ledger        LedgerPort
	merger        SemanticMergerPort
	clock         Clock
	highThreshold float64
	midThreshold  float64

	mu      sync.Mutex
	queue   []PromotionCandidate
	notify  chan struct{}
	stats   L2DedupeStats
	running bool
	stopped bool
	ctx     context.Context
	cancel  context.CancelFunc
	wg      sync.WaitGroup
	idleCh  chan struct{}
}

// NewGlobalFIFOQueue 构造 L2 全局单 FIFO 队列。
func NewGlobalFIFOQueue(
	dataRoot string,
	ledger LedgerPort,
	merger SemanticMergerPort,
	cfg dto.MemoryConsolidationConfig,
	clock Clock,
) *GlobalFIFOQueue {
	if ledger == nil {
		ledger = DefaultLedgerAdapter{}
	}
	if clock == nil {
		clock = RealClock{}
	}
	high := cfg.MinHashHighThreshold
	mid := cfg.MinHashMidThreshold
	if high <= 0 {
		high = 0.85
	}
	if mid <= 0 {
		mid = 0.35
	}
	return &GlobalFIFOQueue{
		dataRoot:      strings.TrimSpace(dataRoot),
		ledger:        ledger,
		merger:        merger,
		clock:         clock,
		highThreshold: high,
		midThreshold:  mid,
		notify:        make(chan struct{}, 1),
	}
}

// Start 启动单 FIFO 后台消费协程（幂等）。
func (q *GlobalFIFOQueue) Start(parent context.Context) {
	q.mu.Lock()
	if q.running {
		q.mu.Unlock()
		return
	}
	if parent == nil {
		parent = context.Background()
	}
	q.ctx, q.cancel = context.WithCancel(parent)
	q.running = true
	q.stopped = false
	q.wg.Add(1)
	go q.loop()
	q.mu.Unlock()
}

// Enqueue 将一批 L2 升格候选按 FIFO 顺序入队（永不阻塞、永不打回）。
func (q *GlobalFIFOQueue) Enqueue(items ...PromotionCandidate) int {
	if len(items) == 0 {
		return 0
	}
	q.mu.Lock()
	q.queue = append(q.queue, items...)
	depth := len(q.queue)
	q.mu.Unlock()

	select {
	case q.notify <- struct{}{}:
	default:
	}
	return depth
}

// Pending 返回当前 FIFO 队内待处理候选数。
func (q *GlobalFIFOQueue) Pending() int {
	q.mu.Lock()
	n := len(q.queue)
	q.mu.Unlock()
	return n
}

// Stats 返回当前 L2 MinHash 三档判重统计。
func (q *GlobalFIFOQueue) Stats() L2DedupeStats {
	q.mu.Lock()
	s := q.stats
	q.mu.Unlock()
	return s
}

// DTOStats 返回契约层统计快照。
func (q *GlobalFIFOQueue) DTOStats() dto.MemoryL2DedupeStats {
	return q.Stats().ToDTO()
}

// Drain 同步排空当前队列中的所有已入队项（若后台协程已启动则等待至队空；否则同步逐条处理）。
func (q *GlobalFIFOQueue) Drain(ctx context.Context) error {
	q.mu.Lock()
	running := q.running
	q.mu.Unlock()

	if !running {
		for {
			item, ok := q.popFIFO()
			if !ok {
				return nil
			}
			if _, err := q.ProcessOne(ctx, item); err != nil {
				return err
			}
		}
	}

	ticker := time.NewTicker(2 * time.Millisecond)
	defer ticker.Stop()
	for {
		if q.Pending() == 0 {
			// 等待当前正在执行的最后一项落盘完成（再确认一次空队且通过锁屏障）。
			q.mu.Lock()
			empty := len(q.queue) == 0 && q.idleCh == nil
			q.mu.Unlock()
			if empty {
				return nil
			}
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
		}
	}
}

// Stop 停止后台消费协程并等待在途项处理完成。
func (q *GlobalFIFOQueue) Stop(ctx context.Context) error {
	q.mu.Lock()
	if !q.running {
		q.mu.Unlock()
		return nil
	}
	q.stopped = true
	q.cancel()
	q.mu.Unlock()

	done := make(chan struct{})
	go func() {
		q.wg.Wait()
		close(done)
	}()
	select {
	case <-done:
		q.mu.Lock()
		q.running = false
		q.mu.Unlock()
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (q *GlobalFIFOQueue) popFIFO() (PromotionCandidate, bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if len(q.queue) == 0 {
		return PromotionCandidate{}, false
	}
	item := q.queue[0]
	// 归零槽位避免指针/切片滞留 GC。
	q.queue[0] = PromotionCandidate{}
	q.queue = q.queue[1:]
	if len(q.queue) == 0 {
		q.queue = q.queue[:0]
	}
	return item, true
}

func (q *GlobalFIFOQueue) loop() {
	defer q.wg.Done()
	for {
		for {
			q.mu.Lock()
			if len(q.queue) == 0 {
				q.idleCh = nil
				q.mu.Unlock()
				break
			}
			item := q.queue[0]
			q.queue[0] = PromotionCandidate{}
			q.queue = q.queue[1:]
			if len(q.queue) == 0 {
				q.queue = q.queue[:0]
			}
			if q.idleCh == nil {
				q.idleCh = make(chan struct{})
			}
			q.mu.Unlock()

			_, _ = q.ProcessOne(q.ctx, item)
		}

		select {
		case <-q.ctx.Done():
			return
		case <-q.notify:
		}
	}
}

// ProcessOne 对单条 L2 升格候选执行 32 字节 MinHash 三档判重并落盘。
func (q *GlobalFIFOQueue) ProcessOne(ctx context.Context, item PromotionCandidate) (L2ProcessOutcome, error) {
	if hit, _ := ContainsSecret(item.Title); hit {
		return L2ProcessOutcome{Action: L2ActionSkippedSecret}, nil
	}
	if hit, _ := ContainsSecret(item.Body); hit {
		return L2ProcessOutcome{Action: L2ActionSkippedSecret}, nil
	}

	state, idx, err := q.ledger.LoadWithIndex(q.dataRoot, memory.ScopeGlobal)
	if err != nil {
		return L2ProcessOutcome{}, err
	}

	sig := memory.ComputeEntryMinHash(item.Title, item.Body)
	bestScore, bestID := idx.BestMinHashMatch(sig)

	now := q.clock.Now().UTC()
	ref := strings.TrimSpace(item.SourceRef)
	if ref == "" && strings.TrimSpace(item.ProjectID) != "" {
		ref = fmt.Sprintf("project:%s:%s", strings.TrimSpace(item.ProjectID), item.ID)
	}

	switch {
	case bestID != "" && bestScore >= q.highThreshold:
		// 档位 1（>= 0.85）：0-LLM 直接合并 refs 引用来源。
		if ref != "" {
			if _, err := q.ledger.AppendRefOnly(ctx, q.dataRoot, memory.ScopeGlobal, bestID, ref); err != nil {
				return L2ProcessOutcome{}, err
			}
		}
		q.mu.Lock()
		q.stats.TotalCandidates++
		q.stats.ZeroLLMDeduped++
		q.mu.Unlock()
		return L2ProcessOutcome{
			Action:       L2ActionZeroLLMDeduped,
			TargetID:     bestID,
			MinHashScore: bestScore,
		}, nil

	case bestID != "" && bestScore >= q.midThreshold:
		// 档位 2（[0.35, 0.85)）：针对命中的单条旧记录做轻量语义合并。
		var existing memory.Entry
		found := false
		for _, e := range state.Entries {
			if e.ID == bestID {
				existing = e
				found = true
				break
			}
		}
		if !found {
			return q.insertFresh(ctx, state.Entries, item, sig, ref, now, bestScore)
		}

		merged := MergedEntry{
			Title: existing.Title,
			Body:  mergeBodyDeterministic(existing.Body, item.Body),
			Tags:  mergeUniqueStrings(existing.Tags, item.Tags, memory.MaxTags),
		}
		if q.merger != nil {
			m, err := q.merger.Merge(ctx, existing, item)
			if err != nil {
				return L2ProcessOutcome{}, err
			}
			if strings.TrimSpace(m.Title) != "" {
				merged.Title = trimToBytes(strings.TrimSpace(m.Title), memory.MaxTitleBytes)
			}
			if strings.TrimSpace(m.Body) != "" {
				merged.Body = trimToBytes(strings.TrimSpace(m.Body), memory.MaxBodyBytes)
			}
			if len(m.Tags) > 0 {
				merged.Tags = sanitizeTags(m.Tags)
			}
		}

		var incomingRefs []string
		if ref != "" {
			incomingRefs = []string{ref}
		}
		change := memory.Change{
			Scope:      memory.ScopeGlobal,
			ID:         existing.ID,
			Action:     memory.ActionUpdate,
			Title:      merged.Title,
			Body:       merged.Body,
			Tags:       merged.Tags,
			Source:     "l2_fifo_merge",
			Origin:     memory.OriginSession,
			Kind:       existing.Kind,
			Confidence: memory.ConfidenceObserved,
			Evidence:   append(append([]memory.Evidence(nil), existing.Evidence...), sanitizeEvidence(item.Evidence)...),
			Time:       existing.Time,
			LineFrom:   existing.LineFrom,
			LineTo:     existing.LineTo,
			Revision:   existing.Revision + 1,
			SourceKind: dto.MemorySourceL1Promotion,
			OrderKey:   existing.OrderKey,
			TermMask:   memory.ComputeEntryTermMask(merged.Title, merged.Body, existing.ID, merged.Tags),
			MinHash:    memory.ComputeEntryMinHash(merged.Title, merged.Body),
			Activation: dto.MemoryActivation{
				Hits:       existing.Activation.Hits + 1,
				LastUsedTS: now.Unix(),
			},
			Refs: mergeRefs(existing.Refs, incomingRefs),
		}
		if _, _, err := q.ledger.ApplyBatchWithCursors(ctx, q.dataRoot, memory.ScopeGlobal, []memory.Change{change}, nil); err != nil {
			return L2ProcessOutcome{}, err
		}
		q.mu.Lock()
		q.stats.TotalCandidates++
		q.stats.LightMerged++
		q.mu.Unlock()
		return L2ProcessOutcome{
			Action:       L2ActionLightMerged,
			TargetID:     existing.ID,
			MinHashScore: bestScore,
		}, nil

	default:
		// 档位 3（< 0.35）：确定不重复，直接写入。
		return q.insertFresh(ctx, state.Entries, item, sig, ref, now, bestScore)
	}
}

func (q *GlobalFIFOQueue) insertFresh(
	ctx context.Context,
	existing []memory.Entry,
	item PromotionCandidate,
	sig [8]uint32,
	ref string,
	now time.Time,
	bestScore float64,
) (L2ProcessOutcome, error) {
	id, err := memory.NormalizeID(item.ID)
	if err != nil {
		return L2ProcessOutcome{}, err
	}
	// 防止不同项目撞同 ID 但内容完全不同：自动加短后缀避免覆写。
	used := make(map[string]struct{}, len(existing))
	var maxKey dto.RationalKey
	for _, e := range existing {
		used[e.ID] = struct{}{}
		if e.OrderKey.Valid() && (!maxKey.Valid() || memory.CompareRationalKey(e.OrderKey, maxKey) > 0) {
			maxKey = e.OrderKey
		}
	}
	if _, exists := used[id]; exists {
		for suffix := 2; ; suffix++ {
			cand := fmt.Sprintf("%s-%d", id, suffix)
			if len(cand) > memory.MaxIDLen {
				cand = cand[:memory.MaxIDLen]
			}
			if _, taken := used[cand]; !taken {
				id = cand
				break
			}
		}
	}

	var refs []string
	if ref != "" {
		refs = []string{ref}
	}
	orderKey := memory.Mediant(maxKey, dto.RationalKey{})
	title := trimToBytes(strings.TrimSpace(item.Title), memory.MaxTitleBytes)
	body := trimToBytes(strings.TrimSpace(item.Body), memory.MaxBodyBytes)
	tags := sanitizeTags(item.Tags)
	change := memory.Change{
		Scope:      memory.ScopeGlobal,
		ID:         id,
		Action:     memory.ActionAdd,
		Title:      title,
		Body:       body,
		Tags:       tags,
		Source:     "l2_fifo_promote",
		Origin:     memory.OriginSession,
		Kind:       normalizeKind(item.Kind),
		Confidence: memory.ConfidenceObserved,
		Evidence:   sanitizeEvidence(item.Evidence),
		Time:       now,
		SourceKind: dto.MemorySourceL1Promotion,
		OrderKey:   orderKey,
		TermMask:   memory.ComputeEntryTermMask(title, body, id, tags),
		MinHash:    sig,
		Activation: dto.MemoryActivation{
			Hits:       1,
			LastUsedTS: now.Unix(),
		},
		Refs: refs,
	}
	if _, _, err := q.ledger.ApplyBatchWithCursors(ctx, q.dataRoot, memory.ScopeGlobal, []memory.Change{change}, nil); err != nil {
		return L2ProcessOutcome{}, err
	}
	q.mu.Lock()
	q.stats.TotalCandidates++
	q.stats.DirectAdded++
	q.mu.Unlock()
	return L2ProcessOutcome{
		Action:       L2ActionDirectAdded,
		TargetID:     id,
		MinHashScore: bestScore,
	}, nil
}

func mergeBodyDeterministic(existingBody, incomingBody string) string {
	eb := strings.TrimSpace(existingBody)
	ib := strings.TrimSpace(incomingBody)
	if ib == "" || strings.Contains(eb, ib) {
		return eb
	}
	if eb == "" {
		return trimToBytes(ib, memory.MaxBodyBytes)
	}
	return trimToBytes(eb+"\n"+ib, memory.MaxBodyBytes)
}

func mergeUniqueStrings(a, b []string, limit int) []string {
	seen := make(map[string]struct{}, len(a)+len(b))
	out := make([]string, 0, len(a)+len(b))
	for _, list := range [][]string{a, b} {
		for _, item := range list {
			s := strings.TrimSpace(item)
			if s == "" {
				continue
			}
			if _, ok := seen[s]; ok {
				continue
			}
			seen[s] = struct{}{}
			out = append(out, s)
			if limit > 0 && len(out) >= limit {
				return out
			}
		}
	}
	return out
}
