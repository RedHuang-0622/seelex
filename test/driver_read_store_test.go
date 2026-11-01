package test

import (
	"context"
	"fmt"
	"io"
	"path/filepath"
	"testing"
	"time"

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

// 本文件是 wi-p4-store-reads 的端到端判据：**真 hub（不注入假端口）+ 真 store**
// + 真驱动客户端。它回答的是一个此前只能靠注入夹具回答的问题——
// "板子上的 session.snapshot / session.history 读的到底是不是盘上的行"。
//
// 与 `test/driver_read_ports_test.go` 的分工：那边钉协议形状（注入只读端口），
// 这边钉数据来源（store 适配器 + 冷启动重建出来的索引 + 真 hub 装配）。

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

// TestDriverReadsRealStoreOverHub 是判据 1/2/3/5 的合并证据。
func TestDriverReadsRealStoreOverHub(t *testing.T) {
	window := limit.Get().HistoryWindow
	const sessionID = "sess-disk"
	total := window + 55

	stateDir := t.TempDir()
	dataRoot := t.TempDir()
	storePath := filepath.Join(dataRoot, "sessions")
	seedStoreRows(t, dataRoot, sessionID, "盘上会话", total)

	pipePath := driverPipePath(t)
	// **不注入 Index、不注入 Reads**：索引靠冷启动重建，行靠 store 适配器。
	app, err := boot.RunHub(boot.HubOptions{
		Version:       "store-reads-test",
		Out:           io.Discard,
		StateDir:      stateDir,
		PipePath:      pipePath,
		StorePath:     storePath,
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

	// ---- 判据 2：read_api 不再是 not_wired（真读数）----
	features, protoVersion, implemented := helloFeatures(t, pipePath, stateDir)
	if features["read_api"] == "not_wired" || features["read_api"] == "" {
		t.Fatalf("hello.features.read_api = %q，期望已接线（wi-p4-driver-read）", features["read_api"])
	}
	t.Logf("hello → proto_version=%d features.read_api=%s history_window=%s implemented=%d 个方法",
		protoVersion, features["read_api"], features["history_window"], len(implemented))

	// ---- 驱动连接 ----
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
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

	// ---- 判据 1：snapshot 读的是盘上真实数据 ----
	snapshot, err := client.Snapshot(ctx, sessionID, 0)
	if err != nil {
		t.Fatalf("session.snapshot: %v", err)
	}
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
		t.Fatalf("标题 = %q，期望 盘上会话（来自 message head）", snapshot.Title)
	}
	if snapshot.Window.WindowSize != window || snapshot.Window.Limit != window || !snapshot.Window.HasMore {
		t.Fatalf("回执窗口 = %+v，期望 window_size=limit=%d has_more=true", snapshot.Window, window)
	}
	t.Logf("session.snapshot(盘上) → rows=%d limit=%d window_size=%d has_more=%v 区间=[%d..%d] title=%q",
		len(snapshot.Rows), snapshot.Window.Limit, snapshot.Window.WindowSize,
		snapshot.Window.HasMore, firstRow.Seq, lastRow.Seq, snapshot.Title)

	// ---- 判据 1/5：三页相邻重叠 = 接缝行，页内无空洞 ----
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
	t.Logf("session.history(盘上) 三页 → p1=[%d..%d] p2=[%d..%d] p3=[%d..%d]，相邻页末/首 = 同一行 %d/%d",
		pages[0].Rows[0].Seq, pages[0].Rows[len(pages[0].Rows)-1].Seq,
		pages[1].Rows[0].Seq, pages[1].Rows[len(pages[1].Rows)-1].Seq,
		pages[2].Rows[0].Seq, pages[2].Rows[len(pages[2].Rows)-1].Seq,
		pages[1].Rows[len(pages[1].Rows)-1].Seq, pages[2].Rows[len(pages[2].Rows)-1].Seq)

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
