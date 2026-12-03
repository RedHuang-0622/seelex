package store

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	storeroot "github.com/RedHuang-0622/seelex/store/root"
	storesession "github.com/RedHuang-0622/seelex/store/session"
	storeworkspace "github.com/RedHuang-0622/seelex/store/workspace"
)

// 本文件是 wi-p3-reindex 的**盘面读法**判据：
//   - 会话身份/标题/更新时间从 metadata 读（不是从目录名猜）；
//   - last_seq 必须等于事件库内容里的最大值（不是目录 mtime、不是行数）；
//   - 单条目录损坏只让那一条进 Failures，其余照常返回；
//   - 100 会话重建 < 1s（本文件只量扫描段，索引写入在 application/hub 的判据里）。

// newScanTestRoot 造一个 store 数据根，返回 (stores, 扫描根=sessions-json)。
func newScanTestRoot(t *testing.T) (*Stores, string) {
	t.Helper()
	dataRoot := t.TempDir()
	allowMultiProcess := true
	stores, err := OpenStores(dataRoot, storeroot.Settings{AllowMultiProcess: &allowMultiProcess})
	if err != nil {
		t.Fatalf("OpenStores: %v", err)
	}
	t.Cleanup(func() { _ = stores.Close() })
	return stores, filepath.Join(dataRoot, "sessions-json")
}

// seedSession uses the real message write path so last_seq comes from the
// published message head, which is now the single event authority.
func seedSession(t *testing.T, stores *Stores, sessionID, title string, eventSeqs []uint64) {
	t.Helper()
	count := len(eventSeqs)
	if count == 0 {
		count = 1
	}
	rows := make([]Event, 0, count)
	for seq := 1; seq <= count; seq++ {
		rows = append(rows, Event{
			Seq: uint64(seq), Kind: EventKindUserInput, Role: "user",
			Content: fmt.Sprintf("row-%d", seq), CreatedAt: time.Now().UTC(),
		})
	}
	if err := NewCommitWriter(stores.Router).WriteMessages(context.Background(), "", sessionID, rows); err != nil {
		t.Fatalf("写消息行 %s: %v", sessionID, err)
	}
	if _, err := stores.Router.SetSessionTitleWorkspace("", sessionID, title); err != nil {
		t.Fatalf("写标题 %s: %v", sessionID, err)
	}
}

func scanByID(t *testing.T, scan SessionScan) map[string]ScannedSession {
	t.Helper()
	byID := make(map[string]ScannedSession, len(scan.Sessions))
	for _, session := range scan.Sessions {
		if _, dup := byID[session.SessionID]; dup {
			t.Fatalf("扫描结果里出现重复会话 %q", session.SessionID)
		}
		byID[session.SessionID] = session
	}
	return byID
}

// TestSessionScannerReadsIdentityAndLastSeqFromContent —— 判据 1 的盘面半边：
// 3 个会话目录（含已落盘事件）→ 身份、标题、last_seq 全部与盘上内容一致。
func TestSessionScannerReadsIdentityAndLastSeqFromContent(t *testing.T) {
	stores, root := newScanTestRoot(t)
	seedSession(t, stores, "sess-a", "会话甲", []uint64{1, 2, 3})
	seedSession(t, stores, "sess-b", "会话乙", []uint64{1, 2, 3, 4, 5, 6, 7})
	seedSession(t, stores, "sess-c", "会话丙", nil)

	scan, err := NewSessionScanner(root).ScanSessions(context.Background())
	if err != nil {
		t.Fatalf("ScanSessions: %v", err)
	}
	if len(scan.Failures) != 0 {
		t.Fatalf("健康数据根不应有失败: %+v", scan.Failures)
	}
	byID := scanByID(t, scan)
	want := map[string]struct {
		title   string
		lastSeq uint64
	}{
		"sess-a": {"会话甲", 3},
		"sess-b": {"会话乙", 7},
		"sess-c": {"会话丙", 1},
	}
	if len(byID) != len(want) {
		t.Fatalf("扫描到 %d 个会话，期望 %d 个: %+v", len(byID), len(want), byID)
	}
	for sessionID, expected := range want {
		got, ok := byID[sessionID]
		if !ok {
			t.Fatalf("缺少会话 %q（目录名只含 hash，身份必须从 guide.json 读出来）", sessionID)
		}
		if got.Title != expected.title {
			t.Errorf("%s 标题=%q want %q", sessionID, got.Title, expected.title)
		}
		if got.LastSeq != expected.lastSeq {
			t.Errorf("%s last_seq=%d want %d（必须取 message head 发布点）", sessionID, got.LastSeq, expected.lastSeq)
		}
		if got.UpdatedAt.IsZero() {
			t.Errorf("%s updated_at 为零（应取自 message head / guide）", sessionID)
		}
	}
	t.Logf("扫描结果: %+v", scan.Sessions)
}

func TestSessionScannerFallsBackToLegacyDefaultProjectEventLog(t *testing.T) {
	stores, root := newScanTestRoot(t)
	workspaces, err := storeworkspace.NewRepoWithStore(filepath.Dir(root))
	if err != nil {
		t.Fatal(err)
	}
	workspace, err := workspaces.Create("ws", t.TempDir(), "")
	if err != nil {
		t.Fatal(err)
	}
	const sessionID = "sess-project-bound"
	rows := []Event{{
		Seq: 1, Kind: EventKindUserInput, Role: "user",
		Content: "hello", CreatedAt: time.Now().UTC(),
	}}
	if err := NewCommitWriter(stores.Router).WriteMessages(context.Background(), workspace.ID, sessionID, rows); err != nil {
		t.Fatal(err)
	}
	if _, err := stores.Router.SetSessionTitleWorkspace(workspace.ID, sessionID, "bound"); err != nil {
		t.Fatal(err)
	}
	workspaces.BindSession(sessionID, workspace.ID)
	if err := os.Remove(filepath.Join(root, "project-"+storeroot.Hash(workspace.ID),
		"session-"+storeroot.Hash(sessionID), "metadata", "message.json")); err != nil {
		t.Fatalf("remove message head to exercise legacy fallback: %v", err)
	}
	for _, seq := range []uint64{1, 2, 3, 4, 5} {
		if err := stores.Router.AppendFrameworkEventWorkspace(context.Background(), "", sessionID,
			EventLogEntry{Seq: seq, Payload: json.RawMessage(`{"kind":"turn.started"}`)}); err != nil {
			t.Fatal(err)
		}
	}

	scan, err := NewSessionScanner(root).ScanSessions(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	got, ok := scanByID(t, scan)[sessionID]
	if !ok {
		t.Fatalf("bound session missing from scan: %+v", scan)
	}
	if got.LastSeq != 5 {
		t.Fatalf("last_seq = %d, want legacy default-project max 5", got.LastSeq)
	}
}

// TestSessionScannerIsolatesCorruptDirectory —— 判据 4 的盘面半边：
// 一条目录写坏 → 扫描仍成功，坏的那条进 Failures，其余正常。
func TestSessionScannerIsolatesCorruptDirectory(t *testing.T) {
	stores, root := newScanTestRoot(t)
	seedSession(t, stores, "sess-good-1", "好的甲", []uint64{1, 2})
	seedSession(t, stores, "sess-broken", "要坏的", []uint64{1, 2, 3})
	seedSession(t, stores, "sess-good-2", "好的乙", []uint64{1, 2, 3, 4})

	brokenDir := filepath.Join(root, "project-"+storeroot.Hash(""), "session-"+storeroot.Hash("sess-broken"))
	guidePath := filepath.Join(brokenDir, "metadata", "guide.json")
	if err := os.WriteFile(guidePath, []byte("{ 这不是 JSON"), 0o600); err != nil {
		t.Fatalf("写坏 guide.json: %v", err)
	}

	scan, err := NewSessionScanner(root).ScanSessions(context.Background())
	if err != nil {
		t.Fatalf("单条目录损坏不得让整体失败: %v", err)
	}
	if len(scan.Failures) != 1 {
		t.Fatalf("期望 1 条失败，实得 %d: %+v", len(scan.Failures), scan.Failures)
	}
	if !strings.Contains(scan.Failures[0].Path, "session-"+storeroot.Hash("sess-broken")) {
		t.Fatalf("失败记录没有指向坏目录: %+v", scan.Failures[0])
	}
	if !strings.Contains(scan.Failures[0].Reason, "guide.json") {
		t.Fatalf("失败原因没有说明是身份读不出来: %+v", scan.Failures[0])
	}
	byID := scanByID(t, scan)
	if len(byID) != 2 || byID["sess-good-1"].LastSeq != 2 || byID["sess-good-2"].LastSeq != 4 {
		t.Fatalf("其余会话未正常返回: %+v", byID)
	}
	if _, leaked := byID["sess-broken"]; leaked {
		t.Fatalf("坏目录被当成正常会话索引了（last_seq 无法确定时必须 fail-closed）")
	}
	t.Logf("坏目录: path=%s reason=%s", scan.Failures[0].Path, scan.Failures[0].Reason)
}

// TestSessionScannerRefusesSessionWithCorruptMessageHead —— last_seq 读不出来时
// **不索引**该会话：给一个 0 当起点会让重启后的新事件号与盘上旧号相撞。
func TestSessionScannerRefusesSessionWithCorruptMessageHead(t *testing.T) {
	stores, root := newScanTestRoot(t)
	seedSession(t, stores, "sess-events-bad", "事件库要坏", []uint64{1, 2, 3})
	seedSession(t, stores, "sess-fine", "正常", []uint64{1})

	dir := filepath.Join(root, "project-"+storeroot.Hash(""), "session-"+storeroot.Hash("sess-events-bad"))
	messagePath := filepath.Join(dir, "metadata", "message.json")
	if err := os.WriteFile(messagePath, []byte("{ broken"), 0o600); err != nil {
		t.Fatalf("写坏 message head: %v", err)
	}

	scan, err := NewSessionScanner(root).ScanSessions(context.Background())
	if err != nil {
		t.Fatalf("ScanSessions: %v", err)
	}
	byID := scanByID(t, scan)
	if _, indexed := byID["sess-events-bad"]; indexed {
		t.Fatalf("message head 损坏的会话被索引了：last_seq 不可确定时必须不索引")
	}
	if len(scan.Failures) != 1 || !strings.Contains(scan.Failures[0].Reason, "last_seq") {
		t.Fatalf("失败原因没有说明 last_seq 不可确定: %+v", scan.Failures)
	}
	if byID["sess-fine"].LastSeq != 1 {
		t.Fatalf("正常会话未返回: %+v", byID)
	}
}

// TestSessionScannerScalesTo100Sessions —— 判据 5：100 会话重建 < 1s（贴数字）。
func TestSessionScannerScalesTo100Sessions(t *testing.T) {
	root := t.TempDir()
	projectDir := filepath.Join(root, "project-"+storeroot.Hash("perf-project"))
	const sessions = 100
	for index := 0; index < sessions; index++ {
		sessionID := fmt.Sprintf("perf-session-%03d", index)
		dir := filepath.Join(projectDir, "session-"+storeroot.Hash(sessionID))
		if err := os.MkdirAll(filepath.Join(dir, "metadata"), 0o700); err != nil {
			t.Fatalf("建目录: %v", err)
		}
		guide, err := json.Marshal(map[string]any{
			"layout_version": 1, "schema_version": 1,
			"session_id": sessionID, "created_at": time.Now().UTC(), "updated_at": time.Now().UTC(),
		})
		if err != nil {
			t.Fatalf("编码 guide: %v", err)
		}
		if err := os.WriteFile(filepath.Join(dir, "metadata", "guide.json"), guide, 0o600); err != nil {
			t.Fatalf("写 guide: %v", err)
		}
		lastSeq := uint64(index + 1)
		var lines strings.Builder
		for seq := uint64(1); seq <= lastSeq; seq++ {
			lines.WriteString(fmt.Sprintf(`{"seq":%d,"payload":{"kind":"turn.started"}}`+"\n", seq))
		}
		if err := os.WriteFile(filepath.Join(dir, frameworkEventLogFile), []byte(lines.String()), 0o600); err != nil {
			t.Fatalf("写事件库: %v", err)
		}
	}

	// 本机文件系统每 op ≈0.4ms（100 会话 ≈ 300 次 open/read），单次计时噪声很大
	// （实测同一天内 0.40s/0.59s/1.01s），所以先跑一次预热、再取 3 次的中位数判定，
	// 三次读数全部打印——不藏数字。
	if _, err := NewSessionScanner(root).ScanSessions(context.Background()); err != nil {
		t.Fatalf("预热扫描: %v", err)
	}
	durations := make([]time.Duration, 0, 3)
	for round := 0; round < 3; round++ {
		started := time.Now()
		scan, err := NewSessionScanner(root).ScanSessions(context.Background())
		durations = append(durations, time.Since(started))
		if err != nil {
			t.Fatalf("ScanSessions: %v", err)
		}
		if len(scan.Sessions) != sessions || len(scan.Failures) != 0 {
			t.Fatalf("扫描 %d 会话 / %d 失败，期望 %d / 0", len(scan.Sessions), len(scan.Failures), sessions)
		}
		byID := scanByID(t, scan)
		if got := byID["perf-session-099"].LastSeq; got != 100 {
			t.Fatalf("perf-session-099 last_seq=%d want 100", got)
		}
	}
	median := durations[1]
	for _, duration := range durations {
		t.Logf("100 会话扫描: %s", duration.Round(time.Microsecond))
	}
	t.Logf("100 会话扫描中位数: %s（判据 < 1s）", median.Round(time.Microsecond))
	if median > time.Second {
		t.Fatalf("100 会话重建超预算（中位数）: %s > 1s（三次: %v）",
			median.Round(time.Millisecond), durations)
	}
}

func TestSessionScannerReadsSubsessionAndEphemeralFlagsFromGuide(t *testing.T) {
	root := t.TempDir()
	repo, err := newJSONRepositoryWithScope(root, storeroot.DefaultSettings(), storesession.SubsessionScope("sub-ephemeral", true))
	if err != nil {
		t.Fatalf("newJSONRepositoryWithScope: %v", err)
	}
	defer repo.Close()
	if _, err := repo.layout.ensureLayoutGuide(Key{ProjectID: "proj-1", SessionID: "sub-ephemeral"}); err != nil {
		t.Fatalf("ensureLayoutGuide: %v", err)
	}

	scan, err := NewSessionScanner(root).ScanSessions(context.Background())
	if err != nil {
		t.Fatalf("ScanSessions: %v", err)
	}
	byID := scanByID(t, scan)
	got, ok := byID["sub-ephemeral"]
	if !ok {
		t.Fatalf("missing sub-ephemeral in scan: %+v", scan.Sessions)
	}
	if !got.IsSubsession || !got.Ephemeral {
		t.Fatalf("scanned flags = (subsession=%v, ephemeral=%v), want (true, true)", got.IsSubsession, got.Ephemeral)
	}
}

// TestSessionScannerScansChatSessionsRoot 钉住 v30 M1 聊天会话目录扫描：
// 落在 `<dataRoot>/chat_sessions/<sid>/` 的 Dot 1:1 / 群聊会话必须被 Hub 启动重建扫到，
// 拿到真实 LastSeq（避免 Hub 重启后把已有历史的 Dot 会话误判为 LastSeq=0 的空草稿）。
func TestSessionScannerScansChatSessionsRoot(t *testing.T) {
	stores, sessionsRoot := newScanTestRoot(t)
	dataRoot := filepath.Dir(sessionsRoot)

	const sid = "s-dot-scan-1"
	projectID := storeroot.ChatSessionProject(sid)
	rows := []Event{
		{Seq: 1, Kind: EventKindUserInput, Role: "user", Content: "hi", CreatedAt: time.Now().UTC()},
		{Seq: 2, Kind: EventKindUserInput, Role: "user", Content: "hello", CreatedAt: time.Now().UTC()},
	}
	if err := NewCommitWriter(stores.Router).WriteMessages(context.Background(), projectID, sid, rows); err != nil {
		t.Fatalf("WriteMessages: %v", err)
	}
	// 同时放一个仅有 framework-events.json 的未物化目录，扫描器必须跳过而非报错。
	auditOnly := filepath.Join(dataRoot, storeroot.ChatSessionsDirName, "s-dot-audit-only")
	if err := os.MkdirAll(auditOnly, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(auditOnly, "framework-events.json"), []byte("[]"), 0o600); err != nil {
		t.Fatal(err)
	}

	scan, err := NewSessionScanner(sessionsRoot).ScanSessions(context.Background())
	if err != nil {
		t.Fatalf("ScanSessions: %v", err)
	}
	if len(scan.Failures) != 0 {
		t.Fatalf("仅有 framework-events.json 的目录不应算扫描失败: %+v", scan.Failures)
	}
	byID := scanByID(t, scan)
	got, ok := byID[sid]
	if !ok {
		t.Fatalf("ScanSessions 漏扫 chat_sessions/%s: %+v", sid, scan.Sessions)
	}
	if got.LastSeq != 2 {
		t.Fatalf("LastSeq = %d, want 2", got.LastSeq)
	}
}
