package integration

// subsession_progress_test.go — wi-m2-progress-emit 的两条判据。
//
// 背景（`docs/2026-11-09-subsession-dataflow/README.md` §1.1 末尾那条确证空洞）：
// `RunSessionAssembly` 此前**一处也没有**注入 `SubagentToolCallback`，所以隔离出来的
// 子进程没有任何工具活动来源，`host.subsession.progress` 就算板子侧接好了也无话可报。
//
//	判据 1 TestSubsessionProgressFramesGoUpMonotonically
//	        装配面注入后，工具活动真的产生 progress 帧：seq 严格递增、sub_id 与
//	        `spawned` 报的那个逐字相同、帧有硬上限（参数/正文不进帧），
//	        且这些帧**真的落到板子的索引投影上**（真 hub + 真管道，不是自说自话）。
//	判据 2 TestSubsessionProgressFailureDoesNotBreakTurn
//	        transport 断掉（关掉宿主连接，不是假 sender）时，回合照旧跑到底；
//	        失败有可观测的一条日志（`host.subsession.progress 上报失败`）。
//
// 为什么替身是 `recordingToolSetter` 而不是真 `*assemble.Runtime`：`Runtime` 的
// `toolEvents` 是未导出字段，包外无法触发一次 Publish；而装配面真正调用的就是
// `Runtime.SetSubagentToolCallback` 这一个方法（签名逐字相同），替身顶的就是那一格，
// 帧的另一半（真编码 → 真管道 → 真板子 decode）在同一个用例里是真的。

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/RedHuang-0622/seelex/backend/engine/assemble"
	. "github.com/RedHuang-0622/seelex/boot/sessiondapp"
	"github.com/RedHuang-0622/seelex/contract/dto"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
)

// recordingToolSetter 顶替 `*assemble.Runtime` 的工具活动注入面。
type recordingToolSetter struct {
	mu       sync.Mutex
	callback func(assemble.SubagentToolObservation)
}

func (s *recordingToolSetter) SetSubagentToolCallback(callback func(assemble.SubagentToolObservation)) {
	s.mu.Lock()
	s.callback = callback
	s.mu.Unlock()
}

func (s *recordingToolSetter) injected() func(assemble.SubagentToolObservation) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.callback
}

// fire 模拟 `ToolEventState.Publish` 走一次回调（`AgentNode` 的工具 middleware 就是这么发的）。
func (s *recordingToolSetter) fire(t *testing.T, event dto.SubagentToolEvent) {
	t.Helper()
	callback := s.injected()
	if callback == nil {
		t.Fatalf("装配面没有注入工具活动回调（RunSessionAssembly 的空洞还在）：子进程零来源")
	}
	callback(assemble.SubagentToolObservation{OwnerSessionID: "owner", Event: event})
}

// recordingProgressSender 记录每一帧、再转发给真上报口（记录与"真发出去"两件事都要）。
type recordingProgressSender struct {
	mu    sync.Mutex
	sent  []contracthub.SubsessionProgress
	inner SubsessionProgressSender
}

func (s *recordingProgressSender) ReportSubsessionProgress(progress contracthub.SubsessionProgress) error {
	s.mu.Lock()
	s.sent = append(s.sent, progress)
	inner := s.inner
	s.mu.Unlock()
	if inner != nil {
		return inner.ReportSubsessionProgress(progress)
	}
	return nil
}

func (s *recordingProgressSender) frames() []contracthub.SubsessionProgress {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]contracthub.SubsessionProgress(nil), s.sent...)
}

// progressRigHost 起一台"真板子 + 本进程宿主"，并把一个子进程身份登记进索引
// （progress 的 sub_id 必须先有一条可落的摘要，否则 hub 按丢弃处理）。
func progressRigHost(t *testing.T, sessionID, subID string) (*identityRig, *SessiondHost, *syncBuffer) {
	t.Helper()
	rig := newIdentityRig(t)
	rig.createSession(sessionID)
	log := &syncBuffer{}
	host, err := RunHost(HostOptions{
		PipePath: rig.pipePath, StateDir: rig.stateDir, SessionID: sessionID,
		Turn: identityNoopTurn{}, Out: log, ErrOut: log,
	})
	if err != nil {
		t.Fatalf("RunHost（本进程宿主）: %v\n%s", err, log.String())
	}
	t.Cleanup(func() {
		if err := host.Shutdown("用例收尾"); err != nil {
			t.Errorf("host.Shutdown: %v", err)
		}
		if t.Failed() {
			t.Logf("---- 宿主回显 ----\n%s", log.String())
		}
	})
	// sub_id 的第一手事实是 spawned：帧里的那格必须与它逐字相同（hub 按 (sub_id, seq) 去重）。
	if err := host.ReportSubsessionSpawned(contracthub.SubsessionIdentity{
		SubID: subID, Role: "impl", Kind: contracthub.SubsessionKindSubagent,
	}); err != nil {
		t.Fatalf("ReportSubsessionSpawned: %v\n%s", err, log.String())
	}
	return rig, host, log
}

// TestSubsessionProgressFramesGoUpMonotonically —— 判据 1。
func TestSubsessionProgressFramesGoUpMonotonically(t *testing.T) {
	const (
		sessionID = "s-progress"
		subID     = "impl-wi-m2-progress-emit"
	)
	rig, host, log := progressRigHost(t, sessionID, subID)

	reporter := NewSubsessionProgressReporter(subID, log)
	sender := &recordingProgressSender{inner: host}
	reporter.Attach(sender)

	// 这一行就是 RunSessionAssembly 里的那一行（同一个函数）。
	setter := &recordingToolSetter{}
	AttachSubagentToolProgress(setter, reporter)

	// 一个工具步 = 起手 + 终态；参数与正文刻意做成"大得离谱"——它们一律不许进帧。
	bigArgs := strings.Repeat("a", 64*1024)
	bigResult := strings.Repeat("r", 128*1024)
	setter.fire(t, dto.SubagentToolEvent{
		ID: "subtool-1", NodeID: "node-impl", Name: "read_file",
		Arguments: bigArgs, Status: dto.ToolEventRunning,
	})
	setter.fire(t, dto.SubagentToolEvent{
		ID: "subtool-1", NodeID: "node-impl", Name: "read_file",
		Arguments: bigArgs, Result: bigResult, Status: dto.ToolEventSuccess,
		Duration: 1200 * time.Millisecond,
	})
	setter.fire(t, dto.SubagentToolEvent{
		ID: "subtool-2", NodeID: "node-impl", Name: "bash",
		Arguments: bigArgs, Error: strings.Repeat("e", 4096), Status: dto.ToolEventError,
		Duration: 30 * time.Millisecond,
	})

	frames := sender.frames()
	if len(frames) != 3 {
		t.Fatalf("三条工具事件应产生 3 帧，实际 %d 帧", len(frames))
	}
	var lastSeq uint64
	for index, frame := range frames {
		raw, err := json.Marshal(frame)
		if err != nil {
			t.Fatalf("第 %d 帧序列化失败: %v", index+1, err)
		}
		t.Logf("第 %d 帧原文：%s", index+1, raw)

		if frame.SubID != subID {
			t.Fatalf("第 %d 帧 sub_id=%q，与 spawned 报的 %q 不一致（hub 会当成另一个子进程丢弃）",
				index+1, frame.SubID, subID)
		}
		if frame.Seq <= lastSeq {
			t.Fatalf("seq 必须严格递增：第 %d 帧 seq=%d，上一帧 %d", index+1, frame.Seq, lastSeq)
		}
		lastSeq = frame.Seq
		if frame.Step == "" {
			t.Fatalf("第 %d 帧没有 step（这一帧就没说\"在干什么\"）", index+1)
		}
		if len(frame.Payload) > MaxSubsessionProgressPayloadBytes {
			t.Fatalf("第 %d 帧 payload=%d 字节，超过上限 %d",
				index+1, len(frame.Payload), MaxSubsessionProgressPayloadBytes)
		}
		text := string(raw)
		if strings.Contains(text, "aaaaaaaa") || strings.Contains(text, "rrrrrrrr") ||
			strings.Contains(text, strings.Repeat("e", 300)) {
			t.Fatalf("第 %d 帧把参数/正文/未截断的错误原文塞进去了：%s", index+1, text)
		}
	}
	if frames[0].Step != "read_file" || frames[2].Step != "bash" {
		t.Fatalf("step 应逐帧是工具名，实际 %q / %q", frames[0].Step, frames[2].Step)
	}
	if frames[0].State != contracthub.SubsessionStateRunning {
		t.Fatalf("帧状态应取词表里的 running，实际 %q", frames[0].State)
	}

	// —— 真板子：帧真的落到索引投影上（最后一条 seq 就是摘要里的那格） ——
	entry, summaries := rig.subsessionsOf(sessionID)
	if len(summaries) != 1 {
		t.Fatalf("板子应有 1 条子进程摘要，实际 %d 条：%+v\n%s", len(summaries), summaries, log.String())
	}
	if summaries[0].SubID != subID {
		t.Fatalf("摘要的 sub_id=%q，应是 %q", summaries[0].SubID, subID)
	}
	if summaries[0].Seq != lastSeq {
		t.Fatalf("板子摘要 seq=%d，应是最后一帧的 %d（progress 没落到投影上）",
			summaries[0].Seq, lastSeq)
	}
	if summaries[0].State != contracthub.SubsessionStateRunning {
		t.Fatalf("板子摘要 state=%q，应是 running", summaries[0].State)
	}
	if entry.SubsessionCount != 1 {
		t.Fatalf("子会话计数=%d，应仍是 1（进度一格都不许碰计数）", entry.SubsessionCount)
	}

	sent, failed, dropped, oversize := reporter.Stats()
	if sent != 3 || failed != 0 || dropped != 0 {
		t.Fatalf("读数应是 3 送达 / 0 失败 / 0 丢弃，实际 sent=%d failed=%d dropped=%d oversize=%d",
			sent, failed, dropped, oversize)
	}
	t.Logf("判据 1 实测：3 帧送达，seq=%d..%d，板子摘要 seq=%d state=%s（oversize=%d）",
		frames[0].Seq, lastSeq, summaries[0].Seq, summaries[0].State, oversize)
}

// progressToolTurn 是"子进程回合"的替身：回合里走两步工具活动（回调就是装配面注入的
// 那一个），然后正常返回。progress 发不出去时它仍然必须跑到底。
type progressToolTurn struct {
	callback func(assemble.SubagentToolObservation)
	finished bool
}

func (turn *progressToolTurn) RunTurn(_ context.Context, _ string, _ string, _ string,
	_ func(contracthub.HostEvent)) error {
	if turn.callback != nil {
		turn.callback(assemble.SubagentToolObservation{Event: dto.SubagentToolEvent{
			ID: "subtool-7", NodeID: "node-impl", Name: "read_file", Status: dto.ToolEventRunning,
		}})
		turn.callback(assemble.SubagentToolObservation{Event: dto.SubagentToolEvent{
			ID: "subtool-7", NodeID: "node-impl", Name: "read_file",
			Result: "ok", Status: dto.ToolEventSuccess, Duration: 5 * time.Millisecond,
		}})
	}
	turn.finished = true
	return nil
}

// TestSubsessionProgressFailureDoesNotBreakTurn —— 判据 2。
func TestSubsessionProgressFailureDoesNotBreakTurn(t *testing.T) {
	const (
		sessionID = "s-progress-fail"
		subID     = "impl-wi-m2-progress-fail"
	)
	rig := newIdentityRig(t)
	rig.createSession(sessionID)

	log := &syncBuffer{}
	turn := &progressToolTurn{}
	host, err := RunHost(HostOptions{
		PipePath: rig.pipePath, StateDir: rig.stateDir, SessionID: sessionID,
		Turn: turn, Out: log, ErrOut: log,
	})
	if err != nil {
		t.Fatalf("RunHost: %v\n%s", err, log.String())
	}
	t.Cleanup(func() {
		// 本用例**故意**把传输打断了：收尾路径上的 drained/deregister 一定报错，
		// 那是用例现场的一部分，不是判据失败（判据是"回合是否跑到底"）。
		if shutdownErr := host.Shutdown("用例收尾"); shutdownErr != nil {
			t.Logf("收尾（传输已被本用例关闭，预期报错）：%v", shutdownErr)
		}
		if t.Failed() {
			t.Logf("---- 宿主回显 ----\n%s", log.String())
		}
	})

	// sub_id 的第一手事实是 spawned（断传输之前先登记，进度才有可落的摘要）。
	if err := host.ReportSubsessionSpawned(contracthub.SubsessionIdentity{
		SubID: subID, Role: "impl", Kind: contracthub.SubsessionKindSubagent,
	}); err != nil {
		t.Fatalf("ReportSubsessionSpawned: %v\n%s", err, log.String())
	}

	reporter := NewSubsessionProgressReporter(subID, log)
	reporter.Attach(host)
	setter := &recordingToolSetter{}
	AttachSubagentToolProgress(setter, reporter)
	turn.callback = setter.injected()

	// 先证明通路本来是通的（不然"关掉之后失败"可能只是"一直就没通"）。
	setter.fire(t, dto.SubagentToolEvent{
		ID: "subtool-0", NodeID: "node-impl", Name: "read_file", Status: dto.ToolEventRunning,
	})
	if _, summaries := rig.subsessionsOf(sessionID); len(summaries) != 1 || summaries[0].Seq != 1 {
		t.Fatalf("断传输之前的第一帧就该落到板子上，实际 %+v\n%s", summaries, log.String())
	}

	// **真 transport 断掉**：关掉宿主连接（不是换一个假 sender）。
	if err := host.HostConnection().Close(); err != nil {
		t.Fatalf("关闭宿主连接: %v", err)
	}

	_ = host.RunTurnForIntegration(context.Background(), contracthub.HostDeliverParams{TurnID: "t-progress-fail"})

	if !turn.finished {
		t.Fatalf("progress 发不出去把回合拖垮了：RunTurn 没有跑到底")
	}
	running := host.RunningTurn()
	if running != "" {
		t.Fatalf("回合结束时宿主仍认为在跑 %q", running)
	}
	sent, failed, dropped, oversize := reporter.Stats()
	if failed != 2 {
		t.Fatalf("断传输后两步工具活动应各失败一次，实际 failed=%d（sent=%d dropped=%d oversize=%d）\n%s",
			failed, sent, dropped, oversize, log.String())
	}
	if failed == 0 {
		t.Fatalf("失败被静默吞掉了（没有任何可观测记录）")
	}
	logText := log.String()
	if strings.Count(logText, "host.subsession.progress 上报失败") != 2 {
		t.Fatalf("每一次失败都该有一条可 grep 的记录（应 2 条）：\n%s", logText)
	}
	if !strings.Contains(logText, "回合继续") {
		t.Fatalf("失败日志没写清\"本帧丢弃、回合继续\"：\n%s", logText)
	}
	t.Logf("判据 2 实测：回合跑到底=%v；progress 失败 %d 次 / 送达 %d 次（dropped=%d oversize=%d）",
		turn.finished, failed, sent, dropped, oversize)
	t.Logf("失败日志原文：\n%s", logText)
}
