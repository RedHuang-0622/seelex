package gui

// 早期消息可达性的红绿用例（split 形态，窗口口径 200、会话 738 行）。
//
// 复盘的真实数据：会话 s-bb8a739a7f8a8788 盘上一次是 702 行，翻页修好后现场
// 已到 738 行；分片 message_1_97 … message_701_702 覆盖 seq 1..last_seq，
// `limits.history_window=200`。所以：
//
//	session.snapshot → 行 539..738（200 行），window.has_more=true
//	第一次"加载更早"若发 before_seq=0 → 板子回最新一页（539..738）
//	→ 接缝去重后新增 0 行（永远不动，早期 538 行不可达）
//	发 before_seq=539 → 行 339..539；再 139..339；最后 1..139（has_more=false）
//
// pagedReads 按 store.SessionReads 的语义模拟板侧（含接缝行、before=0=最新一页、
// 页尾含接缝、has_more = 页首之前还有行），不另造一套翻页规则。

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"testing"

	protocol "github.com/RedHuang-0622/seelex/contract/protocol"
	"github.com/RedHuang-0622/seelex/driver/port"
)

type pagedReads struct {
	lastSeq uint64
	window  int
	before  []uint64
}

func (reads *pagedReads) Snapshot(_ context.Context, sessionID string, limit int) (port.Snapshot, error) {
	if limit <= 0 {
		limit = reads.window
	}
	return reads.page(sessionID, reads.lastSeq, limit), nil
}

func (reads *pagedReads) History(_ context.Context, sessionID string, beforeSeq uint64, limit int) (port.HistoryPage, error) {
	reads.before = append(reads.before, beforeSeq)
	if limit <= 0 {
		limit = reads.window
	}
	end := beforeSeq
	if end == 0 || end > reads.lastSeq {
		// before_seq=0（最新页）/ 越界：按最新一页读，与 store.pageAt 同一条口径。
		end = reads.lastSeq
	}
	page := reads.page(sessionID, end, limit)
	return port.HistoryPage{SessionID: sessionID, Rows: page.Rows, Window: page.Window}, nil
}

// page 取行区间 (end-limit, end]，按 seq 升序；has_more = 页首之前还有行。
func (reads *pagedReads) page(sessionID string, end uint64, limit int) port.Snapshot {
	from := uint64(1)
	if end >= uint64(limit) {
		from = end - uint64(limit) + 1
	}
	rows := make([]port.Row, 0, limit)
	for seq := from; seq <= end; seq++ {
		role := "assistant"
		if seq%3 == 1 {
			role = "user"
		}
		rows = append(rows, port.Row{Seq: seq, ID: "msg-" + strconv.FormatUint(seq, 10), Role: role, Content: "第 " + strconv.FormatUint(seq, 10) + " 行"})
	}
	return port.Snapshot{
		SessionID: sessionID,
		Rows:      rows,
		Window: port.Window{
			Limit:         len(rows),
			WindowSize:    reads.window,
			HasMore:       from > 1,
			SeamFound:     true,
			NextBeforeSeq: from,
		},
	}
}

// TestSplitSnapshotReportsHistoryOffsetBeforeWindow 钉住投影：窗口停在
// 539..738 时 `history_offset` 必须是 538（前面还有 538 行），不是 0。
// 前端在 `total_messages>0` 时只认 `offset>0` 判"还有更早历史"
// （client-state.js normalizeHistoryWindow / conversation-view.js
// computeConversationWindow），offset 报 0 会让"加载更早"入口与顶部哨兵一起消失。
func TestSplitSnapshotReportsHistoryOffsetBeforeWindow(t *testing.T) {
	const total = 738
	reads := &pagedReads{lastSeq: total, window: 200}
	deps, view := newSplitDeps(t, reads, "sess-early")
	_ = view
	snapshot, err := deps.ViewSnapshot.Snapshot(context.Background())
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if !snapshot.HasMoreHistory {
		t.Fatalf("初始窗口 539..738 前面还有 %d 行，HasMoreHistory 却是 false", total-200)
	}
	if snapshot.TotalMessages <= 0 {
		t.Fatalf("TotalMessages = %d：前端在 total>0 时只认 offset，投影必须给出窗口事实", snapshot.TotalMessages)
	}
	if snapshot.HistoryOffset != total-200 {
		t.Fatalf("HistoryOffset = %d，期望 %d（窗口首行 seq-1）：前端会把 has_more 判成 false",
			snapshot.HistoryOffset, total-200)
	}
}

// TestSplitHistoryPagingReachesFirstRow 钉住翻页坐标：第一次"加载更早"的
// before_seq 是窗口首行（539），不是 0；连续翻页能一路读到 seq 1。
func TestSplitHistoryPagingReachesFirstRow(t *testing.T) {
	const total = 738
	reads := &pagedReads{lastSeq: total, window: 200}
	deps, _ := newSplitDeps(t, reads, "sess-early")
	ctx := context.Background()

	snapshot, err := deps.ViewSnapshot.Snapshot(ctx)
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	for step := 0; step < 8 && snapshot.HasMoreHistory; step++ {
		if err := deps.History.LoadMoreHistory(ctx, 0); err != nil {
			t.Fatalf("第 %d 次 LoadMoreHistory: %v", step+1, err)
		}
		snapshot, err = deps.ViewSnapshot.Snapshot(ctx)
		if err != nil {
			t.Fatalf("第 %d 次 Snapshot: %v", step+1, err)
		}
	}
	if reads.before[0] != total-200+1 {
		t.Fatalf("第一次翻页 before_seq = %d，期望 %d（窗口首行，含接缝行）——0 等于再读一次最新页",
			reads.before[0], total-200+1)
	}
	if snapshot.HasMoreHistory {
		t.Fatalf("翻页结束后 HasMoreHistory 仍是 true（已到 seq 1）；before_seq 序列 = %v", reads.before)
	}
	if len(snapshot.Conversation) != total {
		t.Fatalf("翻到底后窗口有 %d 行，期望 %d 行（1..%d 全部可达）", len(snapshot.Conversation), total, total)
	}
	if first := snapshot.Conversation[0].EventSeq; first != 1 {
		t.Fatalf("窗口首行 seq = %d，期望 1（早期消息必须可读回）", first)
	}
	if last := snapshot.Conversation[len(snapshot.Conversation)-1].EventSeq; last != total {
		t.Fatalf("窗口末行 seq = %d，期望 %d（最新一页必须留在窗口里）", last, total)
	}
}

// TestSplitHistoryOffsetZeroOnlyWhenNoEarlierRows 钉住投影的边界：窗口已含
// seq 1 时 offset 必须是 0，否则前端会永远显示"还有更早"。
func TestSplitHistoryOffsetZeroOnlyWhenNoEarlierRows(t *testing.T) {
	reads := &pagedReads{lastSeq: 5, window: 200}
	deps, _ := newSplitDeps(t, reads, "sess-short")
	snapshot, err := deps.ViewSnapshot.Snapshot(context.Background())
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if snapshot.HistoryOffset != 0 || snapshot.HasMoreHistory {
		t.Fatalf("整份会话 5 行都在窗口里，offset=%d has_more=%v，期望 0/false",
			snapshot.HistoryOffset, snapshot.HasMoreHistory)
	}
	if len(snapshot.Conversation) != 5 || snapshot.Conversation[0].EventSeq != 1 {
		t.Fatalf("窗口 = %d 行（首行 seq=%d），期望 5 行且首行 seq=1",
			len(snapshot.Conversation), snapshot.Conversation[0].EventSeq)
	}
}

func newSplitDeps(t *testing.T, reads port.Reads, initialSession string) (Dependencies, *DriverView) {
	t.Helper()
	deps, view := DriverDependencies(DriverPortSet{
		Catalog:   &stubCatalog{},
		Reads:     reads,
		Lifecycle: &stubLifecycle{},
		Turns:     &stubTurns{},
		Answers:   &stubAnswers{},
	}, DriverOptions{DriverID: "seelex-gui", InitialSessionID: initialSession})
	if view == nil {
		t.Fatalf("DriverDependencies 没有交出驱动侧视图状态")
	}
	return deps, view
}

// ── H1 坐标一致（A）：history_offset / total_messages / has_more_history ──────
//
// 棋盘页混入工具/占位行时，`rows[0].Seq-1`（行号）与宿主视图的可见消息总数
// （`TotalMessages`）是两条坐标轴。前端把两者当同一空间重算
// （client-state.js normalizeHistoryWindow / protocol.js historyWindowed），
// 因此投影必须把三个字段收进**同一坐标系**。

// projectionReads 是同时记录翻页坐标的只读替身（只实现 Reads，不走 attach）。
type projectionReads struct {
	snapshot port.Snapshot
	history  port.HistoryPage
	before   []uint64
}

func (r *projectionReads) Snapshot(context.Context, string, int) (port.Snapshot, error) {
	return r.snapshot, nil
}

func (r *projectionReads) History(_ context.Context, _ string, beforeSeq uint64, _ int) (port.HistoryPage, error) {
	r.before = append(r.before, beforeSeq)
	return r.history, nil
}

// windowFixture 造一段会话行：每 4 行一条 tool 占位、每 7 行一条 context 占位。
// tool 行不是可见对话消息，context 占位在前后端口径里都算可见（不参与本用例判据）。
func windowFixture(from, to uint64) []port.Row {
	rows := make([]port.Row, 0, to-from+1)
	for seq := from; seq <= to; seq++ {
		role := "assistant"
		switch {
		case seq%7 == 0:
			role = "context"
		case seq%4 == 0:
			role = "tool"
		case seq%3 == 0:
			role = "user"
		}
		rows = append(rows, port.Row{
			Seq: seq, ID: fmt.Sprintf("m-%d", seq), Role: role, Content: fmt.Sprintf("第 %d 行", seq),
		})
	}
	return rows
}

// visibleMessageCount 是前端 `isDurableDialogueMessage` 的测试镜像：只计持久对话
// 消息（排除 system 引导行、工具回合行）。
func visibleMessageCount(messages []protocol.Message) int {
	count := 0
	for _, message := range messages {
		role := strings.ToLower(strings.TrimSpace(message.Role))
		if role == "system" || role == "tool" || role == "tool_result" {
			continue
		}
		if message.Tool != nil && strings.TrimSpace(message.Content) == "" && strings.TrimSpace(message.ReasoningContent) == "" {
			continue
		}
		count++
	}
	return count
}

// visibleRowCount 对 fixture 行做同一判据（tool 行不计）。
func visibleRowCount(rows []port.Row) int {
	messages := make([]protocol.Message, 0, len(rows))
	for _, row := range rows {
		messages = append(messages, protocol.Message{ID: row.ID, Role: row.Role, Content: row.Content})
	}
	return visibleMessageCount(messages)
}

// TestSplitSnapshotCoordinatesShareVisibleSpace 钉住 A 的等价式：宿主视图给出
// 可见总数时，`history_offset + visible == total_messages`（窗口贴尾），且 offset
// 表达的是**窗口之前的可见消息数**，不是行号。
func TestSplitSnapshotCoordinatesShareVisibleSpace(t *testing.T) {
	const lastSeq = 738
	full := windowFixture(1, lastSeq)
	totalVisible := visibleRowCount(full)
	tail := windowFixture(lastSeq-199, lastSeq) // 最新一页 539..738

	reads := &projectionReads{snapshot: port.Snapshot{
		SessionID: "sess-space",
		Rows:      tail,
		Window:    port.Window{Limit: len(tail), WindowSize: 200, HasMore: true},
		View:      []byte(fmt.Sprintf(`{"total_messages":%d}`, totalVisible)),
	}}
	deps, _ := newSplitDeps(t, reads, "sess-space")
	snapshot, err := deps.ViewSnapshot.Snapshot(context.Background())
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	visible := visibleMessageCount(snapshot.Conversation)
	if visible == len(tail) {
		t.Fatalf("前置条件不成立：夹具没混入 tool 占位行（visible=%d rows=%d）", visible, len(tail))
	}
	if snapshot.TotalMessages != totalVisible {
		t.Fatalf("TotalMessages = %d，期望宿主可见总数 %d", snapshot.TotalMessages, totalVisible)
	}
	// 贴尾等价式：窗口之前还有的可见消息 + 窗口内可见消息 = 可见总数。
	if got := snapshot.HistoryOffset + visible; got != snapshot.TotalMessages {
		t.Fatalf("offset(%d)+visible(%d)=%d，期望 total_messages=%d（同一坐标系）",
			snapshot.HistoryOffset, visible, got, snapshot.TotalMessages)
	}
	if snapshot.HistoryOffset != totalVisible-visible {
		t.Fatalf("HistoryOffset = %d，期望 %d（可见空间：total - 窗口可见条数）",
			snapshot.HistoryOffset, totalVisible-visible)
	}
	if snapshot.HistoryOffset == int(tail[0].Seq-1) {
		t.Fatalf("HistoryOffset = %d 是行号 rows[0].Seq-1，不是可见消息数（坐标混用）",
			snapshot.HistoryOffset)
	}
}

// TestSplitSnapshotOffsetStaysInVisibleSpaceWhenPagedBack 钉住窗口停在 339 时
// offset 仍是可见条数：翻一页（139..539）后窗口 139..738，前端据此判断
// 「还有更早」而不能拿到行号 138。
func TestSplitSnapshotOffsetStaysInVisibleSpaceWhenPagedBack(t *testing.T) {
	const lastSeq = 738
	full := windowFixture(1, lastSeq)
	totalVisible := visibleRowCount(full)
	tail := windowFixture(lastSeq-199, lastSeq) // 539..738
	earlier := windowFixture(139, 539)          // 139..539（含接缝行 539）

	reads := &projectionReads{
		snapshot: port.Snapshot{
			SessionID: "sess-space",
			Rows:      tail,
			Window:    port.Window{Limit: len(tail), WindowSize: 200, HasMore: true},
			View:      []byte(fmt.Sprintf(`{"total_messages":%d}`, totalVisible)),
		},
		history: port.HistoryPage{Rows: earlier, Window: port.Window{
			Limit: len(earlier), WindowSize: 200, HasMore: true, SeamFound: true,
		}},
	}
	deps, _ := newSplitDeps(t, reads, "sess-space")
	ctx := context.Background()
	if _, err := deps.ViewSnapshot.Snapshot(ctx); err != nil {
		t.Fatalf("初始 Snapshot: %v", err)
	}
	if err := deps.History.LoadMoreHistory(ctx, 400); err != nil {
		t.Fatalf("LoadMoreHistory: %v", err)
	}
	snapshot, err := deps.ViewSnapshot.Snapshot(ctx)
	if err != nil {
		t.Fatalf("翻页后 Snapshot: %v", err)
	}
	if first := snapshot.Conversation[0].EventSeq; first != 139 {
		t.Fatalf("翻页后窗口首行 = %d，期望 139（前置条件）", first)
	}
	visible := visibleMessageCount(snapshot.Conversation)
	if snapshot.HistoryOffset != totalVisible-visible {
		t.Fatalf("HistoryOffset = %d，期望 %d（可见空间），行号口径会是 %d",
			snapshot.HistoryOffset, totalVisible-visible, int(firstSeqOf(snapshot.Conversation))-1)
	}
	if got := snapshot.HistoryOffset + visible; got != snapshot.TotalMessages {
		t.Fatalf("offset(%d)+visible(%d)=%d，期望 total_messages=%d（同一坐标系）",
			snapshot.HistoryOffset, visible, got, snapshot.TotalMessages)
	}
}

func firstSeqOf(messages []protocol.Message) uint64 {
	if len(messages) == 0 {
		return 0
	}
	return messages[0].EventSeq
}
