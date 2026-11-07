package test

// orphan_approval_test.go — `wi-p5-orphan` 的端到端判据（人的处置口）。
//
//	① 造一份"宿主已死 + 盘上未结案"的现场，孤儿能被**列出来**（带判定依据）；
//	② 作废后 awaiting_approval 消失、会话不再被挡住；
//	③ 重新挂上后 session.snapshot 仍能看见这张卡；
//	④ 两种处置都落进决策账本（`.seelex/decisions/ledger.jsonl`）；
//	⑤ 无静默过期（45 天前的孤儿卡仍在列表里）；
//	⑥ 处置口不是裁决口的旁路（宿主还活着的卡被拒）。
//
// 纪律：不注入假端口。hub 走 boot.RunHub（真 store、真事件库、真租约、真账本落点），
// 驱动走真管道（driver/hubclient），宿主走真协议帧（fakeHost）。
import (
	"context"
	"encoding/json"
	"io"
	"path/filepath"
	"testing"
	"time"

	"github.com/RedHuang-0622/seelex/boot"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
	"github.com/RedHuang-0622/seelex/driver/hubclient"
	"github.com/RedHuang-0622/seelex/driver/port"
	"github.com/RedHuang-0622/seelex/kernel/limit"
	"github.com/RedHuang-0622/seelex/store"
	storedecision "github.com/RedHuang-0622/seelex/store/decision"
	storeroot "github.com/RedHuang-0622/seelex/store/root"
)

// orphanScene 是一份"宿主已死 + 盘上未结案"的现场。
type orphanScene struct {
	stateDir  string
	dataRoot  string
	storePath string
	pipePath  string
	// 三条会话：A 用作废、B 用重新挂上、C 用来证明"不会过期"。
	sessions map[string]string
	// 开卡时那一任宿主的 UPID（按会话记，供判据核对"判定依据里的宿主是谁"）。
	openers map[string]contracthub.UPID
}

// OpenApprovalCard 是测试用的卡片投影（真实形状：宿主 broker 报上来的那一份）。
func orphanCard(decisionID, question string) contracthub.InteractionView {
	return contracthub.InteractionView{
		ID: decisionID, Question: question, Risk: "high", ToolName: "bash",
		Preview: "rm -rf build/cache",
		Options: []contracthub.InteractionOption{
			{ID: "approve", Label: "同意"}, {ID: "deny", Label: "拒绝"},
		},
	}
}

// hubHandle 是一块起好的板：停它必须**只停一次**（`Shutdown` 幂等，但 Serve 的
// error 通道只回一次——清理里再去收一次会永远阻塞）。
type hubHandle struct {
	app    *boot.HubApp
	served chan error
	closed bool
}

// stop 停板并收掉 Serve 的回执（幂等；第二次调用什么都不做）。
func (h *hubHandle) stop(t *testing.T) {
	t.Helper()
	if h == nil || h.closed {
		return
	}
	h.closed = true
	if err := h.app.Shutdown(); err != nil {
		t.Errorf("Shutdown: %v", err)
	}
	if err := <-h.served; err != nil {
		t.Errorf("Serve: %v", err)
	}
}

// startOrphanHub 起一块板（可反复起，用于"宿主死了、板子重启"的两段式现场）。
func startOrphanHub(t *testing.T, scene orphanScene, bootID string) *hubHandle {
	t.Helper()
	app, err := boot.RunHub(boot.HubOptions{
		Version:       "orphan-test",
		Out:           io.Discard,
		StateDir:      scene.stateDir,
		PipePath:      scene.pipePath,
		StorePath:     scene.storePath,
		HistoryWindow: limit.Get().HistoryWindow,
		BootID:        bootID,
		Now:           time.Now,
		// 读面在这里**注入**（W4）：本文件的现场全是"宿主已死"，而读的执行体
		// 现在在 sessiond——起一任活宿主来读会与"孤儿"语义自相矛盾（且旧宿主的
		// 租约还没到期，新宿主的 host.register 会被 LEASE_HELD 拒掉）。
		// 本文件要钉的是**板侧孤儿判定与卡片投影**，不是读的数据来源；
		// 读面走隧道的判据在 test/driver_read_store_test.go。
		Reads: newReadFixture(3),
	})
	if err != nil {
		t.Fatalf("RunHub(%s): %v", bootID, err)
	}
	served := make(chan error, 1)
	go func() { served <- app.Serve() }()
	return &hubHandle{app: app, served: served}
}

// buildOrphanScene 造现场：三条会话各有盘上落好的行；宿主机（fakeHost）分别为
// A 与 B 开出待批卡，然后**宿主进程消失**（连接关掉、板子停掉）。
//
// 三张卡都先由夹具写入会话本地事实源，再向 hub 报 live 派生态。C 的开点时间
// 回拨 45 天，用来证明"时间不会让孤儿自己消失"。
func buildOrphanScene(t *testing.T) orphanScene {
	t.Helper()
	scene := orphanScene{
		stateDir: t.TempDir(),
		dataRoot: t.TempDir(),
		pipePath: driverPipePath(t),
		sessions: map[string]string{
			"void":     "sess-orphan-void",
			"reattach": "sess-orphan-reattach",
			"stale":    "sess-orphan-stale",
			// live 只服务判据 ⑥：它的宿主一直活着，所以它**不是**孤儿。
			"live": "sess-orphan-live",
		},
		openers: map[string]contracthub.UPID{},
	}
	scene.storePath = filepath.Join(scene.dataRoot, "sessions")
	for _, sessionID := range scene.sessions {
		seedStoreRows(t, scene.dataRoot, sessionID, "孤儿审批现场 "+sessionID, 3)
	}

	first := startOrphanHub(t, scene, "boot-orphan-1")
	host := dialFakeHost(t, scene.pipePath, scene.stateDir)

	upidVoid := host.register(scene.sessions["void"])
	scene.openers["void"] = upidVoid
	seedApprovalFact(t, scene.dataRoot, upidVoid, "dec-orphan-void",
		orphanCard("dec-orphan-void", "允许删除 build/cache 吗？"), time.Now().UTC())
	if _, err := host.call(contracthub.MethodHostApprovalOpen, map[string]any{
		"upid": upidVoid, "decision_id": "dec-orphan-void",
		"interaction": orphanCard("dec-orphan-void", "允许删除 build/cache 吗？"),
		"durable":     true,
	}); err != nil {
		t.Fatalf("host.approval.open（void 会话）: %v", err)
	}

	upidReattach := host.register(scene.sessions["reattach"])
	scene.openers["reattach"] = upidReattach
	seedApprovalFact(t, scene.dataRoot, upidReattach, "dec-orphan-reattach",
		orphanCard("dec-orphan-reattach", "允许覆盖 dist/ 产物吗？"), time.Now().UTC())
	if _, err := host.call(contracthub.MethodHostApprovalOpen, map[string]any{
		"upid": upidReattach, "decision_id": "dec-orphan-reattach",
		"interaction": orphanCard("dec-orphan-reattach", "允许覆盖 dist/ 产物吗？"),
		"durable":     true,
	}); err != nil {
		t.Fatalf("host.approval.open（reattach 会话）: %v", err)
	}

	// C：一条 **45 天前**的开点事实（宿主早已不在）。
	upidStale := host.register(scene.sessions["stale"])
	scene.openers["stale"] = upidStale
	seedApprovalFact(t, scene.dataRoot, upidStale, "dec-orphan-stale",
		orphanCard("dec-orphan-stale", "允许清空 45 天前的临时目录吗？"),
		time.Now().UTC().Add(-45*24*time.Hour))

	// —— 宿主死了：连接关掉、板子停掉（进程内的 busy 记账与投影随之全没）——
	_ = host.conn.Close()
	first.stop(t)
	return scene
}

func seedApprovalFact(
	t *testing.T,
	dataRoot string,
	upid contracthub.UPID,
	decisionID string,
	card contracthub.InteractionView,
	at time.Time,
) {
	t.Helper()
	allowMultiProcess := true
	stores, err := store.OpenStores(dataRoot, storeroot.Settings{AllowMultiProcess: &allowMultiProcess})
	if err != nil {
		t.Fatalf("打开会话事实库: %v", err)
	}
	defer func() { _ = stores.Close() }()
	payload, err := json.Marshal(contracthub.ApprovalEventPayload{
		DecisionID: decisionID, Epoch: upid.Epoch, HostUPID: &upid, Interaction: &card,
	})
	if err != nil {
		t.Fatalf("编码审批事实: %v", err)
	}
	if _, err := store.NewEventStore(stores.Router).AppendHostFactWorkspace(
		context.Background(), "", upid.SessionID,
		store.HostFact{Kind: contracthub.HostEventApprovalOpened, At: at.UTC(), Payload: payload},
	); err != nil {
		t.Fatalf("模拟 sessiond 落盘审批事实: %v", err)
	}
}

// busyReasonsOf 读 session.list 里某条会话的 busy 理由（"会话还在不在被人等"的读数）。
func busyReasonsOf(t *testing.T, client *hubclient.Client, sessionID string) []string {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	sessions, err := client.ListSessions(ctx)
	if err != nil {
		t.Fatalf("session.list: %v", err)
	}
	for _, session := range sessions {
		if session.SessionID == sessionID {
			return session.BusyReasons
		}
	}
	t.Fatalf("session.list 里没有 %s（拿到 %d 条）", sessionID, len(sessions))
	return nil
}

func containsString(values []string, want string) bool {
	for _, value := range values {
		if value == want {
			return true
		}
	}
	return false
}

func orphanByID(rows []port.OrphanApproval, decisionID string) (port.OrphanApproval, bool) {
	for _, row := range rows {
		if row.DecisionID == decisionID {
			return row, true
		}
	}
	return port.OrphanApproval{}, false
}

// TestOrphanApprovalHumanDisposalSurface 是 ①–⑤ 的端到端判据。
func TestOrphanApprovalHumanDisposalSurface(t *testing.T) {
	scene := buildOrphanScene(t)
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()

	// —— 第二段：同一数据根起新板（宿主没重连 ⇒ 那三笔都是无主的）——
	second := startOrphanHub(t, scene, "boot-orphan-2")
	t.Cleanup(func() { second.stop(t) })
	driver := dialApprovalDriver(t, scene.pipePath, scene.stateDir, "seelex-tui", "tui")
	// 这一面必须**从聚合体折出来**（D17）：`boot.DriverPorts` 有字段、折出来却是 nil，
	// 等于没接。台账判据在 `driver_ports_grade_test.go`，这里钉"折出来的那一格真能跑帧"。
	orphans := boot.DriverPortsFromClient(driver).Orphans
	if orphans == nil {
		t.Fatalf("boot.DriverPorts.Orphans 是 nil：孤儿审批面没接进聚合体")
	}

	// ① 孤儿清单：三笔都在，判定依据是机械事实（盘上未结案 + 开卡宿主不在活宿主表）。
	list, err := orphans.ListOrphans(ctx)
	if err != nil {
		t.Fatalf("orphan.list: %v", err)
	}
	if len(list.Failures) != 0 {
		t.Fatalf("orphan.list 有读失败：%v", list.Failures)
	}
	listed := make([]string, 0, len(list.Approvals))
	for _, row := range list.Approvals {
		listed = append(listed, row.DecisionID)
	}
	t.Logf("orphan.list → 待处置 %d 笔 %v；已认领 %d 笔；活宿主 0 个（宿主进程已随第一段停掉）",
		len(list.Approvals), listed, len(list.Claimed))
	if len(list.Approvals) != 3 {
		t.Fatalf("孤儿清单应有 3 笔（A/B/C），实际 %d：%v", len(list.Approvals), listed)
	}
	for _, decisionID := range []string{"dec-orphan-void", "dec-orphan-reattach", "dec-orphan-stale"} {
		row, ok := orphanByID(list.Approvals, decisionID)
		if !ok {
			t.Fatalf("孤儿清单缺 %s：%v", decisionID, listed)
		}
		if !row.Basis.OnDiskUnclosed || !row.Basis.OpenerHostDown {
			t.Fatalf("%s 的判定依据不成立：%+v", decisionID, row.Basis)
		}
		if row.Basis.OpenerHost == "" {
			t.Fatalf("%s 的依据里没有开卡宿主（v4 载荷应带 host_upid）：%+v", decisionID, row.Basis)
		}
		if row.Interaction == nil || len(row.Interaction.Options) != 2 {
			t.Fatalf("%s 的卡片投影没重建出来：%+v", decisionID, row.Interaction)
		}
		t.Logf("  孤儿 %s：开于 %s（盘上 seq=%d），开卡宿主=%s，当前活宿主=%q",
			row.DecisionID, row.OpenedAt.Format(time.RFC3339), row.OpenedSeq,
			row.Basis.OpenerHost, row.Basis.LiveHost)
		t.Logf("    判定依据：盘上未结案=%v 开卡宿主不在=%v；人看到的一句话＝「%s」",
			row.Basis.OnDiskUnclosed, row.Basis.OpenerHostDown, row.Reason)
	}

	// ⑤ 无静默过期：C 的卡是 45 天前开的，仍然在列表里。
	stale, _ := orphanByID(list.Approvals, "dec-orphan-stale")
	age := time.Since(stale.OpenedAt)
	t.Logf("⑤ 无静默过期：dec-orphan-stale 已开 %d 天，仍在清单里（observed_at=%s）",
		int(age.Hours()/24), stale.Basis.ObservedAt.Format(time.RFC3339))
	if age < 44*24*time.Hour {
		t.Fatalf("C 的卡不够老（%v），这条判据没有意义", age)
	}

	// ⑥ 处置口不是裁决口的旁路：给一条"宿主还活着"的会话，处置必须被拒。
	liveHost := dialFakeHost(t, scene.pipePath, scene.stateDir)
	liveUpid := liveHost.register(scene.sessions["live"])
	if _, err := liveHost.call(contracthub.MethodHostApprovalOpen, map[string]any{
		"upid": liveUpid, "decision_id": "dec-live-card",
		"interaction": orphanCard("dec-live-card", "允许写主工作区吗？"),
	}); err != nil {
		t.Fatalf("host.approval.open（活宿主）: %v", err)
	}
	if _, err := orphans.DisposeOrphan(ctx, port.OrphanDisposeRequest{
		SessionID: scene.sessions["live"], DecisionID: "dec-live-card",
		Action: port.OrphanActionVoid, Surface: "tui", Reason: "想绕过正常裁决",
	}); err == nil {
		t.Fatal("宿主还活着的卡被 orphan.dispose 受理了：处置口成了裁决口的旁路")
	} else {
		t.Logf("⑥ 处置口拒绝旁路：%s（%s）", hubclient.CodeOf(err), err.Error())
	}
	_ = liveHost.conn.Close()

	// ② 作废：awaiting_approval 消失、会话不再被挡住。
	before := busyReasonsOf(t, driver, scene.sessions["void"])
	t.Logf("② 作废前 %s 的 busy_reasons = %v", scene.sessions["void"], before)
	receipt, err := orphans.DisposeOrphan(ctx, port.OrphanDisposeRequest{
		SessionID: scene.sessions["void"], DecisionID: "dec-orphan-void",
		Action: port.OrphanActionVoid, Surface: "tui", Reason: "宿主已经死了，这张卡我不等了",
	})
	if err != nil {
		t.Fatalf("orphan.dispose(void): %v", err)
	}
	if !receipt.Accepted || receipt.LedgerID == "" || !receipt.Durable {
		t.Fatalf("作废回执不完整：%+v（必须既落账又落盘）", receipt)
	}
	t.Logf("② 作废回执：ledger=%s durable=%v；%s", receipt.LedgerID, receipt.Durable, receipt.Note)
	after := busyReasonsOf(t, driver, scene.sessions["void"])
	t.Logf("② 作废后 %s 的 busy_reasons = %v（不再有 awaiting_approval）", scene.sessions["void"], after)
	if containsString(after, string(contracthub.BusyReasonAwaitingApproval)) {
		t.Fatalf("作废后仍被 awaiting_approval 挡住：%v", after)
	}
	snapshotVoid, err := driver.Snapshot(ctx, scene.sessions["void"], 0)
	if err != nil {
		t.Fatalf("作废后 session.snapshot: %v", err)
	}
	if snapshotVoid.Interaction != nil {
		t.Fatalf("作废后快照里仍有待决项：%+v", snapshotVoid.Interaction)
	}
	t.Logf("② 作废后 session.snapshot.interaction = nil（卡片消失）")

	// ③ 重新挂上：卡片仍然在，会话继续被 awaiting_approval 挡着（人明确要求的）。
	reattach, err := orphans.DisposeOrphan(ctx, port.OrphanDisposeRequest{
		SessionID: scene.sessions["reattach"], DecisionID: "dec-orphan-reattach",
		Action: port.OrphanActionReattach, Surface: "tui", Reason: "这张卡仍然有效，我要它继续等我拍",
	})
	if err != nil {
		t.Fatalf("orphan.dispose(reattach): %v", err)
	}
	if !reattach.Accepted || reattach.LedgerID == "" || !reattach.Durable {
		t.Fatalf("重新挂上回执不完整：%+v", reattach)
	}
	t.Logf("③ 重新挂上回执：ledger=%s durable=%v rewoken=%v；%s",
		reattach.LedgerID, reattach.Durable, reattach.Rewoken, reattach.Note)
	snapshotReattach, err := driver.Snapshot(ctx, scene.sessions["reattach"], 0)
	if err != nil {
		t.Fatalf("重新挂上后 session.snapshot: %v", err)
	}
	if snapshotReattach.Interaction == nil {
		t.Fatal("重新挂上后快照里没有待决项：卡片没挂回去")
	}
	t.Logf("③ 重新挂上后 session.snapshot.interaction{id=%s question=%q options=%d risk=%s}",
		snapshotReattach.Interaction.ID, snapshotReattach.Interaction.Question,
		len(snapshotReattach.Interaction.Options), snapshotReattach.Interaction.Risk)
	if reattachReasons := busyReasonsOf(t, driver, scene.sessions["reattach"]); !containsString(
		reattachReasons, string(contracthub.BusyReasonAwaitingApproval)) {
		t.Fatalf("重新挂上后会话没被 awaiting_approval 挡住（人要求它继续等）：%v", reattachReasons)
	}

	// 清单变化：A 消失、B 进"已认领"、C 仍在待处置。
	list2, err := orphans.ListOrphans(ctx)
	if err != nil {
		t.Fatalf("处置后 orphan.list: %v", err)
	}
	pending2 := make([]string, 0, len(list2.Approvals))
	for _, row := range list2.Approvals {
		pending2 = append(pending2, row.DecisionID)
	}
	claimed2 := make([]string, 0, len(list2.Claimed))
	for _, row := range list2.Claimed {
		claimed2 = append(claimed2, row.DecisionID)
	}
	t.Logf("处置后 orphan.list → 待处置 %v；已认领 %v", pending2, claimed2)
	if _, ok := orphanByID(list2.Approvals, "dec-orphan-void"); ok {
		t.Fatalf("作废过的卡仍出现在待处置清单里：%v", pending2)
	}
	if _, ok := orphanByID(list2.Claimed, "dec-orphan-reattach"); !ok {
		t.Fatalf("重新挂上的卡没进「已认领」：%v", claimed2)
	}
	if _, ok := orphanByID(list2.Approvals, "dec-orphan-stale"); !ok {
		t.Fatalf("45 天前的孤儿卡凭空消失了（静默过期）：%v", pending2)
	}

	// ④ 账本：两条处置都在，且是 orphan_dispose 行（不是 decision 行）。
	rows, err := storedecision.ReadAll(scene.dataRoot)
	if err != nil {
		t.Fatalf("读决策账本: %v", err)
	}
	t.Logf("④ 账本落点 %s 共 %d 行", storedecision.Path(scene.dataRoot), len(rows))
	seen := map[string]bool{}
	for _, row := range rows {
		if row.Kind != "orphan_dispose" {
			continue
		}
		seen[row.Chosen] = true
		t.Logf("④ 账本行 id=%s kind=%s ref=%s option=%s actor=%s/%s reason=%q outcome=%q",
			row.ID, row.Kind, row.Ref, row.Chosen, row.Actor.Kind, row.Actor.Surface, row.Reason, row.Effect)
		if row.Actor.Kind != "user" {
			t.Fatalf("处置的拍板主体应为 user，实际 %q", row.Actor.Kind)
		}
	}
	if !seen["void"] || !seen["reattach"] {
		t.Fatalf("账本里缺处置事实（void=%v reattach=%v），共 %d 行", seen["void"], seen["reattach"], len(rows))
	}
	// 红线：作废**不是**"替人写同意/拒绝"——账本里不该出现 decision 行。
	for _, row := range rows {
		if row.Kind == "decision" {
			t.Fatalf("账本里出现了 decision 行（%+v）：作废不许替人拍板", row)
		}
	}

	// —— 第三段：再重启一次，作废不复活、认领不重问、旧卡不过期 ——
	_ = driver.Close()
	second.stop(t)
	third := startOrphanHub(t, scene, "boot-orphan-3")
	t.Cleanup(func() { third.stop(t) })
	after3 := dialApprovalDriver(t, scene.pipePath, scene.stateDir, "seelex-tui", "tui")
	list3, err := after3.ListOrphans(ctx)
	if err != nil {
		t.Fatalf("重启后 orphan.list: %v", err)
	}
	pending3 := make([]string, 0, len(list3.Approvals))
	for _, row := range list3.Approvals {
		pending3 = append(pending3, row.DecisionID)
	}
	claimed3 := make([]string, 0, len(list3.Claimed))
	for _, row := range list3.Claimed {
		claimed3 = append(claimed3, row.DecisionID)
	}
	t.Logf("重启后 orphan.list → 待处置 %v；已认领 %v", pending3, claimed3)
	if _, ok := orphanByID(list3.Approvals, "dec-orphan-void"); ok {
		t.Fatal("重启后作废过的卡复活了（voided 事实没落盘）")
	}
	if _, ok := orphanByID(list3.Claimed, "dec-orphan-reattach"); !ok {
		t.Fatal("重启后「已认领」丢了：人会对着同一张卡再处置一次")
	}
	if _, ok := orphanByID(list3.Approvals, "dec-orphan-stale"); !ok {
		t.Fatal("重启后 45 天前的孤儿卡消失了（静默过期）")
	}
	snapshotAfter3, err := after3.Snapshot(ctx, scene.sessions["reattach"], 0)
	if err != nil {
		t.Fatalf("重启后 session.snapshot: %v", err)
	}
	if snapshotAfter3.Interaction == nil || snapshotAfter3.Interaction.ID != "dec-orphan-reattach" {
		t.Fatalf("重启后重新挂上的卡不见了：%+v", snapshotAfter3.Interaction)
	}
	t.Logf("重启后 session.snapshot（reattach 会话）interaction{id=%s question=%q}（仍挂着等人）",
		snapshotAfter3.Interaction.ID, snapshotAfter3.Interaction.Question)
}
