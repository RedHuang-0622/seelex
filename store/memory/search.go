package memory

import (
	"fmt"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"
)

// 词法打分权重：标题 > 标签/ID > 正文。
//
// 只用命中次数乘权重，不引入 BM25/TF-IDF 之类需要语料统计的东西——记忆条目数量
// 很小（上限 MaxEntries），并且规则要能被人一眼看懂、被单测逐条断言。
const (
	weightTitle = 3.0
	weightTag   = 2.0
	weightID    = 2.0
	weightBody  = 1.0
)

// Search 按查询词法相关度检索记忆条目（区分大小写无关；空查询/无命中 → nil）。
//
// 默认过滤 Confidence == ConfidenceInferred 的待确认条目，避免未确认推断污染召回。
// 分词口径与上下文里的「相关记忆」选取（backend/engine/context/seelectx/memory）
// 一致：ASCII 词取 ≥2 字符的字母数字串，CJK 取相邻 2-gram（单字噪音太大，不构成词项）。
// 两处保持同一口径，是为了"同一句话在两种记忆面上命中同样的东西"。
func Search(state State, query string, limit int) ([]Hit, error) {
	return SearchWithOptions(state, query, limit, false)
}

// SearchWithOptions 按查询词法相关度检索记忆条目；includeInbox 为 true 时包含 inferred 条目。
func SearchWithOptions(state State, query string, limit int, includeInbox bool) ([]Hit, error) {
	trimmed := strings.TrimSpace(query)
	if trimmed == "" {
		return nil, nil
	}
	if len(trimmed) > MaxQueryBytes {
		return nil, fmt.Errorf("memory: 检索词太长（%d > %d 字节）", len(trimmed), MaxQueryBytes)
	}
	if limit <= 0 {
		limit = DefaultSearchHits
	}
	if limit > MaxSearchHits {
		limit = MaxSearchHits
	}
	terms := tokenize(trimmed)
	if len(terms) == 0 {
		return nil, nil
	}
	hits := make([]Hit, 0, len(state.Entries))
	for _, entry := range state.Entries {
		if !includeInbox && entry.Confidence == ConfidenceInferred {
			continue
		}
		score := entry.score(terms)
		if score <= 0 {
			continue
		}
		hits = append(hits, Hit{Entry: entry, Score: score})
	}
	// 分数降序；同分按 ID 升序——同一个查询在任何一次调用里都得到同一个顺序。
	sort.SliceStable(hits, func(left, right int) bool {
		if hits[left].Score != hits[right].Score {
			return hits[left].Score > hits[right].Score
		}
		return hits[left].ID < hits[right].ID
	})
	if len(hits) > limit {
		hits = hits[:limit]
	}
	if len(hits) == 0 {
		return nil, nil
	}
	return hits, nil
}

// score 统计词项在标题/标签/ID/正文中的命中加权和。
func (e Entry) score(terms []string) float64 {
	title := strings.ToLower(e.Title)
	id := strings.ToLower(e.ID)
	tags := strings.ToLower(strings.Join(e.Tags, " "))
	body := strings.ToLower(e.Body)
	var total float64
	for _, term := range terms {
		total += weightTitle * float64(strings.Count(title, term))
		total += weightID * float64(strings.Count(id, term))
		total += weightTag * float64(strings.Count(tags, term))
		total += weightBody * float64(strings.Count(body, term))
	}
	return total
}

// Snippet 把正文截成检索回显用的短摘要（按 rune 边界切，超限补省略号）。
//
// 只用于工具结果里的"这条大概讲什么"；要看全文走 memory_read 的单条读取。
func Snippet(body string, maxBytes int) string {
	trimmed := strings.TrimSpace(body)
	if maxBytes <= 0 || len(trimmed) <= maxBytes {
		return strings.Join(strings.Fields(trimmed), " ")
	}
	cut := 0
	for index := range trimmed {
		if index > maxBytes {
			break
		}
		cut = index
	}
	if cut <= 0 {
		cut = len(trimmed)
	}
	return strings.Join(strings.Fields(trimmed[:cut]), " ") + "…"
}

// tokenize 把查询切分为词项：ASCII 词（≥2 字符）+ CJK 2-gram。
func tokenize(text string) []string {
	lower := strings.ToLower(text)
	terms := make([]string, 0, 8)
	runes := []rune(lower)
	index := 0
	for index < len(runes) {
		r := runes[index]
		if !unicode.IsLetter(r) && !unicode.IsDigit(r) {
			index++
			continue
		}
		start := index
		for index < len(runes) && (unicode.IsLetter(runes[index]) || unicode.IsDigit(runes[index])) {
			index++
		}
		word := string(runes[start:index])
		if isCJK(word) {
			appendBigrams(&terms, word)
			continue
		}
		if utf8.RuneCountInString(word) >= 2 {
			terms = append(terms, word)
		}
	}
	return dedupe(terms)
}

// isCJK 判断字串是否全为 CJK 统一表意文字/假名。
func isCJK(value string) bool {
	for _, r := range value {
		if !unicode.Is(unicode.Han, r) && !unicode.Is(unicode.Hiragana, r) && !unicode.Is(unicode.Katakana, r) {
			return false
		}
	}
	return len(value) > 0
}

// appendBigrams 把 CJK 串切成相邻 2-gram 词项。
func appendBigrams(terms *[]string, word string) {
	runes := []rune(word)
	for i := 0; i+1 < len(runes); i++ {
		*terms = append(*terms, string(runes[i:i+2]))
	}
}

// dedupe 去重并保持首次出现顺序（同一词项不重复计分）。
func dedupe(terms []string) []string {
	seen := make(map[string]struct{}, len(terms))
	result := make([]string, 0, len(terms))
	for _, term := range terms {
		if _, ok := seen[term]; ok {
			continue
		}
		seen[term] = struct{}{}
		result = append(result, term)
	}
	return result
}
