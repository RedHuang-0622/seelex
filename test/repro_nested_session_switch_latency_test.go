package test

// repro_nested_session_switch_latency_test.go — **会话中的会话在跑工具时，切历史会话要多久**。
//
// 现场（2026-10-30 用户报告）：在「会话中的会话」（teammate 的 Work Item 会话 / 子代理会话）
// 里看着它调工具，然后点左栏一条历史会话，切换要等很久。用户怀疑：**嵌套会话在 tool calling
// 时持着一把锁，把会话切换挡住了**。
//
// 为什么要这一条而不是既有的那几条：既有切换用例（`TestRealSwitchWhileChattingRepro` /
// `TestSwitchToIdleThirdBlocksWhileAliasEngineSessionRuns` / `TestTwoRunning...`）里的
// "在跑的会话"都是**视图会话自己**（主会话跑一个 LLM 回合）。嵌套会话是另一回事：它是
// `<main>-<team>-<role>-wi-<item>` 形态的**派生会话**，跑在独立引擎上，工具调用会把记录、
// 事件、工作区投影写进**同一份进程内状态与同一套存储**。这条用例就是那个形状：主会话空闲、
// 嵌套会话连着一串 `write_file` + `bash`（真调工具、真落盘、真 git 提交），而左栏的
// "历史会话"（已被卸载 → 冷加载）在此期间被反复切进切出，并**逐次计时**。
//
// 判据分两层：
//  1. 现象层（用户可感的那个数）：每次 `Resume(历史会话)` + 紧随其后的 `Snapshot()`（GUI
//     的 `refresh()` 打的正是这两枪）都不许超过 `nestedSwitchBudget`。超了就是"切一次卡住"。
//  2. 事实层：切换之后视图必须真的落在目标会话上（不能为了快而假装切过去）。
//
// 计时口径故意包含 `Snapshot()`：用户看到的是"点了之后对话区出来"，不是 RPC 返回。

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/RedHuang-0622/seelex/contract/dto"
)

// nestedSwitchBudget 是单次切换（Resume + 随后的 Snapshot）的预算。
//
// 它不是性能目标，而是**阻塞判据**：留一个数量级以上的余量，只有"被锁挡住/被 GC 挡住"
// 那类缺陷才会撞线（那种是秒级到十几秒）。
//
// 读数沿革（本机，2026-10-30 同一条用例）：
//   - 缺陷态：热切均值 656.8ms、最大 1.862s（最大一次 3.37s）——根因是残留回收
//     `WorktreeManager.Prune`（两个 git 子进程）同步跑在会话热挂载里；
//   - 修复后：热切均值 15.8ms、最大 158.5ms（约 41 倍）。
//
// 500ms 卡在两者之间：修复态（最大 158.5ms）有 ~3x 余量吸收 Windows 抖动，缺陷态
// （均值就到 656ms，一半以上的采样会越线）必红。预算曾经是 3s——那个数太松，缺陷态
// 会以"偶发超时"的形式漂过去。
const nestedSwitchBudget = 500 * time.Millisecond

// nestedWorkerToolCalls 造一串**真的会执行**的工具调用：写文件 → git add → git commit，
// 重复 rounds 轮。用 write_file 而不是 `echo > file`（PowerShell 会写出 UTF-16LE + BOM，
// 断言内容会被编码而不是语义卡住，见 worktree 用例里的同一条注记）。
func nestedWorkerToolCalls(rounds int) []scriptedResponse {
	calls := make([]scriptedResponse, 0, rounds*3+1)
	for round := 1; round <= rounds; round++ {
		calls = append(calls,
			scriptedResponse{
				toolName: "write_file",
				toolArgs: fmt.Sprintf(`{"path":"nested-round-%02d.txt","content":"nested round %02d\n"}`, round, round),
			},
			scriptedResponse{toolName: "bash", toolArgs: `{"command":"git add -A"}`},
			scriptedResponse{
				toolName: "bash",
				toolArgs: fmt.Sprintf(`{"command":"git commit -m nested-round-%02d"}`, round),
			},
		)
	}
	return append(calls, scriptedResponse{text: "worker[exec]：这一串工具跑完了"})
}

// TestNestedTeammateToolCallDoesNotBlockHistorySwitch 是本文档开头那个现场的真实测量。
func TestNestedTeammateToolCallDoesNotBlockHistorySwitch(t *testing.T) {
	if testing.Short() {
		t.Skip("真实装配 + 真 git + 真 teammate 作业，short 模式跳过")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()

	const itemID = "wi-nested"
	provider := &teamworkSmokeProvider{
		leaderCalls: []scriptedResponse{
			// 第一轮：只排活，**不派发**——派发要等到历史会话准备好之后再发，
			// 这样"嵌套会话在跑工具"与"切历史会话"才真正重叠。
			{toolName: "goal_begin", toolArgs: `{"title":"嵌套"}`},
			{toolName: "goal_plan", toolArgs: `{"team_id":"nested-team","members":[{"role":"exec","role_session_id":"nested-exec","tools_policy":"readwrite"}],"milestones":[{"id":"m-nested","name":"嵌套"}]}`},
			{toolName: "goal_work", toolArgs: `{"milestone":"m-nested","items":[{"id":"` + itemID + `","role":"exec","name":"连着调工具","goal":"连着调用一串工具并提交"}]}`},
			{text: "leader：计划已排，先不派发"},
			// 历史会话那一轮（视图在新建的会话上 → provider 按"没有 worker 标记"当 leader 回合）。
			{text: "历史会话：这是很久以前的一轮对话"},
			// 第二轮：派发 → teammate 作业在后台跑起来。
			{toolName: "subagent_dispatch", toolArgs: `{"item":"` + itemID + `","goal":"连着调用一串工具并提交"}`},
			{text: "leader：已派发"},
		},
		workerCalls: nestedWorkerToolCalls(8),
	}
	smoke := newTeamworkSmoke(t, provider)

	root := initSmokeGitRepo(t)
	if err := smoke.components.Workspace.Switch.CreateWorkspace("nested-project", root, ""); err != nil {
		t.Fatalf("CreateWorkspace: %v", err)
	}

	// ── 主会话（团队作业面）：计划 + 排活，不派发 ──────────────────────
	if err := smoke.components.Conversation.Submission.Submit(ctx, "开一个团队，排一件事，先别派发"); err != nil {
		t.Fatalf("Submit 主会话: %v", err)
	}
	if err := smoke.components.Runtime.Lifecycle.WaitForIdle(ctx); err != nil {
		t.Fatalf("WaitForIdle 主会话: %v", err)
	}
	mainSessionID := viewSnapshot(t, smoke.components.Session.Snapshot).Session.ID
	if mainSessionID == "" {
		t.Fatal("主会话没有物化")
	}

	// ── 历史会话：真的一轮对话 → 切回主会话 → 卸载（下次切它是**冷加载**）────
	if err := smoke.components.Session.DraftEntry.Begin(); err != nil {
		t.Fatalf("新建会话: %v", err)
	}
	if err := smoke.components.Conversation.Submission.Submit(ctx, "历史会话：很久以前的问题"); err != nil {
		t.Fatalf("Submit 历史会话: %v", err)
	}
	if err := smoke.components.Runtime.Lifecycle.WaitForIdle(ctx); err != nil {
		t.Fatalf("WaitForIdle 历史会话: %v", err)
	}
	historySessionID := viewSnapshot(t, smoke.components.Session.Snapshot).Session.ID
	if historySessionID == "" || historySessionID == mainSessionID {
		t.Fatalf("历史会话没有独立物化：main=%q history=%q", mainSessionID, historySessionID)
	}
	if err := smoke.components.Session.Resume.Resume(mainSessionID); err != nil {
		t.Fatalf("切回主会话: %v", err)
	}
	if err := smoke.components.Session.Lifecycle.Unload(historySessionID); err != nil {
		t.Fatalf("卸载历史会话（让它下次切进来走冷加载）: %v", err)
	}

	// ── 第二轮 leader 回合：派发 → 嵌套会话开始连着调工具 ────────────────
	if err := smoke.components.Conversation.Submission.Submit(ctx, "派发刚才那件事"); err != nil {
		t.Fatalf("Submit 派发: %v", err)
	}
	if err := smoke.components.Runtime.Lifecycle.WaitForIdle(ctx); err != nil {
		t.Fatalf("WaitForIdle 派发: %v", err)
	}
	dispatchReceipt := smoke.toolResultOf("subagent_dispatch")
	if !strings.Contains(dispatchReceipt, `"handle"`) {
		t.Fatalf("派发受理回执不含 handle：%q\n会话逐行：\n%s", dispatchReceipt, smoke.conversationDump())
	}

	// ── 测量：嵌套会话跑工具期间，反复切「已卸载的历史会话」与主会话 ─────────
	type switchSample struct {
		label    string
		elapsed  time.Duration
		snapshot time.Duration
	}
	samples := make([]switchSample, 0, 32)
	stacksDumped := false
	measure := func(label, target string) error {
		started := time.Now()
		// 切换在独立 goroutine 上跑：慢的时候要能在**它卡着的那一刻**抓 goroutine 现场
		// （事后抓只能看到它已经做完）。1s 只是"值得看一眼"的阈值，不是判据——
		// 判据是下面的 nestedSwitchBudget。
		done := make(chan error, 1)
		go func() { done <- smoke.components.Session.Resume.Resume(target) }()
		var err error
		select {
		case err = <-done:
		case <-time.After(time.Second):
			if !stacksDumped {
				stacksDumped = true
				t.Logf("切换（%s → %s）已经超过 1s，抓现场：\n%s", label, target, allGoroutineStacks())
			}
			err = <-done
		}
		elapsed := time.Since(started)
		if err != nil {
			return err
		}
		// GUI 的 refresh()：切换 RPC 之后紧接着拉一次权威快照，用户看到的"卡住"
		// 包含这一枪，所以计时必须把它算进去。
		snapshotStarted := time.Now()
		_ = viewSnapshot(t, smoke.components.Session.Snapshot)
		snapshotElapsed := time.Since(snapshotStarted)
		samples = append(samples, switchSample{label: label, elapsed: elapsed, snapshot: snapshotElapsed})
		if total := elapsed + snapshotElapsed; total > nestedSwitchBudget {
			t.Fatalf("切%s花了 %v（Resume %v + Snapshot %v），超过预算 %v"+
				"\n嵌套会话是否正卡着锁？goroutine 现场：\n%s",
				label, total, elapsed, snapshotElapsed, nestedSwitchBudget, allGoroutineStacks())
		}
		if got := viewSnapshot(t, smoke.components.Session.Snapshot).Session.ID; got != target {
			t.Fatalf("切%s之后视图 = %q，want %q（切换没有落到目标会话上）", label, got, target)
		}
		return nil
	}

	// 第一枪是**冷切换**（历史会话刚被卸载）：这一枪最容易踩到"等嵌套会话收尾"。
	if err := measure("历史会话（冷）", historySessionID); err != nil {
		t.Fatalf("冷切历史会话: %v", err)
	}
	coldSample := samples[0]

	// 作业终态之前一直采样（worker 回合里 24 次工具调用，覆盖"正在调工具"的窗口）。
	deadline := time.Now().Add(60 * time.Second)
	workerTarget := len(provider.workerCalls)
	for time.Now().Before(deadline) {
		if _, workers := provider.counts(); workers >= workerTarget {
			break
		}
		for _, target := range []string{mainSessionID, historySessionID} {
			label := "主会话（热）"
			if target == historySessionID {
				label = "历史会话（热）"
			}
			if err := measure(label, target); err != nil {
				t.Fatalf("采样中切换失败（%s）: %v", label, err)
			}
		}
	}
	if _, workers := provider.counts(); workers < workerTarget {
		t.Fatalf("worker 回合没有跑完（%d/%d 轮）——采样窗口没覆盖到工具执行", workers, workerTarget)
	}

	var warmMax, warmTotal, snapshotMax time.Duration
	for _, sample := range samples[1:] {
		if sample.elapsed > warmMax {
			warmMax = sample.elapsed
		}
		if sample.snapshot > snapshotMax {
			snapshotMax = sample.snapshot
		}
		warmTotal += sample.elapsed
	}
	warmAvg := time.Duration(0)
	if len(samples) > 1 {
		warmAvg = warmTotal / time.Duration(len(samples)-1)
	}
	t.Logf("切换采样：%d 次（冷 1 + 热 %d）；冷切 Resume=%v Snapshot=%v",
		len(samples), len(samples)-1, coldSample.elapsed, coldSample.snapshot)
	t.Logf("热切 Resume：均值 %v / 最大 %v；Snapshot 最大 %v", warmAvg, warmMax, snapshotMax)

	// 嵌套会话本身要把这一串工具真的跑完（否则上面测的只是"作业秒失败"）。
	job := smoke.waitJobTerminal(t, dispatchHandle(t, dispatchReceipt))
	if job.State != dto.AsyncStateDone {
		t.Fatalf("嵌套会话作业没有正常收场：state=%s exit=%d summary=%q", job.State, job.ExitCode, job.Summary)
	}
	// 现场留下的产物：证明 worker 的工具调用真的在跑（不是脚本空转）。
	entries, err := os.ReadDir(root)
	if err != nil {
		t.Fatalf("读主工作区: %v", err)
	}
	nested := 0
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), "nested-round-") {
			nested++
		}
	}
	t.Logf("嵌套会话工具产物：主工作区 %d 个 nested-round 文件（root=%s）", nested, filepath.Base(root))
}

// dispatchHandle 从派发受理回执里取作业句柄（回执形状见 team_dispatch）。
func dispatchHandle(t *testing.T, receipt string) string {
	t.Helper()
	index := strings.Index(receipt, `"handle":"`)
	if index < 0 {
		t.Fatalf("派发回执里没有 handle：%q", receipt)
	}
	rest := receipt[index+len(`"handle":"`):]
	end := strings.Index(rest, `"`)
	if end < 0 {
		t.Fatalf("派发回执的 handle 没有闭合：%q", receipt)
	}
	return rest[:end]
}
