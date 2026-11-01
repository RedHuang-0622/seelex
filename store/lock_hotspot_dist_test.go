//go:build lockdist

package store

// 分布探针（**不是判据**，只打印数字）：把 TestCommitNotBlockedByFullHistoryRead
// 的"3 次基线取中位 vs 1 次并发提交"旧口径重复 N 次，给出 baseline / latency /
// extra 的分布。
//
// 用途：复核"单次对比"这个口径为什么不可信（2026-11-05 用它得到 baseline
// 中位 36.0ms / p90 78.0ms / max 108.3ms、extra 中位 −12.4ms / p90 35.4ms /
// max 84.7ms，见 docs/2026-11-02-driver-remote-ports/
// p4-lock-hotspot-measurement-caliber.md）。改口径之后想再验一次新的抖动结构，
// 也应该在这里加对应用例，而不是把它塞进判据。
//
//	go test -tags lockdist ./store -run TestDistCommitVsFullRead -race -v
//
// 本文件不参与常规构建（build tag）。

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestDistCommitVsFullRead(t *testing.T) {
	const (
		projectID  = "dist-project"
		sessionID  = "dist-sess"
		rows       = 1500
		batch      = 100
		payload    = 8 * 1024
		iterations = 20
	)
	root := t.TempDir()
	router := newLockProfileRouter(t, root)

	pad := strings.Repeat("x", payload)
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

	seq := uint64(rows)
	// warmup：让页缓存/allocator/race 运行时先热起来，不计入分布。
	for index := 0; index < 5; index++ {
		seq++
		_ = commit(seq, "warmup")
	}

	baselines := make([]time.Duration, 0, iterations)
	latencies := make([]time.Duration, 0, iterations)
	extras := make([]time.Duration, 0, iterations)

	for index := 0; index < iterations; index++ {
		samples := make([]time.Duration, 3)
		for sample := range samples {
			seq++
			samples[sample] = commit(seq, "baseline")
		}
		slices.Sort(samples)
		baseline := samples[len(samples)/2]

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

		extra := latency - baseline
		baselines = append(baselines, baseline)
		latencies = append(latencies, latency)
		extras = append(extras, extra)
		fmt.Printf("DISTROW iter=%02d baseline=%.4fms latency=%.4fms extra=%+.4fms\n",
			index+1, float64(baseline)/float64(time.Millisecond),
			float64(latency)/float64(time.Millisecond),
			float64(extra)/float64(time.Millisecond))
	}

	stat := func(name string, values []time.Duration) {
		sorted := slices.Clone(values)
		slices.Sort(sorted)
		median := sorted[len(sorted)/2]
		// p90（nearest-rank）
		rank := (90*len(sorted) + 99) / 100
		if rank < 1 {
			rank = 1
		}
		p90 := sorted[rank-1]
		fmt.Printf("DISTSTAT %s median=%.4fms p90=%.4fms min=%.4fms max=%.4fms\n",
			name, float64(median)/float64(time.Millisecond), float64(p90)/float64(time.Millisecond),
			float64(sorted[0])/float64(time.Millisecond), float64(sorted[len(sorted)-1])/float64(time.Millisecond))
	}
	stat("baseline", baselines)
	stat("latency", latencies)
	stat("extra", extras)
}
