package store

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	storeroot "github.com/RedHuang-0622/seelex/store/root"
)

// 本文件是 `store/session_reads.go` 的判据（wi-p4-store-reads）：
//
//   - `(before_seq-limit, before_seq]` 的取法**含接缝行**，相邻页必然重叠 >=1 行
//     （滚动修复的锚点前提，见 docs/2026-09-11-session-history-paging-wheel）；
//   - 页内**无空洞**（LRU 淘汰的前缀以摘要行承接，行号连续）；
//   - limit 缺省**不在本层**：limit<=0 显式报错，不写第二个窗口口径；
//   - 会话落在别的项目目录时**显式报错**，绝不返回空页（空页 = 假事实）。

// sessionReadsFixture 用真实写入路径（CommitWriter）造一个有 rows 行的会话。
func sessionReadsFixture(t *testing.T, rows int, projectID, sessionID string) (*SessionReads, *Stores) {
	t.Helper()
	allowMultiProcess := true
	stores, err := OpenStores(t.TempDir(), storeroot.Settings{AllowMultiProcess: &allowMultiProcess})
	if err != nil {
		t.Fatalf("OpenStores: %v", err)
	}
	t.Cleanup(func() { _ = stores.Close() })
	events := make([]Event, 0, rows)
	for index := 0; index < rows; index++ {
		role := "user"
		kind := EventKindUserInput
		if index%2 == 1 {
			role = "assistant"
			kind = ""
		}
		events = append(events, Event{
			Seq:  uint64(index + 1),
			Kind: kind, Role: role,
			MessageID: fmt.Sprintf("msg-%d", index+1),
			Content:   fmt.Sprintf("第 %d 行", index+1), CreatedAt: time.Now().UTC(),
		})
	}
	if err := NewCommitWriter(stores.Router).WriteMessages(context.Background(), projectID, sessionID, events); err != nil {
		t.Fatalf("写消息行: %v", err)
	}
	return NewSessionReads(stores.Router, nil), stores
}

func TestSessionReadsEventsPagesDurableRowsAfterSourceSeq(t *testing.T) {
	reads, _ := sessionReadsFixture(t, 6, "", "sess-events")
	page, err := reads.Events(context.Background(), "sess-events", 3, 2, nil)
	if err != nil {
		t.Fatalf("Events: %v", err)
	}
	if len(page.Events) != 2 || page.Events[0].SourceSeq != 4 || page.Events[1].SourceSeq != 5 {
		t.Fatalf("events = %+v", page.Events)
	}
	if !page.HasMore || page.NextAfterSeq != 5 {
		t.Fatalf("page metadata = %+v", page)
	}
}

func TestSessionReadsEventsKindFilterScansPastSparseRows(t *testing.T) {
	reads, _ := sessionReadsFixture(t, 6, "", "sess-events-kinds")
	first, err := reads.Events(context.Background(), "sess-events-kinds", 0, 2, []string{"user_input"})
	if err != nil {
		t.Fatalf("first Events: %v", err)
	}
	if len(first.Events) != 2 || first.Events[0].SourceSeq != 1 ||
		first.Events[1].SourceSeq != 3 || !first.HasMore || first.NextAfterSeq != 4 {
		t.Fatalf("first filtered page = %+v", first)
	}
	second, err := reads.Events(context.Background(), "sess-events-kinds", first.NextAfterSeq, 2, []string{"user_input"})
	if err != nil {
		t.Fatalf("second Events: %v", err)
	}
	if len(second.Events) != 1 || second.Events[0].SourceSeq != 5 ||
		second.HasMore || second.NextAfterSeq != 6 {
		t.Fatalf("second filtered page = %+v", second)
	}
}

// TestSessionReadsHistoryPagesShareSeamRow 是滚动修复那条协议保证的存储侧判据：
// 相邻两页的"上一页首行"就是"下一页末行"（重叠恰好是接缝行，不是零重叠）。
func TestSessionReadsHistoryPagesShareSeamRow(t *testing.T) {
	const total = 255
	reads, _ := sessionReadsFixture(t, total, "", "sess-seam")

	snapshot, err := reads.Snapshot(context.Background(), "sess-seam", 200)
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(snapshot.Rows) != 200 {
		t.Fatalf("快照 %d 行，期望 200", len(snapshot.Rows))
	}
	if snapshot.Rows[0].Seq != 56 || snapshot.Rows[199].Seq != total {
		t.Fatalf("快照区间 [%d..%d]，期望 [56..255]（尾部 limit 行）",
			snapshot.Rows[0].Seq, snapshot.Rows[199].Seq)
	}
	if !snapshot.HasMore {
		t.Fatalf("总 %d 行取尾部 200 行，has_more 必须为 true", total)
	}
	if snapshot.Total != total {
		t.Fatalf("Total=%d，期望 %d", snapshot.Total, total)
	}

	const pageSize = 40
	first, err := reads.History(context.Background(), "sess-seam", 0, pageSize)
	if err != nil {
		t.Fatalf("History(tail): %v", err)
	}
	pages := []SessionPage{first}
	for page := 2; page <= 3; page++ {
		before := pages[len(pages)-1].Rows[0].Seq
		next, err := reads.History(context.Background(), "sess-seam", before, pageSize)
		if err != nil {
			t.Fatalf("History(第 %d 页): %v", page, err)
		}
		if !next.SeamFound {
			t.Fatalf("第 %d 页的接缝行 %d 不存在（seam_found=false）", page, before)
		}
		pages = append(pages, next)
	}
	for index := 1; index < len(pages); index++ {
		previous, current := pages[index-1], pages[index]
		// 接缝行：上一页首行 == 下一页末行。零重叠 = 锚点必然失效。
		if current.Rows[len(current.Rows)-1].Seq != previous.Rows[0].Seq {
			t.Fatalf("第 %d/%d 页没有重叠：上一页首行=%d 本页末行=%d",
				index, index+1, previous.Rows[0].Seq, current.Rows[len(current.Rows)-1].Seq)
		}
		for position := 1; position < len(current.Rows); position++ {
			if current.Rows[position].Seq != current.Rows[position-1].Seq+1 {
				t.Fatalf("第 %d 页内部有空洞：%d → %d",
					index+1, current.Rows[position-1].Seq, current.Rows[position].Seq)
			}
		}
	}
	t.Logf("store 侧三页 → p1=[%d..%d] p2=[%d..%d] p3=[%d..%d]，重叠行 = 接缝行 %d",
		pages[0].Rows[0].Seq, pages[0].Rows[len(pages[0].Rows)-1].Seq,
		pages[1].Rows[0].Seq, pages[1].Rows[len(pages[1].Rows)-1].Seq,
		pages[2].Rows[0].Seq, pages[2].Rows[len(pages[2].Rows)-1].Seq,
		pages[1].Rows[len(pages[1].Rows)-1].Seq)
}

// TestSessionReadsRejectsImplicitLimit 钉住"窗口口径只有一处"：本层不补默认值。
func TestSessionReadsRejectsImplicitLimit(t *testing.T) {
	reads, _ := sessionReadsFixture(t, 5, "", "sess-limit")
	for _, limit := range []int{0, -1} {
		if _, err := reads.Snapshot(context.Background(), "sess-limit", limit); !errors.Is(err, ErrSessionReadLimitRequired) {
			t.Fatalf("Snapshot(limit=%d) 错误 = %v，期望 ErrSessionReadLimitRequired", limit, err)
		}
		if _, err := reads.History(context.Background(), "sess-limit", 0, limit); !errors.Is(err, ErrSessionReadLimitRequired) {
			t.Fatalf("History(limit=%d) 错误 = %v，期望 ErrSessionReadLimitRequired", limit, err)
		}
	}
}

// TestSessionReadsSeamFoundIsAFact 钉住 seam_found 的语义：只有真实存在的
// before_seq 才算"接缝在"，越界按最新一页返回并如实报 false。
func TestSessionReadsSeamFoundIsAFact(t *testing.T) {
	reads, _ := sessionReadsFixture(t, 30, "", "sess-fact")

	found, err := reads.History(context.Background(), "sess-fact", 20, 10)
	if err != nil {
		t.Fatalf("History(接缝=20): %v", err)
	}
	if !found.SeamFound || found.Rows[len(found.Rows)-1].Seq != 20 || found.Rows[0].Seq != 11 {
		t.Fatalf("接缝页 = %+v（区间应 [11..20] 且 seam_found=true）", found)
	}
	beyond, err := reads.History(context.Background(), "sess-fact", 999, 10)
	if err != nil {
		t.Fatalf("History(接缝=999): %v", err)
	}
	if beyond.SeamFound {
		t.Fatalf("越界接缝 seam_found 必须为 false（不许假设调用方上传的接缝一定在）")
	}
	if beyond.Rows[len(beyond.Rows)-1].Seq != 30 {
		t.Fatalf("越界接缝应退回最新一页，末行 = %d，期望 30", beyond.Rows[len(beyond.Rows)-1].Seq)
	}
}

// TestReadsTreatMissingSessionDirectoryAsEmpty 钉住"空会话 vs 不存在"的口径：
// 会话是否存在由板子的索引判（`server.sessionEntry`），store 只回答盘上有什么。
// 盘上一处都没有 = 空页（刚建、还没有任何提交），不冒充 SESSION_NOT_FOUND。
func TestReadsTreatMissingSessionDirectoryAsEmpty(t *testing.T) {
	reads, _ := sessionReadsFixture(t, 3, "", "sess-real")
	page, err := reads.Snapshot(context.Background(), "sess-fresh", 10)
	if err != nil {
		t.Fatalf("空会话 Snapshot: %v", err)
	}
	if len(page.Rows) != 0 || page.HasMore || page.Total != 0 || page.SeamFound {
		t.Fatalf("空会话页 = %+v，期望 0 行/has_more=false/total=0（不许编造行）", page)
	}
}

// TestSessionReadsEventsTreatMissingSessionDirectoryAsEmpty 钉住 Events 读法与
// page 读法（TestReadsTreatMissingSessionDirectoryAsEmpty）同一取向：刚建、
// 还没有任何提交的会话（盘上没有会话目录）读事件 = 空页（0 行、has_more=false），
// 不报 fs.ErrNotExist（"file does not exist"）。hub `session.events` 对新会话的
// 补读路径正建立在这条判据上；kinds 过滤与不过滤都必须过同一判据。
func TestSessionReadsEventsTreatMissingSessionDirectoryAsEmpty(t *testing.T) {
	reads, _ := sessionReadsFixture(t, 3, "", "sess-real")
	page, err := reads.Events(context.Background(), "sess-fresh", 0, 10, nil)
	if err != nil {
		t.Fatalf("空会话 Events(不过滤): %v", err)
	}
	if len(page.Events) != 0 || page.HasMore || page.NextAfterSeq != 0 {
		t.Fatalf("空会话事件页 = %+v，期望 0 行/has_more=false", page)
	}
	filtered, err := reads.Events(context.Background(), "sess-fresh", 0, 10, []string{EventKindUserInput})
	if err != nil {
		t.Fatalf("空会话 Events(过滤): %v", err)
	}
	if len(filtered.Events) != 0 || filtered.HasMore {
		t.Fatalf("空会话过滤事件页 = %+v，期望 0 行/has_more=false", filtered)
	}
}

// TestSessionReadsIgnoresArtifactDirWithoutGuide 钉住"什么算会话目录"的单一判据
// （2026-11-25 现场）：项目里新建会话、绑工作区后**首次快照**报
//
//	session storage: session is not under the resolved project directory：
//	绑定表说在 project ""，盘上却在 project-…
//
// 根因不是"绑定表错了"，而是两处判据漂开：绑定作用域的判定用 `active`
// （metadata/guide.json 存在才算会话目录），而"别的项目里有没有它"的扫描只看
// 目录名存在。未物化的草稿在绑定项目里只留下 `framework-events.json`（绑定审计
// 事件就是一个真事实），于是扫描把这份**没有已发布行**的目录当成"会话数据在
// 别的项目"，逼出无法构造 Key 的显式错误——而它其实一处已发布行都没有 = 空页。
//
// 判据：没有 guide.json 的散落目录不参与归属扫描；扫描与 active 同一口径。
// 这不是新语义——`AppendFrameworkEvent`（sessionstore.go）早就写死了"只有执行
// 事实、没有 message 提交的目录不是会话"，扫描器也按 fail-closed 不索引它；
// 只是"别的项目里有没有它"这一步此前用了更松的目录名判据。
func TestSessionReadsIgnoresArtifactDirWithoutGuide(t *testing.T) {
	allowMultiProcess := true
	stores, err := OpenStores(t.TempDir(), storeroot.Settings{AllowMultiProcess: &allowMultiProcess})
	if err != nil {
		t.Fatalf("OpenStores: %v", err)
	}
	t.Cleanup(func() { _ = stores.Close() })
	repository, ok := stores.Router.jsonRepository()
	if !ok {
		t.Fatal("jsonRepository 不可用")
	}
	const sessionID = "s-draft-bound-to-project"
	// 绑定项目里只留下一条审计事件（与真实现场逐字同形）。
	artifactDir := filepath.Join(repository.root,
		"project-"+storeroot.Hash("ws-bound"), "session-"+storeroot.Hash(sessionID))
	if err := os.MkdirAll(artifactDir, 0o755); err != nil {
		t.Fatalf("造散落目录: %v", err)
	}
	if err := os.WriteFile(filepath.Join(artifactDir, "framework-events.json"),
		[]byte(`{"seq":1,"payload":{"kind":"workspace.changed"}}`), 0o600); err != nil {
		t.Fatalf("写审计事件: %v", err)
	}

	reads := NewSessionReads(stores.Router, nil)
	page, err := reads.Snapshot(context.Background(), sessionID, 10)
	if err != nil {
		t.Fatalf("只有审计事件的草稿快照必须交回空页，得到错误: %v", err)
	}
	if len(page.Rows) != 0 || page.Total != 0 || page.HasMore {
		t.Fatalf("空页 = %+v，期望 0 行/total=0/has_more=false", page)
	}
	events, err := reads.Events(context.Background(), sessionID, 0, 10, nil)
	if err != nil {
		t.Fatalf("Events 与 page 必须同一答案，得到错误: %v", err)
	}
	if len(events.Events) != 0 || events.HasMore {
		t.Fatalf("空事件页 = %+v，期望 0 行/has_more=false", events)
	}
}

// TestSessionReadsEventsRefusesToGuessProject 是 Events 对"不返回假空页"判据的
// 复用证明：会话在 project-a 里而绑定表说默认项目 → 显式 ErrSessionReadProjectMismatch，
// 与 page 读法同一答案；会话只在默认项目目录而绑定表指到别处 → 盘上唯一可构造
// Key 的位置就是默认项目，直接读那里（复用 pageElsewhere 的兜底语义）。
func TestSessionReadsEventsRefusesToGuessProject(t *testing.T) {
	const sessionID = "sess-events-project"
	reads, _ := sessionReadsFixture(t, 7, "project-a", sessionID)
	if _, err := reads.Events(context.Background(), sessionID, 0, 5, nil); !errors.Is(err, ErrSessionReadProjectMismatch) {
		t.Fatalf("绑定表与盘上目录不一致时 Events 错误 = %v，期望 ErrSessionReadProjectMismatch", err)
	}
	// 会话真实落在默认项目目录，但绑定表指到别处：读默认项目，交回真实行。
	const defaultSession = "sess-events-default"
	defaultReads, _ := sessionReadsFixture(t, 5, "", defaultSession)
	defaultBound := NewSessionReads(defaultReads.router, func(string) (string, bool) { return "project-b", true })
	page, err := defaultBound.Events(context.Background(), defaultSession, 0, 5, nil)
	if err != nil {
		t.Fatalf("绑定表缺失时 Events: %v", err)
	}
	if len(page.Events) != 5 || page.Events[0].SourceSeq != 1 {
		t.Fatalf("默认项目兜底读 = %+v，期望前 5 行", page.Events)
	}
}

// TestSessionReadsRefusesToGuessProject 是"不返回假空页"的判据：会话在
// project-a 里，而绑定表说它在默认项目 → 显式报 ErrSessionReadProjectMismatch。
func TestSessionReadsRefusesToGuessProject(t *testing.T) {
	const sessionID = "sess-project"
	reads, stores := sessionReadsFixture(t, 7, "project-a", sessionID)
	if _, err := reads.Snapshot(context.Background(), sessionID, 5); !errors.Is(err, ErrSessionReadProjectMismatch) {
		t.Fatalf("绑定表与盘上目录不一致时错误 = %v，期望 ErrSessionReadProjectMismatch", err)
	}
	// 真的按 project-a 去读时读得到（证明前面的错是因为"说不清在哪"，不是读不出来）。
	bound := NewSessionReads(stores.Router, func(string) (string, bool) { return "project-a", true })
	page, err := bound.Snapshot(context.Background(), sessionID, 5)
	if err != nil {
		t.Fatalf("按绑定 project-a 读: %v", err)
	}
	if len(page.Rows) != 5 || page.Rows[len(page.Rows)-1].Seq != 7 {
		t.Fatalf("按绑定读到的页 = %d 行，末行 seq=%d（期望 5 行、末行 7）", len(page.Rows), page.Rows[len(page.Rows)-1].Seq)
	}
	if page.ProjectID != "project-a" {
		t.Fatalf("page.ProjectID = %q，期望 project-a", page.ProjectID)
	}
}

// TestSessionReadsTitleComesFromDisk 钉住标题的事实源：message head 的目录枚举面。
func TestSessionReadsTitleComesFromDisk(t *testing.T) {
	reads, stores := sessionReadsFixture(t, 4, "", "sess-title")
	if _, err := stores.Router.SetSessionTitleWorkspace("", "sess-title", "盘上标题"); err != nil {
		t.Fatalf("写标题: %v", err)
	}
	page, err := reads.Snapshot(context.Background(), "sess-title", 10)
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if page.Title != "盘上标题" {
		t.Fatalf("标题 = %q，期望 盘上标题", page.Title)
	}
	if page.ProjectID != "" {
		t.Fatalf("默认项目 ProjectID 应为空串，实际 %q", page.ProjectID)
	}
}

// TestSessionReadsFallsBackToDefaultWhenBoundDirOnlyHasFrameworkEvents 复现真实缺陷：
// Dot 会话绑定到 `chat:<sid>`，盘上 `chat_sessions/<sid>/` 仅有 `framework-events.json`
// （无 metadata/guide.json），而实际对话行落在默认项目 `""`。pageAt 不得把仅有审计文件的
// 目录当作有效会话目录返回空页，必须与 locateSessionRows 共用 active() 判据并回退读到历史。
func TestSessionReadsFallsBackToDefaultWhenBoundDirOnlyHasFrameworkEvents(t *testing.T) {
	const sid = "s-dot-audit-only"
	_, stores := sessionReadsFixture(t, 6, "", sid)

	// 在绑定作用域 chat:<sid> 目录中仅落一个 framework-events.json（无 metadata/guide.json）。
	chatProject := storeroot.ChatSessionProject(sid)
	repo, ok := stores.Router.jsonRepository()
	if !ok {
		t.Fatal("expected jsonRepository")
	}
	chatDir := repo.sessionDir(Key{ProjectID: chatProject, SessionID: sid})
	if err := os.MkdirAll(chatDir, 0o700); err != nil {
		t.Fatalf("mkdir chatDir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(chatDir, "framework-events.json"), []byte("[]"), 0o600); err != nil {
		t.Fatalf("write framework-events.json: %v", err)
	}

	reads := NewSessionReads(stores.Router, func(string) (string, bool) { return chatProject, true })
	snap, err := reads.Snapshot(context.Background(), sid, 10)
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(snap.Rows) != 6 || snap.Total != 6 {
		t.Fatalf("Snapshot 应回退读到默认项目 6 行历史，实得 rows=%d total=%d", len(snap.Rows), snap.Total)
	}
	hist, err := reads.History(context.Background(), sid, 4, 4)
	if err != nil {
		t.Fatalf("History: %v", err)
	}
	if len(hist.Rows) != 4 || !hist.SeamFound {
		t.Fatalf("History 应回退读到接缝页 4 行，实得 rows=%d seam=%v", len(hist.Rows), hist.SeamFound)
	}
}
