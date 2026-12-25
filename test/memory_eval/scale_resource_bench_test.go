package memoryeval

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/RedHuang-0622/seelex/contract/dto"
	"github.com/RedHuang-0622/seelex/kernel/memory/consolidate"
	"github.com/RedHuang-0622/seelex/store/memory"
)

// ScaleScenarioMetrics 记录单个压测/基准场景的真实资源、膨胀、重复率与延迟量化指标。
type ScaleScenarioMetrics struct {
	Name            string
	Category        string
	OpsCount        int
	LiveEntries     int
	TotalLedgerRows int
	LedgerBloatRate float64 // TotalLedgerRows / max(LiveEntries, 1)
	DiskBytesTotal  int64
	JSONLBytes      int64
	IndexBytes      int64
	MarkdownBytes   int64
	HeapDeltaKB     float64
	TotalAllocKB    float64
	NearDupPairs    int     // 活跃条目中 MinHash >= 0.80 的高度相似对数
	NearDupRatio    float64 // NearDupPairs / max(LiveEntries, 1)
	LatencyP50Us    float64
	LatencyP95Us    float64
	LatencyP99Us    float64
}

func dirMemoryDiskStats(baseDir, scope string) (jsonlB, idxB, mdB, totalB int64, rows int) {
	pJSONL := memory.LedgerPath(baseDir, scope)
	pIdx := memory.IndexPath(baseDir, scope)
	pMD := memory.MarkdownPath(baseDir, scope)
	if st, err := os.Stat(pJSONL); err == nil {
		jsonlB = st.Size()
		if raw, rerr := os.ReadFile(pJSONL); rerr == nil {
			for _, line := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
				if strings.TrimSpace(line) != "" {
					rows++
				}
			}
		}
	}
	if st, err := os.Stat(pIdx); err == nil {
		idxB = st.Size()
	}
	if st, err := os.Stat(pMD); err == nil {
		mdB = st.Size()
	}
	totalB = jsonlB + idxB + mdB
	return
}

func countNearDuplicatePairs(entries []memory.Entry, threshold float64) int {
	pairs := 0
	for i := 0; i < len(entries); i++ {
		sigA := entries[i].MinHash
		if sigA == ([8]uint32{}) {
			sigA = memory.ComputeEntryMinHash(entries[i].Title, entries[i].Body)
		}
		for j := i + 1; j < len(entries); j++ {
			sigB := entries[j].MinHash
			if sigB == ([8]uint32{}) {
				sigB = memory.ComputeEntryMinHash(entries[j].Title, entries[j].Body)
			}
			if memory.EstimateJaccard(sigA, sigB) >= threshold {
				pairs++
			}
		}
	}
	return pairs
}

// TestMemoryV2ScaleAndResourceBenchmark50Plus 运行 54 个系统级基准场景，
// 量化内存占用、磁盘账本膨胀、L1/L2 相似条目堆积、并发锁竞争与延迟退化，
// 为重新建模与针对性代码重构提供硬数据。
func TestMemoryV2ScaleAndResourceBenchmark50Plus(t *testing.T) {
	ctx := context.Background()
	var results []ScaleScenarioMetrics

	// 组 1（12 场景）：不同条目规模（20, 50, 100, 150, 200, 200+churn）下的内存、磁盘与 2-adic 检索延迟
	scales := []int{20, 50, 100, 150, 180, 200}
	for _, n := range scales {
		for _, mode := range []string{"clean_append", "heavy_revise_3x"} {
			tmp := t.TempDir()
			baseDir := filepath.Join(tmp, ".seelex")

			runtime.GC()
			var mBefore, mAfter runtime.MemStats
			runtime.ReadMemStats(&mBefore)

			// 写入 n 条
			changes := make([]memory.Change, 0, n)
			for i := 0; i < n; i++ {
				id := fmt.Sprintf("m-scale-%04d", i)
				title := fmt.Sprintf("Service %d architecture decision", i)
				body := fmt.Sprintf("Module %d uses PostgreSQL port %d with Go worker pool %d for order pipeline", i, 5400+i, i%8)
				changes = append(changes, memory.Change{
					Action:     memory.ActionAdd,
					ID:         id,
					Kind:       "decision",
					Confidence: memory.ConfidenceObserved,
					Title:      title,
					Body:       body,
					SourceKind: dto.MemorySourceSession,
					LineFrom:   uint64(i*10 + 1),
					LineTo:     uint64(i*10 + 10),
				})
			}
			if _, _, err := memory.ApplyBatchWithCursors(ctx, baseDir, memory.ScopeProject, changes, map[string]uint64{"s1": uint64(n * 10)}); err != nil {
				t.Fatalf("scale %d/%s initial apply: %v", n, mode, err)
			}

			// 若为 heavy_revise_3x，连续执行 3 轮高频局部修订，模拟长周期账本膨胀
			if mode == "heavy_revise_3x" {
				for round := 1; round <= 3; round++ {
					revs := make([]memory.Change, 0, n/2)
					for i := 0; i < n; i += 2 {
						revs = append(revs, memory.Change{
							Action:         memory.ActionUpdate,
							ID:             fmt.Sprintf("m-scale-%04d", i),
							Kind:           "decision",
							Confidence:     memory.ConfidenceObserved,
							Title:          fmt.Sprintf("Service %d architecture decision r%d", i, round),
							Body:           fmt.Sprintf("Module %d upgraded to PostgreSQL 16 port %d revision %d", i, 5400+i, round),
							SourceKind:     dto.MemorySourceSession,
							Revision:       round,
							RevisionReason: "schema_evolution",
						})
					}
					if _, _, err := memory.ApplyBatchWithCursors(ctx, baseDir, memory.ScopeProject, revs, map[string]uint64{"s1": uint64(n*10 + round*100)}); err != nil {
						t.Fatalf("scale %d/%s round %d: %v", n, mode, round, err)
					}
				}
			}

			// 测量 20 次 LoadWithIndex + SearchInRange 延迟
			lats := make([]float64, 0, 20)
			var liveCount int
			for q := 0; q < 20; q++ {
				st := time.Now()
				state, idx, err := memory.LoadWithIndex(baseDir, memory.ScopeProject)
				if err != nil {
					t.Fatalf("LoadWithIndex: %v", err)
				}
				liveCount = len(state.Entries)
				_, _ = idx.SearchInRange(dto.MemoryRangeQuery{
					LineFrom: 1,
					LineTo:   uint64(n * 10),
					Contains: fmt.Sprintf("PostgreSQL %d", 5400+(q%n)),
					Limit:    10,
				})
				lats = append(lats, float64(time.Since(st).Microseconds()))
			}

			runtime.ReadMemStats(&mAfter)
			jb, ib, mb, tb, rows := dirMemoryDiskStats(baseDir, memory.ScopeProject)
			heapDelta := float64(int64(mAfter.HeapAlloc)-int64(mBefore.HeapAlloc)) / 1024.0
			if heapDelta < 0 {
				heapDelta = 0
			}
			results = append(results, ScaleScenarioMetrics{
				Name:            fmt.Sprintf("scale_%d_%s", n, mode),
				Category:        "scale_disk_mem",
				OpsCount:        20,
				LiveEntries:     liveCount,
				TotalLedgerRows: rows,
				LedgerBloatRate: float64(rows) / float64(maxInt(liveCount, 1)),
				DiskBytesTotal:  tb,
				JSONLBytes:      jb,
				IndexBytes:      ib,
				MarkdownBytes:   mb,
				HeapDeltaKB:     heapDelta,
				TotalAllocKB:    float64(mAfter.TotalAlloc-mBefore.TotalAlloc) / 1024.0,
				LatencyP50Us:    percentileFloat64(lats, 0.50),
				LatencyP95Us:    percentileFloat64(lats, 0.95),
				LatencyP99Us:    percentileFloat64(lats, 0.99),
			})
		}
	}

	// 组 2（12 场景）：L1 相似条目堆积压测（不同重复率 0%/30%/60%/80% × 3 轮次 10/30/60）
	// 重点检测：ArbitrateCRUDOps 在模型用新 ID 重复提取相似事实时，是否产生严重 L1 相似条目膨胀！
	dupRates := []float64{0.0, 0.3, 0.6, 0.8}
	turnCounts := []int{10, 30, 60}
	for _, dr := range dupRates {
		for _, turns := range turnCounts {
			tmp := t.TempDir()
			baseDir := filepath.Join(tmp, ".seelex")
			var existing []memory.Entry
			lats := make([]float64, 0, turns)

			for turn := 0; turn < turns; turn++ {
				var op consolidate.CRUDOp
				isDup := dr > 0 && turn > 0 && float64(turn%10)/10.0 < dr
				if isDup {
					baseIdx := turn % maxInt(1, turn/3)
					op = consolidate.CRUDOp{
						Action:     consolidate.OpAdd,
						ID:         fmt.Sprintf("m-dup-turn-%03d", turn), // 新 ID 但语义高度雷同！
						Kind:       "gotcha",
						Confidence: memory.ConfidenceObserved,
						Salience:   0.88,
						Title:      fmt.Sprintf("PowerShell 5.1 command chaining pitfall %d", baseIdx%3),
						Body:       fmt.Sprintf("Windows PowerShell 5.1 does not support && chaining operator; use semicolon and check LASTEXITCODE case %d", baseIdx%3),
						Evidence:   []memory.Evidence{{SessionID: "s-dup", Quote: "PowerShell 5.1 does not support &&"}},
					}
				} else {
					op = consolidate.CRUDOp{
						Action:     consolidate.OpAdd,
						ID:         fmt.Sprintf("m-uniq-turn-%03d", turn),
						Kind:       "fact",
						Confidence: memory.ConfidenceObserved,
						Salience:   0.88,
						Title:      fmt.Sprintf("Unique component %d telemetry endpoint", turn),
						Body:       fmt.Sprintf("Component alpha-%d exposes metrics on grpc port %d with TLS profile v%d", turn, 9000+turn, turn%5),
						Evidence:   []memory.Evidence{{SessionID: "s-dup", Quote: fmt.Sprintf("Component alpha-%d", turn)}},
					}
				}

				st := time.Now()
				plan := consolidate.ArbitrateCRUDOps([]consolidate.CRUDOp{op}, existing, nil, consolidate.ArbiterContext{
					Scope:           memory.ScopeProject,
					ProjectID:       "p-dup",
					SessionID:       "s-dup",
					ConsolidationID: fmt.Sprintf("c-%d", turn),
					SourceKind:      dto.MemorySourceSession,
					SourceRef:       dto.MemorySourceRef{SessionID: "s-dup", EventFrom: uint64(turn * 5), EventTo: uint64((turn + 1) * 5)},
					Now:             time.Now().UTC(),
					CapacityCap:     memory.MaxEntries,
					ACTRDecay:       0.5,
				}, nil)
				if len(plan.Changes) > 0 {
					_, _, _ = memory.ApplyBatchWithCursors(ctx, baseDir, memory.ScopeProject, plan.Changes, map[string]uint64{"s-dup": uint64((turn + 1) * 5)})
					stLoaded, _ := memory.Load(baseDir, memory.ScopeProject)
					existing = stLoaded.Entries
				}
				lats = append(lats, float64(time.Since(st).Microseconds()))
			}

			jb, ib, mb, tb, rows := dirMemoryDiskStats(baseDir, memory.ScopeProject)
			nearDups := countNearDuplicatePairs(existing, 0.80)
			results = append(results, ScaleScenarioMetrics{
				Name:            fmt.Sprintf("l1_dup_rate%.0f_t%d", dr*100, turns),
				Category:        "l1_similarity_bloat",
				OpsCount:        turns,
				LiveEntries:     len(existing),
				TotalLedgerRows: rows,
				LedgerBloatRate: float64(rows) / float64(maxInt(len(existing), 1)),
				DiskBytesTotal:  tb,
				JSONLBytes:      jb,
				IndexBytes:      ib,
				MarkdownBytes:   mb,
				NearDupPairs:    nearDups,
				NearDupRatio:    float64(nearDups) / float64(maxInt(len(existing), 1)),
				LatencyP50Us:    percentileFloat64(lats, 0.50),
				LatencyP95Us:    percentileFloat64(lats, 0.95),
				LatencyP99Us:    percentileFloat64(lats, 0.99),
			})
		}
	}

	// 组 3（10 场景）：L2 Global FIFO + MinHash 高频同义轰炸（20..200 次升格请求）
	for _, batch := range []int{20, 40, 60, 80, 100, 120, 140, 160, 180, 200} {
		tmp := t.TempDir()
		baseDir := filepath.Join(tmp, ".seelex")
		q := consolidate.NewGlobalFIFOQueue(baseDir, consolidate.DefaultLedgerAdapter{}, nil, dto.DefaultMemoryConsolidationConfig(), nil)
		lats := make([]float64, 0, batch)
		for i := 0; i < batch; i++ {
			topic := i % 10 // 10 个核心通用规律被跨项目反复升格
			cand := consolidate.PromotionCandidate{
				ID:         fmt.Sprintf("g-topic-%d-%d", topic, i),
				Kind:       "gotcha",
				Confidence: memory.ConfidenceObserved,
				Salience:   0.9,
				Title:      fmt.Sprintf("Global toolchain gotcha topic %d", topic),
				Body:       fmt.Sprintf("Always run gofmt and go vet before committing package group %d on Windows PowerShell", topic),
				SourceRef:  fmt.Sprintf("project:p%d:m-%d", i%5, i),
				ProjectID:  fmt.Sprintf("p%d", i%5),
				SessionID:  fmt.Sprintf("s%d", i),
			}
			st := time.Now()
			_, _ = q.ProcessOne(ctx, cand)
			lats = append(lats, float64(time.Since(st).Microseconds()))
		}
		state, _ := memory.Load(baseDir, memory.ScopeGlobal)
		jb, ib, mb, tb, rows := dirMemoryDiskStats(baseDir, memory.ScopeGlobal)
		nearDups := countNearDuplicatePairs(state.Entries, 0.80)
		results = append(results, ScaleScenarioMetrics{
			Name:            fmt.Sprintf("l2_fifo_flood_%d", batch),
			Category:        "l2_dedupe_scale",
			OpsCount:        batch,
			LiveEntries:     len(state.Entries),
			TotalLedgerRows: rows,
			LedgerBloatRate: float64(rows) / float64(maxInt(len(state.Entries), 1)),
			DiskBytesTotal:  tb,
			JSONLBytes:      jb,
			IndexBytes:      ib,
			MarkdownBytes:   mb,
			NearDupPairs:    nearDups,
			NearDupRatio:    float64(nearDups) / float64(maxInt(len(state.Entries), 1)),
			LatencyP50Us:    percentileFloat64(lats, 0.50),
			LatencyP95Us:    percentileFloat64(lats, 0.95),
			LatencyP99Us:    percentileFloat64(lats, 0.99),
		})
	}

	// 组 4（10 场景）：多协程并发 OS 文件锁压测（1, 2, 4, 8, 16 并发 × 2 负载）
	for _, workers := range []int{1, 2, 4, 8, 16} {
		for _, opsPerWorker := range []int{5, 10} {
			tmp := t.TempDir()
			baseDir := filepath.Join(tmp, ".seelex")
			var mu sync.Mutex
			lats := make([]float64, 0, workers*opsPerWorker)
			var wg sync.WaitGroup
			for w := 0; w < workers; w++ {
				wg.Add(1)
				go func(wid int) {
					defer wg.Done()
					for k := 0; k < opsPerWorker; k++ {
						st := time.Now()
						_, _, err := memory.ApplyBatchWithCursors(ctx, baseDir, memory.ScopeProject, []memory.Change{{
							Action:     memory.ActionAdd,
							ID:         fmt.Sprintf("m-conc-w%d-k%d", wid, k),
							Kind:       "fact",
							Confidence: memory.ConfidenceObserved,
							Title:      fmt.Sprintf("Worker %d fact %d", wid, k),
							Body:       fmt.Sprintf("Concurrent write verification worker %d step %d", wid, k),
							SourceKind: dto.MemorySourceSession,
						}}, map[string]uint64{fmt.Sprintf("s-%d", wid): uint64(k + 1)})
						if err != nil {
							t.Errorf("concurrent write failed: %v", err)
						}
						d := float64(time.Since(st).Microseconds())
						mu.Lock()
						lats = append(lats, d)
						mu.Unlock()
					}
				}(w)
			}
			wg.Wait()
			state, _ := memory.Load(baseDir, memory.ScopeProject)
			jb, ib, mb, tb, rows := dirMemoryDiskStats(baseDir, memory.ScopeProject)
			results = append(results, ScaleScenarioMetrics{
				Name:            fmt.Sprintf("conc_w%d_ops%d", workers, opsPerWorker),
				Category:        "concurrency_lock",
				OpsCount:        workers * opsPerWorker,
				LiveEntries:     len(state.Entries),
				TotalLedgerRows: rows,
				LedgerBloatRate: float64(rows) / float64(maxInt(len(state.Entries), 1)),
				DiskBytesTotal:  tb,
				JSONLBytes:      jb,
				IndexBytes:      ib,
				MarkdownBytes:   mb,
				LatencyP50Us:    percentileFloat64(lats, 0.50),
				LatencyP95Us:    percentileFloat64(lats, 0.95),
				LatencyP99Us:    percentileFloat64(lats, 0.99),
			})
		}
	}

	// 组 5（10 场景）：EDF×cμ 优先队列 + AoI 合并在高并发排队（50..500 任务）下的微秒级吞吐与内存
	for _, nTasks := range []int{50, 100, 150, 200, 250, 300, 350, 400, 450, 500} {
		q := consolidate.NewEDFTaskQueue()
		now := time.Now().UTC()
		runtime.GC()
		var mBefore, mAfter runtime.MemStats
		runtime.ReadMemStats(&mBefore)
		lats := make([]float64, 0, nTasks)
		for i := 0; i < nTasks; i++ {
			st := time.Now()
			q.Enqueue(consolidate.ConsolidationTask{
				ProjectID:     "p-edf",
				SessionID:     fmt.Sprintf("s-%d", i%50), // 触发大量 AoI 合并
				RightLine:     uint64(i + 1),
				TokenEstimate: 1000 + (i%20)*3000,
				ExpireAt:      now.Add(time.Duration(30+i%250) * time.Second),
			}, now)
			lats = append(lats, float64(time.Since(st).Microseconds()))
		}
		popped := 0
		for {
			if _, ok := q.Pop(now); !ok {
				break
			}
			popped++
		}
		runtime.ReadMemStats(&mAfter)
		results = append(results, ScaleScenarioMetrics{
			Name:         fmt.Sprintf("edf_aoi_n%d", nTasks),
			Category:     "edf_queue_scale",
			OpsCount:     nTasks,
			LiveEntries:  popped,
			TotalAllocKB: float64(mAfter.TotalAlloc-mBefore.TotalAlloc) / 1024.0,
			LatencyP50Us: percentileFloat64(lats, 0.50),
			LatencyP95Us: percentileFloat64(lats, 0.95),
			LatencyP99Us: percentileFloat64(lats, 0.99),
		})
	}

	// 输出完整的 54 场景量化报告
	var b strings.Builder
	fmt.Fprintf(&b, "\n# Seelex Memory v2 54-Scenario Scale & Resource Benchmark\n\n")
	fmt.Fprintf(&b, "| # | Scenario | Category | Live | LedgerRows | Bloat | Disk(KB) | NearDups | Alloc(KB) | P50(us) | P95(us) | P99(us) |\n")
	fmt.Fprintf(&b, "|---:|---|---|---:|---:|---:|---:|---:|---:|---:|---:|---:|\n")
	for i, r := range results {
		fmt.Fprintf(&b, "| %d | `%s` | %s | %d | %d | %.2fx | %.1f | %d | %.1f | %.0f | %.0f | %.0f |\n",
			i+1, r.Name, r.Category, r.LiveEntries, r.TotalLedgerRows, r.LedgerBloatRate,
			float64(r.DiskBytesTotal)/1024.0, r.NearDupPairs, r.TotalAllocKB,
			r.LatencyP50Us, r.LatencyP95Us, r.LatencyP99Us)
	}
	t.Log(b.String())

	if len(results) < 50 {
		t.Fatalf("expected >= 50 benchmark scenarios, got %d", len(results))
	}
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}
