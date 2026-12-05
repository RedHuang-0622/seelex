package test

// session_switch_wallclock_bench_test.go — 冷加载会话的三组墙钟对照（2026-11-17 用户口径）。
//
// 场景：一个**真实持久化**的会话拥有一个团队 Work Item worktree（真 git 仓库、真现场）。
// 关掉装配（新进程 = 空 worktree 注册表）后，用 GUI 的同一套调用（ResumeSession + Snapshot）
// 冷切回该会话，按三种链路计时：
//
//	A. 串行（旧行为）：worktree 认领先跑完，视图才就绪。判定 = Resume 返回 + 快照可见
//	   且可输入（session.status != restoring、chat.running=false）；worktree 已在册。
//	B. 并行、不含 worktree：视图就绪即可查看/发起；后台认领仍在跑。
//	C. 并行、含 worktree：从切换开始到后台 worktree 认领完成。
//
// 三组都以**真实会话**为墙钟对象（真 store、真 git 现场、真装配），不是 mock 计时。
// 串行/并行只由一个诊断开关切换（SEELEX_SYNC_WORKTREE_ON_ATTACH），恢复内容完全相同。
//
// 运行：go test ./test/ -run TestColdSessionSwitchWallClockAB -count=1 -v -timeout 15m
// 跳过：-short（真实装配 + 真 git + 多次重启数据根）。

import (
	"context"
	"fmt"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/RedHuang-0622/seelex/application"
	storepkg "github.com/RedHuang-0622/seelex/store"
	storeworkunit "github.com/RedHuang-0622/seelex/store/workunit"
)

type wallclockSample struct {
	view     time.Duration // 切到"可见且可输入"
	worktree time.Duration // worktree 现场在册
	sendable bool
}

// TestColdSessionSwitchWallClockAB 量三组墙钟并输出排序。
func TestColdSessionSwitchWallClockAB(t *testing.T) {
	if testing.Short() {
		t.Skip("真实装配 + 真 git + 多次重启数据根，short 模式跳过")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Minute)
	defer cancel()

	itemIDs := []string{"wi-wallclock-1", "wi-wallclock-2", "wi-wallclock-3"}
	itemsJSON := `{"milestone":"m-wallclock","items":[`
	for index, itemID := range itemIDs {
		if index > 0 {
			itemsJSON += ","
		}
		itemsJSON += `{"id":"` + itemID + `","role":"exec","name":"墙钟现场 ` + itemID + `","goal":"只创建一个真实现场"}`
	}
	itemsJSON += `]}`
	leaderCalls := []scriptedResponse{
		{toolName: "goal_begin", toolArgs: `{"title":"墙钟"}`},
		{toolName: "goal_plan", toolArgs: `{"team_id":"wallclock-team","members":[{"role":"exec","role_session_id":"wallclock-exec","tools_policy":"readwrite"}],"milestones":[{"id":"m-wallclock","name":"墙钟"}]}`},
		{toolName: "goal_work", toolArgs: itemsJSON},
		{text: "leader：计划已排"},
	}
	for _, itemID := range itemIDs {
		leaderCalls = append(leaderCalls,
			scriptedResponse{toolName: "subagent_dispatch", toolArgs: `{"item":"` + itemID + `","goal":"只创建一个真实现场"}`},
			scriptedResponse{text: "leader：已派发 " + itemID},
		)
	}
	workerCalls := make([]scriptedResponse, 0, len(itemIDs))
	for range itemIDs {
		// 让 worker 在真实现场里停一会儿：墙钟要量的现场必须**留在磁盘上**。
		// 成功收尾会 merge + remove；这里在它跑工具时中断装配，现场按设计保留。
		workerCalls = append(workerCalls, scriptedResponse{toolName: "bash", toolArgs: `{"command":"sleep 5"}`})
	}
	provider := &teamworkSmokeProvider{leaderCalls: leaderCalls, workerCalls: workerCalls}
	root := t.TempDir()
	repo := filepath.Join(root, "repo")
	initGitRepoAt(t, repo)

	setup := newTeamworkSmokeAt(t, provider, root)
	if err := setup.components.Workspace.Switch.CreateWorkspace("wallclock-project", repo, ""); err != nil {
		t.Fatalf("CreateWorkspace: %v", err)
	}
	submitAndWait := func(prompt string) {
		t.Helper()
		if err := setup.components.Conversation.Submission.Submit(ctx, prompt); err != nil {
			t.Fatalf("Submit %q: %v", prompt, err)
		}
		if err := setup.components.Runtime.Lifecycle.WaitForIdle(ctx); err != nil {
			t.Fatalf("WaitForIdle %q: %v", prompt, err)
		}
	}
	submitAndWait("开一个团队，排三件活，先别派发")
	for _, itemID := range itemIDs {
		submitAndWait("派发 " + itemID)
	}
	receipt := setup.toolResultOf("subagent_dispatch")
	if !strings.Contains(receipt, `"handle"`) {
		t.Fatalf("派发回执不含 handle：%q\n%s", receipt, setup.conversationDump())
	}
	// 不等 worker 收尾：它们的 bash sleep 还在跑，现场一定在磁盘上（成功收尾会 merge+remove）。
	nodeIDs := waitSceneNodeIDs(t, repo, len(itemIDs), 30*time.Second)

	mainSessionID := viewSnapshot(t, setup.components.Session.Snapshot).Session.ID
	if mainSessionID == "" {
		t.Fatal("主会话没有物化")
	}
	for _, nodeID := range nodeIDs {
		if _, ok := setup.harness.runtime.NodeWorktreeInfoFor(nodeID); !ok {
			t.Fatalf("前置：现场 %q 未在册", nodeID)
		}
	}
	workspace, ok := setup.harness.workspaces.SessionWorkspace(mainSessionID)
	if !ok || strings.TrimSpace(workspace.ID) == "" {
		t.Fatalf("主会话没有工作区绑定：%+v ok=%v", workspace, ok)
	}
	projectID := workspace.ID
	// 中断装配（worker 还在现场里 sleep）：现场按"失败/中断保留"设计留在磁盘上。
	setup.components.Runtime.Lifecycle.Shutdown()

	// 关键：删掉**携带 Worktree 的单元记录**，让重启后的现场只能走"计划 + 账本"的
	// adopt 路径（否则 Restore 会按记录直接登记，量不到 git 认领）。
	unitStore := storeworkunit.NewSessionStore(storepkg.NewWorkUnitSessionRoots(setup.harness.st))
	records, err := unitStore.List(projectID, mainSessionID)
	if err != nil {
		t.Fatalf("List workunit records: %v", err)
	}
	deleted := 0
	for _, record := range records {
		if strings.TrimSpace(record.Worktree.Path) != "" {
			if err := unitStore.Delete(projectID, mainSessionID, record.NodeID); err != nil {
				t.Fatalf("Delete workunit record %q: %v", record.NodeID, err)
			}
			deleted++
		}
	}
	if deleted == 0 {
		t.Fatalf("没有找到携带 Worktree 的单元记录（重启后 adopt 会是空操作）")
	}

	// 三组各 3 次；每次都是**新装配**（空 worktree 注册表）冷切同一会话。
	parallel := make([]wallclockSample, 0, 3)
	serial := make([]wallclockSample, 0, 3)
	for round := 0; round < 3; round++ {
		parallel = append(parallel, measureColdSwitch(t, root, mainSessionID, nodeIDs, false))
		serial = append(serial, measureColdSwitch(t, root, mainSessionID, nodeIDs, true))
	}

	// 组 3 = 并行下"视图与现场都就绪"的墙钟 = max(view, worktree)。
	parallelIncluding := make([]wallclockSample, 0, len(parallel))
	for _, sample := range parallel {
		total := sample.view
		if sample.worktree > total {
			total = sample.worktree
		}
		parallelIncluding = append(parallelIncluding, wallclockSample{view: total, worktree: sample.worktree, sendable: sample.sendable})
	}
	parallelView := wallclockMedians(parallel, func(s wallclockSample) time.Duration { return s.view })
	parallelWorktree := wallclockMedians(parallel, func(s wallclockSample) time.Duration { return s.worktree })
	parallelTotal := wallclockMedians(parallelIncluding, func(s wallclockSample) time.Duration { return s.view })
	serialWall := wallclockMedians(serial, func(s wallclockSample) time.Duration { return s.view })
	serialWorktree := wallclockMedians(serial, func(s wallclockSample) time.Duration { return s.worktree })

	for _, sample := range append(append([]wallclockSample{}, parallel...), serial...) {
		if !sample.sendable {
			t.Fatalf("冷切之后会话不可发起（sendable=false）：%+v", sample)
		}
	}
	// 串行必须"视图就绪时现场已在册"。
	for _, sample := range serial {
		if sample.worktree > sample.view+5*time.Millisecond {
			t.Fatalf("串行样本里 worktree 晚于视图：view=%v worktree=%v", sample.view, sample.worktree)
		}
	}
	if parallelWorktree <= parallelView {
		t.Logf("注意：本机并行样本里现场在视图前就绪（view=%v worktree=%v），组 3 与组 2 相同", parallelView, parallelWorktree)
	}

	t.Logf("冷切同一真实会话（n=3 中位数）：")
	t.Logf("  1) worktree 串行（旧行为）      : 墙钟 %v（视图就绪时现场已在册）", serialWall)
	t.Logf("  2) 并行·不含 worktree（可查看/可发起）: 墙钟 %v", parallelView)
	t.Logf("  3) 并行·含 worktree（现场在册）  : 墙钟 %v", parallelTotal)
	t.Logf("  对照：串行样本的 worktree 在册时刻 %v；并行现场比视图晚 %v",
		serialWorktree, parallelWorktree-parallelView)

	type rank struct {
		name string
		wall time.Duration
	}
	ranking := []rank{
		{"并行·不含 worktree", parallelView},
		{"并行·含 worktree", parallelTotal},
		{"worktree 串行", serialWall},
	}
	sort.Slice(ranking, func(i, j int) bool { return ranking[i].wall < ranking[j].wall })
	parts := make([]string, 0, len(ranking))
	for index, item := range ranking {
		parts = append(parts, fmt.Sprintf("%d. %s=%v", index+1, item.name, item.wall))
	}
	t.Logf("时间排序：%s", strings.Join(parts, " < "))

	if parallelTotal < parallelView {
		t.Fatalf("组 3（%v）不应早于组 2（%v）", parallelTotal, parallelView)
	}
	// 跨组时序只报告不判死：认领很快（小仓库）时，后台 git 与恢复阶段的并发
	// 在 Windows 上可以 legit 地让并行视图比串行墙钟慢 ~10ms（资源竞争）。
	// 并行的收益是"视图永远不等慢 git"（结构性），不是每台机器上严格更快。
	if serialWall+5*time.Millisecond < parallelView {
		t.Logf("注意：串行墙钟（%v）快于并行视图（%v）——本机认领太快，收益被并发开销抵平",
			serialWall, parallelView)
	}
}

// measureColdSwitch 用一份新装配（空 worktree 注册表）冷切目标会话。
func measureColdSwitch(t *testing.T, root, sessionID string, nodeIDs []string, syncWorktree bool) wallclockSample {
	t.Helper()
	t.Setenv("SEELEX_SYNC_WORKTREE_ON_ATTACH", map[bool]string{true: "1", false: "0"}[syncWorktree])
	fresh := newTeamworkSmokeAt(t, &teamworkSmokeProvider{}, root)
	for _, nodeID := range nodeIDs {
		if _, ok := fresh.harness.runtime.NodeWorktreeInfoFor(nodeID); ok {
			t.Fatalf("前置：新装配的 worktree 注册表必须为空（%s 已在册）", nodeID)
		}
	}

	started := time.Now()
	adopted := make(chan time.Duration, 1)
	go func() {
		for {
			all := true
			for _, nodeID := range nodeIDs {
				if _, ok := fresh.harness.runtime.NodeWorktreeInfoFor(nodeID); !ok {
					all = false
					break
				}
			}
			if all {
				adopted <- time.Since(started)
				return
			}
			if time.Since(started) > 30*time.Second {
				adopted <- -1
				return
			}
			time.Sleep(time.Millisecond)
		}
	}()
	if err := fresh.components.Session.Resume.Resume(sessionID); err != nil {
		t.Fatalf("Resume(%s): %v", sessionID, err)
	}
	snapshot := viewSnapshot(t, fresh.components.Session.Snapshot)
	view := time.Since(started)
	sendable := snapshot.Session.ID == sessionID &&
		snapshot.Session.Status != application.SessionStatusRestoring &&
		!snapshot.Chat.Running

	worktree := <-adopted
	if worktree < 0 {
		t.Fatalf("后台 worktree 认领 30s 未完成（nodes=%v）", nodeIDs)
	}
	fresh.components.Runtime.Lifecycle.Shutdown()
	return wallclockSample{view: view, worktree: worktree, sendable: sendable}
}

// wallclockMedians 取样本中位数（3 次里取中间值；偶数取平均）。
func wallclockMedians(samples []wallclockSample, pick func(wallclockSample) time.Duration) time.Duration {
	if len(samples) == 0 {
		return 0
	}
	values := make([]time.Duration, 0, len(samples))
	for _, sample := range samples {
		values = append(values, pick(sample))
	}
	sort.Slice(values, func(i, j int) bool { return values[i] < values[j] })
	mid := len(values) / 2
	if len(values)%2 == 1 {
		return values[mid]
	}
	return (values[mid-1] + values[mid]) / 2
}

// waitSceneNodeIDs 轮询 git worktree 清单，直到 dispatch 建出 want 个真实现场。
func waitSceneNodeIDs(t *testing.T, repo string, want int, timeout time.Duration) []string {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if nodeIDs := sceneNodeIDsFromRepo(t, repo); len(nodeIDs) >= want {
			return nodeIDs
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("%v 内没有等到 %d 个现场（repo=%s，当前 %v）", timeout, want, repo, sceneNodeIDsFromRepo(t, repo))
	return nil
}

// sceneNodeIDsFromRepo 从 `git worktree list --porcelain` 里取本管理器命名的现场后缀
// （`<repo>-seelex-<nodeID>` → nodeID）。
func sceneNodeIDsFromRepo(t *testing.T, repo string) []string {
	t.Helper()
	out, err := runGitOutput(repo, "worktree", "list", "--porcelain")
	if err != nil {
		t.Fatalf("git worktree list: %v (%s)", err, out)
	}
	const infix = "-seelex-"
	nodeIDs := make([]string, 0, 4)
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "worktree ") {
			continue
		}
		base := filepath.Base(strings.TrimSpace(strings.TrimPrefix(line, "worktree ")))
		index := strings.LastIndex(base, infix)
		if index < 0 {
			continue
		}
		if nodeID := strings.TrimSpace(base[index+len(infix):]); nodeID != "" {
			nodeIDs = append(nodeIDs, nodeID)
		}
	}
	return nodeIDs
}
