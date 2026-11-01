package test

import (
	"context"
	"fmt"
	"io"
	"path/filepath"
	"testing"
	"time"

	apphub "github.com/RedHuang-0622/seelex/application/hub"
	hubsrv "github.com/RedHuang-0622/seelex/application/hub/server"
	"github.com/RedHuang-0622/seelex/boot"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
	"github.com/RedHuang-0622/seelex/driver/hubclient"
	"github.com/RedHuang-0622/seelex/driver/port"
	"github.com/RedHuang-0622/seelex/kernel/limit"
)

// 本文件是 wi-p4-driver-read 的**端到端**判据：真 hub（真管道）+ 真驱动客户端
// （`driver/hubclient`）+ 一条假宿主连接。三个方法都经线上帧走通：
//
//   - session.snapshot 的条数 = kernel/limit 的 limits.history_window（两边同数）；
//   - session.history 连续 3 页：相邻页重叠、无跳页、无空洞；
//   - interaction.answer 真的把裁决投成宿主的 host.resolve。
//
// 板侧的会话内容端口这里是**注入的假实现**（端口契约照写）：真正的 store 读面
// 适配器尚未落地，见 docs/2026-11-02-driver-remote-ports/README.md §7。

// readFixture 是 `apphub.SessionReads` 的端到端夹具：语义照端口契约
// （快照取尾部 limit 行；history 的 before_seq 含接缝行）。
type readFixture struct {
	rows []contracthub.ConversationRow
}

func newReadFixture(count int) *readFixture {
	fixture := &readFixture{}
	for index := 0; index < count; index++ {
		seq := uint64(index + 1)
		fixture.rows = append(fixture.rows, contracthub.ConversationRow{
			RowSeq: seq, RowID: fmt.Sprintf("row-%d", seq), Role: "user",
			Content: fmt.Sprintf("第 %d 行", seq),
		})
	}
	return fixture
}

func (f *readFixture) Snapshot(_ context.Context, sessionID string, size int) (apphub.SessionContent, error) {
	from := len(f.rows) - size
	if from < 0 {
		from = 0
	}
	return apphub.SessionContent{
		SessionID: sessionID, Title: "会话一", Limit: size, WindowSize: size,
		Rows: f.rows[from:], HasMore: from > 0,
	}, nil
}

func (f *readFixture) History(_ context.Context, sessionID string, beforeSeq uint64, size int) (apphub.SessionContent, error) {
	to := len(f.rows) - 1
	seam := false
	if beforeSeq > 0 {
		seam = true
		to = int(beforeSeq) - 1 // 夹具的行号 = 下标+1
		if to >= len(f.rows) {
			return apphub.SessionContent{}, apphub.ErrSessionNotFound
		}
	}
	from := to - size + 1
	if from < 0 {
		from = 0
	}
	return apphub.SessionContent{
		SessionID: sessionID, Limit: size, WindowSize: size,
		Rows: f.rows[from : to+1], HasMore: from > 0, SeamFound: seam,
	}, nil
}

func TestDriverReadPortsOverHubPipe(t *testing.T) {
	// 判据 3 的一半证据：窗口口径来自 kernel/limit，与契约出厂值同一个数。
	window := limit.Get().HistoryWindow
	if window != contracthub.DefaultReadLimit {
		t.Fatalf("limits.history_window=%d，契约出厂值=%d：两边必须是同一个口径",
			window, contracthub.DefaultReadLimit)
	}

	stateDir := t.TempDir()
	dataRoot := t.TempDir()
	storePath := filepath.Join(dataRoot, "sessions")
	pipePath := driverPipePath(t)
	index := apphub.NewMemoryIndex()
	if err := index.Put(context.Background(), contracthub.SessionEntry{
		SessionID: "sess-read", State: contracthub.SessionStateActive, Title: "会话一",
		UpdatedAt: time.Now().UTC(), LastActiveAt: time.Now().UTC(),
	}); err != nil {
		t.Fatalf("写索引: %v", err)
	}
	app, err := boot.RunHub(boot.HubOptions{
		Version:  "driver-read-test",
		Out:      io.Discard,
		StateDir: stateDir,
		PipePath: pipePath,
		// StorePath 只为装配租约仲裁（host.register 需要 epoch）；会话内容仍由注入的
		// 只读端口提供——本判据测的是读面协议，不是落盘。
		StorePath:     storePath,
		Index:         index,
		Reads:         newReadFixture(window + 55),
		HistoryWindow: window,
		BootID:        "boot-driver-read-test",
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

	// ---- 判据 3a：快照条数 = limits.history_window ----
	snapshot, err := client.Snapshot(context.Background(), "sess-read", 0)
	if err != nil {
		t.Fatalf("session.snapshot: %v", err)
	}
	if len(snapshot.Rows) != window {
		t.Fatalf("快照 %d 行，limits.history_window=%d", len(snapshot.Rows), window)
	}
	if snapshot.Window.WindowSize != window || snapshot.Window.Limit != window {
		t.Fatalf("回执窗口口径 = %+v，期望 window_size=limit=%d", snapshot.Window, window)
	}
	if !snapshot.Window.HasMore {
		t.Fatalf("盘上 %d 行取 %d 行之后必须 has_more=true", window+55, window)
	}
	if snapshot.State != string(contracthub.SessionStateActive) || snapshot.Title != "会话一" {
		t.Fatalf("元信息不符：state=%q title=%q", snapshot.State, snapshot.Title)
	}
	t.Logf("session.snapshot → rows=%d window_size=%d limit=%d has_more=%v next_before_seq=%d（limits.history_window=%d）",
		len(snapshot.Rows), snapshot.Window.WindowSize, snapshot.Window.Limit, snapshot.Window.HasMore,
		snapshot.Window.NextBeforeSeq, window)

	// ---- 判据 3b：连续 3 页，相邻页重叠、无跳页、无空洞 ----
	pageSize := 40 // 小于窗口：显式步长，与 TUI 的增量翻页同一取向
	first, err := client.History(context.Background(), "sess-read", 0, pageSize)
	if err != nil {
		t.Fatalf("session.history(tail): %v", err)
	}
	pages := []port.HistoryPage{first}
	for page := 2; page <= 3; page++ {
		before := pages[len(pages)-1].Rows[0].Seq
		next, err := client.History(context.Background(), "sess-read", before, pageSize)
		if err != nil {
			t.Fatalf("session.history（第 %d 页）: %v", page, err)
		}
		if !next.Window.SeamFound {
			t.Fatalf("第 %d 页的接缝行 %d 不存在（seam_found=false）", page, before)
		}
		pages = append(pages, next)
	}
	for index := 1; index < len(pages); index++ {
		prev, current := pages[index-1], pages[index]
		if current.Rows[len(current.Rows)-1].Seq != prev.Rows[0].Seq {
			t.Fatalf("第 %d/%d 页没有重叠：prev首=%d current末=%d",
				index, index+1, prev.Rows[0].Seq, current.Rows[len(current.Rows)-1].Seq)
		}
		for position := 1; position < len(current.Rows); position++ {
			if current.Rows[position].Seq != current.Rows[position-1].Seq+1 {
				t.Fatalf("第 %d 页内部有空洞：%d → %d",
					index+1, current.Rows[position-1].Seq, current.Rows[position].Seq)
			}
		}
	}
	t.Logf("session.history 三页 → p1=[%d..%d] p2=[%d..%d] p3=[%d..%d]，相邻重叠行 %d/%d",
		pages[0].Rows[0].Seq, pages[0].Rows[len(pages[0].Rows)-1].Seq,
		pages[1].Rows[0].Seq, pages[1].Rows[len(pages[1].Rows)-1].Seq,
		pages[2].Rows[0].Seq, pages[2].Rows[len(pages[2].Rows)-1].Seq,
		pages[1].Rows[len(pages[1].Rows)-1].Seq, pages[2].Rows[len(pages[2].Rows)-1].Seq)

	// ---- 判据 4：裁决真的下发给宿主 ----
	host := dialFakeHost(t, pipePath, stateDir)
	upid := host.register("sess-read")
	prompt := contracthub.InteractionView{
		ID: "dec-read-1", Question: "允许写主工作区吗？",
		Options:  []contracthub.InteractionOption{{ID: "approve", Label: "同意"}, {ID: "deny", Label: "拒绝"}},
		Risk:     "high",
		ToolName: "bash",
		Preview:  "git commit -m x",
	}
	if _, err := host.call(contracthub.MethodHostApprovalOpen, map[string]any{
		"upid": upid, "decision_id": prompt.ID, "interaction": prompt,
	}); err != nil {
		t.Fatalf("host.approval.open: %v", err)
	}
	withPrompt, err := client.Snapshot(context.Background(), "sess-read", 0)
	if err != nil {
		t.Fatalf("session.snapshot（带待决项）: %v", err)
	}
	if withPrompt.Interaction == nil || withPrompt.Interaction.ID != prompt.ID || len(withPrompt.Interaction.Options) != 2 {
		t.Fatalf("快照没有带出待决项：%+v", withPrompt.Interaction)
	}
	receipt, err := client.AnswerInteraction(context.Background(), port.AnswerRequest{
		SessionID: "sess-read", InteractionID: prompt.ID, OptionID: "approve", ClientMsgID: "m-read-1",
	})
	if err != nil {
		t.Fatalf("interaction.answer: %v", err)
	}
	if !receipt.Accepted || receipt.InteractionID != prompt.ID {
		t.Fatalf("裁决回执不符：%+v", receipt)
	}
	resolved, ok := host.nextInbound(5 * time.Second)
	if !ok || resolved.Method != contracthub.MethodHostResolve {
		t.Fatalf("宿主没有收到 host.resolve（got %q ok=%v）", resolved.Method, ok)
	}
	var resolve contracthub.HostResolveParams
	if err := resolved.DecodeParams(&resolve); err != nil {
		t.Fatalf("host.resolve 参数无法解析：%v", err)
	}
	if resolve.DecisionID != prompt.ID || resolve.OptionID != "approve" || resolve.ClientMsgID != "m-read-1" {
		t.Fatalf("下行裁决参数不符：%+v", resolve)
	}
	t.Logf("interaction.answer → accepted=true；宿主收到 host.resolve{decision=%s option=%s client_msg=%s}",
		resolve.DecisionID, resolve.OptionID, resolve.ClientMsgID)

	// 错误码与既有审批语义一致：没有这条待决项 → SESSION_NOT_FOUND；选项不在表里 → BAD_FRAME。
	if _, err := client.AnswerInteraction(context.Background(), port.AnswerRequest{
		SessionID: "sess-read", InteractionID: "dec-nope", OptionID: "approve",
	}); hubclient.CodeOf(err) != contracthub.ErrCodeSessionNotFound {
		t.Fatalf("未知待决项的错误码 = %q，期望 %s（err=%v）",
			hubclient.CodeOf(err), contracthub.ErrCodeSessionNotFound, err)
	}
	if _, err := client.AnswerInteraction(context.Background(), port.AnswerRequest{
		SessionID: "sess-read", InteractionID: prompt.ID, OptionID: "maybe",
	}); hubclient.CodeOf(err) != hubsrv.LocalCodeBadFrame {
		t.Fatalf("非法选项的错误码 = %q，期望 %s（err=%v）",
			hubclient.CodeOf(err), hubsrv.LocalCodeBadFrame, err)
	}
	t.Logf("错误码：未知待决项=%s，非法选项=%s",
		contracthub.ErrCodeSessionNotFound, hubsrv.LocalCodeBadFrame)
}
