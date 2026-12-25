package memory

import (
	"fmt"
	"reflect"
	"testing"
)

// TestMinHashDedupeAndSemilatticeCursors — D10 存储底座红测：
// 1. 32 字节 MinHash 中英文同义/相似/无关三档相似度校验；
// 2. 并半格 JoinCursors 交换律、结合律、幂等律与单调不倒退校验。
func TestMinHashDedupeAndSemilatticeCursors(t *testing.T) {
	// 1. MinHash 相同文本 -> 1.0
	base := "Windows PowerShell 5.1 不支持 && 串联命令，必须使用分号分隔并检查 LASTEXITCODE"
	sigBase := ComputeMinHash(base)
	if score := EstimateJaccard(sigBase, ComputeMinHash(base)); score != 1.0 {
		t.Fatalf("identical text Jaccard = %v, want 1.0", score)
	}

	// 近乎同义（仅极小措辞差异）-> 高分
	nearDup := "Windows PowerShell 5.1 不支持 && 串联命令，必须使用分号分隔并检查 LASTEXITCODE 错误码"
	scoreNear := EstimateJaccard(sigBase, ComputeMinHash(nearDup))
	if scoreNear < 0.6 {
		t.Fatalf("near-duplicate CN/EN Jaccard = %v, want >= 0.6", scoreNear)
	}

	// 完全无关文本 -> 低分 (< 0.35)
	unrelated := "PostgreSQL JSONB GIN index speeds up containment queries on order metadata"
	scoreUnrelated := EstimateJaccard(sigBase, ComputeMinHash(unrelated))
	if scoreUnrelated >= 0.35 {
		t.Fatalf("unrelated text Jaccard = %v, want < 0.35", scoreUnrelated)
	}

	// BestMinHashMatch 命中正确条目
	entries := []Entry{
		{ID: "pg-gin", Title: "PG GIN", Body: unrelated, MinHash: ComputeMinHash(unrelated)},
		{ID: "ps-51", Title: "PS 5.1", Body: base, MinHash: sigBase},
	}
	idx := BuildDyadicIndex(entries)
	bestScore, bestID := idx.BestMinHashMatch(ComputeMinHash(nearDup))
	if bestID != "ps-51" || bestScore < 0.6 {
		t.Fatalf("BestMinHashMatch = (%v, %q), want (>=0.6, ps-51)", bestScore, bestID)
	}

	// 2. JoinCursors 并半格代数定律：交换律、结合律、幂等律
	a := map[string]uint64{"s1": 10, "s2": 5}
	b := map[string]uint64{"s2": 12, "s3": 7}
	c := map[string]uint64{"s1": 4, "s3": 20, "s4": 1}

	// 交换律: a ⊔ b == b ⊔ a
	ab := JoinCursors(a, b)
	ba := JoinCursors(b, a)
	if !reflect.DeepEqual(ab, ba) {
		t.Fatalf("commutativity violated: %v vs %v", ab, ba)
	}

	// 结合律: (a ⊔ b) ⊔ c == a ⊔ (b ⊔ c)
	abc1 := JoinCursors(JoinCursors(a, b), c)
	abc2 := JoinCursors(a, JoinCursors(b, c))
	if !reflect.DeepEqual(abc1, abc2) {
		t.Fatalf("associativity violated: %v vs %v", abc1, abc2)
	}

	// 幂等律: a ⊔ a == a
	aa := JoinCursors(a, a)
	if !reflect.DeepEqual(aa, a) {
		t.Fatalf("idempotence violated: %v vs %v", aa, a)
	}

	// 单调不倒退
	want := map[string]uint64{"s1": 10, "s2": 12, "s3": 20, "s4": 1}
	if !reflect.DeepEqual(abc1, want) {
		t.Fatalf("joined cursors = %v, want %v", abc1, want)
	}
}

func BenchmarkL2MinHashDedupe(b *testing.B) {
	entries := make([]Entry, 0, 200)
	for i := 0; i < 200; i++ {
		text := fmt.Sprintf("Global rule %d: Windows PowerShell toolchain note module-%d", i, i)
		entries = append(entries, Entry{
			ID:      fmt.Sprintf("g-%03d", i),
			Title:   fmt.Sprintf("Rule %d", i),
			Body:    text,
			MinHash: ComputeMinHash(text),
		})
	}
	idx := BuildDyadicIndex(entries)
	probe := ComputeMinHash("Global rule 142: Windows PowerShell toolchain note module-142")

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		score, id := idx.BestMinHashMatch(probe)
		if id == "" || score <= 0 {
			b.Fatal("expected match")
		}
	}
}
