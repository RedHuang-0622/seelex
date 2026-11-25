package registry

// job_range.go —— `bg_manage(op=fetch)` 的**区间读**面（P3）。
//
// 为什么需要它与既有的 fetch 并存：既有 fetch 是**消费式增量**（`advanceTail` 推游标、
// 取过的字节不再给），这对"看看它现在跑到哪"是对的；但主 agent 想**完整读回**一份产出
// （例如子代理那 20KB 正文）时，消费式读三件事都做不到：读不全、读了就没、也没法只取中段。
//
// 两套语义互斥且不互相干扰：
//   - 给 `offset` / `max_bytes` / `full` = 区间读（本文件，**不动游标**）；
//   - 什么都不给 = 消费式增量（老路径，逐字节不变）。

import (
	"context"
	"fmt"
	"io"
	"os"
	"unicode/utf8"

	"github.com/RedHuang-0622/seelex/contract/dto"
)

// asyncRangeBudget 是单次区间读的缺省字节上限（未给 max_bytes 时）。
//
// 取 64KiB：一次正常答复（含工具回执）装得下，又不至于让模型一次抽走整份日志把上下文灌满。
// 模型要更多就翻页（回执里有 next_offset / has_more），或显式给更大的 max_bytes。
const asyncRangeBudget = 64 << 10

// FetchRange 按区间读一份作业产出（不推进消费游标）。
//
// 与 `Fetch` 的分工见文件头。身份校验与 Fetch 同源：句柄必须属于**本次调用的会话**，
// 否则一律拒绝（跨会话读别人的产出是越权，不是便利）。
func (m *jobManager) FetchRange(ctx context.Context, sessionID string, handle JobHandle) ([]byte, error) {
	run, ok := m.router.async.snapshot(handle.Handle)
	if !ok {
		if state, retired := m.router.async.retiredState(handle.Handle); retired {
			return nil, fmt.Errorf(
				"bg_manage: 句柄 %q 已销项（终态 %s）；销项之后的产出请在销项前读回", handle.Handle, state)
		}
		return nil, fmt.Errorf("bg_manage: 未知句柄 %q（句柄只在本次会话的登记表里有效）", handle.Handle)
	}
	if run.sessionID != sessionID {
		return nil, fmt.Errorf("bg_manage: 句柄 %q 不属于本会话", handle.Handle)
	}
	path := run.logPath
	if path == "" {
		return nil, fmt.Errorf("bg_manage: 句柄 %q 没有产出文件（这类作业不落文件）", handle.Handle)
	}

	info, err := os.Stat(path)
	if err != nil {
		return nil, fmt.Errorf("bg_manage: 读产出文件失败: %w", err)
	}
	total := info.Size()
	offset := handle.Offset
	if handle.Full {
		offset = 0
	}
	if offset < 0 {
		offset = 0
	}
	if offset > total {
		// 越过尾不算错：回执如实说"没有更多"，调用方据此收手而不是重试。
		offset = total
	}
	limit := handle.MaxBytes
	if limit <= 0 {
		limit = asyncRangeBudget
	}
	want := total - offset
	if want > limit {
		want = limit
	}
	text, err := readFileRange(path, offset, want)
	if err != nil {
		return nil, fmt.Errorf("bg_manage: 读产出区间失败: %w", err)
	}
	next := offset + int64(len(text))
	status, hint := asyncStatusForRun(run)
	if next < total {
		hint = fmt.Sprintf("以上是第 %d..%d 字节（共 %d）；还有 %d 字节，带 offset=%d 继续读",
			offset, next, total, total-next, next)
	} else {
		hint = fmt.Sprintf("以上是第 %d..%d 字节（共 %d，已到末尾）；区间读不推进消费游标，"+
			"op=fetch 不带 offset 仍是增量语义", offset, next, total)
	}
	execution := (*dto.ExecutionSummary)(nil)
	if run.execSummary.Provider != "" {
		cloned := run.execSummary
		execution = &cloned
	}
	payload := asyncPayload{
		Status:     status,
		Handle:     run.handle,
		Kind:       run.kind,
		State:      run.state,
		ExitCode:   run.exit,
		LogPath:    path,
		Output:     text,
		Summary:    run.summary,
		Hint:       hint,
		Execution:  execution,
		OutputRef:  path,
		Offset:     offset,
		NextOffset: next,
		TotalBytes: total,
		HasMore:    next < total,
	}
	return encodeAsync(payload)
}

// asyncStatusForRun 与 polledPayload 的 status 词表同一份（区间读不新造词）。
func asyncStatusForRun(run asyncRun) (string, string) {
	if run.state == asyncStateRunning {
		return "progress", ""
	}
	return "finished", ""
}

// readFileRange 读 [offset, offset+length)，并把末尾**回退到完整的 UTF-8 字符边界**。
//
// 为什么必须回退：页是按字节切的，切点落在多字节字符中间时，这一页的末尾就是半个汉字。
// 半个字符一旦经过 JSON（工具回执就是 JSON）会被替换成 U+FFFD，于是"读回来 8192 字节"
// 变成 8196 字节——分页拼回的正文在每页接缝处都多出几个乱码字符，而总量对不上更会让
// 调用方永远读不完（next_offset 与回执长度不再自洽）。
//
// 回退的代价是每页最多少 3 字节，下一段（next_offset）从边界接着读，**不丢不重**。
func readFileRange(path string, offset, length int64) (string, error) {
	if length <= 0 {
		return "", nil
	}
	file, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer func() { _ = file.Close() }()
	if _, err := file.Seek(offset, io.SeekStart); err != nil {
		return "", err
	}
	buf := make([]byte, length)
	read, err := io.ReadFull(file, buf)
	if err != nil && err != io.ErrUnexpectedEOF && err != io.EOF {
		return "", err
	}
	chunk := buf[:read]
	// 只有当"后面还有内容"时才需要回退：读到最后一段时，文件本身已经是合法边界。
	if info, statErr := file.Stat(); statErr == nil && offset+int64(read) < info.Size() {
		cut := len(chunk)
		for i := 0; i < utf8.UTFMax && cut > 0; i++ {
			r, size := utf8.DecodeLastRune(chunk[:cut])
			if r != utf8.RuneError || size > 1 {
				break
			}
			cut--
		}
		chunk = chunk[:cut]
	}
	return string(chunk), nil
}
