package memory

import (
	"fmt"
	"math/rand"
	"strings"
	"testing"

	"github.com/RedHuang-0622/seelex/contract/dto"
)

// TestDyadicRangeSearchMatchesExactScanWithPruning — D5 红测：
// 1000 次随机闭区间 + 关键词查询，2-adic 梅森素数位图剪枝必须与暴力线性扫描 100% 等价（零假阴性），
// 且整体块剪枝率 >= 75%。
func TestDyadicRangeSearchMatchesExactScanWithPruning(t *testing.T) {
	vocab := []string{
		"ecommerce", "timestamp", "postgres", "redis", "kafka", "grpc",
		"oauth", "jwt", "docker", "k8s", "prometheus", "grafana",
		"wails", "svelte", "typescript", "golang", "sqlite", "raft",
		"支付", "订单", "缓存", "并发", "索引", "归档", "回滚", "鉴权",
	}

	rng := rand.New(rand.NewSource(20261225))
	const totalEntries = 200
	entries := make([]Entry, 0, totalEntries)
	var cursor uint64 = 1
	for i := 0; i < totalEntries; i++ {
		span := uint64(5 + rng.Intn(16)) // 5..20 lines
		lineFrom := cursor
		lineTo := cursor + span - 1
		cursor = lineTo + 1

		// 每条记忆选 2~3 个随机词，保证稀疏度符合真实记忆分布
		w1 := vocab[rng.Intn(len(vocab))]
		w2 := vocab[rng.Intn(len(vocab))]
		title := fmt.Sprintf("Fact %03d about %s", i, w1)
		body := fmt.Sprintf("Detailed decision record %d covering %s and %s in module-%d.", i, w1, w2, i%17)
		text := title + " " + body
		entries = append(entries, Entry{
			ID:         fmt.Sprintf("m-%03d", i),
			Title:      title,
			Body:       body,
			Kind:       []string{KindFact, KindDecision, KindGotcha, KindPreference, KindPointer}[i%5],
			SourceKind: dto.MemorySourceSession,
			LineFrom:   lineFrom,
			LineTo:     lineTo,
			TermMask:   ComputeTermMask(text),
		})
	}
	maxLine := cursor - 1

	idx := BuildDyadicIndex(entries)

	var totalBlocks, totalPruned int
	for qIdx := 0; qIdx < 1000; qIdx++ {
		a := uint64(1 + rng.Int63n(int64(maxLine)))
		b := uint64(1 + rng.Int63n(int64(maxLine)))
		if a > b {
			a, b = b, a
		}
		word := vocab[rng.Intn(len(vocab))]
		q := dto.MemoryRangeQuery{
			LineFrom: a,
			LineTo:   b,
			Contains: word,
		}

		res, err := idx.SearchInRange(q)
		if err != nil {
			t.Fatalf("query #%d (%+v) error: %v", qIdx, q, err)
		}
		totalBlocks += res.Stats.BlocksTotal
		totalPruned += res.Stats.BlocksPruned

		// 暴力线性扫描作为真值
		wantIDs := linearScanMatchIDs(entries, q)
		gotIDs := make([]string, len(res.Entries))
		for i, e := range res.Entries {
			gotIDs[i] = e.ID
		}
		if len(gotIDs) != len(wantIDs) {
			t.Fatalf("query #%d (%+v): got %d entries %v, want %d %v", qIdx, q, len(gotIDs), gotIDs, len(wantIDs), wantIDs)
		}
		for i := range wantIDs {
			if gotIDs[i] != wantIDs[i] {
				t.Fatalf("query #%d (%+v): mismatch at %d: got %q, want %q", qIdx, q, i, gotIDs[i], wantIDs[i])
			}
		}
	}

	if totalBlocks == 0 {
		t.Fatal("expected non-zero BlocksTotal")
	}
	pruningRatio := float64(totalPruned) / float64(totalBlocks)
	if pruningRatio < 0.75 {
		t.Fatalf("pruning ratio %.4f < 0.75 (pruned=%d, total=%d)", pruningRatio, totalPruned, totalBlocks)
	}
	t.Logf("1000 random range queries: exact match 100%%, pruning ratio = %.2f%% (%d/%d blocks)",
		pruningRatio*100, totalPruned, totalBlocks)
}

func linearScanMatchIDs(entries []Entry, q dto.MemoryRangeQuery) []string {
	qTerms := Tokenize(q.Contains)
	lowerSub := strings.ToLower(strings.TrimSpace(q.Contains))
	var out []string
	for _, e := range entries {
		if q.LineFrom > 0 && e.LineTo < q.LineFrom {
			continue
		}
		if q.LineTo > 0 && (e.LineFrom == 0 || e.LineFrom > q.LineTo) {
			continue
		}
		if q.Kind != "" && e.Kind != q.Kind {
			continue
		}
		if q.SourceKind != "" && e.SourceKind != q.SourceKind {
			continue
		}
		if lowerSub != "" {
			full := e.Title + " " + e.Body + " " + strings.Join(e.Tags, " ") + " " + e.ID
			if len(qTerms) > 0 {
				eTerms := Tokenize(full)
				eSet := make(map[string]struct{}, len(eTerms))
				for _, tok := range eTerms {
					eSet[tok] = struct{}{}
				}
				matched := true
				for _, qt := range qTerms {
					if _, ok := eSet[qt]; !ok {
						matched = false
						break
					}
				}
				if !matched {
					continue
				}
			} else if !strings.Contains(strings.ToLower(full), lowerSub) {
				continue
			}
		}
		out = append(out, e.ID)
	}
	return out
}

// TestSternBrocotOrderKeyInsertsWithoutReindexing — D6 红测：
// 连续 64 次拆分插入（含交替最坏路径），每步满足 gcd(p,q)==1、严格单调递增、兄弟条目零改写。
func TestSternBrocotOrderKeyInsertsWithoutReindexing(t *testing.T) {
	left := dto.RationalKey{P: 1, Q: 1}
	right := dto.RationalKey{P: 2, Q: 1}
	siblingA := left
	siblingB := right

	keys := []dto.RationalKey{left, right}
	lo, hi := left, right
	for step := 0; step < 64; step++ {
		m := Mediant(lo, hi)
		if !m.Valid() {
			t.Fatalf("step %d: invalid mediant %+v", step, m)
		}
		if g := gcdUint64(m.P, m.Q); g != 1 {
			t.Fatalf("step %d: mediant %+v not reduced, gcd=%d", step, m, g)
		}
		if CompareRationalKey(lo, m) >= 0 || CompareRationalKey(m, hi) >= 0 {
			t.Fatalf("step %d: strict order violated: lo=%+v m=%+v hi=%+v", step, lo, m, hi)
		}
		keys = append(keys, m)
		// 交替向左右拆分（Fibonacci 最坏路径）
		if step%2 == 0 {
			lo = m
		} else {
			hi = m
		}
	}

	// 兄弟条目未被改写
	if siblingA != (dto.RationalKey{P: 1, Q: 1}) || siblingB != (dto.RationalKey{P: 2, Q: 1}) {
		t.Fatalf("siblings mutated: %+v %+v", siblingA, siblingB)
	}

	// 验证所有生成的键互不相等且可严格全序排序
	for i := 0; i < len(keys); i++ {
		for j := i + 1; j < len(keys); j++ {
			if CompareRationalKey(keys[i], keys[j]) == 0 {
				t.Fatalf("duplicate rational keys at %d and %d: %+v vs %+v", i, j, keys[i], keys[j])
			}
		}
	}

	// 验证 RebalanceOrderKeys 重平衡后保持相对顺序且约简为整数
	entries := make([]Entry, len(keys))
	for i, k := range keys {
		entries[i] = Entry{ID: fmt.Sprintf("e-%02d", i), OrderKey: k}
	}
	rebalanced := RebalanceOrderKeys(entries)
	if len(rebalanced) != len(entries) {
		t.Fatalf("rebalanced len = %d, want %d", len(rebalanced), len(entries))
	}
	for i := 0; i < len(rebalanced); i++ {
		if rebalanced[i].OrderKey.P != uint64(i+1) || rebalanced[i].OrderKey.Q != 1 {
			t.Fatalf("rebalanced[%d].OrderKey = %+v, want {%d, 1}", i, rebalanced[i].OrderKey, i+1)
		}
	}
}

func TestACTRActivationAndColdArchiveOrdering(t *testing.T) {
	now := int64(1_700_000_000)
	entries := []Entry{
		{
			ID:         "hot-fact",
			Kind:       KindFact,
			Activation: dto.MemoryActivation{Hits: 20, LastUsedTS: now - 10},
		},
		{
			ID:         "cold-fact",
			Kind:       KindFact,
			Activation: dto.MemoryActivation{Hits: 1, LastUsedTS: now - 86400*30},
		},
		{
			ID:         "cold-decision",
			Kind:       KindDecision,
			Activation: dto.MemoryActivation{Hits: 1, LastUsedTS: now - 86400*30},
		},
	}

	scoreFact := ComputeActivation(entries[1].Activation, entries[1].Kind, now, 0.5)
	scoreDec := ComputeActivation(entries[2].Activation, entries[2].Kind, now, 0.5)
	if scoreDec-scoreFact < 1.49 || scoreDec-scoreFact > 1.51 {
		t.Fatalf("decision protection bonus = %v, want +1.5", scoreDec-scoreFact)
	}

	sorted := SortColdArchiveCandidates(entries, now, 0.5)
	if sorted[0].ID != "cold-fact" {
		t.Fatalf("coldest candidate = %q, want cold-fact", sorted[0].ID)
	}
	if sorted[len(sorted)-1].ID != "hot-fact" {
		t.Fatalf("hottest candidate = %q, want hot-fact", sorted[len(sorted)-1].ID)
	}
}

func BenchmarkDyadicSearchInRange(b *testing.B) {
	vocab := []string{
		"ecommerce", "timestamp", "postgres", "redis", "kafka", "grpc",
		"oauth", "jwt", "docker", "k8s", "prometheus", "grafana",
		"wails", "svelte", "typescript", "golang", "sqlite", "raft",
		"支付", "订单", "缓存", "并发", "索引", "归档", "回滚", "鉴权",
	}
	rng := rand.New(rand.NewSource(42))
	entries := make([]Entry, 0, 200)
	var cursor uint64 = 1
	for i := 0; i < 200; i++ {
		lineFrom := cursor
		lineTo := cursor + 9
		cursor = lineTo + 1
		w1 := vocab[rng.Intn(len(vocab))]
		w2 := vocab[rng.Intn(len(vocab))]
		title := fmt.Sprintf("Entry %03d %s", i, w1)
		body := fmt.Sprintf("Body about %s and %s", w1, w2)
		entries = append(entries, Entry{
			ID:       fmt.Sprintf("e-%03d", i),
			Title:    title,
			Body:     body,
			LineFrom: lineFrom,
			LineTo:   lineTo,
			TermMask: ComputeTermMask(title + " " + body),
		})
	}
	idx := BuildDyadicIndex(entries)
	q := dto.MemoryRangeQuery{
		LineFrom: 200,
		LineTo:   1200,
		Contains: "postgres",
	}

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		res, err := idx.SearchInRange(q)
		if err != nil {
			b.Fatal(err)
		}
		if res.Stats.BlocksTotal == 0 {
			b.Fatal("empty blocks")
		}
	}
}
