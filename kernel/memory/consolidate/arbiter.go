package consolidate

import (
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/RedHuang-0622/seelex/contract/dto"
	"github.com/RedHuang-0622/seelex/store/memory"
)

const (
	minObservedSalience         = 0.65
	l1MinHashDuplicateThreshold = 0.85
)

// CRUD 操作词表。
const (
	OpAdd    = "add"
	OpUpdate = "update"
	OpRevise = "revise"
	OpDelete = "delete"
)

var relPathPattern = regexp.MustCompile(`(?:^|[\s` + "`" + `"'(\[])([A-Za-z0-9_.-]+(?:/[A-Za-z0-9_.-]+)+)`)

// CRUDOp 是模型提取产出的单条增量记忆操作。
type CRUDOp struct {
	Action         string            `json:"action"`
	ID             string            `json:"id"`
	Kind           string            `json:"kind,omitempty"`
	Confidence     string            `json:"confidence,omitempty"`
	Salience       float64           `json:"salience,omitempty"`
	Title          string            `json:"title,omitempty"`
	Body           string            `json:"body,omitempty"`
	Tags           []string          `json:"tags,omitempty"`
	Evidence       []memory.Evidence `json:"evidence,omitempty"`
	RevisedBy      string            `json:"revised_by,omitempty"`
	RevisionReason string            `json:"revision_reason,omitempty"`
	LineFrom       uint64            `json:"line_from,omitempty"`
	LineTo         uint64            `json:"line_to,omitempty"`
	InsertAfterID  string            `json:"insert_after_id,omitempty"`
	InsertBeforeID string            `json:"insert_before_id,omitempty"`
	Refs           []string          `json:"refs,omitempty"`
}

// ArbiterContext 承载一次确定性裁决所需的上下文元信息。
type ArbiterContext struct {
	Scope           string
	WorkDir         string
	ProjectID       string
	SessionID       string
	ConsolidationID string
	SourceKind      dto.MemorySourceKind
	SourceRef       dto.MemorySourceRef
	Now             time.Time
	CapacityCap     int
	ACTRDecay       float64
}

// ArbiterPlan 是确定性 CRUD 裁决器的输出。
type ArbiterPlan struct {
	Changes     []memory.Change
	AddedIDs    []string
	UpdatedIDs  []string
	RevisedIDs  []string
	RemovedIDs  []string
	ArchivedIDs []string
	ModifiedIDs []string
	Skipped     []dto.MemoryConsolidationSkipItem
}

// ArbitrateCRUDOps 执行纯 Go 确定性 CRUD 归并裁决：
//  1. ID 规范化与批内去重；
//  2. SecretGuard 硬拦截（含标题、正文、引用证据）；
//  3. Evidence 必填守门与 pointer 相对路径只读校验；
//  4. observed > inferred 不可降级守门；
//  5. revise 局部冲突覆写：保留原 [line_from, line_to]、OrderKey 与未冲突事实，
//     递增 Revision 并记录 RevisedBy / RevisionReason；
//  6. Stern-Brocot 有理序键分配（支持拆条/指定邻居插槽与尾部追加）；
//  7. 容量逼近上限时按 ACT-R 幂律激活排序冷归档最冷条目（前置 remove 以防超限）；
//  8. 返回 ModifiedIDs 供上层 L2/Dot refs 反向标脏。
func ArbitrateCRUDOps(
	ops []CRUDOp,
	existing []memory.Entry,
	_ *memory.DyadicIndex,
	actx ArbiterContext,
	checker PathChecker,
) ArbiterPlan {
	var plan ArbiterPlan
	if actx.Now.IsZero() {
		actx.Now = time.Now().UTC()
	}
	if actx.CapacityCap <= 0 {
		actx.CapacityCap = memory.MaxEntries
	}
	if actx.ACTRDecay <= 0 || actx.ACTRDecay >= 1 {
		actx.ACTRDecay = 0.5
	}

	byID := make(map[string]memory.Entry, len(existing)+len(ops))
	var maxOrderKey dto.RationalKey
	for _, e := range existing {
		if e.MinHash == ([8]uint32{}) {
			e.MinHash = memory.ComputeEntryMinHash(e.Title, e.Body)
		}
		byID[e.ID] = e
		if e.OrderKey.Valid() && (!maxOrderKey.Valid() || memory.CompareRationalKey(e.OrderKey, maxOrderKey) > 0) {
			maxOrderKey = e.OrderKey
		}
	}

	var seenInBatch map[string]struct{}
	if len(ops) > 1 {
		seenInBatch = make(map[string]struct{}, len(ops))
	}
	var addedInBatch map[string]struct{}
	var modifiedSet map[string]struct{}
	plan.Changes = make([]memory.Change, 0, len(ops))
	sourceLabel := "consolidate:" + strings.TrimSpace(actx.ConsolidationID)

	for _, raw := range ops {
		action := strings.ToLower(strings.TrimSpace(raw.Action))
		if action == "" {
			action = OpAdd
		}
		if action == memory.ActionRemove {
			action = OpDelete
		}

		id, err := memory.NormalizeID(raw.ID)
		if err != nil {
			plan.Skipped = append(plan.Skipped, dto.MemoryConsolidationSkipItem{
				ID:     raw.ID,
				Title:  raw.Title,
				Reason: "invalid_id",
			})
			continue
		}
		if seenInBatch != nil {
			if _, dup := seenInBatch[id]; dup {
				plan.Skipped = append(plan.Skipped, dto.MemoryConsolidationSkipItem{
					ID:     id,
					Title:  raw.Title,
					Reason: "duplicate",
				})
				continue
			}
			seenInBatch[id] = struct{}{}
		}

		if action == OpDelete {
			if _, exists := byID[id]; !exists {
				plan.Skipped = append(plan.Skipped, dto.MemoryConsolidationSkipItem{
					ID:     id,
					Title:  raw.Title,
					Reason: "not_found",
				})
				continue
			}
			plan.Changes = append(plan.Changes, memory.Change{
				Scope:           actx.Scope,
				ID:              id,
				Action:          memory.ActionRemove,
				Source:          sourceLabel,
				ConsolidationID: actx.ConsolidationID,
			})
			plan.RemovedIDs = append(plan.RemovedIDs, id)
			if modifiedSet == nil {
				modifiedSet = make(map[string]struct{}, len(ops))
			}
			modifiedSet[id] = struct{}{}
			delete(byID, id)
			continue
		}

		if action != OpAdd && action != OpUpdate && action != OpRevise {
			plan.Skipped = append(plan.Skipped, dto.MemoryConsolidationSkipItem{
				ID:     id,
				Title:  raw.Title,
				Reason: "invalid_action",
			})
			continue
		}

		ev := sanitizeEvidence(raw.Evidence)
		if len(ev) == 0 {
			plan.Skipped = append(plan.Skipped, dto.MemoryConsolidationSkipItem{
				ID:     id,
				Title:  raw.Title,
				Reason: "missing_evidence",
			})
			continue
		}

		if hasSecretInCandidate(raw.Title, raw.Body, ev) {
			plan.Skipped = append(plan.Skipped, dto.MemoryConsolidationSkipItem{
				ID:     id,
				Title:  raw.Title,
				Reason: "secret_detected",
			})
			continue
		}

		kind := normalizeKind(raw.Kind)
		confidence := normalizeConfidence(raw.Confidence)

		if kind == memory.KindPointer && checker != nil && strings.TrimSpace(actx.WorkDir) != "" {
			if paths := extractRelativePaths(raw.Title + " " + raw.Body); len(paths) > 0 {
				missing := false
				for _, p := range paths {
					if !checker.Exists(actx.WorkDir, p) {
						missing = true
						break
					}
				}
				if missing {
					plan.Skipped = append(plan.Skipped, dto.MemoryConsolidationSkipItem{
						ID:     id,
						Title:  raw.Title,
						Reason: "path_not_found",
					})
					continue
				}
			}
		}

		title := trimToBytes(strings.TrimSpace(raw.Title), memory.MaxTitleBytes)
		body := trimToBytes(strings.TrimSpace(raw.Body), memory.MaxBodyBytes)
		if title == "" || body == "" {
			plan.Skipped = append(plan.Skipped, dto.MemoryConsolidationSkipItem{
				ID:     id,
				Title:  title,
				Reason: "empty_content",
			})
			continue
		}

		var matched memory.Entry
		var hasExisting bool
		if action == OpRevise {
			matched, hasExisting = byID[id]
			if !hasExisting {
				plan.Skipped = append(plan.Skipped, dto.MemoryConsolidationSkipItem{
					ID:     id,
					Title:  title,
					Reason: "not_found",
				})
				continue
			}
		} else {
			matched, hasExisting = findExistingEntry(id, title, raw.Tags, byID)
		}

		if hasExisting {
			if matched.Confidence == memory.ConfidenceObserved && confidence == memory.ConfidenceInferred {
				plan.Skipped = append(plan.Skipped, dto.MemoryConsolidationSkipItem{
					ID:     id,
					Title:  title,
					Reason: "inferred_cannot_override_observed",
				})
				continue
			}
			if equalNormalizedSpace(matched.Title, title) &&
				equalNormalizedSpace(matched.Body, body) {
				plan.Skipped = append(plan.Skipped, dto.MemoryConsolidationSkipItem{
					ID:     id,
					Title:  title,
					Reason: "duplicate",
				})
				continue
			}
		}

		if confidence == memory.ConfidenceObserved {
			if action == OpRevise {
				if raw.Salience > 0 && raw.Salience < minObservedSalience {
					plan.Skipped = append(plan.Skipped, dto.MemoryConsolidationSkipItem{
						ID:     id,
						Title:  title,
						Reason: "low_salience",
					})
					continue
				}
			} else if raw.Salience < minObservedSalience {
				plan.Skipped = append(plan.Skipped, dto.MemoryConsolidationSkipItem{
					ID:     id,
					Title:  title,
					Reason: "low_salience",
				})
				continue
			}
		}

		tags := sanitizeTags(raw.Tags)
		if len(tags) == 0 && hasExisting && len(matched.Tags) > 0 {
			tags = append([]string(nil), matched.Tags...)
		}

		termMask := memory.ComputeEntryTermMask(title, body, id, tags)
		minHash := memory.ComputeEntryMinHash(title, body)

		if !hasExisting && action == OpAdd && hasL1MinHashDuplicate(byID, kind, minHash) {
			plan.Skipped = append(plan.Skipped, dto.MemoryConsolidationSkipItem{
				ID:     id,
				Title:  title,
				Reason: "l1_minhash_duplicate",
			})
			continue
		}

		change := memory.Change{
			Scope:           actx.Scope,
			ID:              id,
			Title:           title,
			Body:            body,
			Tags:            tags,
			Source:          sourceLabel,
			Origin:          memory.OriginSession,
			ConsolidationID: actx.ConsolidationID,
			Kind:            kind,
			Confidence:      confidence,
			Evidence:        ev,
			Time:            actx.Now,
			SourceRef:       actx.SourceRef,
			SourceKind:      actx.SourceKind,
			TermMask:        termMask,
			MinHash:         minHash,
			Refs:            mergeRefs(matched.Refs, raw.Refs),
		}

		if hasExisting {
			change.ID = matched.ID
			change.Action = memory.ActionUpdate
			// 保留原条目逻辑闭区间 [line_from, line_to]、有理序键与首次观测时间。
			change.LineFrom = matched.LineFrom
			change.LineTo = matched.LineTo
			change.OrderKey = matched.OrderKey
			if !matched.Time.IsZero() {
				change.Time = matched.Time
			}
			if !matched.SourceRef.IsZero() {
				change.SourceRef = matched.SourceRef
			}
			change.Activation = dto.MemoryActivation{
				Hits:       matched.Activation.Hits + 1,
				LastUsedTS: actx.Now.Unix(),
			}
			if action == OpRevise || strings.TrimSpace(raw.RevisedBy) != "" || strings.TrimSpace(raw.RevisionReason) != "" {
				change.Revision = matched.Revision + 1
				change.RevisedBy = strings.TrimSpace(raw.RevisedBy)
				change.RevisionReason = strings.TrimSpace(raw.RevisionReason)
			} else {
				change.Revision = matched.Revision
			}

			if action == OpRevise {
				plan.RevisedIDs = append(plan.RevisedIDs, change.ID)
			}
			plan.UpdatedIDs = append(plan.UpdatedIDs, change.ID)
			if modifiedSet == nil {
				modifiedSet = make(map[string]struct{}, len(ops))
			}
			modifiedSet[change.ID] = struct{}{}
		} else {
			change.Action = memory.ActionAdd
			change.LineFrom = raw.LineFrom
			change.LineTo = raw.LineTo
			change.OrderKey = allocateOrderKey(raw, byID, &maxOrderKey)
			change.Activation = dto.MemoryActivation{
				Hits:       1,
				LastUsedTS: actx.Now.Unix(),
			}
			plan.AddedIDs = append(plan.AddedIDs, change.ID)
			if addedInBatch == nil {
				addedInBatch = make(map[string]struct{}, len(ops))
			}
			addedInBatch[change.ID] = struct{}{}
		}

		plan.Changes = append(plan.Changes, change)
		byID[change.ID] = memory.Entry{
			ID:              change.ID,
			Title:           change.Title,
			Body:            change.Body,
			Tags:            change.Tags,
			ConsolidationID: change.ConsolidationID,
			Kind:            change.Kind,
			Confidence:      change.Confidence,
			Evidence:        change.Evidence,
			Time:            change.Time,
			LineFrom:        change.LineFrom,
			LineTo:          change.LineTo,
			SourceRef:       change.SourceRef,
			Revision:        change.Revision,
			RevisedBy:       change.RevisedBy,
			RevisionReason:  change.RevisionReason,
			SourceKind:      change.SourceKind,
			OrderKey:        change.OrderKey,
			TermMask:        change.TermMask,
			MinHash:         change.MinHash,
			Activation:      change.Activation,
			Refs:            change.Refs,
		}
	}

	// 若本批新增导致活跃条目总数超过容量上限，按 ACT-R 幂律热度冷归档最冷旧条目。
	if len(byID) > actx.CapacityCap {
		excess := len(byID) - actx.CapacityCap
		evictPool := make([]memory.Entry, 0, len(byID))
		for id, e := range byID {
			if _, justAdded := addedInBatch[id]; justAdded {
				continue
			}
			evictPool = append(evictPool, e)
		}
		cold := SelectColdArchiveCandidates(evictPool, excess, actx.Now.Unix(), actx.ACTRDecay)
		if len(cold) > 0 {
			evictChanges := make([]memory.Change, 0, len(cold))
			for _, e := range cold {
				evictChanges = append(evictChanges, memory.Change{
					Scope:           actx.Scope,
					ID:              e.ID,
					Action:          memory.ActionRemove,
					Source:          "actr_cold_archive:" + actx.ConsolidationID,
					ConsolidationID: actx.ConsolidationID,
				})
				plan.ArchivedIDs = append(plan.ArchivedIDs, e.ID)
				plan.RemovedIDs = append(plan.RemovedIDs, e.ID)
				if modifiedSet == nil {
					modifiedSet = make(map[string]struct{}, len(cold))
				}
				modifiedSet[e.ID] = struct{}{}
				delete(byID, e.ID)
			}
			// 将冷归档 remove 置于本批变动之前，保证 ApplyBatchWithCursors 演练不触碰容量上限。
			plan.Changes = append(evictChanges, plan.Changes...)
		}
	}

	if len(modifiedSet) > 0 {
		plan.ModifiedIDs = make([]string, 0, len(modifiedSet))
		for id := range modifiedSet {
			plan.ModifiedIDs = append(plan.ModifiedIDs, id)
		}
		sort.Strings(plan.ModifiedIDs)
	}

	return plan
}

// SelectColdArchiveCandidates 按 ACT-R 幂律激活分升序返回最冷的 count 条记忆候选。
func SelectColdArchiveCandidates(entries []memory.Entry, count int, nowTS int64, decay float64) []memory.Entry {
	if count <= 0 || len(entries) == 0 {
		return nil
	}
	sorted := memory.SortColdArchiveCandidates(entries, nowTS, decay)
	if count < len(sorted) {
		sorted = sorted[:count]
	}
	return sorted
}

func allocateOrderKey(op CRUDOp, byID map[string]memory.Entry, maxKey *dto.RationalKey) dto.RationalKey {
	afterID := strings.ToLower(strings.TrimSpace(op.InsertAfterID))
	beforeID := strings.ToLower(strings.TrimSpace(op.InsertBeforeID))

	if afterID != "" || beforeID != "" {
		var left, right dto.RationalKey
		if afterID != "" {
			if e, ok := byID[afterID]; ok && e.OrderKey.Valid() {
				left = e.OrderKey
			}
		}
		if beforeID != "" {
			if e, ok := byID[beforeID]; ok && e.OrderKey.Valid() {
				right = e.OrderKey
			}
		}
		if left.Valid() && !right.Valid() {
			// 找到紧跟在 left 之后的最小合法 OrderKey，实现真正的区间内插槽。
			for _, e := range byID {
				if !e.OrderKey.Valid() {
					continue
				}
				if memory.CompareRationalKey(e.OrderKey, left) > 0 {
					if !right.Valid() || memory.CompareRationalKey(e.OrderKey, right) < 0 {
						right = e.OrderKey
					}
				}
			}
		}
		if !left.Valid() && right.Valid() {
			// 找到紧邻 right 之前的最大合法 OrderKey。
			for _, e := range byID {
				if !e.OrderKey.Valid() {
					continue
				}
				if memory.CompareRationalKey(e.OrderKey, right) < 0 {
					if !left.Valid() || memory.CompareRationalKey(e.OrderKey, left) > 0 {
						left = e.OrderKey
					}
				}
			}
		}
		key := memory.Mediant(left, right)
		if !maxKey.Valid() || memory.CompareRationalKey(key, *maxKey) > 0 {
			*maxKey = key
		}
		return key
	}

	key := memory.Mediant(*maxKey, dto.RationalKey{})
	*maxKey = key
	return key
}

func sanitizeEvidence(items []memory.Evidence) []memory.Evidence {
	out := make([]memory.Evidence, 0, len(items))
	for _, ev := range items {
		quote := strings.TrimSpace(ev.Quote)
		if quote == "" {
			continue
		}
		if utf8.RuneCountInString(quote) > memory.MaxEvidenceQuoteRunes {
			runes := []rune(quote)
			quote = string(runes[:memory.MaxEvidenceQuoteRunes])
		}
		out = append(out, memory.Evidence{
			SessionID: strings.TrimSpace(ev.SessionID),
			FromTurn:  ev.FromTurn,
			ToTurn:    ev.ToTurn,
			Quote:     quote,
		})
	}
	return out
}

func hasSecretInCandidate(title, body string, ev []memory.Evidence) bool {
	if hit, _ := ContainsSecret(title); hit {
		return true
	}
	if hit, _ := ContainsSecret(body); hit {
		return true
	}
	for _, item := range ev {
		if hit, _ := ContainsSecret(item.Quote); hit {
			return true
		}
	}
	return false
}

func normalizeKind(kind string) string {
	switch strings.ToLower(strings.TrimSpace(kind)) {
	case memory.KindFact, memory.KindDecision, memory.KindPreference, memory.KindGotcha, memory.KindPointer:
		return strings.ToLower(strings.TrimSpace(kind))
	default:
		return memory.KindFact
	}
}

func normalizeConfidence(conf string) string {
	switch strings.ToLower(strings.TrimSpace(conf)) {
	case memory.ConfidenceObserved:
		return memory.ConfidenceObserved
	default:
		return memory.ConfidenceInferred
	}
}

func hasL1MinHashDuplicate(byID map[string]memory.Entry, kind string, sig [8]uint32) bool {
	if sig == ([8]uint32{}) {
		return false
	}
	for _, e := range byID {
		if e.Kind != kind {
			continue
		}
		if memory.EstimateJaccard(sig, e.MinHash) >= l1MinHashDuplicateThreshold {
			return true
		}
	}
	return false
}

func findExistingEntry(
	id string,
	title string,
	tags []string,
	byID map[string]memory.Entry,
) (memory.Entry, bool) {
	if e, ok := byID[id]; ok {
		return e, true
	}
	normTitle := normalizeSpace(title)
	if normTitle == "" {
		return memory.Entry{}, false
	}
	// 确定性遍历顺序：按 ID 升序匹配标题或标签重叠。
	ids := make([]string, 0, len(byID))
	for k := range byID {
		ids = append(ids, k)
	}
	sort.Strings(ids)
	for _, k := range ids {
		e := byID[k]
		if normalizeSpace(e.Title) == normTitle {
			return e, true
		}
		if len(tags) > 0 && len(e.Tags) > 0 && hasTagOverlap(tags, e.Tags) &&
			strings.Contains(normalizeSpace(e.Title), normTitle) {
			return e, true
		}
	}
	return memory.Entry{}, false
}

func hasTagOverlap(a, b []string) bool {
	set := make(map[string]struct{}, len(a))
	for _, t := range a {
		if n := strings.ToLower(strings.TrimSpace(t)); n != "" {
			set[n] = struct{}{}
		}
	}
	for _, t := range b {
		if _, ok := set[strings.ToLower(strings.TrimSpace(t))]; ok {
			return true
		}
	}
	return false
}

func extractRelativePaths(text string) []string {
	matches := relPathPattern.FindAllStringSubmatch(text, -1)
	if len(matches) == 0 {
		return nil
	}
	out := make([]string, 0, len(matches))
	for _, m := range matches {
		if len(m) > 1 {
			p := strings.TrimRight(m[1], ".,:;)")
			if p != "" && !strings.HasPrefix(p, "http") {
				out = append(out, p)
			}
		}
	}
	return out
}

func sanitizeTags(tags []string) []string {
	out := make([]string, 0, len(tags))
	for _, t := range tags {
		n := trimToBytes(strings.TrimSpace(t), memory.MaxTagBytes)
		if n == "" {
			continue
		}
		out = append(out, n)
		if len(out) >= memory.MaxTags {
			break
		}
	}
	return out
}

func mergeRefs(existing, incoming []string) []string {
	if len(existing) == 0 && len(incoming) == 0 {
		return nil
	}
	seen := make(map[string]struct{}, len(existing)+len(incoming))
	out := make([]string, 0, len(existing)+len(incoming))
	for _, list := range [][]string{existing, incoming} {
		for _, r := range list {
			trimmed := strings.TrimSpace(r)
			if trimmed == "" {
				continue
			}
			if _, ok := seen[trimmed]; ok {
				continue
			}
			seen[trimmed] = struct{}{}
			out = append(out, trimmed)
		}
	}
	sort.Strings(out)
	return out
}

func normalizeSpace(s string) string {
	return strings.Join(strings.Fields(strings.ToLower(s)), " ")
}

// equalNormalizedSpace 零分配比较两段文本在忽略大小写并折叠连续空白后是否等价。
func equalNormalizedSpace(a, b string) bool {
	ia, ib := 0, 0
	na, nb := len(a), len(b)
	skipSpace := func(s string, i, n int) int {
		for i < n {
			if s[i] < utf8.RuneSelf {
				if s[i] == ' ' || s[i] == '\t' || s[i] == '\n' || s[i] == '\r' || s[i] == '\v' || s[i] == '\f' {
					i++
					continue
				}
				break
			}
			r, sz := utf8.DecodeRuneInString(s[i:])
			if !unicode.IsSpace(r) {
				break
			}
			i += sz
		}
		return i
	}
	nextNormRune := func(s string, i, n int) (rune, int, bool) {
		if i >= n {
			return 0, i, false
		}
		if s[i] < utf8.RuneSelf {
			c := s[i]
			if c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '\v' || c == '\f' {
				return ' ', skipSpace(s, i, n), true
			}
			if c >= 'A' && c <= 'Z' {
				c += 'a' - 'A'
			}
			return rune(c), i + 1, true
		}
		r, sz := utf8.DecodeRuneInString(s[i:])
		if unicode.IsSpace(r) {
			return ' ', skipSpace(s, i, n), true
		}
		return unicode.ToLower(r), i + sz, true
	}

	ia = skipSpace(a, ia, na)
	ib = skipSpace(b, ib, nb)
	for {
		ra, nia, oka := nextNormRune(a, ia, na)
		rb, nib, okb := nextNormRune(b, ib, nb)
		// 忽略尾部空白
		if oka && ra == ' ' && nia >= na {
			oka = false
		}
		if okb && rb == ' ' && nib >= nb {
			okb = false
		}
		if !oka || !okb {
			return oka == okb
		}
		if ra != rb {
			return false
		}
		ia, ib = nia, nib
	}
}

func trimToBytes(s string, maxBytes int) string {
	if len(s) <= maxBytes {
		return s
	}
	cut := maxBytes
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return strings.TrimSpace(s[:cut])
}
