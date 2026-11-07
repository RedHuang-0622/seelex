package server

import (
	"context"
	"fmt"
	"testing"
	"time"

	apphub "github.com/RedHuang-0622/seelex/application/hub"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
)

// 本文件是 wi-p4-driver-read 的板侧判据：
//   - session.snapshot 的条数 = 板子的窗口口径（limits.history_window → Options.HistoryWindow）；
//   - session.history 连续翻 3 页：相邻页重叠 >=1 行、无跳页无空洞；
//   - 没有装配只读端口时**显式**回 METHOD_NOT_IMPLEMENTED（不回空页）；
//   - interaction.answer 真的转给宿主（host.resolve 出线），且错误码与既有审批语义一致。

// fakeReads 是 `apphub.SessionReads` 的测试实现：语义照端口契约写
// （含接缝行 / before_seq=0 = tail），这样板侧判据打在真实语义上。
type fakeReads struct {
	rows    []contracthub.ConversationRow // 升序
	total   int
	seqOf   map[uint64]int
	lastLim int
	// view 是宿主视图（protocol.Snapshot 的 JSON）测试桩：nil = 老宿主没带视图。
	view []byte
}

func newFakeReads(count int) *fakeReads {
	reads := &fakeReads{total: count, seqOf: make(map[uint64]int, count)}
	for index := 0; index < count; index++ {
		seq := uint64(index + 1)
		reads.rows = append(reads.rows, contracthub.ConversationRow{
			RowSeq: seq, RowID: fmt.Sprintf("row-%d", seq), Role: "user",
			Content: fmt.Sprintf("第 %d 行", seq),
		})
		reads.seqOf[seq] = index
	}
	return reads
}

func (f *fakeReads) Snapshot(_ context.Context, sessionID string, limit int) (apphub.SessionContent, error) {
	if len(f.rows) == 0 {
		return apphub.SessionContent{}, apphub.ErrSessionNotFound
	}
	f.lastLim = limit
	from := len(f.rows) - limit
	if from < 0 {
		from = 0
	}
	return apphub.SessionContent{
		SessionID: sessionID, Limit: limit, WindowSize: limit,
		Rows:    append([]contracthub.ConversationRow(nil), f.rows[from:]...),
		HasMore: from > 0, SeamFound: false,
		View: f.view,
	}, nil
}

func (f *fakeReads) History(_ context.Context, sessionID string, beforeSeq uint64, limit int) (apphub.SessionContent, error) {
	if len(f.rows) == 0 {
		return apphub.SessionContent{}, apphub.ErrSessionNotFound
	}
	f.lastLim = limit
	// tail 或接缝行存在：一页 = (to-limit, to]，**含 to**。
	to := len(f.rows) - 1
	seamFound := false
	if beforeSeq > 0 {
		index, ok := f.seqOf[beforeSeq]
		if !ok {
			return apphub.SessionContent{}, apphub.ErrSessionNotFound
		}
		to, seamFound = index, true
	}
	from := to - limit + 1
	if from < 0 {
		from = 0
	}
	return apphub.SessionContent{
		SessionID: sessionID, Limit: limit, WindowSize: limit,
		Rows:    append([]contracthub.ConversationRow(nil), f.rows[from:to+1]...),
		HasMore: from > 0, SeamFound: seamFound,
	}, nil
}

func (f *fakeReads) Events(_ context.Context, sessionID string, afterSeq uint64, limit int, kinds []string) (contracthub.SessionEventsResult, error) {
	result := contracthub.SessionEventsResult{SessionID: sessionID, NextAfterSeq: afterSeq}
	for index := range f.rows {
		seq := uint64(index + 1)
		if seq <= afterSeq {
			continue
		}
		if len(result.Events) >= limit {
			result.HasMore = true
			break
		}
		result.Events = append(result.Events, contracthub.SessionEventRow{
			SourceSeq: seq, Kind: "user_input",
			Payload: []byte(fmt.Sprintf(`{"seq":%d}`, seq)),
		})
		result.NextAfterSeq = seq
	}
	return result, nil
}

// 判据 3：snapshot 的条数与板子的窗口口径一致（两边都是 200）。
func TestSessionSnapshotUsesBoardWindow(t *testing.T) {
	index := apphub.NewMemoryIndex()
	reads := newFakeReads(contracthub.DefaultReadLimit + 37) // 盘上有 237 行
	h := newHarnessWithOptions(t, Options{Index: index, Reads: reads, Now: func() time.Time { return fixedNow }})
	mustPut(t, index, contracthub.SessionEntry{
		SessionID: "sess-snapshot", State: contracthub.SessionStateActive, Title: "会话一",
		UpdatedAt: fixedNow, LastActiveAt: fixedNow,
	})
	c := h.dialAndHello()

	result := decodeResult[contracthub.SessionSnapshotResult](t, c.mustRequest(
		contracthub.MethodSessionSnapshot, contracthub.SessionSnapshotParams{SessionID: "sess-snapshot"}))
	if len(result.Rows) != contracthub.DefaultReadLimit {
		t.Fatalf("快照条数 = %d，期望 %d（limits.history_window 出厂值）", len(result.Rows), contracthub.DefaultReadLimit)
	}
	if result.Window.WindowSize != contracthub.DefaultReadLimit || result.Window.Limit != contracthub.DefaultReadLimit {
		t.Fatalf("窗口口径 = %+v，期望 limit=window_size=%d", result.Window, contracthub.DefaultReadLimit)
	}
	if !result.Window.HasMore {
		t.Fatalf("盘上 237 行取 200 行之后必须 has_more=true：%+v", result.Window)
	}
	if result.State != contracthub.SessionStateActive || result.Title != "会话一" {
		t.Fatalf("元信息不符：state=%q title=%q", result.State, result.Title)
	}
	t.Logf("session.snapshot: rows=%d window_size=%d limit=%d has_more=%v next_before_seq=%d",
		len(result.Rows), result.Window.WindowSize, result.Window.Limit, result.Window.HasMore, result.Window.NextBeforeSeq)

	// limit 大于窗口时被收敛，不放大：驱动不能借 limit 让板子交出一整本会话。
	big := decodeResult[contracthub.SessionSnapshotResult](t, c.mustRequest(
		contracthub.MethodSessionSnapshot, contracthub.SessionSnapshotParams{SessionID: "sess-snapshot", Limit: contracthub.DefaultReadLimit * 5}))
	if len(big.Rows) != contracthub.DefaultReadLimit || big.Window.Limit != contracthub.DefaultReadLimit {
		t.Fatalf("limit 超过窗口未被收敛：rows=%d window=%+v", len(big.Rows), big.Window)
	}

	// 会话不存在 → SESSION_NOT_FOUND（不是空页）。
	expectCode(t, c.request(contracthub.MethodSessionSnapshot,
		contracthub.SessionSnapshotParams{SessionID: "no-such-session"}), contracthub.ErrCodeSessionNotFound)
}

// 判据 4：连续翻 3 页，相邻页有重叠、无跳页、无空洞。
func TestSessionHistoryPagesOverlapWithoutGaps(t *testing.T) {
	index := apphub.NewMemoryIndex()
	reads := newFakeReads(95)
	h := newHarnessWithOptions(t, Options{Index: index, Reads: reads, HistoryWindow: 10,
		Now: func() time.Time { return fixedNow }})
	mustPut(t, index, contracthub.SessionEntry{
		SessionID: "sess-history", State: contracthub.SessionStateActive,
		UpdatedAt: fixedNow, LastActiveAt: fixedNow,
	})
	c := h.dialAndHello()

	// 第 1 页：tail（before_seq=0）。
	first := decodeResult[contracthub.SessionHistoryResult](t, c.mustRequest(
		contracthub.MethodSessionHistory, contracthub.SessionHistoryParams{SessionID: "sess-history"}))
	if len(first.Rows) != 10 {
		t.Fatalf("第 1 页 = %d 行，期望 10（板子窗口）", len(first.Rows))
	}
	pages := []contracthub.SessionHistoryResult{first}
	for page := 2; page <= 3; page++ {
		before := pages[len(pages)-1].Rows[0].RowSeq // 上一页最老一行 = 本页接缝
		next := decodeResult[contracthub.SessionHistoryResult](t, c.mustRequest(
			contracthub.MethodSessionHistory, contracthub.SessionHistoryParams{
				SessionID: "sess-history", BeforeSeq: before, Limit: 10,
			}))
		if !next.Window.SeamFound {
			t.Fatalf("第 %d 页接缝行 %d 未找到（seam_found=false）：驱动只能按尺寸猜视口", page, before)
		}
		if next.Rows[len(next.Rows)-1].RowSeq != before {
			t.Fatalf("第 %d 页最后一行 = %d，期望接缝行 %d（含接缝行才保证重叠）",
				page, next.Rows[len(next.Rows)-1].RowSeq, before)
		}
		pages = append(pages, next)
	}
	// 重叠 + 无空洞：把三页按 seq 铺开，相邻页必须共享一行且首尾相接。
	for index := 1; index < len(pages); index++ {
		prev, current := pages[index-1], pages[index]
		overlap := prev.Rows[0].RowSeq == current.Rows[len(current.Rows)-1].RowSeq
		gap := prev.Rows[0].RowSeq - current.Rows[len(current.Rows)-1].RowSeq
		if !overlap || gap != 0 {
			t.Fatalf("第 %d/%d 页不连续：prev首=%d current末=%d（重叠=%v 差值=%d）",
				index, index+1, prev.Rows[0].RowSeq, current.Rows[len(current.Rows)-1].RowSeq, overlap, gap)
		}
		// 页内严格升序且步长 1（无空洞）。
		for position := 1; position < len(current.Rows); position++ {
			if current.Rows[position].RowSeq != current.Rows[position-1].RowSeq+1 {
				t.Fatalf("第 %d 页内部有空洞：%d → %d",
					index+1, current.Rows[position-1].RowSeq, current.Rows[position].RowSeq)
			}
		}
	}
	t.Logf("三页读数：p1=[%d..%d] p2=[%d..%d] p3=[%d..%d]（重叠行：%d/%d）",
		pages[0].Rows[0].RowSeq, pages[0].Rows[len(pages[0].Rows)-1].RowSeq,
		pages[1].Rows[0].RowSeq, pages[1].Rows[len(pages[1].Rows)-1].RowSeq,
		pages[2].Rows[0].RowSeq, pages[2].Rows[len(pages[2].Rows)-1].RowSeq,
		pages[1].Rows[len(pages[1].Rows)-1].RowSeq, pages[2].Rows[len(pages[2].Rows)-1].RowSeq)
}

func TestSessionEventsReadsAfterSourceSeq(t *testing.T) {
	h := newHarness(t)
	reads := newFakeReads(6)
	h.server.opts.Reads = reads
	c := h.dialAndHello()
	mustPut(t, h.index, contracthub.SessionEntry{
		SessionID: "sess-events", State: contracthub.SessionStateDormant,
	})
	result := decodeResult[contracthub.SessionEventsResult](t,
		c.mustRequest(contracthub.MethodSessionEvents, contracthub.SessionEventsParams{
			SessionID: "sess-events", AfterSeq: 3, Limit: 2,
		}))
	if len(result.Events) != 2 || result.Events[0].SourceSeq != 4 ||
		result.Events[1].SourceSeq != 5 || result.NextAfterSeq != 5 || !result.HasMore {
		t.Fatalf("session.events result = %+v", result)
	}
}

// 判据（W4 起）：没注入只读端口 = 走宿主隧道；这个会话没有已注册宿主时
// **显式**回 HOST_UNREACHABLE（可重试的现场事实），绝不回空页——
// 空页会被驱动渲染成"这个会话没有历史"，而那是假事实。
func TestSessionReadsWithoutHostIsHostUnreachable(t *testing.T) {
	index := apphub.NewMemoryIndex()
	h := newHarnessWithOptions(t, Options{Index: index, Now: func() time.Time { return fixedNow }})
	mustPut(t, index, contracthub.SessionEntry{
		SessionID: "sess-noread", State: contracthub.SessionStateActive,
		UpdatedAt: fixedNow, LastActiveAt: fixedNow,
	})
	c := h.dialAndHello()
	for _, method := range []string{contracthub.MethodSessionSnapshot, contracthub.MethodSessionHistory} {
		var params any = contracthub.SessionSnapshotParams{SessionID: "sess-noread"}
		if method == contracthub.MethodSessionHistory {
			params = contracthub.SessionHistoryParams{SessionID: "sess-noread"}
		}
		reply := c.request(method, params)
		expectCode(t, reply, contracthub.ErrCodeHostUnreachable)
		if reply.Error.Remedy == "" {
			t.Fatalf("%s 的 HOST_UNREACHABLE 必须带 remedy", method)
		}
	}
}

// 判据 4：interaction.answer 真的把裁决转给宿主，且错误码与既有审批语义一致。
func TestInteractionAnswerRoutesToHost(t *testing.T) {
	leases := apphub.NewMemoryLeases()
	leases.Now = func() time.Time { return fixedNow }
	h := newHarnessWithOptions(t, Options{Index: apphub.NewMemoryIndex(), Leases: leases,
		Reads: newFakeReads(3), Now: func() time.Time { return fixedNow }})
	sessionID := "sess-answer"
	mustPut(t, h.index, contracthub.SessionEntry{
		SessionID: sessionID, State: contracthub.SessionStateActive,
		UpdatedAt: fixedNow, LastActiveAt: fixedNow,
	})
	host := h.dialAndHello()
	upid := mustRegister(t, host, hostRun(sessionID, 1, time.Date(2026, 11, 2, 10, 0, 0, 0, time.UTC))).Lease.UPID

	// 没有待决项时裁决 → SESSION_NOT_FOUND（"这个决策点不存在"），
	// 与 broker 的"没有这条请求"同一语义：不许静默 Accepted。
	driver := h.dialAndHello()
	expectCode(t, driver.request(contracthub.MethodInteractionAnswer, contracthub.InteractionAnswerParams{
		SessionID: sessionID, InteractionID: "dec-missing", OptionID: "approve",
	}), contracthub.ErrCodeSessionNotFound)

	// 宿主开一个带可读投影的决策点。
	prompt := contracthub.InteractionView{
		ID: "dec-1", Question: "允许写主工作区吗？",
		Options:  []contracthub.InteractionOption{{ID: "approve", Label: "同意"}, {ID: "deny", Label: "拒绝"}},
		Risk:     "high",
		ToolName: "bash",
		Preview:  "git commit -m x",
	}
	host.mustRequest(contracthub.MethodHostApprovalOpen, map[string]any{
		"upid": upid, "decision_id": prompt.ID, "interaction": prompt,
	})

	// 快照里能看到这条待决项（驱动据此渲染审批卡）。
	snapshot := decodeResult[contracthub.SessionSnapshotResult](t, driver.mustRequest(
		contracthub.MethodSessionSnapshot, contracthub.SessionSnapshotParams{SessionID: sessionID}))
	if snapshot.Interaction == nil || snapshot.Interaction.ID != "dec-1" || len(snapshot.Interaction.Options) != 2 {
		t.Fatalf("快照没有带出待决项：%+v", snapshot.Interaction)
	}

	// 选项不在表里 → 显式拒绝（不许把"取消"记成"同意"）。
	expectCode(t, driver.request(contracthub.MethodInteractionAnswer, contracthub.InteractionAnswerParams{
		SessionID: sessionID, InteractionID: "dec-1", OptionID: "maybe",
	}), LocalCodeBadFrame)

	// 合法裁决：受理，并且宿主真的收到 host.resolve。
	receipt := decodeResult[contracthub.InteractionAnswerResult](t, driver.mustRequest(
		contracthub.MethodInteractionAnswer, contracthub.InteractionAnswerParams{
			SessionID: sessionID, InteractionID: "dec-1", OptionID: "approve", ClientMsgID: "m-1",
		}))
	if !receipt.Accepted || receipt.InteractionID != "dec-1" || receipt.OptionID != "approve" {
		t.Fatalf("裁决回执不符：%+v", receipt)
	}
	resolved := host.read()
	if resolved.Method != contracthub.MethodHostResolve {
		t.Fatalf("宿主收到 %q，期望 host.resolve", resolved.Method)
	}
	var params contracthub.HostResolveParams
	if err := resolved.DecodeParams(&params); err != nil {
		t.Fatalf("host.resolve 参数无法解析：%v", err)
	}
	if params.DecisionID != "dec-1" || params.OptionID != "approve" || params.ClientMsgID != "m-1" {
		t.Fatalf("下行裁决参数不符：%+v", params)
	}
	t.Logf("interaction.answer -> accepted=true，宿主收到 host.resolve{decision=%s option=%s client_msg=%s}",
		params.DecisionID, params.OptionID, params.ClientMsgID)

	// 结案后再裁决 → SESSION_NOT_FOUND（决策点已消失）。
	host.mustRequest(contracthub.MethodHostApprovalClosed, map[string]any{
		"upid": upid, "decision_id": "dec-1", "option_id": "approve",
	})
	expectCode(t, driver.request(contracthub.MethodInteractionAnswer, contracthub.InteractionAnswerParams{
		SessionID: sessionID, InteractionID: "dec-1", OptionID: "approve",
	}), contracthub.ErrCodeSessionNotFound)
}

// 判据：没有宿主时裁决必须是 HOST_UNREACHABLE（不是"已受理"）。
func TestInteractionAnswerWithoutHostIsHostUnreachable(t *testing.T) {
	h := newHarness(t)
	sessionID := "sess-answer-nohost"
	mustPut(t, h.index, contracthub.SessionEntry{
		SessionID: sessionID, State: contracthub.SessionStateActive,
		UpdatedAt: fixedNow, LastActiveAt: fixedNow,
	})
	// 板侧记一条待决项（即便没有宿主，决策点的投影也可能来自上一条宿主连接）。
	h.server.noteApproval(sessionID, "dec-2", true)
	h.server.noteInteractionPrompt(sessionID, "dec-2", &contracthub.InteractionView{ID: "dec-2",
		Options: []contracthub.InteractionOption{{ID: "approve"}}})
	c := h.dialAndHello()
	reply := c.request(contracthub.MethodInteractionAnswer, contracthub.InteractionAnswerParams{
		SessionID: sessionID, InteractionID: "dec-2", OptionID: "approve",
	})
	expectCode(t, reply, contracthub.ErrCodeHostUnreachable)
	if reply.Error.Remedy == "" {
		t.Fatal("HOST_UNREACHABLE 必须带 remedy")
	}
}
