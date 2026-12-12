package registry

// job_range_test.go —— P3「分页读回」的判据。
//
// 钉三件事：
//  1. 一份**超过单次预算**的产出能被分段读完，且各段**首尾相接、无缝无重**（拼回长度
//     等于回执报的 total_bytes，末页 has_more=false 且 next_offset=total）；
//  2. 边界（起点越过尾部）给出可判断的 has_more/next_offset，而不是报错；
//  3. 区间读**不推进消费游标**——读完之后再走老 fetch，仍按原游标给增量（两套语义
//     互不污染）。
//
// 刻意**不**在这里断言"文件内容里逐字含我写入的正文"：子代理作业的产出文件由运行体系
// 边跑边写（收口时还会补一行摘要），那是写入面的契约（P1 的 sessiond 落盘用例管它），
// 不是分页算术的判据。这里的判据只关于"读的是哪一段、下一段从哪开始"。

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/RedHuang-0622/seelex/contract/dto"
)

func TestFetchRangeReadsWholeOutputInPages(t *testing.T) {
	router := asyncTestRouter(t, true)
	ctx := asyncTestCtx(t.TempDir(), "sess-range")

	handle := addTestJob(t, router, "sess-range", "long audit")
	if err := router.async.appendNote(handle, strings.Repeat("作业正文片段-", 3000)); err != nil {
		t.Fatalf("appendNote: %v", err)
	}
	if !completeTestJob(router, handle, dto.AsyncStateDone) {
		t.Fatal("completeTestJob 没能合成终态")
	}

	manager := &jobManager{router: router}
	const pageSize = 8 << 10
	var (
		rebuilt    strings.Builder
		offset     int64
		totalBytes int64
		pages      int
	)
	for {
		raw, err := manager.FetchRange(ctx, "sess-range", JobHandle{
			Handle: handle, HasOffset: true, Offset: offset, MaxBytes: pageSize,
		})
		if err != nil {
			t.Fatalf("FetchRange(offset=%d): %v", offset, err)
		}
		var page asyncPayload
		if err := json.Unmarshal(raw, &page); err != nil {
			t.Fatal(err)
		}
		if page.Offset != offset {
			t.Fatalf("回执 offset = %d, want %d（回执必须说清读的是哪一段）", page.Offset, offset)
		}
		if totalBytes != 0 && page.TotalBytes != totalBytes {
			t.Fatalf("total_bytes 在同一份文件上漂了：%d → %d", totalBytes, page.TotalBytes)
		}
		totalBytes = page.TotalBytes
		if page.NextOffset != page.Offset+int64(len(page.Output)) {
			t.Fatalf("next_offset 与本次读出长度不符：offset=%d len=%d next=%d",
				page.Offset, len(page.Output), page.NextOffset)
		}
		if page.HasMore && len(page.Output) == 0 {
			// 还有没读的却给 0 字节 = 调用方会原地打转。
			t.Fatalf("has_more=true 但这一段是空的（offset=%d）", offset)
		}
		rebuilt.WriteString(page.Output)
		pages++
		if !page.HasMore {
			if page.NextOffset != page.TotalBytes {
				t.Fatalf("没更多了但 next_offset=%d != total_bytes=%d", page.NextOffset, page.TotalBytes)
			}
			break
		}
		if page.NextOffset <= offset {
			t.Fatalf("has_more=true 但 next_offset 没前进（offset=%d next=%d）", offset, page.NextOffset)
		}
		offset = page.NextOffset
	}
	if pages < 2 {
		t.Fatalf("正文却只用 %d 页读完（分页没生效？）", pages)
	}
	if int64(rebuilt.Len()) != totalBytes {
		t.Fatalf("分页拼回 %d 字节，回执报 total_bytes=%d（有跳段或重复段）", rebuilt.Len(), totalBytes)
	}
}

func TestFetchRangeHandlesEdgesAndKeepsCursor(t *testing.T) {
	router := asyncTestRouter(t, true)
	ctx := asyncTestCtx(t.TempDir(), "sess-range2")

	handle := addTestJob(t, router, "sess-range2", "short")
	body := "第一段\n第二段\n"
	if err := router.async.appendNote(handle, body); err != nil {
		t.Fatalf("appendNote: %v", err)
	}
	if !completeTestJob(router, handle, dto.AsyncStateDone) {
		t.Fatal("completeTestJob 没能合成终态")
	}
	manager := &jobManager{router: router}

	// 起点越过尾部：如实说"没有更多"，不报错（否则调用方会重试）。
	tail, err := manager.FetchRange(ctx, "sess-range2", JobHandle{
		Handle: handle, HasOffset: true, Offset: 1 << 20,
	})
	if err != nil {
		t.Fatalf("越尾读取不该报错: %v", err)
	}
	var tailPage asyncPayload
	if err := json.Unmarshal(tail, &tailPage); err != nil {
		t.Fatal(err)
	}
	if tailPage.Output != "" || tailPage.HasMore {
		t.Fatalf("越尾读取 = %+v, want 空且 has_more=false", tailPage)
	}

	// 区间读不推进消费游标：紧接着的老 fetch 仍从**开头**给整份正文。
	fetched, err := manager.Fetch(ctx, JobHandle{Handle: handle})
	if err != nil {
		t.Fatalf("区间读之后的老 fetch 失败: %v", err)
	}
	var page asyncPayload
	if err := json.Unmarshal(fetched, &page); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(page.Output, body) {
		t.Fatalf("区间读动了消费游标：老 fetch 拿到 %q, want 含 %q", page.Output, body)
	}
}

// addTestJob 登记一条进程内作业（测试用；不再依赖已删除的子代理作业入口）。
func addTestJob(t *testing.T, router *Router, sessionID, title string) string {
	t.Helper()
	run, _, err := router.async.beginJob(JobSpec{
		Kind: JobKindInline, SessionID: sessionID, Command: title, Title: title,
	})
	if err != nil {
		t.Fatalf("beginJob: %v", err)
	}
	return run.handle
}

// completeTestJob 合成终态（测试用；与执行体被动 done 同一迁移）。
func completeTestJob(router *Router, handle string, state dto.AsyncState) bool {
	snapshot, ok := router.async.snapshot(handle)
	if !ok || snapshot.state != asyncStateRunning {
		return false
	}
	switch state {
	case dto.AsyncStateDone:
		router.async.finish(handle, 0)
	case dto.AsyncStateFailed:
		router.async.finish(handle, 1)
	case dto.AsyncStateKilled:
		router.async.markKilled(handle)
		router.async.finish(handle, asyncKilledExit)
	default:
		return false
	}
	return true
}
