package dream

import (
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/RedHuang-0622/seelex/contract/dto"
	"github.com/RedHuang-0622/seelex/store/memory"
)

const minObservedSalience = 0.65

var relPathPattern = regexp.MustCompile(`(?:^|[\s` + "`" + `"'(\[])([A-Za-z0-9_.-]+(?:/[A-Za-z0-9_.-]+)+)`)

// Candidate 是 LLM 提取阶段产出的单条候选记忆。
type Candidate struct {
	ID         string            `json:"id"`
	Kind       string            `json:"kind"`
	Confidence string            `json:"confidence"`
	Salience   float64           `json:"salience"`
	Title      string            `json:"title"`
	Body       string            `json:"body"`
	Tags       []string          `json:"tags"`
	Evidence   []memory.Evidence `json:"evidence"`
}

// MergePlan 是确定性归并裁决器的输出：可直接落盘的 Changes 与被拒绝的 Skipped 列表。
type MergePlan struct {
	Changes    []memory.Change
	AddedIDs   []string
	UpdatedIDs []string
	InboxIDs   []string
	Skipped    []dto.DreamSkipItem
}

// MergeCandidates 执行纯 Go 确定性归并裁决：
//  1. 校验 ID 合法性；
//  2. 无 Evidence 必拒 (missing_evidence)；
//  3. 命中 SecretGuard 必拒 (secret_detected)；
//  4. Kind == pointer 时经只读 PathChecker 核验相对路径 (path_not_found)；
//  5. observed 永远不被 inferred 覆盖 (inferred_cannot_override_observed)；
//  6. 正文等价去重 (duplicate)；
//  7. inferred 一律进 Inbox；observed 需 salience >= 0.65。
func MergeCandidates(
	candidates []Candidate,
	existing []memory.Entry,
	target Target,
	dreamID string,
	checker PathChecker,
) MergePlan {
	var plan MergePlan
	byID := make(map[string]memory.Entry, len(existing))
	for _, e := range existing {
		byID[e.ID] = e
	}

	seenInBatch := make(map[string]struct{}, len(candidates))
	for _, raw := range candidates {
		id, err := memory.NormalizeID(raw.ID)
		if err != nil {
			plan.Skipped = append(plan.Skipped, dto.DreamSkipItem{
				ID:     raw.ID,
				Title:  raw.Title,
				Reason: "invalid_id",
			})
			continue
		}
		if _, dup := seenInBatch[id]; dup {
			plan.Skipped = append(plan.Skipped, dto.DreamSkipItem{
				ID:     id,
				Title:  raw.Title,
				Reason: "duplicate",
			})
			continue
		}
		seenInBatch[id] = struct{}{}

		ev := sanitizeEvidence(raw.Evidence)
		if len(ev) == 0 {
			plan.Skipped = append(plan.Skipped, dto.DreamSkipItem{
				ID:     id,
				Title:  raw.Title,
				Reason: "missing_evidence",
			})
			continue
		}

		if hasSecretInCandidate(raw.Title, raw.Body, ev) {
			plan.Skipped = append(plan.Skipped, dto.DreamSkipItem{
				ID:     id,
				Title:  raw.Title,
				Reason: "secret_detected",
			})
			continue
		}

		kind := normalizeKind(raw.Kind)
		confidence := normalizeConfidence(raw.Confidence)

		if kind == memory.KindPointer && checker != nil && strings.TrimSpace(target.WorkDir) != "" {
			if paths := extractRelativePaths(raw.Title + " " + raw.Body); len(paths) > 0 {
				missing := false
				for _, p := range paths {
					if !checker.Exists(target.WorkDir, p) {
						missing = true
						break
					}
				}
				if missing {
					plan.Skipped = append(plan.Skipped, dto.DreamSkipItem{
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
			plan.Skipped = append(plan.Skipped, dto.DreamSkipItem{
				ID:     id,
				Title:  title,
				Reason: "empty_content",
			})
			continue
		}

		matched, hasExisting := findExistingEntry(id, title, raw.Tags, byID, existing)
		if hasExisting {
			if matched.Confidence == memory.ConfidenceObserved && confidence == memory.ConfidenceInferred {
				plan.Skipped = append(plan.Skipped, dto.DreamSkipItem{
					ID:     id,
					Title:  title,
					Reason: "inferred_cannot_override_observed",
				})
				continue
			}
			if normalizeSpace(matched.Title) == normalizeSpace(title) &&
				normalizeSpace(matched.Body) == normalizeSpace(body) {
				plan.Skipped = append(plan.Skipped, dto.DreamSkipItem{
					ID:     id,
					Title:  title,
					Reason: "duplicate",
				})
				continue
			}
		}

		if confidence == memory.ConfidenceObserved && raw.Salience < minObservedSalience {
			plan.Skipped = append(plan.Skipped, dto.DreamSkipItem{
				ID:     id,
				Title:  title,
				Reason: "low_salience",
			})
			continue
		}

		action := memory.ActionAdd
		targetID := id
		if hasExisting {
			action = memory.ActionUpdate
			targetID = matched.ID
		}

		change := memory.Change{
			Scope:      target.Scope,
			ID:         targetID,
			Action:     action,
			Title:      title,
			Body:       body,
			Tags:       sanitizeTags(raw.Tags),
			Source:     "dream:" + dreamID,
			Origin:     memory.OriginDream,
			DreamID:    dreamID,
			Kind:       kind,
			Confidence: confidence,
			Evidence:   ev,
		}
		plan.Changes = append(plan.Changes, change)

		if confidence == memory.ConfidenceInferred {
			plan.InboxIDs = append(plan.InboxIDs, targetID)
		} else if action == memory.ActionAdd {
			plan.AddedIDs = append(plan.AddedIDs, targetID)
		} else {
			plan.UpdatedIDs = append(plan.UpdatedIDs, targetID)
		}

		// 更新内存索引，防止同批后续候选与刚接收的变更产生冲突。
		byID[targetID] = memory.Entry{
			ID:         targetID,
			Title:      title,
			Body:       body,
			Tags:       change.Tags,
			Origin:     memory.OriginDream,
			DreamID:    dreamID,
			Kind:       kind,
			Confidence: confidence,
			Evidence:   ev,
		}
	}

	return plan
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
	if hit, _ := ContainsSecret(title + "\n" + body); hit {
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

func findExistingEntry(
	id string,
	title string,
	tags []string,
	byID map[string]memory.Entry,
	all []memory.Entry,
) (memory.Entry, bool) {
	if e, ok := byID[id]; ok {
		return e, true
	}
	normTitle := normalizeSpace(title)
	if normTitle == "" {
		return memory.Entry{}, false
	}
	for _, e := range all {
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

func normalizeSpace(s string) string {
	return strings.Join(strings.Fields(strings.ToLower(s)), " ")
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
