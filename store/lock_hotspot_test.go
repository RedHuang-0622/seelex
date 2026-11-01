package store

// 锁热点验收测试（2026-09-09 分析落盘；2026-09-10 由 redprobe 文件转常规）。
//
//  1. TestProbeNoHistoryCacheWritten：v8 JSON 布局不再产生 history.json
//     （D9/S11：H1 的持柄场景随文件退役消除）；
//  2. TestCommitNotBlockedByFullHistoryRead：一次全量历史读不得让提交多等
//     超过预算（H2/H3：pprof 里 66% 的锁等待是**写者在等读者**）。
//
// 两条都是常规测试（不带 build tag），随 `go test ./store` 一起跑。
// H2 的结构性判据在 message_read_lock_test.go
// （TestMessageReadDecodeOutsideWriterLock）——本文件的第 2 条是同一根因的
// 时序面验收。

import (
	"fmt"
	"io/fs"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// errorsIsSkipAll 兼容 filepath.SkipAll 被包成 error 返回的调用姿势。
func errorsIsSkipAll(err error) bool {
	return err != nil && strings.Contains(err.Error(), "skip all")
}

// newLockProfileRouter 打开一个指向 tempdir 的 router（锁热点测试专用）。
func newLockProfileRouter(t *testing.T, root string) *Router {
	t.Helper()
	router, err := NewRouter(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = router.Close() })
	return router
}

// signalFirstPublishedRead 把"读者已走到解码边界"变成确定性前提：返回的
// entered 在第一个读者即将解码时关闭（不阻塞读者）。
//
// 旧版本用 `time.Sleep(5ms)` 赌读者先进入临界区。实测这个赌注会输：读者的
// 前置工作（取 head、枚举分片）就够把提交放过去，于是即使把解码放回写者锁内，
// 只靠 sleep 的版本依然"绿"——假绿。改成事件同步后，读者是否持锁不再取决于
// 调度运气：读者已在解码时发起提交，独占读必然把提交挡在后面。
func signalFirstPublishedRead(t *testing.T) <-chan struct{} {
	t.Helper()
	entered := make(chan struct{})
	var once sync.Once
	publishedReadHook = func() { once.Do(func() { close(entered) }) }
	t.Cleanup(func() { publishedReadHook = nil })
	return entered
}

// TestProbeNoHistoryCacheWritten 断言 v8 JSON 布局的完整提交不再产生
// history.json（S11：provider 缓存文件已退役；正文事实源 = message 事件行）。
// 回归面：T-DP-02 的局部断言。
func TestProbeNoHistoryCacheWritten(t *testing.T) {
	root := t.TempDir()
	router := newLockProfileRouter(t, root)
	const projectID, sessionID = "lock-project", "sess-history"

	if err := router.SaveCommitWorkspace(projectID, sessionID, Commit{
		Events: []Event{{Seq: 1, Role: "user", Content: "seed", MessageID: "seed"}},
	}); err != nil {
		t.Fatal(err)
	}
	found := ""
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !entry.IsDir() && filepath.Base(path) == "history.json" {
			found = path
			return filepath.SkipAll
		}
		return nil
	})
	if err != nil && !errorsIsSkipAll(err) {
		t.Fatal(err)
	}
	if found != "" {
		t.Fatalf("history.json 复活: %s", found)
	}
}

// TestCommitNotBlockedByFullHistoryRead 断言"提交不被一次全量历史读长时间挡住"。
//
// 判据用"相对同轮无竞争基线的增量"，不用绝对耗时：绝对提交耗时由分片数量
// 决定（读侧修好后依然存在的写侧成本），只有增量才是读者独占造成的等待。
//
// 2026-11-05 口径修正（阈值不动，仍 30ms）——原实现是"3 次基线取中位 vs 1 次
// 并发提交"的单次对比，实测该口径不可信：`-race` 下同一测量连跑 20 次得到
// baseline 中位 36.0ms / p90 78.0ms / max 108.3ms（抖动 5 倍），单次 extra 从
// −65.8ms 摆到 +84.7ms、中位 −12.4ms（负值 = 并发提交反而更快）、p90 35.4ms
// ——信噪比 < 1，"一次对比"的结论由噪声决定。现在改为：
//  1. warmup（提交成本随 head/分片体积单调增长，前几次读数天然偏慢，不计入）；
//  2. 每轮"读前基线 + 并发提交 + 读后基线"，基线取两者**较小值**（抵消 head
//     增长带来的漂移，且宁可低估基线——判据偏严不偏松）；
//  3. 连跑 5 轮，判据落在**中位数**上：单轮的 GC/IO 毛刺不能左右结论，而
//     "读者持锁"这类真回归每轮都中，中位数照样越线。
//
// 结构性判据（写者不得排在锁内解码的读者后面）在 message_read_lock_test.go，
// 不依赖任何耗时；本条只管"额外等待的量级"。
func TestCommitNotBlockedByFullHistoryRead(t *testing.T) {
	const (
		projectID   = "lock-project"
		sessionID   = "sess-big"
		rows        = 1500
		batch       = 100
		payload     = 8 * 1024
		extraBudget = 30 * time.Millisecond
		absoluteCap = 500 * time.Millisecond
		warmupRuns  = 3
		rounds      = 5
	)
	root := t.TempDir()
	router := newLockProfileRouter(t, root)

	pad := strings.Repeat("x", payload)
	commit := func(seq uint64, content string) time.Duration {
		begin := time.Now()
		err := router.SaveCommitWorkspace(projectID, sessionID, Commit{Events: []Event{
			{Seq: seq, Role: "user", Content: content, CreatedAt: time.Now().UTC(), TokenCount: 1},
		}})
		if err != nil {
			t.Fatal(err)
		}
		return time.Since(begin)
	}

	for start := 0; start < rows; start += batch {
		events := make([]Event, 0, batch)
		for index := start; index < start+batch; index++ {
			events = append(events, Event{
				Seq: uint64(index + 1), Role: "user",
				Content:   fmt.Sprintf("row-%d-%s", index, pad),
				CreatedAt: time.Now().UTC(), TokenCount: payload / 4,
			})
		}
		if err := router.SaveCommitWorkspace(projectID, sessionID, Commit{Events: events}); err != nil {
			t.Fatal(err)
		}
	}

	// warmup：前几次提交要走冷页缓存/冷 race 运行时，读数天然偏慢，不计入。
	seq := uint64(rows)
	for index := 0; index < warmupRuns; index++ {
		seq++
		_ = commit(seq, "warmup")
	}

	extras := make([]time.Duration, 0, rounds)
	latencies := make([]time.Duration, 0, rounds)
	for round := 0; round < rounds; round++ {
		// 读前基线（无竞争）。
		seq++
		baselineBefore := commit(seq, "baseline")

		// 读者已在解码（钩子事件），此时发起提交：读者若还占着 messageMu，
		// 提交就必须等它把全量历史解码完。
		entered := signalFirstPublishedRead(t)
		readerDone := make(chan error, 1)
		go func() {
			_, _, err := router.LoadRangeWorkspace(projectID, sessionID, 0, 0)
			readerDone <- err
		}()
		select {
		case <-entered:
		case <-time.After(30 * time.Second):
			t.Fatal("读者未进入解码：publishedReadHook 未被调用")
		}

		seq++
		latency := commit(seq, "contended")
		if err := <-readerDone; err != nil {
			t.Fatal(err)
		}

		// 读后基线（无竞争）：与并发提交同一时刻的缓存温度，用来抵消
		// "head 随提交单调长大"的漂移。取两者较小值 = 宁可低估基线。
		seq++
		baselineAfter := commit(seq, "baseline")
		baseline := min(baselineBefore, baselineAfter)

		extra := latency - baseline
		extras = append(extras, extra)
		latencies = append(latencies, latency)
		t.Logf("第 %d 轮：裸基线 %v / 并发提交 %v / 额外等待 %v", round+1, baseline, latency, extra)
	}

	sorted := slices.Clone(extras)
	slices.Sort(sorted)
	median := sorted[len(sorted)/2]
	t.Logf("逐轮额外等待 %v；中位=%v（预算 %v）", extras, median, extraBudget)
	for _, latency := range latencies {
		if latency > absoluteCap {
			t.Fatalf("提交绝对耗时 %v 超过兜底上限 %v（逐轮 %v）", latency, absoluteCap, latencies)
		}
	}
	if median > extraBudget {
		t.Fatalf("RED: 全量历史读让提交多等（中位）%v，超过预算 %v；逐轮增量 %v",
			median, extraBudget, extras)
	}
}
