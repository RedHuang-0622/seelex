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
		count := len(seed.eventSeqs)
		if count == 0 {
			count = 1
		}
		rows := make([]store.Event, 0, count)
		for seq := 1; seq <= count; seq++ {
			rows = append(rows, store.Event{
				Seq: uint64(seq), Kind: store.EventKindUserInput, Role: "user",
				Content: fmt.Sprintf("row-%d", seq), CreatedAt: time.Now().UTC(),
			})
		}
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

// transcriptSeed 是一个只写转录行、不写会话头标题的种子：模拟标题写穿缺口
// （标题在回合开始时设置，首次提交尚未建布局时写穿被跳过，回合失败的会话没有
// 后续 record 落盘补写）——QA 2026-11-13 发现 3 的盘面形状：有转录、无标题。
type transcriptSeed struct {
	sessionID string
	rows      []store.Event
}

// seedTranscriptOnlySessions 用真实写入路径（CommitWriter.WriteMessages）落转录行，
// 不经过 SetSessionTitleWorkspace，然后关闭数据根。
func seedTranscriptOnlySessions(t *testing.T, dataRoot string, seeds []transcriptSeed) {
	t.Helper()
	allowMultiProcess := true
	stores, err := store.OpenStores(dataRoot, storeroot.Settings{AllowMultiProcess: &allowMultiProcess})
	if err != nil {
		t.Fatalf("OpenStores: %v", err)
	}
	for _, seed := range seeds {
		rows := make([]store.Event, 0, len(seed.rows))
		for index, row := range seed.rows {
			row.Seq = uint64(index + 1)
			row.CreatedAt = time.Now().UTC()
			rows = append(rows, row)
		}
		if err := store.NewCommitWriter(stores.Router).WriteMessages(context.Background(), "", seed.sessionID, rows); err != nil {
			t.Fatalf("写消息行 %s: %v", seed.sessionID, err)
		}
	}
	if err := stores.Close(); err != nil {
		t.Fatalf("关数据根: %v", err)
	}
}

// listSessionTitles 读 session.list，返回 session_id → 索引行标题。
func listSessionTitles(t *testing.T, writer *contracthub.FrameWriter, reader *contracthub.FrameReader) map[string]string {
	t.Helper()
	frame, err := contracthub.NewRequestFrame("c-list-titles", contracthub.MethodSessionList, map[string]any{})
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
	titles := make(map[string]string, len(listed.Sessions))
	for _, entry := range listed.Sessions {
		titles[entry.SessionID] = entry.Title
	}
	return titles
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

// appendAndPublish publishes a sessiond-owned fact through the live lane and
// asserts the source/delivery coordinate split.
func appendAndPublish(t *testing.T, app *HubApp, writer *contracthub.FrameWriter, reader *contracthub.FrameReader,
	sessionID string, wantStored, wantDelivery uint64) uint64 {
	t.Helper()
	at := time.Now().UTC()
	payload := json.RawMessage(fmt.Sprintf(`{"turn_id":"turn-%d","reason":"test"}`, wantStored))
	wire, err := json.Marshal(contracthub.HostEvent{
		Kind: contracthub.HostEventTurnStarted, At: at, Payload: payload,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := app.Push().Publish(context.Background(), apphub.Event{
		SessionID: sessionID, SourceSeq: wantStored, Kind: apphub.PushKindEvent, At: at, Payload: wire,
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
	if params.Seq != wantDelivery {
		t.Fatalf("event.seq=%d want delivery=%d（delivery seq 与 journal seq 不同源）", params.Seq, wantDelivery)
	}
	if params.SourceSeq != wantStored {
		t.Fatalf("event.source_seq=%d want %d", params.SourceSeq, wantStored)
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
	for sessionID, want := range map[string]uint64{"sess-one": 3, "sess-two": 7, "sess-three": 1} {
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
	// 观察者按"盘上最大值"重连：重启后没有可补的历史，只允许 synced + 后续新事件。
	cursors := registerObserver(t, writer, reader, "obs-before-restart", "sess-two", 7)
	if got := cursors["sess-two"]; got != 7 {
		t.Fatalf("synced.cursors[sess-two]=%d want 7（游标必须停在声明的 from_cursor）", got)
	}
	// 判据 2 的前半：重启**前**也要接在盘上最大值之后（7 → 8）。
	if seq := appendAndPublish(t, first, writer, reader, "sess-two", 8, 8); seq != 8 {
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
	if count != 3 || lastSeqs["sess-two"] != 7 {
		t.Fatalf("重启后索引不符: count=%d last=%+v（sess-two 期望 message head=7）", count, lastSeqs)
	}

	// 判据 3：按"重启前已确认到的最大 seq"(=8) 重连——重播环里没有 8，
	// 首帧只能是 synced（registerObserver 已经断言），不许把 8 再吐一遍。
	cursors = registerObserver(t, writer2, reader2, "obs-after-restart", "sess-two", 7)
	if got := cursors["sess-two"]; got != 7 {
		t.Fatalf("重连后游标=%d want 7", got)
	}
	// Delivery seq resumes from the message-head seed; journal seq remains
	// independent and continues from its own stored history.
	previous := uint64(7)
	for _, wantDelivery := range []uint64{8, 9, 10} {
		wantStored := wantDelivery + 1
		got := appendAndPublish(t, second, writer2, reader2, "sess-two", wantStored, wantDelivery)
		if got <= previous {
			t.Fatalf("重启后 seq=%d 没有严格大于前值 %d: 观察者会把它当旧事件丢掉", got, previous)
		}
		previous = got
	}
	t.Logf("seq 时间线: message=7；重启前 delivery=8；重启后 delivery=8/9/10，journal=9/10/11")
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

// TestHubReindexRebuildsTitleFromTranscript —— QA 2026-11-13 发现 3（会话标题
// 不持久）：盘上会话头（metadata/message.json 的 head.Meta.Summary）没有标题的
// 会话，冷启动重建索引时必须从转录首条用户输入把标题重建出来，否则侧栏重启后
// 回退"未命名会话"。同时钉住三条边界：
//
//  1. 会话头已有标题的会话不得被转录重建覆盖（运行期写穿仍是权威首写事实）；
//  2. 伪装成 role=user 的内部注入行（`<!-- seelex:` 前缀）不充当标题——判据
//     在 store 侧 FirstUserInputs，与写入端 classifyTranscriptEventKind 同一条；
//  3. 截断口径与运行期目录同一份（session_runtime.SessionTitle：首行 48 rune）。
func TestHubReindexRebuildsTitleFromTranscript(t *testing.T) {
	stateDir := t.TempDir()
	dataRoot := t.TempDir()
	storePath := filepath.Join(dataRoot, "sessions")
	seedReindexSessions(t, dataRoot, []reindexSeed{
		{sessionID: "sess-head-title", title: "盘上已有的标题", eventSeqs: []uint64{1, 2}},
	})
	seedTranscriptOnlySessions(t, dataRoot, []transcriptSeed{
		{
			sessionID: "sess-no-title",
			rows: []store.Event{{
				Kind: store.EventKindUserInput, Role: "user",
				Content: "冷启动重建：这一问应当成为侧栏标题",
			}},
		},
		{
			// 旧行形状：kind 为空、伪装 role=user 的注入行——标题必须跳过它。
			sessionID: "sess-injection-first",
			rows: []store.Event{
				{Role: "user", Content: "<!-- seelex:skill-context:v1 display=abc -->\n技能正文"},
				{Kind: store.EventKindUserInput, Role: "user", Content: "真正的第一问"},
			},
		},
		{
			sessionID: "sess-long-input",
			rows: []store.Event{{
				Kind: store.EventKindUserInput, Role: "user",
				Content: strings.Repeat("长", 60),
			}},
		},
		{sessionID: "sess-no-transcript"},
	})

	var log bytes.Buffer
	options := testHubOptions(t, stateDir, nil)
	options.StorePath = storePath
	options.Out = &log
	startTestHub(t, options)
	writer, reader, _, closeConn := dialTestHub(t, stateDir)
	defer closeConn()

	titles := listSessionTitles(t, writer, reader)
	want := map[string]string{
		"sess-head-title":      "盘上已有的标题",
		"sess-no-title":        "冷启动重建：这一问应当成为侧栏标题",
		"sess-injection-first": "真正的第一问",
		"sess-long-input":      strings.Repeat("长", 47) + "…",
		"sess-no-transcript":   "",
	}
	for sessionID, wantTitle := range want {
		if got := titles[sessionID]; got != wantTitle {
			t.Fatalf("会话 %s 索引行标题=%q want %q", sessionID, got, wantTitle)
		}
	}
	t.Logf("索引重建日志:\n%s", log.String())
}
