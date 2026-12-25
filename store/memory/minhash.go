package memory

import (
	"math"
	"strings"
	"unicode/utf8"
	"unsafe"
)

// minHashCount 是 MinHash 签名底层数组长度（8 × uint32 = 32 字节，契约零破坏）。
// minHashBands 采用 b-bit MinHash（16 × uint16 打包进 8 × uint32），
// 在严格保持 32 字节体积不变的前提下将 Jaccard 量化步长从 0.125 减半至 0.0625、方差减半。
const (
	minHashCount = 8
	minHashBands = 16
)

// 16 组独立梅森素数 (2^61 - 1) 哈希系数（均为严格小于 2^61 - 1 的大奇数）。
var (
	minHashA = [minHashBands]uint64{
		0x15a4e35d7b9c1f21,
		0x1d872b41a3f5c907,
		0x0e6b9c3174d2a583,
		0x19f3c7e5b1d84a69,
		0x11c7a9e3d5b284f5,
		0x17e5b9c3a7d16f3b,
		0x0c9d7b53e1a84f27,
		0x1b3f9d75c1e86a4d,
		// 以下 8 组为全 60-bit 奇数梅森素数哈希系数（严格 < 2^61 - 1）
		0x128a2f98d728ae23,
		0x1137449123ef65cd,
		0x15c0fbcfec4d3b2f,
		0x19b5dba58189dbbd,
		0x1956c25bf348b539,
		0x19f111f1b605d019,
		0x123f82a4af194f9b,
		0x1b1c5ed5da6d8119,
	}
	minHashB = [minHashBands]uint64{
		0x09e3779b97f4a7c1,
		0x1428a2f98d728ae2,
		0x07137449123ef65c,
		0x1b5c0fbcfec4d3b2,
		0x0e9b5dba58189dbb,
		0x13956c25bf348b53,
		0x059f111f1b605d01,
		0x1923f82a4af194f9,
		0x1807aa98a3030243,
		0x12835b0145706fbf,
		0x143185be4ee4b28d,
		0x150c7dc3d5ffb4e3,
		0x12be5d74f27b896f,
		0x10deb1fe3b1696b1,
		0x1bdc06a725c71235,
		0x119bf174cf692695,
	}
)

// ComputeMinHash 使用 16 × uint16 b-bit 梅森素数哈希为纯语义文本生成 32 字节 MinHash 签名（零堆分配）。
func ComputeMinHash(text string) [minHashCount]uint32 {
	var mins [minHashBands]uint64
	for r := 0; r < minHashBands; r++ {
		mins[r] = math.MaxUint64
	}
	anyFiltered := hashMinHashText(&mins, text, true)
	if !anyFiltered {
		// 若全部为停用词，回退原始词项避免零签名。
		anyFiltered = hashMinHashText(&mins, text, false)
	}
	if !anyFiltered {
		return [minHashCount]uint32{}
	}
	return packMinHash(&mins)
}

// ComputeEntryMinHash 严格仅对条目语义文本（Title + Body）计算 32 字节 MinHash 签名，
// 绝不混入 Entry.ID 或 Tags，杜绝 ID 污染并保证与 L2 队列口径 100% 一致（零堆分配）。
func ComputeEntryMinHash(title, body string) [minHashCount]uint32 {
	var mins [minHashBands]uint64
	for r := 0; r < minHashBands; r++ {
		mins[r] = math.MaxUint64
	}
	a1 := hashMinHashText(&mins, title, true)
	a2 := hashMinHashText(&mins, body, true)
	anyFiltered := a1 || a2
	if !anyFiltered {
		b1 := hashMinHashText(&mins, title, false)
		b2 := hashMinHashText(&mins, body, false)
		anyFiltered = b1 || b2
	}
	if !anyFiltered {
		return [minHashCount]uint32{}
	}
	return packMinHash(&mins)
}

// ComputeMinHashFromTerms 为已分词的词项集合生成 32 字节（16 × uint16）MinHash 签名。
// 空词项集返回全零签名。
func ComputeMinHashFromTerms(terms []string) [minHashCount]uint32 {
	if len(terms) == 0 {
		return [minHashCount]uint32{}
	}
	var mins [minHashBands]uint64
	for r := 0; r < minHashBands; r++ {
		mins[r] = math.MaxUint64
	}
	anyFiltered := false
	for _, term := range terms {
		if isSearchStopword(term) {
			continue
		}
		anyFiltered = true
		updateMinHash(&mins, term)
	}
	if !anyFiltered {
		for _, term := range terms {
			anyFiltered = true
			updateMinHash(&mins, term)
		}
	}
	if !anyFiltered {
		return [minHashCount]uint32{}
	}
	return packMinHash(&mins)
}

func updateMinHash(mins *[minHashBands]uint64, term string) {
	x := fnv64aModMersenne(term)
	for r := 0; r < minHashBands; r++ {
		h := mersenneHash(x, minHashA[r], minHashB[r])
		if h < mins[r] {
			mins[r] = h
		}
	}
}

func packMinHash(mins *[minHashBands]uint64) [minHashCount]uint32 {
	var sig [minHashCount]uint32
	for i := 0; i < minHashCount; i++ {
		lo := uint32(uint16(mins[2*i]))
		hi := uint32(uint16(mins[2*i+1]))
		sig[i] = lo | (hi << 16)
	}
	return sig
}

// isCJKGlueParticle 判断是否为中文虚词粘连字（仅用于 MinHash 归一化，不改变词法检索分词）。
func isCJKGlueParticle(r rune) bool {
	switch r {
	case '的', '了', '和', '与', '为', '再', '下', '且', '之':
		return true
	}
	return false
}

// hashMinHashText 专为 MinHash 设计的零分配单遍分词并直接更新 mins（无间接闭包调用，栈缓冲不逃逸）：
//   - 英文停用词在 filterStopwords=true 时跳过；
//   - 中文虚词粘连字（的/了/和/与/为/再/下/且/之）在 filterStopwords=true 时跳过不破坏两侧实词 2-gram。
func hashMinHashText(mins *[minHashBands]uint64, text string, filterStopwords bool) bool {
	var stackBuf [128]byte
	var cjkPair [8]byte
	any := false
	n := len(text)
	i := 0
	for i < n {
		b := text[i]
		if b < utf8.RuneSelf {
			if !isASCIIAlnum(b) {
				i++
				continue
			}
			start := i
			hasUpper := false
			for i < n && text[i] < utf8.RuneSelf && isASCIIAlnum(text[i]) {
				if text[i] >= 'A' && text[i] <= 'Z' {
					hasUpper = true
				}
				i++
			}
			wordLen := i - start
			if wordLen < 2 {
				continue
			}
			var tok string
			if !hasUpper {
				tok = text[start:i]
			} else if wordLen <= len(stackBuf) {
				for k := 0; k < wordLen; k++ {
					c := text[start+k]
					if c >= 'A' && c <= 'Z' {
						c += 'a' - 'A'
					}
					stackBuf[k] = c
				}
				tok = unsafe.String(&stackBuf[0], wordLen)
			} else {
				tok = strings.ToLower(text[start:i])
			}
			if filterStopwords && isSearchStopword(tok) {
				continue
			}
			any = true
			updateMinHash(mins, tok)
			continue
		}

		r, size := utf8.DecodeRuneInString(text[i:])
		if !isUnicodeWordRune(r) {
			i += size
			continue
		}
		if isCJKRune(r) {
			var prevRune rune
			hasPrev := false
			for i < n && text[i] >= utf8.RuneSelf {
				nr, nsize := utf8.DecodeRuneInString(text[i:])
				if !isCJKRune(nr) {
					break
				}
				i += nsize
				if filterStopwords && isCJKGlueParticle(nr) {
					continue
				}
				if hasPrev {
					l1 := utf8.EncodeRune(cjkPair[:], prevRune)
					l2 := utf8.EncodeRune(cjkPair[l1:], nr)
					tok := unsafe.String(&cjkPair[0], l1+l2)
					if !filterStopwords || !isSearchStopword(tok) {
						any = true
						updateMinHash(mins, tok)
					}
				}
				prevRune = nr
				hasPrev = true
			}
			continue
		}
		// 其他 Unicode 词回退
		var uniBuf [128]byte
		scanUnicodeWord(text, &i, &uniBuf, false, func(tok string) bool {
			if !filterStopwords || !isSearchStopword(tok) {
				any = true
				updateMinHash(mins, tok)
			}
			return true
		})
	}
	return any
}

// EstimateJaccard 通过 32 字节（16 × uint16）MinHash 签名无偏估算两个词项集合的 Jaccard 相似度（范围 [0, 1]，步长 0.0625）。
func EstimateJaccard(a, b [minHashCount]uint32) float64 {
	if isZeroMinHash(a) || isZeroMinHash(b) {
		return 0
	}
	matches := 0
	for i := 0; i < minHashCount; i++ {
		if uint16(a[i]) == uint16(b[i]) {
			matches++
		}
		if uint16(a[i]>>16) == uint16(b[i]>>16) {
			matches++
		}
	}
	return float64(matches) / float64(minHashBands)
}

// BestMinHashMatch 在索引中扫描 32 字节 MinHash，返回最高 Jaccard 估计值与对应条目 ID。
// 同分按 ID 升序确定性决胜。
func (idx *DyadicIndex) BestMinHashMatch(sig [minHashCount]uint32) (bestScore float64, bestID string) {
	if idx == nil || isZeroMinHash(sig) {
		return 0, ""
	}
	for i := range idx.Entries {
		score := EstimateJaccard(sig, idx.Entries[i].MinHash)
		if score > bestScore || (score > 0 && score == bestScore && (bestID == "" || idx.Entries[i].ID < bestID)) {
			bestScore = score
			bestID = idx.Entries[i].ID
		}
	}
	return bestScore, bestID
}

// BestMinHashMatchEntry 在条目切片中查找 MinHash 最高相似度条目（返回副本指针）。
func BestMinHashMatchEntry(entries []Entry, sig [minHashCount]uint32) (float64, *Entry) {
	if isZeroMinHash(sig) || len(entries) == 0 {
		return 0, nil
	}
	bestScore := 0.0
	bestIdx := -1
	for i := range entries {
		score := EstimateJaccard(sig, entries[i].MinHash)
		if score > bestScore || (score > 0 && score == bestScore && (bestIdx < 0 || entries[i].ID < entries[bestIdx].ID)) {
			bestScore = score
			bestIdx = i
		}
	}
	if bestIdx < 0 {
		return 0, nil
	}
	copied := entries[bestIdx]
	return bestScore, &copied
}

func isZeroMinHash(sig [minHashCount]uint32) bool {
	for _, v := range sig {
		if v != 0 {
			return false
		}
	}
	return true
}
