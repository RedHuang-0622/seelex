package gui_test

// driver_draft_first_turn_live_test.go —— 草稿会话**首回合**事件实时性判据
// （2026-11-13 QA run2 P1：草稿首条消息后端 ~1s 落盘，界面卡"执行中/Loading…"，
// 内容 30-50s 后迟到；第二回合正常）。
//
// 现场与 driver_deps_live_test.go 同一套（真板 + 真宿主 + 真驱动 + 折端口 + 真
// Bridge），差别有三处，全部对应草稿路径的真实形状：
//
//  1. **视图会话从空开始**：InitialSessionID 留空 → 第一次快照触发
//     ensureViewSession → driverDraft.Begin（session.create → view.Select；自
//     1f3a5e32 的 lazy spawn 起不再在 Begin 里 session.resume）。启动器
//     （apphub.HostLauncher）按需在进程内拉起**真装配**宿主（RunSessionAssembly +
//     RunHost）；懒启动语义下唤醒发生在**首条消息**的 turn.on，而不是 Begin 或
//     空草稿的 attach（hub 侧 isUnmaterializedEmptyDraft 对空草稿读面短路）。
//  2. **回合走真事务**：TurnRunner 调 Application.RunHostTurn（StartHost →
//     publishStart → RunWithStream），只是把引擎流换成一句回声——事件形状
//     （turn.started / chat.changed / message.added / snapshot.changed / 终态）
//     与生产逐字一致，只有模型字节是替身。
//  3. **判据走真 Bridge**：NewBridge + Start，事件到达时间按 emit 记账——
//     这是渲染层收到的同一条腿（Wails EventEmitter 之前的一跳）。
//
// 判据（P1 红测）：提交后 10s 内，Bridge 必须把**含提交原文的实时事件**
// 投给渲染层；首回合与第二回合都必须满足（QA 里两回合表现不同）。

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	appassembly "github.com/RedHuang-0622/seelex/application/assembly"
	apphub "github.com/RedHuang-0622/seelex/application/hub"
	"github.com/RedHuang-0622/seelex/boot"
	sessiondapp "github.com/RedHuang-0622/seelex/boot/sessiondapp"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
	protocol "github.com/RedHuang-0622/seelex/contract/protocol"
	"github.com/RedHuang-0622/seelex/gui"
	"github.com/RedHuang-0622/seelex/internal/pluginstest"
)

func draftPipePath(t *testing.T) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		return fmt.Sprintf(`\\.\pipe\seelex-gui-draft-first-turn-%d`, os.Getpid())
	}
	return filepath.Join(t.TempDir(), "seelex-gui-draft-first-turn.sock")
}

// draftEventRecord 记一条 Bridge emit。
// draftDumpRecord 是导出形状（字段导出 + json 标签，供前端回放用例消费）。
type draftDumpRecord struct {
	Name    string          `json:"name"`
	Kind    string          `json:"kind"`
	HasText bool            `json:"has_text"`
	Summary json.RawMessage `json:"summary"`
	AtMS    int64           `json:"at_ms"`
}

type draftEventRecord struct {
	at      time.Time
	name    string
	kind    string
	hasText bool
	summary string
}

type draftRig struct {
	deps gui.Dependencies

	mu       sync.Mutex
	events   []draftEventRecord
	sentence string
	dumpPath string
	dumped   bool

	launchMu sync.Mutex
	launches []string // 每次 sessiond 进程装配记一条（去重前的请求序）
}

// launchCount 报告按需启动器装配过多少个**不同**会话的宿主进程。草稿入口
// 双身份（QA 2026-11-13 发现 4）的直接证据：并发快照轮询撞进 Begin 窗口时，
// 装配数必须仍是 1。
func (rig *draftRig) uniqueLaunchCount() int {
	rig.launchMu.Lock()
	defer rig.launchMu.Unlock()
	seen := make(map[string]bool, len(rig.launches))
	for _, sessionID := range rig.launches {
		seen[sessionID] = true
	}
	return len(seen)
}

func (rig *draftRig) recordLaunch(sessionID string) {
	rig.launchMu.Lock()
	defer rig.launchMu.Unlock()
	rig.launches = append(rig.launches, sessionID)
}

func (rig *draftRig) setSentence(sentence string) {
	rig.mu.Lock()
	defer rig.mu.Unlock()
	rig.sentence = sentence
}

func (rig *draftRig) currentSentence() string {
	rig.mu.Lock()
	defer rig.mu.Unlock()
	return rig.sentence
}

func (rig *draftRig) record(name, kind, summary string, hasText bool) {
	rig.mu.Lock()
	defer rig.mu.Unlock()
	rig.events = append(rig.events, draftEventRecord{
		at: time.Now(), name: name, kind: kind, hasText: hasText, summary: summary,
	})
	rig.maybeDumpLocked()
}

// recordSnapshot 把一次 ViewSnapshot RPC 响应整份记入 dump（M2 双行定位用）：
// 与事件同一条时间线（at_ms 交织），回放端经 acceptSnapshot 应用。
func (rig *draftRig) recordSnapshot(snapshot protocol.Snapshot) {
	raw, err := json.Marshal(snapshot)
	if err != nil {
		return
	}
	rig.record("seelex:snapshot-rpc", "", string(raw), false)
}

// snapshotRecordingView 包装 rig 的 ViewSnapshot 读面：生产前端 refresh 的
// 每一份权威快照都过这里（含并发轮询）。
type snapshotRecordingView struct {
	inner gui.ViewSnapshot
	rig   *draftRig
}

func (v *snapshotRecordingView) Snapshot(ctx context.Context) (protocol.Snapshot, error) {
	snapshot, err := v.inner.Snapshot(ctx)
	if err == nil && v.rig != nil {
		v.rig.recordSnapshot(snapshot)
	}
	return snapshot, err
}

// maybeDumpLocked 把事件流（含 ready 基线）整份导出成 JSON，供前端回放用例
// 消费（DRAFT_FIRST_TURN_DUMP 指定路径；未设置 = 不导出）。在锁内落盘：调用方
// 是 relay goroutine，锁内 I/O 只发生在导出这一条路径上。每次事件后整份重写
// （记录总量是会话级的几十条，成本可忽略），保证导出永远是最新的全量。
func (rig *draftRig) maybeDumpLocked() {
	if rig.dumpPath == "" || len(rig.events) == 0 {
		return
	}
	dump := make([]draftDumpRecord, 0, len(rig.events))
	for _, item := range rig.events {
		dump = append(dump, draftDumpRecord{
			Name: item.name, Kind: item.kind, HasText: item.hasText,
			Summary: json.RawMessage(item.summary),
			AtMS:    item.at.UnixMilli(),
		})
	}
	raw, err := json.Marshal(dump)
	if err != nil {
		return
	}
	if err := os.WriteFile(rig.dumpPath, raw, 0o600); err != nil {
		return
	}
}

func (rig *draftRig) eventsAfter(since time.Time) []draftEventRecord {
	rig.mu.Lock()
	defer rig.mu.Unlock()
	out := make([]draftEventRecord, 0, len(rig.events))
	for _, item := range rig.events {
		if item.at.After(since) {
			out = append(out, item)
		}
	}
	return out
}

// echoHostTurnRunner 是**事件形状与生产一致**的替身回合器：
// 引擎流换成一句回声，事务/投影/落行全部走 Application.RunHostTurn。
type echoHostTurnRunner struct {
	app     *appassembly.Service
	prepare func(sessionID, input string) error
}

func (runner *echoHostTurnRunner) RunTurn(
	ctx context.Context, sessionID, turnID, input string,
	emit func(contracthub.HostEvent),
) error {
	if runner.prepare != nil {
		if err := runner.prepare(sessionID, input); err != nil {
			return fmt.Errorf("boot: 物化会话草稿 %q 失败: %w", sessionID, err)
		}
	}
	reply := "收到：" + input
	stream := func(_ context.Context, _ string, _ string, onChunk func(string)) (string, error) {
		onChunk(reply)
		return reply, nil
	}
	return runner.app.RunHostTurn(ctx, sessionID, turnID, input, nil,
		sessiondapp.TurnClientMsgIDsFromContext(ctx), stream)
}

// draftFrontendSnapshotter 把 sessiond Application 的富视图接进读面（与生产
// sessionFrontendSnapshotter 同一语义）。
type draftFrontendSnapshotter struct {
	service *appassembly.Service
}

func (snapshotter draftFrontendSnapshotter) FrontendSnapshot() (protocol.Snapshot, error) {
	return appassembly.FrontendSnapshot(snapshotter.service)
}

// startDraftRig 摆好草稿现场：板（带按需宿主启动器）+ 驱动 + 折端口 + 真 Bridge。
func startDraftRig(t *testing.T) *draftRig {
	pluginstest.SkipIfMissing(t)
	t.Helper()
	// 插件根显式指定：测试二进制不在仓库/发行树里，责任链上只剩这个注入点
	//（见 internal/startup/plugins.go 的 RequirePlugins——零插件显式失败）。
	repoRoot, err := filepath.Abs("..")
	if err != nil {
		t.Fatalf("解析仓库根: %v", err)
	}
	t.Setenv("SEELEX_PLUGINS", filepath.Join(repoRoot, "plugins"))
	stateDir := t.TempDir()
	dataRoot := t.TempDir()
	storePath := filepath.Join(dataRoot, "sessions")
	pipePath := draftPipePath(t)

	rig := &draftRig{}
	// 快照 RPC 记录也吃同一个导出开关：M2 双行定位需要"前端 refresh 实际拉到
	// 的权威快照"与事件流按时间交织（2026-11-14 用户复核"依旧闪一下"）。
	if dump := os.Getenv("DRAFT_FIRST_TURN_DUMP"); dump != "" {
		rig.dumpPath = dump
	}

	// 按需宿主启动器：草稿的**首条消息**（turn.on → Wake）会为新会话唤醒宿主。
	// 懒启动语义（1f3a5e32）下 Begin 只建 dormant 索引行，空草稿的读面也短路，
	// 都不会走到这里。生产里这是 seelex-sessiond 子进程；测试里在进程内装配同一份
	// RunSessionAssembly + RunHost（读面/单元方法/事件桥与生产同源）。
	launched := map[string]bool{}
	var launchedMu sync.Mutex
	launcher := launcherFunc(func(ctx context.Context, request apphub.LaunchRequest) error {
		launchedMu.Lock()
		if launched[request.SessionID] {
			launchedMu.Unlock()
			return nil
		}
		launched[request.SessionID] = true
		launchedMu.Unlock()
		rig.recordLaunch(request.SessionID)

		assembly, assemblyErr := sessiondapp.RunSessionAssembly(storePath, request.SessionID, "")
		if assemblyErr != nil {
			return assemblyErr
		}
		t.Cleanup(func() { assembly.Close() })

		runner := &echoHostTurnRunner{app: assembly.Application}
		if components := appassembly.ComponentsFor(assembly.Application); components.Session.DraftSubmission != nil {
			runner.prepare = components.Session.DraftSubmission.Materialize
		}
		invocations := mergeDraftInvocations(
			sessiondapp.SessionReadInvocations(assembly.Store.Stores, storePath, draftFrontendSnapshotter{service: assembly.Application}),
			sessiondapp.SessionP2Invocations(assembly),
			sessiondapp.SessionP1Invocations(assembly),
			sessiondapp.SessionP1BInvocations(assembly),
			sessiondapp.SessionP3Invocations(assembly),
			sessiondapp.SessionP5Invocations(assembly),
			sessiondapp.SessionP6Invocations(assembly),
			sessiondapp.SessionGoalInvocations(assembly),
			sessiondapp.SessionSettingsInvocations(assembly),
		)
		host, hostErr := boot.RunHost(boot.HostOptions{
			PipePath: pipePath, StateDir: stateDir, SessionID: request.SessionID,
			DataRoot: dataRoot, Turn: runner,
			Invocations: invocations,
			Out:         io.Discard, ErrOut: io.Discard,
			AfterRegister: func(host *sessiondapp.SessiondHost) error {
				// 生产同一句：应用事件经同步 live 桥进宿主 live lane（没有它
				// 观察者收不到 message.added/chat.changed 等应用事件）。
				assembly.LiveEvents.Bind(host)
				return nil
			},
		})
		if hostErr != nil {
			return hostErr
		}
		go func() { _ = host.Serve() }()
		t.Cleanup(func() { _ = host.Shutdown("测试结束") })
		return nil
	})

	hubApp, hubErr := boot.RunHub(boot.HubOptions{
		Version: "gui-draft-first-turn-test", Out: io.Discard,
		StateDir: stateDir, PipePath: pipePath, StorePath: storePath,
		BootID: "boot-gui-draft-first-turn-test", Now: time.Now,
		Launcher: launcher,
	})
	if hubErr != nil {
		t.Fatalf("RunHub: %v", hubErr)
	}
	served := make(chan error, 1)
	go func() { served <- hubApp.Serve() }()
	t.Cleanup(func() {
		if shutdownErr := hubApp.Shutdown(); shutdownErr != nil {
			t.Errorf("hub Shutdown: %v", shutdownErr)
		}
		if serveErr := <-served; serveErr != nil {
			t.Errorf("hub Serve: %v", serveErr)
		}
	})

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	client, dialErr := boot.DialDriver(ctx, boot.DriverDialOptions{
		StateDir: stateDir, PipePath: pipePath,
		DriverID: "seelex-gui", Kind: "gui", BuildID: "gui-draft-first-turn-test", Out: io.Discard,
	})
	if dialErr != nil {
		t.Fatalf("驱动连板失败: %v", dialErr)
	}
	t.Cleanup(func() { _ = client.Close() })

	ports := boot.DriverPortsFromClient(client)
	deps, _ := gui.DriverDependencies(gui.DriverPortSet{
		Catalog:      ports.Catalog,
		Reads:        ports.Reads,
		EventReads:   ports.EventReads,
		Lifecycle:    ports.Lifecycle,
		Turns:        ports.Turns,
		Answers:      ports.Answers,
		Observations: ports.Observations,
		Residency:    ports.Residency,
		// Conversation 刻意不接：生产 GUI 的 conversation.chat 路径会进真引擎
		//（测试里没有可用账号，回合永远不收尾）；走 turn.on → host.deliver →
		// echoHostTurnRunner（RunHostTurn + 回声流）才有**完整回合**——终态、
		// 落盘与收敛全部发生，事件形状与生产逐字一致。
	}, gui.DriverOptions{
		DriverID: "seelex-gui",
		// 刻意留空：首回合判据要求 ensureViewSession → driverDraft.Begin 全程发生。
		InitialSessionID: "",
		Report:           func(message string) { t.Logf("[report] %s", message) },
	})

	// 快照 RPC 录制：生产前端的 refresh 走 ViewSnapshot.Snapshot——把每份权威
	// 快照按时间记进同一份 dump，回放时与事件流交织，才能在"前端逐步投影"里
	// 定位乐观行/临时行/权威行三态在哪个事件+哪个快照交叉点上并存。
	deps.ViewSnapshot = &snapshotRecordingView{inner: deps.ViewSnapshot, rig: rig}

	bridge, bridgeErr := gui.NewBridge(deps, gui.Options{Title: "draft first turn test"})
	if bridgeErr != nil {
		t.Fatalf("NewBridge: %v", bridgeErr)
	}
	// 并发快照轮询与 Bridge.Start 同窗（QA 2026-11-13 发现 4 的现场）：前端首屏
	// 的 Snapshot 与 Bridge 的启动订阅都会走 ensureViewSession，Begin 的
	// create/resume 窗口里撞进来的轮询只允许一个 Begin、一次宿主装配（断言在
	// 测试体开头）。放这里而不是测试体：必须抢在 bridge.Start 之前起跑。
	const snapshotRacers = 4
	type racerResult struct {
		sessionID string
		err       error
	}
	raceDone := make(chan racerResult, snapshotRacers)
	for i := 0; i < snapshotRacers; i++ {
		go func() {
			snapshot, err := deps.ViewSnapshot.Snapshot(context.Background())
			if err == nil && snapshot.Session.ID == "" {
				err = errors.New("并发快照返回了空视图会话")
			}
			raceDone <- racerResult{sessionID: snapshot.Session.ID, err: err}
		}()
	}
	bridge.Start(context.Background(), func(_ context.Context, name string, payload any) {
		raw, _ := json.Marshal(payload)
		summary := string(raw)
		sentence := rig.currentSentence()
		hasText := sentence != "" && strings.Contains(summary, sentence)
		kind := ""
		if event, ok := payload.(protocol.Event); ok {
			kind = string(event.Kind)
		}
		rig.record(name, kind, summary, hasText)
	})
	t.Cleanup(func() { bridge.Stop() })
	// 并发快照轮询撞进 Begin 窗口时，单飞必须让所有 racer 拿到**同一个**草稿
	// 身份（QA 2026-11-13 发现 4 的"一发两会话"）。懒启动后唤醒次数不再在此处
	// 可见（见测试体里的 0/1 两段），身份一致性仍在这里钉住。
	var racerSessionID string
	for i := 0; i < snapshotRacers; i++ {
		result := <-raceDone
		if result.err != nil {
			t.Fatalf("并发快照轮询失败: %v", result.err)
		}
		if racerSessionID == "" {
			racerSessionID = result.sessionID
			continue
		}
		if result.sessionID != racerSessionID {
			t.Fatalf("并发快照轮询拿到了两个草稿身份：%q vs %q（一发两会话）",
				racerSessionID, result.sessionID)
		}
	}
	rig.deps = deps
	if dump := os.Getenv("DRAFT_FIRST_TURN_DUMP"); dump != "" {
		rig.dumpPath = dump
	}
	return rig
}

// mergeDraftInvocations 合并多组单元方法注册表（与 sessiondapp.mergeInvokeHandlers
// 同一语义；包外无导出，这里就地合一份——键冲突先到先得，与生产顺序一致）。
func mergeDraftInvocations(groups ...map[string]sessiondapp.InvokeHandler) map[string]sessiondapp.InvokeHandler {
	out := make(map[string]sessiondapp.InvokeHandler)
	for _, group := range groups {
		for name, handler := range group {
			if _, exists := out[name]; !exists {
				out[name] = handler
			}
		}
	}
	return out
}

// waitForDraft 有界轮询。
func waitForDraft(t *testing.T, what string, wait func(ctx context.Context) (bool, error)) {
	t.Helper()
	deadline := time.Now().Add(45 * time.Second)
	var lastErr error
	for time.Now().Before(deadline) {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		ready, err := wait(ctx)
		cancel()
		if ready {
			return
		}
		lastErr = err
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("%s：45s 内没有成立（最后错误：%v）", what, lastErr)
}

// TestGUIDraftFirstTurnEventsArriveLive 是 P1 红测主判据。
func TestGUIDraftFirstTurnEventsArriveLive(t *testing.T) {
	if testing.Short() {
		t.Skip("真进程判据（-short 跳过）")
	}
	rig := startDraftRig(t)
	ctx := context.Background()

	// 草稿入口身份（QA 2026-11-13 发现 4）在懒启动语义下的两段判据：
	//
	//   a. 草稿创建阶段装配数必须是 0：Begin 只 session.create + view.Select，
	//      空草稿的读面（snapshot/attach/history）由 hub 的
	//      isUnmaterializedEmptyDraft 短路，都不拉起 sessiond。旧断言在这里要求
	//      "1 次"，前提是 Begin 里 session.resume 会唤醒宿主；1f3a5e32 引入
	//      one-step workspace binding + lazy spawn 后该前提失效（实测 0 次）。
	//   b. 首条消息（turn.on）必须唤醒**恰好一个**宿主：一个草稿意图 = 一个 sid
	//      = 一次装配，"一发两会话"的判据不变，只是观测点后移到真正唤醒处。
	if launches := rig.uniqueLaunchCount(); launches != 0 {
		t.Fatalf("懒启动语义下草稿创建阶段不应唤醒宿主，实际装配 %d 次", launches)
	}

	// 启动：第一次快照触发 ensureViewSession → Begin（create → Select，不 resume）。
	var draftSessionID string
	waitForDraft(t, "草稿 Begin 完成并出现在快照", func(ctx context.Context) (bool, error) {
		snapshot, err := rig.deps.ViewSnapshot.Snapshot(ctx)
		if err != nil {
			return false, err
		}
		if snapshot.Session.ID == "" {
			return false, errors.New("视图会话仍为空")
		}
		draftSessionID = snapshot.Session.ID
		return true, nil
	})
	t.Logf("草稿会话 = %s", draftSessionID)

	submitTurn := func(sentence, clientMsgID string) {
		t.Helper()
		rig.setSentence(sentence)
		submittedAt := time.Now()
		// 前端身份随提交走（与生产 composer 的 optimisticClientMsgID 同一口径）：
		// user 行因此带 client_msg_ids，事件形状与生产一致。
		if receiptSubmitter, ok := rig.deps.SessionSubmit.(gui.SessionReceiptSubmitter); ok {
			if _, err := receiptSubmitter.SubmitToSessionWithImagesReceipt(
				ctx, draftSessionID, sentence, nil, clientMsgID); err != nil {
				t.Fatalf("提交 %q 失败: %v", sentence, err)
			}
		} else if err := rig.deps.SessionSubmit.SubmitToSession(ctx, draftSessionID, sentence); err != nil {
			t.Fatalf("提交 %q 失败: %v", sentence, err)
		}
		// 判据：提交后 10s 内，Bridge emit 出含原文的实时事件。
		deadline := submittedAt.Add(10 * time.Second)
		for {
			found := false
			for _, item := range rig.eventsAfter(submittedAt) {
				if item.hasText {
					found = true
					t.Logf("%s → 实时事件 %s@%s（+%v）",
						sentence, item.kind, item.name, item.at.Sub(submittedAt).Round(time.Millisecond))
					break
				}
			}
			if found {
				return
			}
			if time.Now().After(deadline) {
				rig.dumpEvents(t, submittedAt)
				t.Fatalf("提交 %q 后 10s 内没有任何含原文的实时事件到达渲染层（P1 断流复现）", sentence)
			}
			time.Sleep(50 * time.Millisecond)
		}
	}

	submitTurn("草稿第一句", "submit-draft-first")
	// 首条消息经 turn.on → Wake 拉起唯一一个宿主：并发快照轮询撞进 Begin 窗口
	// 的"一发两会话"判据仍然成立，只是观测点到真正唤醒处（懒启动前的旧断言在
	// Begin 后立刻数 1 次，已随 1f3a5e32 的前提失效）。
	if launches := rig.uniqueLaunchCount(); launches != 1 {
		t.Fatalf("首条消息应唤醒且只唤醒一个宿主（一发两会话），实际装配 %d 次", launches)
	}
	// 对照：第二回合必须同样实时。前置条件 = 第一回合**完全空闲**（终态、
	// 落盘、busy 位清零）——否则 turn.on 会被 busy notice 拒收，第二回合根本
	// 不会跑（那不是断流，是提交被拒）。
	waitForDraft(t, "第一回合收敛且空闲", func(ctx context.Context) (bool, error) {
		snapshot, err := rig.deps.ViewSnapshot.Snapshot(ctx)
		if err != nil {
			return false, err
		}
		if snapshot.Chat.Running {
			return false, nil
		}
		// 显式等待第一回合的 turn.completed 到达渲染层：仅看 snapshot.Chat.Running
		// 可能早于宿主/板侧清除 busy 位，在 Linux -race 下会导致第二句被 busy 拒收。
		hasTurnCompleted := false
		for _, item := range rig.eventsAfter(time.Time{}) {
			if item.kind == contracthub.HostEventTurnCompleted {
				hasTurnCompleted = true
				break
			}
		}
		if !hasTurnCompleted {
			return false, nil
		}
		for _, message := range snapshot.Conversation {
			if strings.Contains(message.Content, "草稿第一句") {
				return true, nil
			}
		}
		return false, nil
	})
	submitTurn("草稿第二句", "submit-draft-second")
}

// dumpEvents 打印窗口内的到达记录（失败诊断用）。
func (rig *draftRig) dumpEvents(t *testing.T, since time.Time) {
	t.Helper()
	for _, item := range rig.eventsAfter(since) {
		summary := item.summary
		if len(summary) > 160 {
			summary = summary[:160] + "…"
		}
		t.Logf("  [event] %s %s kind=%s hasText=%v %s",
			item.at.Sub(since).Round(time.Millisecond), item.name, item.kind, item.hasText, summary)
	}
}

// launcherFunc 把函数适配成 apphub.HostLauncher（测试夹具专用小适配器）。
type launcherFunc func(ctx context.Context, request apphub.LaunchRequest) error

func (fn launcherFunc) Launch(ctx context.Context, request apphub.LaunchRequest) error {
	return fn(ctx, request)
}
