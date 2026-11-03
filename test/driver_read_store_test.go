package test

// driver_read_store_test.go —— W4 的端到端判据：**读面过 host.invoke 隧道**。
//
// 本文件原来钉的是"板子自己链 store 读库"（wi-p4-store-reads）；W4 之后读的执行体
// 搬到了 sessiond，所以判据也换了立场：
//
//   - 板这一侧**没有任何 store 句柄**（连 `StorePath` 都没给，索引与租约都是注入的），
//     仍然能读出盘上真实的行——这直接证明"读的不是板自己查库"；
//   - 宿主侧用的是**生产的注册函数** `boot.SessionReadInvocations`（不是测试桩），
//     外面只包一层计数：计数非零 = 读请求真的到过宿主进程的那一侧；
//   - 没有宿主时读面**明确失败**（HOST_UNREACHABLE），不是"空页"；
//   - 宿主没注册这个方法时板子转述宿主的 METHOD_NOT_IMPLEMENTED（原样上抛，不猜能力）。
//
// 与 `test/driver_read_ports_test.go` 的分工：那边钉协议形状（注入只读端口），
// 这边钉数据来源与路由（隧道 + 宿主侧真 store）。

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	apphub "github.com/RedHuang-0622/seelex/application/hub"
	hubsrv "github.com/RedHuang-0622/seelex/application/hub/server"
	"github.com/RedHuang-0622/seelex/backend/limit/approval"
	"github.com/RedHuang-0622/seelex/boot"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
	"github.com/RedHuang-0622/seelex/driver/hubclient"
	"github.com/RedHuang-0622/seelex/driver/port"
	"github.com/RedHuang-0622/seelex/kernel/limit"
	"github.com/RedHuang-0622/seelex/store"
	storeroot "github.com/RedHuang-0622/seelex/store/root"
)

// seedStoreRows 用真实写入路径（CommitWriter）把 rows 行写进默认项目的会话目录。
//
// 不用夹具直接落盘：判据要的就是"盘上真实数据"，手搓 JSON 会把 shard 命名、
// head 发布点、seq 分配三处口径一起绕过，读面再绿也证明不了什么。
func seedStoreRows(t *testing.T, dataRoot, sessionID, title string, rows int) {
	t.Helper()
	allowMultiProcess := true
	stores, err := store.OpenStores(dataRoot, storeroot.Settings{AllowMultiProcess: &allowMultiProcess})
	if err != nil {
		t.Fatalf("OpenStores: %v", err)
	}
	defer func() {
		if err := stores.Close(); err != nil {
			t.Fatalf("关数据根: %v", err)
		}
	}()
	events := make([]store.Event, 0, rows)
	for index := 0; index < rows; index++ {
		role, kind := "user", store.EventKindUserInput
		if index%2 == 1 {
			role, kind = "assistant", ""
		}
		events = append(events, store.Event{
			Seq: uint64(index + 1), Kind: kind, Role: role,
			MessageID: fmt.Sprintf("msg-%d", index+1),
			Content:   fmt.Sprintf("第 %d 行", index+1), CreatedAt: time.Now().UTC(),
		})
	}
	if err := store.NewCommitWriter(stores.Router).WriteMessages(context.Background(), "", sessionID, events); err != nil {
		t.Fatalf("写消息行 %s: %v", sessionID, err)
	}
	if _, err := stores.Router.SetSessionTitleWorkspace("", sessionID, title); err != nil {
		t.Fatalf("写标题 %s: %v", sessionID, err)
	}
}

// hostReadInvocations 打开数据根的 store 句柄并装出**生产那一个**读面注册表。
//
// W4 起板侧不再自己查库：`session.snapshot` / `session.history` 由该会话的宿主执行。
// 用例里的"宿主"是 fakeHost（只走协议、不装引擎），所以这里给它一份真的执行体：
// `boot.SessionReadInvocations` 就是 seelex-sessiond 用的那个函数，不是测试桩。
func hostReadInvocations(t *testing.T, dataRoot, storePath string) map[string]boot.InvokeHandler {
	t.Helper()
	allowMultiProcess := true
	stores, err := store.OpenStores(dataRoot, storeroot.Settings{AllowMultiProcess: &allowMultiProcess})
	if err != nil {
		t.Fatalf("宿主侧打开数据根: %v", err)
	}
	t.Cleanup(func() {
		if err := stores.Close(); err != nil {
			t.Errorf("关宿主侧数据根: %v", err)
		}
	})
	invocations := boot.SessionReadInvocations(stores, storePath)
	if invocations == nil {
		t.Fatal("宿主侧读面注册表为空（有 store 时必须非空）")
	}
	return invocations
}

// helloFeatures 用一条独立连接读 `hello` 回执里的 features（板子的事实自述）。
func helloFeatures(t *testing.T, pipePath, stateDir string) (map[string]string, int, []string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	conn, err := hubsrv.Dial(ctx, pipePath, 10*time.Second)
	if err != nil {
		t.Fatalf("hello 探针连板失败: %v", err)
	}
	defer func() { _ = conn.Close() }()
	readSide, writeSide, writeExtra, splitErr := hubsrv.SplitDuplex(conn)
	if splitErr != nil {
		t.Fatalf("拆分 hello 探针连接失败: %v", splitErr)
	}
	if writeExtra != nil {
		defer func() { _ = writeExtra.Close() }()
	}
	writer := contracthub.NewFrameWriter(writeSide)
	reader := contracthub.NewFrameReader(readSide)
	frame, err := contracthub.NewRequestFrame("hello-probe", contracthub.MethodHello, map[string]any{
		"install_id": boot.DeriveInstallID(stateDir),
		"driver_id":  "read-api-probe",
		"kind":       "driver",
	})
	if err != nil {
		t.Fatalf("编码 hello: %v", err)
	}
	if err := writer.WriteFrame(frame); err != nil {
		t.Fatalf("发 hello: %v", err)
	}
	reply, err := reader.ReadFrame()
	if err != nil {
		t.Fatalf("读 hello 回执: %v", err)
	}
	if reply.Error != nil {
		t.Fatalf("hello 失败: %s %s", reply.Error.Code, reply.Error.Message)
	}
	var welcome struct {
		ProtoVersion int               `json:"proto_version"`
		Features     map[string]string `json:"features"`
		Implemented  []string          `json:"implemented"`
	}
	if err := reply.DecodeResult(&welcome); err != nil {
		t.Fatalf("解 hello 回执: %v", err)
	}
	return welcome.Features, welcome.ProtoVersion, welcome.Implemented
}

// boardWithoutStore 起一块**没有 store 句柄**的板：索引与租约都是注入的。
//
// 这是本文件几乎所有用例的前提：板不认识数据根，能读出内容就只能是通过隧道让
// 宿主去读。`--store-path` 空 = 事件库/租约仲裁都不在板里（本文件的判据也不需要它们）。
func boardWithoutStore(t *testing.T, sessionID, title string) (*boot.HubApp, string, string) {
	t.Helper()
	stateDir := t.TempDir()
	pipePath := driverPipePath(t)
	index := apphub.NewMemoryIndex()
	if err := index.Put(context.Background(), contracthub.SessionEntry{
		SessionID: sessionID, State: contracthub.SessionStateActive, Title: title,
		UpdatedAt: time.Now().UTC(), LastActiveAt: time.Now().UTC(),
	}); err != nil {
		t.Fatalf("写索引: %v", err)
	}
	leases := apphub.NewMemoryLeases()
	leases.Now = time.Now
	app, err := boot.RunHub(boot.HubOptions{
		Version:  "reads-tunnel-test",
		Out:      io.Discard,
		StateDir: stateDir,
		PipePath: pipePath,
		Index:    index,
		Leases:   leases,
		// 刻意不给 StorePath、不注入 Reads：读面只有宿主隧道这一条路。
		HistoryWindow: limit.Get().HistoryWindow,
		BootID:        "boot-reads-tunnel-test",
		Now:           time.Now,
	})
	if err != nil {
		t.Fatalf("RunHub: %v", err)
	}
	served := make(chan error, 1)
	go func() { served <- app.Serve() }()
	t.Cleanup(func() {
		if err := app.Shutdown(); err != nil {
			t.Errorf("Shutdown: %v", err)
		}
		if err := <-served; err != nil {
			t.Errorf("Serve: %v", err)
		}
	})
	return app, pipePath, stateDir
}

// dialDriver 起一条真驱动连接（与 TUI/GUI 同一个 hubclient）。
func dialDriver(t *testing.T, pipePath, stateDir string) *hubclient.Client {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	conn, err := hubsrv.Dial(ctx, pipePath, 10*time.Second)
	if err != nil {
		t.Fatalf("驱动连板失败: %v", err)
	}
	readSide, writeSide, writeExtra, splitErr := hubsrv.SplitDuplex(conn)
	if splitErr != nil {
		t.Fatalf("拆分驱动连接失败: %v", splitErr)
	}
	client, err := hubclient.Dial(hubclient.Options{
		Link: hubclient.Link{Read: readSide, Write: writeSide, Close: func() error {
			if writeExtra != nil {
				_ = writeExtra.Close()
			}
			return conn.Close()
		}},
		InstallID: boot.DeriveInstallID(stateDir),
		DriverID:  "seelex-tui",
		Kind:      "tui",
	})
	if err != nil {
		t.Fatalf("驱动 hello 失败: %v", err)
	}
	t.Cleanup(func() { _ = client.Close() })
	return client
}

// countedInvocation 在宿主侧的注册函数外面套一层计数（判据：读请求真的到过宿主）。
func countedInvocation(next boot.InvokeHandler, counter *int64) boot.InvokeHandler {
	return func(ctx context.Context, params json.RawMessage) (any, error) {
		atomic.AddInt64(counter, 1)
		return next(ctx, params)
	}
}

// TestDriverReadsOverHostTunnel 是 W4 本体的主判据。
func TestDriverReadsOverHostTunnel(t *testing.T) {
	window := limit.Get().HistoryWindow
	const sessionID = "sess-tunnel"
	total := window + 55

	// 数据根只属于宿主：板那边一个字都没有（见 boardWithoutStore）。
	dataRoot := t.TempDir()
	storePath := filepath.Join(dataRoot, "sessions")
	seedStoreRows(t, dataRoot, sessionID, "盘上会话", total)
	allowMultiProcess := true
	hostStores, err := store.OpenStores(dataRoot, storeroot.Settings{AllowMultiProcess: &allowMultiProcess})
	if err != nil {
		t.Fatalf("宿主打开数据根: %v", err)
	}
	t.Cleanup(func() {
		if err := hostStores.Close(); err != nil {
			t.Errorf("关宿主数据根: %v", err)
		}
	})

	_, pipePath, stateDir := boardWithoutStore(t, sessionID, "板侧索引标题")

	// 宿主侧读面 = **生产那一个**注册函数，只多一层计数。
	var snapshotCalls, historyCalls int64
	invocations := boot.SessionReadInvocations(hostStores, storePath)
	if invocations == nil {
		t.Fatal("宿主侧读面注册表为空（生产路径要求它在有 store 时非空）")
	}
	invocations[apphub.UnitMethodSessionSnapshot] = countedInvocation(
		invocations[apphub.UnitMethodSessionSnapshot], &snapshotCalls)
	invocations[apphub.UnitMethodSessionHistory] = countedInvocation(
		invocations[apphub.UnitMethodSessionHistory], &historyCalls)

	host, err := boot.RunHost(boot.HostOptions{
		PipePath: pipePath, StateDir: stateDir, SessionID: sessionID,
		DataRoot: dataRoot, Turn: &scriptedTurn{deltas: []string{"好"}},
		Out: io.Discard, ErrOut: io.Discard,
		Invocations: invocations,
	})
	if err != nil {
		t.Fatalf("起宿主失败: %v", err)
	}
	go func() { _ = host.Serve() }()
	t.Cleanup(func() { _ = host.Shutdown("测试结束") })

	// `read_api` 如实报"走隧道"：这是"这块板读的是谁"的现场判据。
	features, protoVersion, implemented := helloFeatures(t, pipePath, stateDir)
	if features["read_api"] != "host.invoke" {
		t.Fatalf("hello.features.read_api = %q，期望 host.invoke（W4：读面过宿主隧道）", features["read_api"])
	}
	t.Logf("hello → proto_version=%d read_api=%s history_window=%s implemented=%d 个方法",
		protoVersion, features["read_api"], features["history_window"], len(implemented))

	client := dialDriver(t, pipePath, stateDir)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	// 宿主的 host.register 与板侧的宿主绑定是异步的：有界重试，不靠固定 sleep。
	var snapshot port.Snapshot
	deadline := time.Now().Add(20 * time.Second)
	for {
		snapshot, err = client.Snapshot(ctx, sessionID, 0)
		if err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("session.snapshot 一直失败（宿主可能没注册上）: err=%v code=%q", err, hubclient.CodeOf(err))
		}
		time.Sleep(20 * time.Millisecond)
	}

	// ---- 判据 1：板侧无 store 句柄，快照读的却是盘上真实数据 ----
	if len(snapshot.Rows) != window {
		t.Fatalf("快照 %d 行，limits.history_window=%d", len(snapshot.Rows), window)
	}
	firstRow, lastRow := snapshot.Rows[0], snapshot.Rows[len(snapshot.Rows)-1]
	if lastRow.Seq != uint64(total) || lastRow.Content != fmt.Sprintf("第 %d 行", total) {
		t.Fatalf("快照末行 seq=%d content=%q，期望 seq=%d content=\"第 %d 行\"（盘上最后一行）",
			lastRow.Seq, lastRow.Content, total, total)
	}
	if firstRow.Seq != uint64(total-window+1) || firstRow.ID != fmt.Sprintf("msg-%d", total-window+1) {
		t.Fatalf("快照首行 seq=%d row_id=%q，期望 seq=%d row_id=msg-%d",
			firstRow.Seq, firstRow.ID, total-window+1, total-window+1)
	}
	if snapshot.Title != "盘上会话" {
		t.Fatalf("标题 = %q，期望 盘上会话（来自宿主侧 message head）", snapshot.Title)
	}
	if snapshot.Window.WindowSize != window || snapshot.Window.Limit != window || !snapshot.Window.HasMore {
		t.Fatalf("回执窗口 = %+v，期望 window_size=limit=%d has_more=true", snapshot.Window, window)
	}
	t.Logf("session.snapshot(隧道) → rows=%d limit=%d window_size=%d has_more=%v 区间=[%d..%d] title=%q",
		len(snapshot.Rows), snapshot.Window.Limit, snapshot.Window.WindowSize,
		snapshot.Window.HasMore, firstRow.Seq, lastRow.Seq, snapshot.Title)

	// ---- 判据 1/2：三页相邻重叠 = 接缝行，页内无空洞（每页都是一次 host.invoke）----
	const pageSize = 40
	first, err := client.History(ctx, sessionID, 0, pageSize)
	if err != nil {
		t.Fatalf("session.history(tail): %v", err)
	}
	pages := []port.HistoryPage{first}
	for page := 2; page <= 3; page++ {
		before := pages[len(pages)-1].Rows[0].Seq
		next, err := client.History(ctx, sessionID, before, pageSize)
		if err != nil {
			t.Fatalf("session.history（第 %d 页）: %v", page, err)
		}
		if !next.Window.SeamFound {
			t.Fatalf("第 %d 页的接缝行 %d 不存在（seam_found=false）", page, before)
		}
		pages = append(pages, next)
	}
	for index := 1; index < len(pages); index++ {
		previous, current := pages[index-1], pages[index]
		if current.Rows[len(current.Rows)-1].Seq != previous.Rows[0].Seq {
			t.Fatalf("第 %d/%d 页没有重叠：上一页首行=%d 本页末行=%d",
				index, index+1, previous.Rows[0].Seq, current.Rows[len(current.Rows)-1].Seq)
		}
		if len(current.Rows) != pageSize {
			t.Fatalf("第 %d 页 %d 行，期望 %d 行", index+1, len(current.Rows), pageSize)
		}
		for position := 1; position < len(current.Rows); position++ {
			if current.Rows[position].Seq != current.Rows[position-1].Seq+1 {
				t.Fatalf("第 %d 页内部有空洞：%d → %d",
					index+1, current.Rows[position-1].Seq, current.Rows[position].Seq)
			}
		}
	}
	t.Logf("session.history(隧道) 三页 → p1=[%d..%d] p2=[%d..%d] p3=[%d..%d]",
		pages[0].Rows[0].Seq, pages[0].Rows[len(pages[0].Rows)-1].Seq,
		pages[1].Rows[0].Seq, pages[1].Rows[len(pages[1].Rows)-1].Seq,
		pages[2].Rows[0].Seq, pages[2].Rows[len(pages[2].Rows)-1].Seq)

	// ---- 判据 3：读请求真的到过宿主（宿主侧计数；板侧没有别的读法）----
	if got := atomic.LoadInt64(&snapshotCalls); got < 1 {
		t.Fatalf("宿主侧 session.snapshot 计数 = %d：读请求没有经过宿主", got)
	}
	if got := atomic.LoadInt64(&historyCalls); got < 3 {
		t.Fatalf("宿主侧 session.history 计数 = %d，期望 >=3（三页各一次 host.invoke）", got)
	}
	t.Logf("宿主侧计数 → session.snapshot=%d session.history=%d（板侧没有 StorePath：板不认识数据根）",
		atomic.LoadInt64(&snapshotCalls), atomic.LoadInt64(&historyCalls))
}

// TestDriverReadsWithoutHostIsExplicit 是负向判据：没有宿主时读面**明确失败**。
//
// 不许折叠成"空页"：驱动会把空页渲染成"这个会话没有历史"，而那是假事实。
func TestDriverReadsWithoutHostIsExplicit(t *testing.T) {
	const sessionID = "sess-nohost"
	_, pipePath, stateDir := boardWithoutStore(t, sessionID, "有索引但没宿主")
	client := dialDriver(t, pipePath, stateDir)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	snapshot, err := client.Snapshot(ctx, sessionID, 0)
	if err == nil {
		t.Fatalf("没有宿主时必须失败，却拿到了 %d 行（空结果也是失败）", len(snapshot.Rows))
	}
	if code := hubclient.CodeOf(err); code != contracthub.ErrCodeHostUnreachable {
		t.Fatalf("错误码 = %q，期望 HOST_UNREACHABLE（宿主没绑定）：%v", code, err)
	}
	page, err := client.History(ctx, sessionID, 0, 20)
	if err == nil {
		t.Fatalf("没有宿主时 session.history 必须失败，却拿到了 %d 行", len(page.Rows))
	}
	if code := hubclient.CodeOf(err); code != contracthub.ErrCodeHostUnreachable {
		t.Fatalf("session.history 错误码 = %q，期望 HOST_UNREACHABLE：%v", code, err)
	}
	t.Logf("没有宿主 → session.snapshot/session.history 各回 HOST_UNREACHABLE（%v）", err)
}

// TestDriverReadsUnregisteredUnitMethodIsTransparent 是第三条失败姿态：
// 宿主在，但**没注册**这个方法 → 板子原样转述宿主的 METHOD_NOT_IMPLEMENTED。
//
// 板子不替宿主猜能力（不做"没有就算空"的降级），也不自己编一个错误码。
func TestDriverReadsUnregisteredUnitMethodIsTransparent(t *testing.T) {
	const sessionID = "sess-unregistered"
	_, pipePath, stateDir := boardWithoutStore(t, sessionID, "宿主没注册读方法")
	host, err := boot.RunHost(boot.HostOptions{
		PipePath: pipePath, StateDir: stateDir, SessionID: sessionID,
		DataRoot: t.TempDir(), Turn: &scriptedTurn{deltas: []string{"好"}},
		Out: io.Discard, ErrOut: io.Discard,
		// 空注册表 = 这个进程不承载内容（METHOD_NOT_IMPLEMENTED 的诚实来源）。
		Invocations: nil,
	})
	if err != nil {
		t.Fatalf("起宿主失败: %v", err)
	}
	go func() { _ = host.Serve() }()
	t.Cleanup(func() { _ = host.Shutdown("测试结束") })

	client := dialDriver(t, pipePath, stateDir)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	var code string
	deadline := time.Now().Add(20 * time.Second)
	for {
		_, err = client.Snapshot(ctx, sessionID, 0)
		code = hubclient.CodeOf(err)
		// 宿主刚 register、绑定还没落到路由表时是 HOST_UNREACHABLE：那一态不是本用例的
		// 判据对象（上一条用例已钉），等它变成"宿主回的"再断言。
		if code != contracthub.ErrCodeHostUnreachable {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("20s 内宿主的读方法始终没被执行到（一直 HOST_UNREACHABLE）: %v", err)
		}
		time.Sleep(20 * time.Millisecond)
	}
	if code != hubsrv.LocalCodeMethodNotImplemented {
		t.Fatalf("错误码 = %q，期望宿主回的 METHOD_NOT_IMPLEMENTED（原样转述）: %v", code, err)
	}
	if err == nil {
		t.Fatal("未注册的读方法必须报错，不许回空内容")
	}
	t.Logf("宿主没注册读方法 → 板子原样转述 %s（%v）", code, err)
}

// TestDriverReadsPendingPromptClosure 保留原来的审批闭环判据：待决项投影 +
// 裁决真的转给宿主 + 结案后消失。
//
// 它用**注入的只读端口**（本文件的假宿主不回答 host.invoke）：这条用例测的是
// 审批事实的投影与裁决路径，不是读的数据来源——后者由上面的隧道用例钉。
func TestDriverReadsPendingPromptClosure(t *testing.T) {
	window := limit.Get().HistoryWindow
	const sessionID = "sess-disk"
	total := window + 55

	stateDir := t.TempDir()
	dataRoot := t.TempDir()
	storePath := filepath.Join(dataRoot, "sessions")
	seedStoreRows(t, dataRoot, sessionID, "盘上会话", total)

	pipePath := driverPipePath(t)
	app, err := boot.RunHub(boot.HubOptions{
		Version:       "store-reads-test",
		Out:           io.Discard,
		StateDir:      stateDir,
		PipePath:      pipePath,
		StorePath:     storePath,
		Reads:         newReadFixture(window),
		HistoryWindow: window,
		BootID:        "boot-store-reads-test",
		Now:           time.Now,
	})
	if err != nil {
		t.Fatalf("RunHub: %v", err)
	}
	served := make(chan error, 1)
	go func() { served <- app.Serve() }()
	t.Cleanup(func() {
		if err := app.Shutdown(); err != nil {
			t.Errorf("Shutdown: %v", err)
		}
		if err := <-served; err != nil {
			t.Errorf("Serve: %v", err)
		}
	})

	client := dialDriver(t, pipePath, stateDir)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	if _, err := client.Snapshot(ctx, sessionID, 0); err != nil {
		t.Fatalf("session.snapshot: %v", err)
	}

	// ---- 判据 3：待决项来自审批 broker 的**真实待批项** ----
	host := dialFakeHost(t, pipePath, stateDir)
	upid := host.register(sessionID)

	broker := approval.NewApprovalBroker(nil)
	decided := make(chan approval.ApprovalDecision, 1)
	requestErr := make(chan error, 1)
	go func() {
		decision, err := broker.Request(ctx, approval.ApprovalRequest{
			ID: "dec-disk-1", SessionID: sessionID,
			Question: "允许写主工作区吗？",
			Options: []approval.InteractionOption{
				{ID: "approve", Label: "同意"}, {ID: "deny", Label: "拒绝"},
			},
			Risk: "high", ToolName: "bash", Preview: "git commit -m x",
		})
		if err != nil {
			requestErr <- err
			return
		}
		decided <- decision
	}()
	pending := waitPendingApproval(t, broker, sessionID)
	// 线上投影的事实源就是 broker 手里那份待批项（唯一投影点：boot.ApprovalInteractionView）。
	view := boot.ApprovalInteractionView(pending)
	if _, err := host.call(contracthub.MethodHostApprovalOpen, map[string]any{
		"upid": upid, "decision_id": view.ID, "interaction": view,
	}); err != nil {
		t.Fatalf("host.approval.open: %v", err)
	}
	withPrompt, err := client.Snapshot(ctx, sessionID, 0)
	if err != nil {
		t.Fatalf("session.snapshot（带待决项）: %v", err)
	}
	if withPrompt.Interaction == nil {
		t.Fatalf("快照没有带出待决项（host.approval.open 的投影丢了）")
	}
	got := withPrompt.Interaction
	if got.ID != pending.ID || got.Question != "允许写主工作区吗？" || got.Risk != "high" {
		t.Fatalf("待决项投影不符：%+v（broker 手里是 %+v）", got, pending)
	}
	if len(got.Options) != 2 || got.Options[0].ID != "approve" || got.Options[1].ID != "deny" {
		t.Fatalf("选项表不符：%+v（顺序即界面上 1/2/3 的顺序）", got.Options)
	}
	t.Logf("session.snapshot → interaction{id=%s question=%q risk=%s options=[%s,%s] tool=%s}",
		got.ID, got.Question, got.Risk, got.Options[0].ID, got.Options[1].ID, got.ToolName)

	// ---- 裁决闭环：线上 answer → 宿主 host.resolve → broker 真的收到 ----
	receipt, err := client.AnswerInteraction(ctx, port.AnswerRequest{
		SessionID: sessionID, InteractionID: got.ID, OptionID: "approve", ClientMsgID: "m-disk-1",
	})
	if err != nil {
		t.Fatalf("interaction.answer: %v", err)
	}
	if !receipt.Accepted {
		t.Fatalf("裁决回执 = %+v，期望 accepted", receipt)
	}
	resolved, ok := host.nextInbound(5 * time.Second)
	if !ok || resolved.Method != contracthub.MethodHostResolve {
		t.Fatalf("宿主没有收到 host.resolve（got %q ok=%v）", resolved.Method, ok)
	}
	var resolve contracthub.HostResolveParams
	if err := resolved.DecodeParams(&resolve); err != nil {
		t.Fatalf("解 host.resolve: %v", err)
	}
	if resolve.DecisionID != got.ID || resolve.OptionID != "approve" {
		t.Fatalf("下行裁决 = %+v，期望 decision=%s option=approve", resolve, got.ID)
	}
	if err := broker.Resolve(resolve.DecisionID, approval.ApprovalDecision{OptionID: resolve.OptionID}); err != nil {
		t.Fatalf("broker.Resolve: %v", err)
	}
	select {
	case decision := <-decided:
		if decision.OptionID != "approve" {
			t.Fatalf("broker 收到的裁决 = %+v，期望 approve", decision)
		}
	case err := <-requestErr:
		t.Fatalf("broker.Request: %v", err)
	case <-time.After(5 * time.Second):
		t.Fatalf("broker 5s 内没有收到裁决")
	}
	if _, err := host.call(contracthub.MethodHostApprovalClosed, map[string]any{
		"upid": upid, "decision_id": got.ID, "option_id": "approve",
	}); err != nil {
		t.Fatalf("host.approval.closed: %v", err)
	}
	closed, err := client.Snapshot(ctx, sessionID, 0)
	if err != nil {
		t.Fatalf("session.snapshot（结案后）: %v", err)
	}
	if closed.Interaction != nil {
		t.Fatalf("结案后快照仍带待决项：%+v", closed.Interaction)
	}
	t.Logf("interaction.answer → accepted=true；宿主收到 host.resolve{decision=%s option=%s}；broker 收到同一裁决；结案后 interaction=nil",
		resolve.DecisionID, resolve.OptionID)
}

// waitPendingApproval 等 broker 里出现该会话的待批项（broker 是异步开单）。
func waitPendingApproval(t *testing.T, broker *approval.ApprovalBroker, sessionID string) approval.Interaction {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if pending := broker.PendingBySession(sessionID); len(pending) > 0 {
			return pending[0]
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("broker 5s 内没有开出待批项（session=%s）", sessionID)
	return approval.Interaction{}
}
