package memory

import (
	"fmt"
	"math"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"
	"unsafe"
)

// 词法打分权重：标题 > 标签/ID > 正文。
//
// 结合轻量停用词过滤与域内 mini-IDF 加权，压制通用高频词噪音，
// 保持零外部依赖、完全确定性排序与可单测断言的清晰语义。
const (
	weightTitle = 3.0
	weightTag   = 2.0
	weightID    = 2.0
	weightBody  = 1.0

	// 多词项查询时，低于最高分该比例的弱噪音命中会被截断。
	relativeScoreCutoffRatio = 0.35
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
		var noHits []Hit // 既有契约：空查询返回 (nil, nil)，见 search_test.go
		return noHits, nil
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
	rawTerms := Tokenize(trimmed)
	if len(rawTerms) == 0 {
		var noHits []Hit // 既有契约：无有效词项返回 nil 切片
		return noHits, nil
	}

	// 过滤 EN/ZH 轻量停用词；若查询全为停用词则回退原始词项，确保不丢失合法查询。
	terms := make([]string, 0, len(rawTerms))
	for _, t := range rawTerms {
		if !isSearchStopword(t) {
			terms = append(terms, t)
		}
	}
	if len(terms) == 0 {
		terms = rawTerms
	}

	// 计算作用域内 mini-IDF：稀有区分词权重高于全库通用词（如 "本地"、"端口"）。
	eligibleCount := 0
	var dfStack [32]int
	var df []int
	if len(terms) <= len(dfStack) {
		df = dfStack[:len(terms)]
	} else {
		df = make([]int, len(terms))
	}
	for i := range state.Entries {
		e := &state.Entries[i]
		if !includeInbox && e.Confidence == ConfidenceInferred {
			continue
		}
		eligibleCount++
		for j, term := range terms {
			if entryContainsFold(e, term) {
				df[j]++
			}
		}
	}
	if eligibleCount == 0 {
		var noHits []Hit // 既有契约：无候选条目返回 nil 切片
		return noHits, nil
	}

	var idfStack [32]float64
	var idf []float64
	if len(terms) <= len(idfStack) {
		idf = idfStack[:len(terms)]
	} else {
		idf = make([]float64, len(terms))
	}
	denomBase := float64(eligibleCount + 1)
	for j := range terms {
		idf[j] = 1.0 + math.Log(denomBase/float64(df[j]+1))
	}

	hits := make([]Hit, 0, len(state.Entries))
	for i := range state.Entries {
		e := &state.Entries[i]
		if !includeInbox && e.Confidence == ConfidenceInferred {
			continue
		}
		score := e.scoreWeighted(terms, idf)
		if score <= 0 {
			continue
		}
		hits = append(hits, Hit{Entry: *e, Score: score})
	}
	if len(hits) == 0 {
		var noHits []Hit // 既有契约：无命中返回 nil 切片
		return noHits, nil
	}

	// 分数降序；同分按 ID 升序——同一个查询在任何一次调用里都得到同一个顺序。
	sort.SliceStable(hits, func(left, right int) bool {
		if hits[left].Score != hits[right].Score {
			return hits[left].Score > hits[right].Score
		}
		return hits[left].ID < hits[right].ID
	})

	// 相对分值截断：多词项查询下丢弃远低于首命中分的弱通用词干扰项。
	if len(hits) > 1 && len(terms) >= 2 {
		cutoff := hits[0].Score * relativeScoreCutoffRatio
		kept := 1
		for kept < len(hits) && hits[kept].Score >= cutoff {
			kept++
		}
		hits = hits[:kept]
	}

	if len(hits) > limit {
		hits = hits[:limit]
	}
	return hits, nil
}

// entryContainsFold 判断条目任一检索字段是否包含已小写的目标子串（零全串拼接）。
func entryContainsFold(e *Entry, lowerTerm string) bool {
	if countFold(e.Title, lowerTerm) > 0 || countFold(e.ID, lowerTerm) > 0 || countFold(e.Body, lowerTerm) > 0 {
		return true
	}
	for _, tag := range e.Tags {
		if countFold(tag, lowerTerm) > 0 {
			return true
		}
	}
	return false
}

// scoreWeighted 统计词项在标题/标签/ID/正文中的 mini-IDF 加权命中和。
func (e *Entry) scoreWeighted(terms []string, idf []float64) float64 {
	var total float64
	for j, term := range terms {
		var raw float64
		if c := countFold(e.Title, term); c > 0 {
			raw += weightTitle * float64(c)
		}
		if c := countFold(e.ID, term); c > 0 {
			raw += weightID * float64(c)
		}
		for _, tag := range e.Tags {
			if c := countFold(tag, term); c > 0 {
				raw += weightTag * float64(c)
			}
		}
		if c := countFold(e.Body, term); c > 0 {
			raw += weightBody * float64(c)
		}
		if raw > 0 {
			total += raw * idf[j]
		}
	}
	return total
}

// countFold 统计非重叠大小写无关子串命中次数；对纯 ASCII 目标词走零分配字节扫描。
func countFold(s, lowerTarget string) int {
	n := len(lowerTarget)
	if n == 0 || len(s) < n {
		return 0
	}
	if isASCIIString(lowerTarget) {
		count := 0
		limit := len(s) - n
		for i := 0; i <= limit; {
			matched := true
			for j := 0; j < n; j++ {
				b := s[i+j]
				if b >= 'A' && b <= 'Z' {
					b += 'a' - 'A'
				}
				if b != lowerTarget[j] {
					matched = false
					break
				}
			}
			if matched {
				count++
				i += n
			} else {
				i++
			}
		}
		return count
	}
	// 含 CJK / 非 ASCII 目标词：CJK 字节大小写无关，直接 strings.Count；否则回退 ToLower。
	if !hasUpperASCII(s) && isCaseInvariantUTF8(lowerTarget) {
		return strings.Count(s, lowerTarget)
	}
	return strings.Count(strings.ToLower(s), lowerTarget)
}

func isASCIIString(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= utf8.RuneSelf {
			return false
		}
	}
	return true
}

func hasUpperASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= 'A' && s[i] <= 'Z' {
			return true
		}
	}
	return false
}

func isCaseInvariantUTF8(s string) bool {
	for _, r := range s {
		if r < utf8.RuneSelf {
			if r >= 'A' && r <= 'Z' {
				return false
			}
			continue
		}
		if !isCJKRune(r) {
			return false
		}
	}
	return true
}

// isSearchStopword 零分配 EN/ZH 轻量停用词判定（供检索打分与 MinHash 复用）。
func isSearchStopword(tok string) bool {
	switch tok {
	case "the", "is", "are", "was", "were", "be", "been", "being",
		"an", "of", "to", "in", "for", "on", "with", "at", "by", "from", "as", "into", "about",
		"what", "which", "who", "whom", "where", "when", "why", "how",
		"do", "does", "did", "have", "has", "had",
		"must", "should", "would", "could", "can", "may", "might", "will", "shall",
		"and", "or", "but", "if", "then", "that", "this", "these", "those",
		"it", "its", "they", "them", "their", "we", "our", "you", "your", "he", "she", "his", "her",
		"user", "users",
		"什么", "哪些", "哪个", "怎么", "如何", "用哪", "口和", "的是", "是在", "的有", "一个", "这个", "那个":
		return true
	}
	return false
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

// ForEachToken 单遍零分配流式扫描文本词项并回调 fn（返回 false 时提前中止）。
//
// 词项口径与 Tokenize 100% 一致：ASCII/拉丁字母数字词（≥2 字符，小写）+ CJK 相邻 2-gram。
// 注意：回调参数 tok 在含大写字母时可能复用栈缓冲区，仅在当次回调期间有效，调用方不得跨回调保留。
func ForEachToken(text string, fn func(tok string) bool) {
	forEachTokenInternal(text, false, fn)
}

// forEachTokenInternal 单遍 UTF-8 字节流分词核心：
//   - copyTransient=false：含大写词使用栈缓冲（仅回调内有效）；
//   - copyTransient=true：含大写词拷贝为独立 string（供 Tokenize 切片安全返回），
//     全小写 ASCII 词与 CJK 2-gram 仍直接切片原 text，0 堆分配。
func forEachTokenInternal(text string, copyTransient bool, fn func(tok string) bool) {
	n := len(text)
	i := 0
	for i < n {
		b := text[i]
		if b < utf8.RuneSelf {
			if !isASCIIAlnum(b) {
				i++
				continue
			}
			// ASCII 词快速路径：扫描连续 ASCII 字母数字；若紧跟非 ASCII 非 CJK 字母则转入 Unicode 词路径。
			start := i
			hasUpper := false
			for i < n {
				c := text[i]
				if c < utf8.RuneSelf {
					if !isASCIIAlnum(c) {
						break
					}
					if c >= 'A' && c <= 'Z' {
						hasUpper = true
					}
					i++
					continue
				}
				r, _ := utf8.DecodeRuneInString(text[i:])
				if isCJKRune(r) || !isUnicodeWordRune(r) {
					break
				}
				// 极少数场景：ASCII 与非 ASCII 拉丁字母相连，走 Unicode 词路径。
				i = start
				var uniBuf [128]byte
				if !scanUnicodeWord(text, &i, &uniBuf, copyTransient, fn) {
					return
				}
				start = -1
				break
			}
			if start < 0 {
				continue
			}
			wordLen := i - start
			if wordLen < 2 {
				continue
			}
			if !hasUpper {
				if !fn(text[start:i]) {
					return
				}
				continue
			}
			if wordLen <= 64 {
				var buf [64]byte
				for k := 0; k < wordLen; k++ {
					c := text[start+k]
					if c >= 'A' && c <= 'Z' {
						c += 'a' - 'A'
					}
					buf[k] = c
				}
				var tok string
				if copyTransient {
					tok = string(buf[:wordLen])
				} else {
					tok = unsafe.String(&buf[0], wordLen)
				}
				if !fn(tok) {
					return
				}
			} else {
				if !fn(strings.ToLower(text[start:i])) {
					return
				}
			}
			continue
		}

		r, size := utf8.DecodeRuneInString(text[i:])
		if !isUnicodeWordRune(r) {
			i += size
			continue
		}
		if isCJKRune(r) {
			// CJK 相邻 2-gram：原串 UTF-8 字节天然连续且大小写无关，直接切片零分配。
			prevStart := i
			i += size
			for i < n {
				if text[i] < utf8.RuneSelf {
					break
				}
				nr, nsize := utf8.DecodeRuneInString(text[i:])
				if !isCJKRune(nr) {
					break
				}
				curStart := i
				i += nsize
				if !fn(text[prevStart:i]) {
					return
				}
				prevStart = curStart
			}
			continue
		}
		var uniBuf [128]byte
		if !scanUnicodeWord(text, &i, &uniBuf, copyTransient, fn) {
			return
		}
	}
}

func scanUnicodeWord(
	text string,
	pos *int,
	stackBuf *[128]byte,
	copyTransient bool,
	fn func(tok string) bool,
) bool {
	n := len(text)
	i := *pos
	runeCount := 0
	bufLen := 0
	var overflow strings.Builder
	useOverflow := false

	for i < n {
		r, size := utf8.DecodeRuneInString(text[i:])
		if isCJKRune(r) || !isUnicodeWordRune(r) {
			break
		}
		lr := unicode.ToLower(r)
		runeCount++
		if !useOverflow {
			var enc [utf8.UTFMax]byte
			el := utf8.EncodeRune(enc[:], lr)
			if bufLen+el <= len(stackBuf) {
				copy(stackBuf[bufLen:], enc[:el])
				bufLen += el
			} else {
				useOverflow = true
				overflow.Write(stackBuf[:bufLen])
				overflow.Write(enc[:el])
			}
		} else {
			overflow.WriteRune(lr)
		}
		i += size
	}
	*pos = i
	if runeCount < 2 {
		return true
	}
	if useOverflow {
		return fn(overflow.String())
	}
	if copyTransient {
		return fn(string(stackBuf[:bufLen]))
	}
	return fn(unsafe.String(&stackBuf[0], bufLen))
}

// Tokenize 把文本切分为去重词项：ASCII/拉丁字母数字词（≥2 字符，小写）+ CJK 相邻 2-gram。
// 中英文混排（如 "PowerShell5不支持"）会拆成独立 ASCII 词与 CJK 2-gram，
// 供词法搜索、2-adic 梅森素数位图与 32 字节 MinHash 统一复用。
func Tokenize(text string) []string {
	if text == "" {
		return nil
	}
	terms := make([]string, 0, 16)
	var seen map[string]struct{}

	forEachTokenInternal(text, true, func(tok string) bool {
		if seen == nil {
			for _, existing := range terms {
				if existing == tok {
					return true
				}
			}
			terms = append(terms, tok)
			if len(terms) > 16 {
				seen = make(map[string]struct{}, 32)
				for _, t := range terms {
					seen[t] = struct{}{}
				}
			}
			return true
		}
		if _, dup := seen[tok]; dup {
			return true
		}
		seen[tok] = struct{}{}
		terms = append(terms, tok)
		return true
	})
	if len(terms) == 0 {
		return nil
	}
	return terms
}

func isASCIIAlnum(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9')
}

// isCJKRune 判断单个字符是否为 CJK 统一表意文字/假名（高频区段走 O(1) 范围快路径）。
func isCJKRune(r rune) bool {
	if r < 0x3000 {
		return false
	}
	if (r >= 0x4E00 && r <= 0x9FFF) || (r >= 0x3040 && r <= 0x30FF) || (r >= 0x3400 && r <= 0x4DBF) {
		return true
	}
	return unicode.Is(unicode.Han, r) || unicode.Is(unicode.Hiragana, r) || unicode.Is(unicode.Katakana, r)
}

func isUnicodeWordRune(r rune) bool {
	if r < utf8.RuneSelf {
		return isASCIIAlnum(byte(r))
	}
	return unicode.IsLetter(r) || unicode.IsDigit(r)
}
