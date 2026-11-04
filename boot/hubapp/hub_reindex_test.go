package hubapp

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	apphub "github.com/RedHuang-0622/seelex/application/hub"
	hubsrv "github.com/RedHuang-0622/seelex/application/hub/server"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
	"github.com/RedHuang-0622/seelex/store"
	storeroot "github.com/RedHuang-0622/seelex/store/root"
)

// 本文件是 wi-p3-reindex 的**端到端**判据（真装配、真管道、真盘）：
//
//	1) 3 个会话目录（含已落盘事件）→ hub 冷启动 → session.list 立即 3 条且 last_seq 与盘一致；
//	2) hub 重启后再发事件 → 新 seq **严格大于**重启前最大值（逐条断言）；
//	3) 观察者按 from_cursor=重启前最大值重连 → 只收新事件，不重复旧事件；
//	4) 一条目录写坏 → 重建仍成功，坏的一条在 board.state 里可见，其余正常。

type reindexSeed struct {
	sessionID string
	title     string
	eventSeqs []uint64
}

// seedReindexSessions 用真实写入路径造会话，然后**关闭数据根**（RunHub 要自己开）。
func seedReindexSessions(t *testing.T, dataRoot string, seeds []reindexSeed) {
	t.Helper()
	allowMultiProcess := true
	stores, err := store.OpenStores(dataRoot, storeroot.Settings{AllowMultiProcess: &allowMultiProcess})
	if err != nil {
		t.Fatalf("OpenStores: %v", err)
	}
	for _, seed := range seeds {
		rows := []store.Event{{
			Seq: 1, Kind: store.EventKindUserInput, Role: "user",
			Content: "你好", CreatedAt: time.Now().UTC(),
		}}
		if err := store.NewCommitWriter(stores.Router).WriteMessages(context.Background(), "", seed.sessionID, rows); err != nil {
			t.Fatalf("写消息行 %s: %v", seed.sessionID, err)
		}
		if _, err := stores.Router.SetSessionTitleWorkspace("", seed.sessionID, seed.title); err != nil {
			t.Fatalf("写标题 %s: %v", seed.sessionID, err)
		}
		for _, seq := range seed.eventSeqs {
			if err := stores.Router.AppendFrameworkEventWorkspace(context.Background(), "", seed.sessionID,
				store.EventLogEntry{Seq: seq, Payload: json.RawMessage(`{"kind":"turn.started"}`)}); err != nil {
				t.Fatalf("落盘事件 %s seq=%d: %v", seed.sessionID, seq, err)
			}
		}
	}
	if err := stores.Close(); err != nil {
		t.Fatalf("关数据根: %v", err)
	}
}

// sessionDirOf 返回某个会话在数据根里的落点（目录名是 hash，测试要能直接改坏它）。
func sessionDirOf(dataRoot, sessionID string) string {
	return filepath.Join(dataRoot, "sessions-json", "project-"+storeroot.Hash(""), "session-"+storeroot.Hash(sessionID))
}

// startTestHub 起一个真 hub 并把 Serve 跑起来；返回停止函数（幂等）。
func startTestHub(t *testing.T, options HubOptions) (*HubApp, func()) {
	t.Helper()
	app, err := RunHub(options)
	if err != nil {
		t.Fatalf("RunHub: %v", err)
	}
	served := make(chan error, 1)
	go func() { served <- app.Serve() }()
	stopped := false
	stop := func() {
		if stopped {
			return
		}
		stopped = true
		if err := app.Shutdown(); err != nil {
			t.Errorf("Shutdown: %v", err)
		}
		if err := <-served; err != nil {
			t.Errorf("Serve: %v", err)
		}
	}
	t.Cleanup(stop)
	return app, stop
}

// dialTestHub 走真实发现路径连上板子并完成 hello。
func dialTestHub(t *testing.T, stateDir string) (*contracthub.FrameWriter, *contracthub.FrameReader, contracthub.HubUPID, func()) {
	t.Helper()
	endpoint, err := ReadHubEndpoint(stateDir)
	if err != nil {
		t.Fatalf("读 endpoint: %v", err)
	}
	installID := DeriveInstallID(stateDir)
	conn, err := hubsrv.Dial(context.Background(), endpoint.Pipe, 5*time.Second)
	if err != nil {
		t.Fatalf("Dial(%q): %v", endpoint.Pipe, err)
	}
	writer := contracthub.NewFrameWriter(conn)
	reader := contracthub.NewFrameReader(conn)
	hello, err := contracthub.NewRequestFrame("c-hello", contracthub.MethodHello, map[string]any{
		"install_id":   installID,
		"expected_hub": endpoint.HubUPID(installID),
		"driver_id":    "boot-reindex-test",
		"kind":         "tui",
	})
	if err != nil {
		t.Fatalf("构造 hello: %v", err)
	}
	writeAndRead(t, writer, reader, hello)
	return writer, reader, endpoint.HubUPID(installID), func() { _ = conn.Close() }
}

// listSessions 读 session.list，返回 (session_id → last_seq, 行数)。
func listSessions(t *testing.T, writer *contracthub.FrameWriter, reader *contracthub.FrameReader) (map[string]uint64, int) {
	t.Helper()
	frame, err := contracthub.NewRequestFrame("c-list", contracthub.MethodSessionList, map[string]any{})
	if err != nil {
		t.Fatalf("构造 session.list: %v", err)
	}
	reply := writeAndRead(t, writer, reader, frame)
	var listed struct {
		Sessions []contracthub.SessionEntry `json:"sessions"`
		Count    int                        `json:"count"`
	}
	if err := reply.DecodeResult(&listed); err != nil {
		t.Fatalf("解 session.list: %v", err)
	}
	lastSeqs := make(map[string]uint64, len(listed.Sessions))
	for _, entry := range listed.Sessions {
		lastSeqs[entry.SessionID] = entry.LastSeq
	}
	return lastSeqs, listed.Count
}

// boardState 读 board.state（索引重建的观察面）。
type boardStateShape struct {
	Sessions    []contracthub.SessionEntry `json:"sessions"`
	IndexErrors []apphub.ReindexFailure    `json:"index_errors"`
	Reindex     *struct {
		Scanned   int    `json:"scanned"`
		Indexed   int    `json:"indexed"`
		Seeded    int    `json:"seeded"`
		Failed    int    `json:"failed"`
		Root      string `json:"root"`
		ElapsedMS int64  `json:"elapsed_ms"`
	} `json:"reindex"`
}

func readBoardState(t *testing.T, writer *contracthub.FrameWriter, reader *contracthub.FrameReader) boardStateShape {
	t.Helper()
	frame, err := contracthub.NewRequestFrame("c-board", contracthub.MethodBoardState, map[string]any{})
	if err != nil {
		t.Fatalf("构造 board.state: %v", err)
	}
	reply := writeAndRead(t, writer, reader, frame)
	var state boardStateShape
	if err := reply.DecodeResult(&state); err != nil {
		t.Fatalf("解 board.state: %v", err)
	}
	return state
}

// registerObserver 注册观察者并读掉 synced，返回 synced 的游标表。
func registerObserver(t *testing.T, writer *contracthub.FrameWriter, reader *contracthub.FrameReader,
	observerID string, sessionID string, fromCursor uint64) map[string]uint64 {
	t.Helper()
	params := map[string]any{
		"observer_id": observerID,
		"driver_id":   "boot-reindex-test",
		"kind":        "tui",
		"filter":      map[string]any{"session_ids": []string{sessionID}},
		"queue_cap":   8,
	}
	if fromCursor > 0 {
		params["from_cursor"] = fromCursor
	}
	frame, err := contracthub.NewRequestFrame("c-register", contracthub.MethodObserverRegister, params)
	if err != nil {
		t.Fatalf("构造 observer.register: %v", err)
	}
	writeAndRead(t, writer, reader, frame)
	synced := readFrameWithin(t, reader, 5*time.Second)
	if synced.Method != contracthub.MethodSynced {
		t.Fatalf("注册后首帧=%q want synced（重启后没有可补的历史，不许伪造 replay）", synced.Method)
	}
	var syncedParams apphub.SyncedParams
	if err := synced.DecodeParams(&syncedParams); err != nil {
		t.Fatalf("解 synced: %v", err)
	}
	return syncedParams.Cursors
}

// appendAndPublish 走宿主的真实顺序：**先落盘、再推**（host.append 的硬约束）。
// 断言落盘 seq 与推送 seq 都等于 wantSeq —— 这两个计数器必须一起从盘上最大值续起。
func appendAndPublish(t *testing.T, app *HubApp, writer *contracthub.FrameWriter, reader *contracthub.FrameReader,
	sessionID string, wantSeq uint64) uint64 {
	t.Helper()
	journal := app.Journal()
	if journal == nil {
		t.Fatalf("hub 未装配事件库：先落盘后推是硬约束，测试不能绕过")
	}
	payload := json.RawMessage(fmt.Sprintf(`{"turn_id":"turn-%d","reason":"test"}`, wantSeq))
	stored, err := journal.Append(context.Background(), []apphub.JournalEntry{{
		SessionID: sessionID, Kind: contracthub.HostEventTurnStarted,
		At: time.Now().UTC(), Payload: payload,
	}})
	if err != nil {
		t.Fatalf("落盘事件: %v", err)
	}
	if len(stored) != 1 || stored[0] != wantSeq {
		t.Fatalf("落盘 seq=%v want [%d]（事件库也要从盘上最大值续起）", stored, wantSeq)
	}
	if _, err := app.Push().Publish(context.Background(), apphub.Event{
		SessionID: sessionID, Kind: apphub.PushKindEvent, At: time.Now().UTC(), Payload: payload,
	}); err != nil {
		t.Fatalf("Publish: %v", err)
	}
	frame := readFrameWithin(t, reader, 5*time.Second)
	if frame.Method != contracthub.MethodEvent {
		t.Fatalf("驱动收到 %q want event", frame.Method)
	}
	var params apphub.EventParams
	if err := frame.DecodeParams(&params); err != nil {
		t.Fatalf("解 event: %v", err)
	}
	if params.SessionID != sessionID {
		t.Fatalf("event.session_id=%q want %q", params.SessionID, sessionID)
	}
	if params.Seq != wantSeq {
		t.Fatalf("event.seq=%d want %d（推送 seq 必须严格接在盘上最大值之后）", params.Seq, wantSeq)
	}
	return params.Seq
}

// TestHubReindexColdStartAndSeqContinuity —— 判据 1/2/3：
// 冷启动索引 + last_seq 回读 + 重启后 seq 严格递增 + from_cursor 重连不重复。
func TestHubReindexColdStartAndSeqContinuity(t *testing.T) {
	stateDir := t.TempDir()
	dataRoot := t.TempDir()
	storePath := filepath.Join(dataRoot, "sessions")
	seedReindexSessions(t, dataRoot, []reindexSeed{
		{sessionID: "sess-one", title: "会话一", eventSeqs: []uint64{1, 2, 3}},
		{sessionID: "sess-two", title: "会话二", eventSeqs: []uint64{1, 2, 3, 4, 5, 6, 7}},
		{sessionID: "sess-three", title: "会话三"},
	})

	// ---- 第一次冷启动 ----
	var log bytes.Buffer
	options := testHubOptions(t, stateDir, nil)
	options.StorePath = storePath
	options.Out = &log
	first, stopFirst := startTestHub(t, options)
	writer, reader, _, closeConn := dialTestHub(t, stateDir)
	defer closeConn()

	lastSeqs, count := listSessions(t, writer, reader)
	if count != 3 {
		t.Fatalf("session.list 返回 %d 条，期望 3 条: %+v", count, lastSeqs)
	}
	for sessionID, want := range map[string]uint64{"sess-one": 3, "sess-two": 7, "sess-three": 0} {
		if got := lastSeqs[sessionID]; got != want {
			t.Fatalf("%s last_seq=%d want %d（必须与盘上一致）", sessionID, got, want)
		}
	}
	state := readBoardState(t, writer, reader)
	if state.Reindex == nil {
		t.Fatalf("board.state 没有重建摘要：运维看不出这块板重建过什么")
	}
	if state.Reindex.Scanned != 3 || state.Reindex.Indexed != 3 || state.Reindex.Failed != 0 {
		t.Fatalf("重建摘要不符: %+v", state.Reindex)
	}
	if len(state.IndexErrors) != 0 {
		t.Fatalf("健康数据根不应有索引错误: %+v", state.IndexErrors)
	}
	if journal := first.Journal(); journal != nil {
		if seq, err := journal.LastSeq(context.Background(), "sess-two"); err != nil || seq != 7 {
			t.Fatalf("事件库 last_seq=%d err=%v want 7（落盘 seq 也要从盘上续起）", seq, err)
		}
	}

	// 观察者按"盘上最大值"重连：重启后没有可补的历史，只允许 synced + 后续新事件。
	cursors := registerObserver(t, writer, reader, "obs-before-restart", "sess-two", 7)
	if got := cursors["sess-two"]; got != 7 {
		t.Fatalf("synced.cursors[sess-two]=%d want 7（游标必须停在声明的 from_cursor）", got)
	}
	// 判据 2 的前半：重启**前**也要接在盘上最大值之后（7 → 8）。
	if seq := appendAndPublish(t, first, writer, reader, "sess-two", 8); seq != 8 {
		t.Fatalf("冷启动后首条推送 seq=%d want 8", seq)
	}

	// ---- 重启 ----
	closeConn()
	stopFirst()

	second, _ := startTestHub(t, options)
	writer2, reader2, _, closeConn2 := dialTestHub(t, stateDir)
	defer closeConn2()

	lastSeqs, count = listSessions(t, writer2, reader2)
	// 重启前落盘过一条（seq=8），重启后从盘上读回的就是它：索引不是内存残留。
	if count != 3 || lastSeqs["sess-two"] != 8 {
		t.Fatalf("重启后索引不符: count=%d last=%+v（sess-two 期望 8）", count, lastSeqs)
	}

	// 判据 3：按"重启前已确认到的最大 seq"(=8) 重连——重播环里没有 8，
	// 首帧只能是 synced（registerObserver 已经断言），不许把 8 再吐一遍。
	cursors = registerObserver(t, writer2, reader2, "obs-after-restart", "sess-two", 8)
	if got := cursors["sess-two"]; got != 8 {
		t.Fatalf("重连后游标=%d want 8", got)
	}
	// 判据 2：重启后的新事件 seq 严格大于重启前最大值（逐条断言 9 → 10 → 11）。
	previous := uint64(8)
	for _, want := range []uint64{9, 10, 11} {
		got := appendAndPublish(t, second, writer2, reader2, "sess-two", want)
		if got <= previous {
			t.Fatalf("重启后 seq=%d 没有严格大于前值 %d: 观察者会把它当旧事件丢掉", got, previous)
		}
		previous = got
	}
	t.Logf("seq 时间线: 盘上 7 → 重启前 8 → 重启后 9/10/11（严格递增，重连不重复旧事件）")
	t.Logf("索引重建日志:\n%s", log.String())
}

// TestHubReindexKeepsGoingOnCorruptDirectory —— 判据 4：
// 一条目录写坏 → 重建仍成功（其余会话照常列出），坏的那条在 board.state 里可见。
func TestHubReindexKeepsGoingOnCorruptDirectory(t *testing.T) {
	stateDir := t.TempDir()
	dataRoot := t.TempDir()
	storePath := filepath.Join(dataRoot, "sessions")
	seedReindexSessions(t, dataRoot, []reindexSeed{
		{sessionID: "sess-ok-a", title: "好的甲", eventSeqs: []uint64{1, 2}},
		{sessionID: "sess-broken", title: "要坏的", eventSeqs: []uint64{1, 2, 3}},
		{sessionID: "sess-ok-b", title: "好的乙", eventSeqs: []uint64{1, 2, 3, 4}},
	})
	guidePath := filepath.Join(sessionDirOf(dataRoot, "sess-broken"), "metadata", "guide.json")
	if err := os.WriteFile(guidePath, []byte("{ 这不是 JSON"), 0o600); err != nil {
		t.Fatalf("写坏 guide.json: %v", err)
	}

	var log bytes.Buffer
	options := testHubOptions(t, stateDir, nil)
	options.StorePath = storePath
	options.Out = &log
	startTestHub(t, options)
	writer, reader, _, closeConn := dialTestHub(t, stateDir)
	defer closeConn()

	lastSeqs, count := listSessions(t, writer, reader)
	if count != 2 {
		t.Fatalf("session.list 返回 %d 条，期望 2 条（坏目录不索引）: %+v", count, lastSeqs)
	}
	if lastSeqs["sess-ok-a"] != 2 || lastSeqs["sess-ok-b"] != 4 {
		t.Fatalf("好目录的 last_seq 不符: %+v", lastSeqs)
	}
	if _, indexed := lastSeqs["sess-broken"]; indexed {
		t.Fatalf("坏目录被索引了（last_seq 不可确定时必须 fail-closed）")
	}
	state := readBoardState(t, writer, reader)
	if len(state.IndexErrors) != 1 {
		t.Fatalf("board.state.index_errors 有 %d 条，期望 1 条: %+v", len(state.IndexErrors), state.IndexErrors)
	}
	brokenHash := storeroot.Hash("sess-broken")
	if !strings.Contains(state.IndexErrors[0].Path, brokenHash) {
		t.Fatalf("索引错误没指向坏目录: %+v", state.IndexErrors[0])
	}
	if state.Reindex == nil || state.Reindex.Scanned != 3 || state.Reindex.Indexed != 2 || state.Reindex.Failed != 1 {
		t.Fatalf("重建摘要不符: %+v", state.Reindex)
	}
	t.Logf("坏目录在 board.state 可见: path=%s reason=%s", state.IndexErrors[0].Path, state.IndexErrors[0].Reason)
	t.Logf("索引重建日志:\n%s", log.String())
}
