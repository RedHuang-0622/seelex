//go:build !gui

package test

// subsession_read_surface_test.go — 阶段 3（m3-read）的**验收闸**：驱动形态下看得见子代理。
//
// 判据出处：`docs/2026-11-08-subsession-isolation/HANDOFF.md` §6 阶段 3 —
// 「TUI/GUI 在**驱动形态**下能显示子代理列表与详情，且不 import 实现层」。
//
// 四条判据与用例的对应（本文件只量前三格；import 面与回归门槛是命令行事实，写进交付说明）：
//
//	判据 1 列表可读  真派一次活之后，**驱动**调 `execution.subagent_list` 拿到该子进程，
//	                 逐格身份（sub_id/pid/role/kind/parent_upid/work_item_id）+ state/seq；
//	判据 2 详情跟得上 子进程侧推出 3 个工具步（seq 1/2/3，state running→done），
//	                 **同一个会话的两次驱动读数** seq 取最大、state 跟着变；
//	判据 3 空态与错态 无子会话 → `subsessions` 是 `[]` 不是 `null`；
//	                 不存在的会话 → `SESSION_NOT_FOUND`（协议码原样上传）。
//
// 为什么"驱动形态"要用 `boot.TUIDriverModel`：它是生产里唯一的驱动装配入口
// （`InitTUI` 在 `SEELEX_TUI_HUB=1` 下走的就是它），`test/tui_hub_wire_test.go` 也用它。
// 用例证明的是"用户按到的那次读"与这里的每一次调用落在同一条装配上，不是两份像代码。
//
// 发送方的边界（必须写在前面，不许含糊）：见 `subsession_progress_probe_test.go` 的同一段说明——
// 让一个真子进程跑出工具步需要给它模型 provider（回合由 `host.deliver` 触发），跨进程还没接；
// 因此判据 2 量的仍是**这条上行通道 + 驱动读数**：三帧用与子进程**同一种**连接
// （hello → host.register 带 parent 块 → host.subsession.progress）推进真板，
// 再由**驱动**通过 `execution.subagent_list` 读回来。"帧有没有落到那条摘要上、读面跟不跟得上"
// 是真测的；"子进程自己真跑了几步工具"不在这条用例里（交付说明里标半绿）。
//
// 默认跳过（要构建两个真二进制 + 起真子进程，约 60s）：
//
//	SEELEX_PROCESS_TEST=1 go test ./test/ -run TestSubsessionReadSurface -count=1 -v

import (
	"bytes"
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/RedHuang-0622/seelex/application/assembly/componentgraph"
	"github.com/RedHuang-0622/seelex/boot"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
	"github.com/RedHuang-0622/seelex/driver/hubclient"
	"github.com/RedHuang-0622/seelex/tui"
)

// TestSubsessionReadSurfaceInDriverForm 是阶段 3 判据 1/2/3 的实测面。
func TestSubsessionReadSurfaceInDriverForm(t *testing.T) {
	requireProcessGate(t)
	requireWindowsProcessTable(t)

	hubBin, sessiondBin := buildProcessBinaries(t)
	rig := newProcessRig(t, hubBin)
	stateDir := filepath.Join(rig.dataRoot, "state")

	// 真父宿主：UPID 来自真 register（epoch/pid/started_at 都是板的读数，不是我编的）。
	parent := startHostProcess(t, rig, sessiondBin, "sess-m3-read-parent", nil, nil)

	// 运维侧的裸帧驱动（spawn 上报与"回执原文"取证用它，判据面本身走下面的驱动）。
	ops := dialTestDriver(t, rig.pipe, stateDir, "m3-read-ops")
	parentEntry, ok := sessionEntryWithin(t, ops, parent.sessionID, 30*time.Second, nil)
	if !ok {
		t.Fatalf("hub 的 session.list 里没有父会话 %q", parent.sessionID)
	}
	parentUPID := parentEntry.UPID
	if parentUPID.IsZero() {
		t.Fatalf("父会话 %q 的 UPID 是零值（子进程派生与进度归属都无从定）", parent.sessionID)
	}

	// ---- 驱动形态装配（生产唯一入口；帧日志就是判据的线上证据）----
	//
	// 此刻板上只有父会话一个，所以 `TUIDriverModel` 的"最近活跃"选择必然落在它身上；
	// 无子会话的那个会话在判据 3 里才起，不会把这里的选会话搅乱。
	var frames bytes.Buffer
	model, driver, err := boot.TUIDriverModel(componentgraph.Components{}, stateDir, &frames)
	if err != nil {
		t.Fatalf("TUIDriverModel（驱动形态装配）: %v", err)
	}
	if got := driver.SessionID(); got != parent.sessionID {
		t.Fatalf("驱动选中的会话 = %q，期望 %q（板上此刻唯一的会话）", got, parent.sessionID)
	}

	// ---- 判据 1 的前置：真派一次活（真 sessiond 子进程 + 真 spawned 上报）----
	reports := &subsessionReportsRecorder{}
	reports.forwardSpawnedToHub(ops, parentUPID)
	logs := &syncLogWriter{}
	spawner, err := boot.NewSubsessionSpawner(boot.SubsessionSpawnerOptions{
		Binary:    sessiondBin,
		StorePath: filepath.Join(rig.dataRoot, "sessions"),
		StateDir:  stateDir,
		PipePath:  rig.pipe,
		Out:       logs, ErrOut: logs,
		Parent:  parentUPID,
		Reports: reports,
	})
	if err != nil {
		t.Fatalf("装配 spawner 失败: %v", err)
	}
	t.Cleanup(func() { spawner.KillAll("m3-read 收尾") })

	params := validSpawnParams(t, parent.sessionID, "impl", "wi-m3-verify", parentUPID.Key())
	if validateErr := params.Validate(); validateErr != nil {
		t.Fatalf("spawn 参数不合法: %v", validateErr)
	}
	spawned, spawnErr := spawner.SpawnCommand(context.Background(), params)
	if spawnErr != nil {
		t.Fatalf("SpawnCommand 失败: %v\n回显:\n%s", spawnErr, logs.String())
	}
	if row, alive := readProcessRow(t, spawned.PID); !alive {
		t.Fatalf("子进程 pid=%d 起来就不在进程表里（列表里就算有摘要也没承载者）", spawned.PID)
	} else {
		t.Logf("判据 1 前置：真子进程 pid=%d，命令行含 %q",
			row.PID, firstLineContaining(row.CommandLine, "--role=subsession"))
	}

	// ---- 判据 1：驱动调 execution.subagent_list，拿到该子进程（逐格身份 + state/seq）----
	firstRead := readSubagentsUntil(t, driver, parent.sessionID, 30*time.Second,
		func(result contracthub.SubagentListResult) bool {
			for _, summary := range result.Subsessions {
				if summary.SubID == params.SubSessionID {
					return true
				}
			}
			return false
		})
	if len(firstRead.Subsessions) != 1 {
		t.Fatalf("父会话 %s 名下的子代理 %d 个，期望 1 个；回执=%s",
			parent.sessionID, len(firstRead.Subsessions), mustJSON(t, firstRead))
	}
	firstSummary := firstRead.Subsessions[0]
	want := contracthub.SubsessionIdentity{
		SubID:      params.SubSessionID,
		PID:        spawned.PID,
		Kind:       "teammate",
		Role:       "impl",
		ParentUPID: parentUPID.Key(),
		WorkItemID: params.WorkItemID,
	}
	if problems := identityProblems(firstSummary.SubsessionIdentity, want); len(problems) > 0 {
		t.Fatalf("驱动的第一次读数身份不齐：%v；回执=%s", problems, mustJSON(t, firstRead))
	}
	//  spawned 刚到时还没有任何 progress 帧：state 未上报、seq 为 0（这是"详情从零开始"的起点）。
	if firstSummary.Seq != 0 || firstSummary.State != "" {
		t.Fatalf("spawned 之后应当是 state=\"\" seq=0，实得 state=%q seq=%d（第一次读数不是起点，判据 2 的对比就不成立）",
			firstSummary.State, firstSummary.Seq)
	}
	t.Logf("判据 1 实测（列表）：驱动 `execution.subagent_list` 回执原文 = %s", mustJSON(t, firstRead))
	t.Logf("判据 1 实测（逐格）：%s", describeSubsessionSummaries(firstRead.Subsessions))

	// ---- 判据 2 的前置：子进程侧推出 3 个工具步 ----
	probe := dialPipeClient(t, rig.pipe)
	if _, helloErr := probe.call(contracthub.MethodHello, map[string]any{
		"install_id":   installID(stateDir),
		"driver_id":    "m3-read-progress-probe",
		"kind":         "tui",
		"expected_hub": nil,
	}); helloErr != nil {
		t.Fatalf("探针 hello 失败: %v", helloErr)
	}
	if _, registerErr := probe.call(contracthub.MethodHostRegister, map[string]any{
		"upid": contracthub.UPID{
			SessionID: params.SubSessionID + "-readprobe",
			PID:       spawned.PID, // 与子进程同一 PID：register 的身份合并（非空才覆盖）不改写投影里的 pid
			StartedAt: time.Now().UTC(),
		},
		"parent": contracthub.SubsessionIdentity{
			SubID: params.SubSessionID, ParentUPID: parentUPID.Key(),
		},
	}); registerErr != nil {
		t.Fatalf("探针 host.register（带 parent 块）失败: %v", registerErr)
	}
	steps := []progressStep{
		{seq: 1, step: "read_file"},
		{seq: 2, step: "grep_search"},
		{seq: 3, step: "bash"},
	}
	for _, step := range steps {
		// 前两帧 running、最后一帧 done：既量"seq 取最大"，也量"state 跟着变"。
		state := contracthub.SubsessionStateRunning
		if step.seq == steps[len(steps)-1].seq {
			state = contracthub.SubsessionStateDone
		}
		reply, pushErr := probe.pushProgressState(params.SubSessionID, step.seq, step.step, state)
		if pushErr != nil {
			t.Fatalf("推第 %d 帧（step=%s）失败: %v", step.seq, step.step, pushErr)
		}
		if !reply.Accepted || !reply.Applied || reply.Duplicate {
			t.Fatalf("第 %d 帧应当落地（accepted+applied，非重投），实得 %+v", step.seq, reply)
		}
	}

	// ---- 判据 2：同一个会话的第二次驱动读数 —— seq 取最大、state 跟上 ----
	lastSeq := steps[len(steps)-1].seq
	secondRead := readSubagentsUntil(t, driver, parent.sessionID, 30*time.Second,
		func(result contracthub.SubagentListResult) bool {
			for _, summary := range result.Subsessions {
				if summary.SubID == params.SubSessionID {
					return summary.Seq == lastSeq
				}
			}
			return false
		})
	var secondSummary contracthub.SubsessionSummary
	found := false
	for _, candidate := range secondRead.Subsessions {
		if candidate.SubID == params.SubSessionID {
			secondSummary, found = candidate, true
		}
	}
	if !found {
		t.Fatalf("第二次读数里没有子进程 %q；回执=%s", params.SubSessionID, mustJSON(t, secondRead))
	}
	if secondSummary.Seq != lastSeq {
		t.Fatalf("三帧推完之后摘要 seq=%d，期望 %d（取最大）；回执=%s",
			secondSummary.Seq, lastSeq, mustJSON(t, secondRead))
	}
	if secondSummary.State != contracthub.SubsessionStateDone {
		t.Fatalf("摘要 state=%q，期望 %q（跟着最后一帧走）；回执=%s",
			secondSummary.State, contracthub.SubsessionStateDone, mustJSON(t, secondRead))
	}
	if secondSummary.UpdatedAt == nil || secondSummary.UpdatedAt.IsZero() {
		t.Fatalf("摘要 updated_at 缺失（nil = 键不落，详情那一行没有「更新于」可显示）；回执=%s",
			mustJSON(t, secondRead))
	}
	// 身份段不许被进度改花（进度只带 sub_id）。
	if secondSummary.PID != spawned.PID || secondSummary.Role != "impl" {
		t.Fatalf("进度改花了身份段：pid=%d role=%q（子进程 pid=%d）",
			secondSummary.PID, secondSummary.Role, spawned.PID)
	}
	t.Logf("判据 2 实测（详情两次读数对比）：第一次 seq=%d state=%q → 第二次 seq=%d state=%q（三帧 seq=%d/%d/%d）",
		firstSummary.Seq, firstSummary.State, secondSummary.Seq, secondSummary.State,
		steps[0].seq, steps[1].seq, steps[2].seq)
	t.Logf("判据 2 实测（详情回执原文）：%s", mustJSON(t, secondRead))

	// ---- 判据（里程碑原句）：TUI 在驱动形态下**显示**列表与详情 ----
	//
	// 数据源就是上面那条线上读面（`tui.SubagentLister` ← `boot.TUIHub` ← hubclient），
	// 中间没有第二种注入点：Alt+S 排的 Cmd 调的就是 `driver.SubagentList`。
	model, _ = updateModel(t, model, tea.WindowSizeMsg{Width: 140, Height: 40})
	model, _ = updateModel(t, model, tea.KeyMsg{Type: tea.KeyEnter}) // 空回车：收掉启动图，UI 才渲染面板
	model, command := updateModel(t, model, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'s'}, Alt: true})
	model = deliverSubagentFetch(t, model, command)
	view := model.View()
	for _, wantText := range []string{
		"子代理",               // 面板表头
		params.SubSessionID, // 身份：sub_id
		"impl",              // 身份：role
		"teammate",          // 身份：kind
		"完成",                // state 词表 → 终端短标签
		"seq 3",             // 进度：seq 取最大
		"详情",                // 详情行入场（state/seq/updated_at 都在这一行）
	} {
		if !strings.Contains(view, wantText) {
			t.Fatalf("TUI 面板里没有 %q（驱动形态下显示不出这一格）\n面板原文：\n%s",
				wantText, tail(view, 2000))
		}
	}
	t.Logf("里程碑判据实测（显示）：Alt+S 面板在驱动形态下同时显示列表与详情，面板原文：\n%s",
		tail(strings.Join(panelLinesOf(view), "\n"), 2000))

	// ---- 判据 3a：无子会话 → `subsessions` 是 `[]` 不是 `null` ----
	//
	// 另起一个父会话（它名下没起过任何子进程）。等它自己打出"已注册"再读，
	// 免得把"索引里还没有这一行"误当成"空列表"。
	empty := startHostProcess(t, rig, sessiondBin, "sess-m3-read-empty", nil, nil)
	emptyRead := readSubagentsUntil(t, driver, empty.sessionID, 30*time.Second,
		func(contracthub.SubagentListResult) bool { return true })
	if emptyRead.Subsessions == nil {
		t.Fatalf("无子会话时 `subsessions` 是 null（驱动侧要多写一个分支）；回执=%s", mustJSON(t, emptyRead))
	}
	if len(emptyRead.Subsessions) != 0 {
		t.Fatalf("会话 %s 名下不该有子代理，实得 %d 个", empty.sessionID, len(emptyRead.Subsessions))
	}
	// 线上原文：驱动只回"非 nil"，`[]` 还是 `null` 要看帧里的字节。
	rawReply, rawErr := ops.call(contracthub.MethodExecutionSubagentList,
		contracthub.SubagentListParams{SessionID: empty.sessionID})
	if rawErr != nil {
		t.Fatalf("execution.subagent_list（空态裸帧）失败: %v", rawErr)
	}
	rawText := string(rawReply.Result)
	if !strings.Contains(rawText, `"subsessions":[]`) {
		t.Fatalf("空态线上原文不是 `\"subsessions\":[]`，实得 %s", rawText)
	}
	t.Logf("判据 3a 实测（空态）：驱动读数 %s；线上原文 = %s", mustJSON(t, emptyRead), rawText)

	// ---- 判据 3b：不存在的会话 → SESSION_NOT_FOUND ----
	ghostID := "sess-m3-read-ghost"
	_, ghostErr := driver.SubagentList(context.Background(), ghostID)
	if ghostErr == nil {
		t.Fatalf("不存在的会话 %q 居然读成功了（SESSION_NOT_FOUND 没生效）", ghostID)
	}
	if code := hubclient.CodeOf(ghostErr); code != contracthub.ErrCodeSessionNotFound {
		t.Fatalf("不存在会话的错误码 = %q，期望 %q；错误原文=%v",
			code, contracthub.ErrCodeSessionNotFound, ghostErr)
	}
	t.Logf("判据 3b 实测（错态）：会话 %q 的协议错误原文 = %v", ghostID, ghostErr)

	// ---- 线上证据：这三条读数各自是一条 method 帧（帧日志逐行贴出）----
	log := strings.Join(driver.FrameLog(), "\n")
	t.Logf("驱动帧日志（%d 行）：\n%s", len(driver.FrameLog()), log)
	for _, wantFrame := range []string{
		"→ execution.subagent_list session=" + parent.sessionID,
		"← execution.subagent_list session=" + parent.sessionID,
		"→ execution.subagent_list session=" + empty.sessionID,
		"✗ execution.subagent_list 失败 session=" + ghostID,
	} {
		if !strings.Contains(log, wantFrame) {
			t.Fatalf("帧日志里没有 %q（判据缺一条线上来源）", wantFrame)
		}
	}
	if driver.Err() != nil {
		t.Fatalf("驱动最后一次取数失败: %v", driver.Err())
	}
}

// readSubagentsUntil 有界轮询"驱动读一次子代理列表"，直到 accept 成立或超时。
//
// 为什么用轮询而不是固定 sleep：spawned 的上报与子进程自己的 register 会先后落进
// 同一条摘要（后面那次是身份合并），读面是拉取式的，等的应该是**事实到达**而不是时间。
func readSubagentsUntil(t *testing.T, driver *boot.TUIHub, sessionID string,
	timeout time.Duration, accept func(contracthub.SubagentListResult) bool) contracthub.SubagentListResult {
	t.Helper()
	deadline := time.Now().Add(timeout)
	var last contracthub.SubagentListResult
	var lastErr error
	for {
		result, err := driver.SubagentList(context.Background(), sessionID)
		if err != nil {
			lastErr = err
		} else {
			last = result
			if accept == nil || accept(result) {
				return result
			}
		}
		if time.Now().After(deadline) {
			if lastErr != nil {
				t.Fatalf("execution.subagent_list 会话 %s 在 %s 内一直失败: %v", sessionID, timeout, lastErr)
			}
			return last
		}
		time.Sleep(100 * time.Millisecond)
	}
}

// pushProgressState 推一帧带 state 的子进程进度（判据 2 要 running → done 两次状态）。
func (c *pipeClient) pushProgressState(subID string, seq uint64, step, state string) (progressReply, error) {
	c.t.Helper()
	reply, err := c.call(contracthub.MethodHostSubsessionProgress, map[string]any{
		"sub_id": subID, "seq": seq,
		"state": state,
		"step":  step,
		"at":    time.Now().UTC(),
	})
	if err != nil {
		return progressReply{}, err
	}
	var decoded progressReply
	if decodeErr := reply.DecodeResult(&decoded); decodeErr != nil {
		c.t.Fatalf("解析 progress 回执失败: %v", decodeErr)
	}
	return decoded, nil
}

// panelLinesOf 只挑出画面里的**子代理面板**那几行（证据要贴得看得清，不贴整屏）。
//
// 判据要人复核的是"列表那一行 + 详情那一行"，整屏 40 行里其余部分与判据无关。
func panelLinesOf(view string) []string {
	var out []string
	for _, line := range strings.Split(view, "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.Contains(trimmed, "子代理") || strings.Contains(trimmed, "详情") ||
			strings.Contains(trimmed, "seq ") {
			out = append(out, trimmed)
		}
	}
	return out
}

// updateModel 送一条 Msg 进模型（`test` 包里已有同名语义的 send，这里只做 tui.Model 断言）。
func updateModel(t *testing.T, model tui.Model, message tea.Msg) (tui.Model, tea.Cmd) {
	t.Helper()
	updated, command := model.Update(message)
	typed, ok := updated.(tui.Model)
	if !ok {
		t.Fatalf("Update 返回的不是 tui.Model: %T", updated)
	}
	return typed, command
}

// deliverSubagentFetch 执行 Alt+S 排出的命令（读一次 + 刷新节拍），把读数喂回模型。
//
// 节拍是 3s 的定时器，不是这一拍要断言的东西：**超时即放行**（同 tui 包里的用例口径）。
func deliverSubagentFetch(t *testing.T, model tui.Model, command tea.Cmd) tui.Model {
	t.Helper()
	if command == nil {
		return model
	}
	done := make(chan tea.Msg, 1)
	go func() { done <- command() }()
	var message tea.Msg
	select {
	case message = <-done:
	case <-time.After(5 * time.Second):
		t.Fatalf("5s 内没有拿到 execution.subagent_list 的读数（面板一直空转）")
	}
	if batch, ok := message.(tea.BatchMsg); ok {
		for _, sub := range batch {
			model = deliverSubagentFetch(t, model, sub)
		}
		return model
	}
	if message == nil {
		return model
	}
	model, _ = updateModel(t, model, message)
	return model
}
