package memory

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"math/bits"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/RedHuang-0622/seelex/contract/dto"
	storeroot "github.com/RedHuang-0622/seelex/store/root"
)

// IndexFile 是派生索引文件名（纯派生，memory.jsonl 为唯一真相源，缺失或损坏可随时重建）。
const IndexFile = "memory_index.json"

// mersenneP 是梅森素数 2^61 - 1，作为无偏双哈希与 MinHash 的公共模数。
const mersenneP uint64 = (1 << 61) - 1

// 词项位图双哈希固定参数（均严格小于 2^61 - 1 且为奇数）。
const (
	termMaskA1 uint64 = 0x13a5f2c9d7b1e403
	termMaskB1 uint64 = 0x0b7e151628aed2a7
	termMaskA2 uint64 = 0x1c9b3d7f5a2e8611
	termMaskB2 uint64 = 0x143f6a8885a308d3
)

// orderKeyRebalanceThreshold 是 Stern-Brocot 分子/分母触发重平衡的阈值（2^56）。
const orderKeyRebalanceThreshold uint64 = 1 << 56

// IndexPath 返回作用域派生索引文件路径。
func IndexPath(baseDir, scope string) string {
	return filepath.Join(Dir(baseDir, scope), IndexFile)
}

// fnv64aModMersenne 计算字符串的 FNV-1a 64-bit 哈希并约简至 [0, 2^61-2]。
func fnv64aModMersenne(s string) uint64 {
	const (
		offset64 = 14695981039346656037
		prime64  = 1099511628211
	)
	var h uint64 = offset64
	for i := 0; i < len(s); i++ {
		h ^= uint64(s[i])
		h *= prime64
	}
	h = (h & mersenneP) + (h >> 61)
	if h >= mersenneP {
		h -= mersenneP
	}
	return h
}

// mersenneHash 计算 (a*x + b) mod (2^61 - 1)，借助 128-bit 乘法保证零溢出且精确。
func mersenneHash(x, a, b uint64) uint64 {
	hi, lo := bits.Mul64(a, x)
	// 2^64 ≡ 8 = 2^3 (mod 2^61 - 1)，hi < 2^58 故 hi<<3 < 2^61，三项之和 < 3*2^61 < 2^63。
	sum := (lo & mersenneP) + (lo >> 61) + (hi << 3) + b
	sum = (sum & mersenneP) + (sum >> 61)
	if sum >= mersenneP {
		sum -= mersenneP
	}
	return sum
}

// ComputeTermMask 使用梅森素数双哈希为文本生成 64-bit 词项位图（每个词项置 2 个位，零堆分配）。
func ComputeTermMask(text string) uint64 {
	var mask uint64
	ForEachToken(text, func(term string) bool {
		mask |= termBits(term)
		return true
	})
	return mask
}

// ComputeTermsMask 为已分词的词项列表生成 64-bit 词项位图。
func ComputeTermsMask(terms []string) uint64 {
	var mask uint64
	for _, term := range terms {
		mask |= termBits(term)
	}
	return mask
}

// ComputeEntryTermMask 零分配计算条目的 64-bit 词项位图（覆盖 Title / Body / Tags / ID，与 Tokenize(entrySearchText) 100% 等价）。
func ComputeEntryTermMask(title, body, id string, tags []string) uint64 {
	var mask uint64
	add := func(term string) bool {
		mask |= termBits(term)
		return true
	}
	ForEachToken(title, add)
	ForEachToken(body, add)
	for _, tag := range tags {
		ForEachToken(tag, add)
	}
	ForEachToken(id, add)
	return mask
}

func termBits(term string) uint64 {
	x := fnv64aModMersenne(term)
	h1 := mersenneHash(x, termMaskA1, termMaskB1)
	h2 := mersenneHash(x, termMaskA2, termMaskB2)
	return (uint64(1) << (h1 & 63)) | (uint64(1) << (h2 & 63))
}

// entrySearchText 构造条目用于分词/位图/MinHash 的统一文本面。
func entrySearchText(e Entry) string {
	var b strings.Builder
	b.WriteString(e.Title)
	if e.Body != "" {
		b.WriteByte(' ')
		b.WriteString(e.Body)
	}
	if len(e.Tags) > 0 {
		b.WriteByte(' ')
		b.WriteString(strings.Join(e.Tags, " "))
	}
	if e.ID != "" {
		b.WriteByte(' ')
		b.WriteString(e.ID)
	}
	return b.String()
}

// DyadicIndex 是在排序条目上构建的 2-adic 二进块位图聚合索引，
// 同时缓存每块行号包围盒 [MinLineFrom, MaxLineTo] 与条目 MinHash，
// 支撑 O(log N) 零假阴性范围剪枝与 L2 1ms 同义判重。
type DyadicIndex struct {
	Entries     []Entry    `json:"entries,omitempty"`
	Levels      [][]uint64 `json:"levels,omitempty"`
	MinLineFrom [][]uint64 `json:"min_line_from,omitempty"`
	MaxLineTo   [][]uint64 `json:"max_line_to,omitempty"`
	BaseLevel   int        `json:"base_level"`
}

// BuildDyadicIndex 为条目集合构建 2-adic 二进块位图索引。
// 条目按 (LineFrom, LineTo, ID) 升序排列，缺失 TermMask/MinHash 的旧条目自动确定性补算。
func BuildDyadicIndex(entries []Entry) *DyadicIndex {
	n := len(entries)
	if n == 0 {
		return &DyadicIndex{}
	}

	sorted := make([]Entry, n)
	copy(sorted, entries)
	for i := range sorted {
		if sorted[i].TermMask == 0 {
			sorted[i].TermMask = ComputeEntryTermMask(sorted[i].Title, sorted[i].Body, sorted[i].ID, sorted[i].Tags)
		}
		if isZeroMinHash(sorted[i].MinHash) {
			sorted[i].MinHash = ComputeEntryMinHash(sorted[i].Title, sorted[i].Body)
		}
	}
	sort.Slice(sorted, func(i, j int) bool {
		if sorted[i].LineFrom != sorted[j].LineFrom {
			return sorted[i].LineFrom < sorted[j].LineFrom
		}
		if sorted[i].LineTo != sorted[j].LineTo {
			return sorted[i].LineTo < sorted[j].LineTo
		}
		return sorted[i].ID < sorted[j].ID
	})

	level0Mask := make([]uint64, n)
	level0Min := make([]uint64, n)
	level0Max := make([]uint64, n)
	for i, e := range sorted {
		level0Mask[i] = e.TermMask
		level0Min[i] = e.LineFrom
		level0Max[i] = e.LineTo
	}

	levels := [][]uint64{level0Mask}
	minLines := [][]uint64{level0Min}
	maxLines := [][]uint64{level0Max}

	for len(levels[len(levels)-1]) > 1 {
		prevMask := levels[len(levels)-1]
		prevMin := minLines[len(minLines)-1]
		prevMax := maxLines[len(maxLines)-1]

		nextLen := (len(prevMask) + 1) / 2
		curMask := make([]uint64, nextLen)
		curMin := make([]uint64, nextLen)
		curMax := make([]uint64, nextLen)

		for k := 0; k < nextLen; k++ {
			left := 2 * k
			right := left + 1
			curMask[k] = prevMask[left]
			curMin[k] = prevMin[left]
			curMax[k] = prevMax[left]
			if right < len(prevMask) {
				curMask[k] |= prevMask[right]
				if prevMin[right] < curMin[k] {
					curMin[k] = prevMin[right]
				}
				if prevMax[right] > curMax[k] {
					curMax[k] = prevMax[right]
				}
			}
		}
		levels = append(levels, curMask)
		minLines = append(minLines, curMin)
		maxLines = append(maxLines, curMax)
	}

	baseLevel := 0
	if n >= 4 {
		baseLevel = 1 // 2-entry leaf blocks for crisp pruning stats
	}

	return &DyadicIndex{
		Entries:     sorted,
		Levels:      levels,
		MinLineFrom: minLines,
		MaxLineTo:   maxLines,
		BaseLevel:   baseLevel,
	}
}

// SearchInRange 利用 2-adic 二进块位图与行号包围盒剪枝执行闭区间检索，保证零假阴性。
func (idx *DyadicIndex) SearchInRange(q dto.MemoryRangeQuery) (RangeSearchResult, error) {
	if err := q.Validate(); err != nil {
		return RangeSearchResult{}, err
	}
	return idx.searchInRangeValidated(q), nil
}

func (idx *DyadicIndex) searchInRangeValidated(q dto.MemoryRangeQuery) RangeSearchResult {
	if idx == nil || len(idx.Entries) == 0 {
		return RangeSearchResult{}
	}

	n := len(idx.Entries)
	baseLevel := idx.BaseLevel
	if baseLevel < 0 || baseLevel >= len(idx.Levels) {
		baseLevel = 0
	}
	blocksTotal := len(idx.Levels[baseLevel])

	containsTrim := strings.TrimSpace(q.Contains)
	var (
		qTermsBuf [16]string
		qTerms    []string
		qLower    string
		queryMask uint64
	)
	if containsTrim != "" {
		// 单遍提取查询词项并同时构造 queryMask，小查询直接落栈数组避免堆分配。
		qTerms = qTermsBuf[:0]
		forEachTokenInternal(containsTrim, true, func(tok string) bool {
			for _, existing := range qTerms {
				if existing == tok {
					return true
				}
			}
			qTerms = append(qTerms, tok)
			queryMask |= termBits(tok)
			return true
		})
		if len(qTerms) == 0 {
			qLower = strings.ToLower(containsTrim)
		}
	}

	stats := RangeSearchStats{
		BlocksTotal:  blocksTotal,
		EntriesTotal: n,
	}
	var matches []Entry

	var walk func(level, k int)
	walk = func(level, k int) {
		if q.Limit > 0 && len(matches) >= q.Limit {
			return
		}
		// 1. 行号包围盒剪枝
		if q.LineFrom > 0 && idx.MaxLineTo[level][k] < q.LineFrom {
			stats.BlocksPruned += dyadicBaseBlocksUnder(level, k, baseLevel, blocksTotal)
			return
		}
		if q.LineTo > 0 && idx.MinLineFrom[level][k] > q.LineTo {
			stats.BlocksPruned += dyadicBaseBlocksUnder(level, k, baseLevel, blocksTotal)
			return
		}
		// 2. 2-adic 梅森素数位图剪枝（零假阴性：条目命中全部查询词项必满足 (mask & queryMask) == queryMask）
		if queryMask != 0 && (idx.Levels[level][k]&queryMask) != queryMask {
			stats.BlocksPruned += dyadicBaseBlocksUnder(level, k, baseLevel, blocksTotal)
			return
		}

		// 3. 到达叶子块或底层：逐条精确核验
		if level <= baseLevel {
			start := k << uint(level)
			end := (k + 1) << uint(level)
			if end > n {
				end = n
			}
			for i := start; i < end; i++ {
				if q.Limit > 0 && len(matches) >= q.Limit {
					return
				}
				e := &idx.Entries[i]
				stats.EntriesScanned++
				if !entryOverlapsRange(*e, q.LineFrom, q.LineTo) {
					continue
				}
				if queryMask != 0 && (e.TermMask&queryMask) != queryMask {
					continue
				}
				if q.Kind != "" && e.Kind != q.Kind {
					continue
				}
				if q.SourceKind != "" && e.SourceKind != q.SourceKind {
					continue
				}
				if containsTrim != "" && !entryMatchesContains(e, qTerms, qLower) {
					continue
				}
				matches = append(matches, *e)
			}
			return
		}

		// 4. 递归下探左右二进子块
		left := 2 * k
		right := left + 1
		walk(level-1, left)
		if right < len(idx.Levels[level-1]) {
			walk(level-1, right)
		}
	}

	walk(len(idx.Levels)-1, 0)

	return RangeSearchResult{
		Entries: matches,
		Stats:   stats,
	}
}

func dyadicBaseBlocksUnder(level, k, baseLevel, blocksTotal int) int {
	if level <= baseLevel {
		return 1
	}
	shift := uint(level - baseLevel)
	start := k << shift
	end := (k + 1) << shift
	if end > blocksTotal {
		end = blocksTotal
	}
	if start >= end {
		return 0
	}
	return end - start
}

// QueryByMask 按行号闭区间与 64-bit 词项位图快速召回候选冲突集（任一位重叠即保留），
// 供记忆收敛阶段召回最小冲突候选集（memory-system-v2.md §1.5B）。
func (idx *DyadicIndex) QueryByMask(lineFrom, lineTo, termMask uint64, limit int) []Entry {
	if idx == nil || len(idx.Entries) == 0 {
		return nil
	}
	var out []Entry
	var walk func(level, k int)
	walk = func(level, k int) {
		if limit > 0 && len(out) >= limit {
			return
		}
		if lineFrom > 0 && idx.MaxLineTo[level][k] < lineFrom {
			return
		}
		if lineTo > 0 && idx.MinLineFrom[level][k] > lineTo {
			return
		}
		if termMask != 0 && (idx.Levels[level][k]&termMask) == 0 {
			return
		}
		if level == 0 {
			e := idx.Entries[k]
			if !entryOverlapsRange(e, lineFrom, lineTo) {
				return
			}
			if termMask != 0 && (e.TermMask&termMask) == 0 {
				return
			}
			out = append(out, e)
			return
		}
		left := 2 * k
		right := left + 1
		walk(level-1, left)
		if right < len(idx.Levels[level-1]) {
			walk(level-1, right)
		}
	}
	walk(len(idx.Levels)-1, 0)
	return out
}

// entryOverlapsRange 判断条目闭区间是否与查询区间 [lineFrom, lineTo] 相交。
// lineFrom==0 && lineTo==0 表示无界（兼容无行号的旧条目）。
func entryOverlapsRange(e Entry, lineFrom, lineTo uint64) bool {
	if lineFrom == 0 && lineTo == 0 {
		return true
	}
	if lineFrom > 0 && e.LineTo < lineFrom {
		return false
	}
	if lineTo > 0 && (e.LineFrom == 0 || e.LineFrom > lineTo) {
		return false
	}
	return true
}

// entryMatchesContains 精确核验条目是否包含查询条件（有词项时全词项命中；无词项时子串命中）。
// 基于零分配 ForEachToken 与栈位图逐字段扫描，保证与 Tokenize(entrySearchText(e)) 100% 等价且零堆分配。
func entryMatchesContains(e *Entry, qTerms []string, qLower string) bool {
	if len(qTerms) == 0 {
		return entryContainsFold(e, qLower)
	}
	if len(qTerms) == 1 {
		target := qTerms[0]
		found := false
		check := func(tok string) bool {
			if tok == target {
				found = true
				return false
			}
			return true
		}
		ForEachToken(e.Title, check)
		if found {
			return true
		}
		ForEachToken(e.Body, check)
		if found {
			return true
		}
		ForEachToken(e.ID, check)
		if found {
			return true
		}
		for _, tag := range e.Tags {
			ForEachToken(tag, check)
			if found {
				return true
			}
		}
		return false
	}
	if len(qTerms) <= 64 {
		wantMask := uint64(1)<<uint(len(qTerms)) - 1
		if len(qTerms) == 64 {
			wantMask = ^uint64(0)
		}
		var hitMask uint64
		check := func(tok string) bool {
			for i, qt := range qTerms {
				bit := uint64(1) << uint(i)
				if (hitMask&bit) == 0 && tok == qt {
					hitMask |= bit
					if hitMask == wantMask {
						return false
					}
					break
				}
			}
			return true
		}
		ForEachToken(e.Title, check)
		if hitMask == wantMask {
			return true
		}
		ForEachToken(e.Body, check)
		if hitMask == wantMask {
			return true
		}
		ForEachToken(e.ID, check)
		if hitMask == wantMask {
			return true
		}
		for _, tag := range e.Tags {
			ForEachToken(tag, check)
			if hitMask == wantMask {
				return true
			}
		}
		return hitMask == wantMask
	}

	// 超长查询（>64 去重词项）回退切片计数
	matched := make([]bool, len(qTerms))
	rem := len(qTerms)
	check := func(tok string) bool {
		for i, qt := range qTerms {
			if !matched[i] && tok == qt {
				matched[i] = true
				rem--
				if rem == 0 {
					return false
				}
				break
			}
		}
		return true
	}
	ForEachToken(e.Title, check)
	if rem == 0 {
		return true
	}
	ForEachToken(e.Body, check)
	if rem == 0 {
		return true
	}
	ForEachToken(e.ID, check)
	if rem == 0 {
		return true
	}
	for _, tag := range e.Tags {
		ForEachToken(tag, check)
		if rem == 0 {
			return true
		}
	}
	return rem == 0
}

// CompareRationalKey 使用 128-bit 精确乘法比较两个 Stern-Brocot 有理序键，零溢出。
// 合法正有理数排在零值/非法键之前。
func CompareRationalKey(a, b dto.RationalKey) int {
	aValid := a.Valid()
	bValid := b.Valid()
	switch {
	case !aValid && !bValid:
		return 0
	case aValid && !bValid:
		return -1
	case !aValid && bValid:
		return 1
	}
	aHi, aLo := bits.Mul64(a.P, b.Q)
	bHi, bLo := bits.Mul64(b.P, a.Q)
	if aHi != bHi {
		if aHi < bHi {
			return -1
		}
		return 1
	}
	if aLo != bLo {
		if aLo < bLo {
			return -1
		}
		return 1
	}
	return 0
}

// Mediant 计算两个有理序键的 Stern-Brocot 法里中位数 (p1+p2)/(q1+q2) 并约分至 gcd(p,q)=1。
// 支持边界插槽：a 为零值时按 0/1 处理（头插），b 为零值时按 1/0 处理（尾插），双零返回 1/1。
func Mediant(a, b dto.RationalKey) dto.RationalKey {
	if !a.Valid() && !b.Valid() {
		return dto.RationalKey{P: 1, Q: 1}
	}
	if !a.Valid() {
		// 头插：与 0/1 取中位数 -> b.P / (b.Q + 1)
		p, q := b.P, b.Q+1
		g := gcdUint64(p, q)
		return dto.RationalKey{P: p / g, Q: q / g}
	}
	if !b.Valid() {
		// 尾插：与 1/0 取中位数 -> (a.P + 1) / a.Q
		p, q := a.P+1, a.Q
		g := gcdUint64(p, q)
		return dto.RationalKey{P: p / g, Q: q / g}
	}
	if CompareRationalKey(a, b) > 0 {
		a, b = b, a
	}
	p := a.P + b.P
	q := a.Q + b.Q
	g := gcdUint64(p, q)
	return dto.RationalKey{P: p / g, Q: q / g}
}

// gcdUint64 使用欧几里得算法计算最大公约数。
func gcdUint64(a, b uint64) uint64 {
	for b != 0 {
		a, b = b, a%b
	}
	if a == 0 {
		return 1
	}
	return a
}

// NeedsOrderKeyRebalance 检查是否有条目的有理序键逼近 2^56 阈值，需在压实时重平衡。
func NeedsOrderKeyRebalance(entries []Entry) bool {
	for _, e := range entries {
		if e.OrderKey.P > orderKeyRebalanceThreshold || e.OrderKey.Q > orderKeyRebalanceThreshold {
			return true
		}
	}
	return false
}

// RebalanceOrderKeys 按当前全序（OrderKey 优先，回退 ID）对条目重分配紧凑整数序键 {1/1, 2/1, ...}，
// 返回新切片，不改写调用方原切片。
func RebalanceOrderKeys(entries []Entry) []Entry {
	out := make([]Entry, len(entries))
	copy(out, entries)
	sort.Slice(out, func(i, j int) bool {
		return compareEntries(out[i], out[j])
	})
	for i := range out {
		out[i].OrderKey = dto.RationalKey{P: uint64(i + 1), Q: 1}
	}
	return out
}

// writeIndexAtomic 重建并原子落盘 memory_index.json（调用方已持有锁），返回构建好的索引供进程内缓存复用。
func writeIndexAtomic(baseDir, scope string, entries []Entry) (*DyadicIndex, error) {
	idx := BuildDyadicIndex(entries)
	raw, err := json.Marshal(idx)
	if err != nil {
		return nil, fmt.Errorf("memory: 编码派生索引失败: %w", err)
	}
	raw = append(raw, '\n')
	if err := storeroot.WriteAtomic(IndexPath(baseDir, scope), raw, 0o600); err != nil {
		return nil, err
	}
	return idx, nil
}

const maxLedgerCacheEntries = 64

type ledgerCacheEntry struct {
	modTimeNano int64
	size        int64
	state       State
	index       *DyadicIndex
	lastAccess  atomic.Uint64
}

type ledgerReadCache struct {
	mu      sync.RWMutex
	entries map[string]*ledgerCacheEntry
	seq     atomic.Uint64
}

var readCache = &ledgerReadCache{
	entries: make(map[string]*ledgerCacheEntry, maxLedgerCacheEntries),
}

func canonicalLedgerKey(path string) string {
	return filepath.Clean(path)
}

func cloneStateShallow(s State) State {
	if len(s.Entries) == 0 {
		return State{Scope: s.Scope, Rows: s.Rows}
	}
	entries := make([]Entry, len(s.Entries))
	copy(entries, s.Entries)
	return State{
		Scope:   s.Scope,
		Entries: entries,
		Rows:    s.Rows,
	}
}

func (c *ledgerReadCache) get(ledgerPath string, modTimeNano, size int64, needIndex bool) (State, *DyadicIndex, bool) {
	key := canonicalLedgerKey(ledgerPath)
	c.mu.RLock()
	entry, ok := c.entries[key]
	if ok && entry.modTimeNano == modTimeNano && entry.size == size && (!needIndex || entry.index != nil) {
		entry.lastAccess.Store(c.seq.Add(1))
		state := cloneStateShallow(entry.state)
		idx := entry.index
		c.mu.RUnlock()
		return state, idx, true
	}
	c.mu.RUnlock()
	return State{}, nil, false
}

func (c *ledgerReadCache) put(ledgerPath string, modTimeNano, size int64, state State, idx *DyadicIndex) {
	key := canonicalLedgerKey(ledgerPath)
	item := &ledgerCacheEntry{
		modTimeNano: modTimeNano,
		size:        size,
		state:       cloneStateShallow(state),
		index:       idx,
	}
	item.lastAccess.Store(c.seq.Add(1))

	c.mu.Lock()
	if _, exists := c.entries[key]; !exists && len(c.entries) >= maxLedgerCacheEntries {
		var oldestKey string
		var oldestSeq uint64 = ^uint64(0)
		for k, v := range c.entries {
			s := v.lastAccess.Load()
			if s < oldestSeq {
				oldestSeq = s
				oldestKey = k
			}
		}
		if oldestKey != "" {
			delete(c.entries, oldestKey)
		}
	}
	c.entries[key] = item
	c.mu.Unlock()
}

func (c *ledgerReadCache) invalidate(ledgerPath string) {
	key := canonicalLedgerKey(ledgerPath)
	c.mu.Lock()
	delete(c.entries, key)
	c.mu.Unlock()
}

func refreshLedgerCache(ledgerPath string, state State, idx *DyadicIndex) {
	info, err := os.Stat(ledgerPath)
	if err != nil {
		readCache.invalidate(ledgerPath)
		return
	}
	readCache.put(ledgerPath, info.ModTime().UnixNano(), info.Size(), state, idx)
}

// LoadWithIndex 加载作用域折叠状态与 2-adic 派生索引；
// 先经由 os.Stat(mtime, size) 校验进程内读缓存命中，未命中时再从磁盘加载并重建索引。
// 若 memory_index.json 缺失、损坏或条目数与账本不一致，自动从 memory.jsonl 确定性重建。
func LoadWithIndex(baseDir, scope string) (State, *DyadicIndex, error) {
	normalized, err := NormalizeScope(scope)
	if err != nil {
		return State{}, nil, err
	}
	ledger := LedgerPath(baseDir, normalized)
	info, statErr := os.Stat(ledger)
	if statErr != nil {
		if os.IsNotExist(statErr) {
			readCache.invalidate(ledger)
			return State{Scope: normalized}, &DyadicIndex{}, nil
		}
		return State{}, nil, fmt.Errorf("memory: 检查账本 %s 失败: %w", ledger, statErr)
	}
	mtime := info.ModTime().UnixNano()
	size := info.Size()
	if state, idx, ok := readCache.get(ledger, mtime, size, true); ok {
		return state, idx, nil
	}

	rows, err := readRows(ledger)
	if err != nil {
		return State{}, nil, err
	}
	entries, err := Fold(rows)
	if err != nil {
		return State{}, nil, err
	}
	state := State{Scope: normalized, Entries: entries, Rows: len(rows)}

	var idx *DyadicIndex
	raw, err := storeroot.ReadSharedFile(IndexPath(baseDir, state.Scope))
	if err == nil && len(raw) > 0 {
		var cached DyadicIndex
		if uErr := json.Unmarshal(raw, &cached); uErr == nil && len(cached.Entries) == len(state.Entries) {
			idx = &cached
		}
	} else if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return State{}, nil, err
	}
	if idx == nil {
		idx = BuildDyadicIndex(state.Entries)
	}
	readCache.put(ledger, mtime, size, state, idx)
	return state, idx, nil
}
