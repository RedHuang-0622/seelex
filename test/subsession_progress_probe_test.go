package test

// subsession_progress_probe_test.go — 判据 2（详情：各自在干什么）与判据 3（幂等 / 不连坐）
// 的**真进程 + 真板**实测面（wi-m2-verify）。
//
// 为什么另起一个文件而不是塞进 subsession_link_test.go：那条用例量的是"进程起来了、
// 收尸干净、索引行读得到"（判据 1/2a/2c），一次跑完要几十秒；进度这条线要的是
// "帧落到父会话索引行的那条摘要上、取 seq 最大的那一帧、重投逐字不变"，判据面不同、
// 失败时要看的东西也不同，混在一条用例里任何一头红都要重跑三件事。
//
// ## 发送方是谁（这一条必须写在前面，不许含糊）
//
// 生产里推进度的是**子进程自己**（`boot/subsession_progress.go` 的工具活动 → `host.subsession.progress`）。
// 让一个真子进程"跑出 3 个工具步"需要给它一个模型 provider（回合由 `host.deliver` 触发，
// 每一步工具调用都来自模型的 tool_calls）；本仓库的 mock provider 只存在于**进程内**
// harness（`test/headless_restore_prefix_probe_test.go` 的 SSE 假服务），跨进程还没有接。
// 所以本文件量的是**这条上行通道本身**：用一条与子进程**同一种**连接（`hello` →
// `host.register` 带 parent 块 → `host.subsession.progress`）把三帧真正推进真板，
// 再回读父会话索引行。
//
// 与子进程那条连接的差别只有一处、且已隔离在外：本探针的 `pid` 直接取子进程的真 PID，
// 所以 `register` 对身份段的合并（`mergeSubsessionIdentity`：非空才覆盖）不会改写投影里的
// `pid/epoch`；`sub_id` 刻意只带 `sub_id` + `parent_upid` 两格，不动 role/kind/work_item_id。
// 也就是说：**"帧有没有正确落到那条摘要上、取不取最新"是真测的；"子进程真跑了几步工具"
// 不在这条用例里**（见交付说明，判据 2 的半绿那一格）。

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	hubsrv "github.com/RedHuang-0622/seelex/application/hub/server"
	"github.com/RedHuang-0622/seelex/boot"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
	"github.com/RedHuang-0622/seelex/internal/pluginstest"
	"github.com/RedHuang-0622/seelex/internal/testutil"
)

// progressStep 是一次"工具步"（判据 2 要贴的三帧：seq 与 step）。
type progressStep struct {
	seq  uint64
	step string
}

// pipeClient 是一条到板的**裸帧**连接。
//
// 同一个包里的 `testDriver` 只做驱动语义（hello + 命令）；这里要的是**宿主**语义：
// 同一条连接上先把 `host.register` 走完（子进程就是这么注册的），再上行事实帧。
type pipeClient struct {
	t      *testing.T
	conn   io.ReadWriteCloser
	extra  io.Closer
	reader *contracthub.FrameReader
	writer *contracthub.FrameWriter
	next   uint64
}

// dialPipeClient 连上板（命名管道 + JSONL 帧），不发任何命令。
func dialPipeClient(t *testing.T, pipePath string) *pipeClient {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	conn, err := hubsrv.Dial(ctx, pipePath, 10*time.Second)
	if err != nil {
		t.Fatalf("连板失败 pipe=%s: %v", pipePath, err)
	}
	readSide, writeSide, writeExtra, splitErr := hubsrv.SplitDuplex(conn)
	if splitErr != nil {
		t.Fatalf("拆分连接句柄失败: %v", splitErr)
	}
	client := &pipeClient{
		t: t, conn: conn, extra: writeExtra,
		reader: contracthub.NewFrameReader(readSide), writer: contracthub.NewFrameWriter(writeSide),
	}
	t.Cleanup(func() {
		if client.extra != nil {
			_ = client.extra.Close()
		}
		_ = client.conn.Close()
	})
	return client
}

// call 发一条命令并等它自己的回执（推送帧在这里与判据无关，跳过）。
func (c *pipeClient) call(method string, params any) (contracthub.Frame, error) {
	c.t.Helper()
	c.next++
	id := fmt.Sprintf("probe%d", c.next)
	frame, err := contracthub.NewRequestFrame(id, method, params)
	if err != nil {
		return contracthub.Frame{}, err
	}
	if err := c.writer.WriteFrame(frame); err != nil {
		return contracthub.Frame{}, err
	}
	deadline := time.Now().Add(15 * time.Second)
	for {
		if time.Now().After(deadline) {
			return contracthub.Frame{}, fmt.Errorf("%s 等回执超时", method)
		}
		reply, readErr := c.reader.ReadFrame()
		if readErr != nil {
			return contracthub.Frame{}, fmt.Errorf("%s 读回执失败: %w", method, readErr)
		}
		if reply.IsRequest() {
			continue // host.* 下行推送：本探针不接命令
		}
		if reply.ID != id {
			continue
		}
		if reply.Error != nil {
			return reply, reply.Error
		}
		return reply, nil
	}
}

// progressReply 是 `host.subsession.progress` 的帧级回执（与板上那一份同形）。
type progressReply struct {
	Accepted  bool `json:"accepted"`
	Applied   bool `json:"applied"`
	Duplicate bool `json:"duplicate,omitempty"`
}

// pushProgress 推一帧子进程进度，返回帧级回执（错误原文一起交回，判据要贴）。
func (c *pipeClient) pushProgress(subID string, seq uint64, step string) (progressReply, error) {
	c.t.Helper()
	reply, err := c.call(contracthub.MethodHostSubsessionProgress, map[string]any{
		"sub_id": subID, "seq": seq,
		"state": contracthub.SubsessionStateRunning,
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

// TestSubsessionProgressIsLatestFrameAndIdempotent —— 判据 2 + 判据 3 的实测面。
func TestSubsessionProgressIsLatestFrameAndIdempotent(t *testing.T) {
	pluginstest.SkipIfMissing(t)
	requireProcessGate(t)
	requireWindowsProcessTable(t)

	hubBin, sessiondBin := buildProcessBinaries(t)
	rig := newProcessRig(t, hubBin)

	// 真父宿主（它的 UPID 来自真 register；进度帧的归属就落在它这条会话的索引行上）。
	parent := startHostProcess(t, rig, sessiondBin, "sess-progress-parent", nil, nil)
	driver := dialTestDriver(t, rig.pipe, filepath.Join(rig.dataRoot, "state"), "m2-progress")
	parentEntry, ok := sessionEntryWithin(t, driver, parent.sessionID, 30*time.Second, nil)
	if !ok {
		t.Fatalf("hub 的 session.list 里没有父会话 %q", parent.sessionID)
	}
	parentUPID := parentEntry.UPID
	if parentUPID.IsZero() {
		t.Fatalf("父会话 %q 的 UPID 是零值（进度帧的归属无从定）", parent.sessionID)
	}

	reports := &subsessionReportsRecorder{}
	reports.forwardSpawnedToHub(driver, parentUPID)
	logs := &syncLogWriter{}
	spawner, err := boot.NewSubsessionSpawner(boot.SubsessionSpawnerOptions{
		Binary:    sessiondBin,
		StorePath: filepath.Join(rig.dataRoot, "sessions"),
		StateDir:  filepath.Join(rig.dataRoot, "state"),
		PipePath:  rig.pipe,
		Env:       append(os.Environ(), "SEELEX_PLUGINS="+filepath.Join(testutil.RepoRoot(), "plugins")),
		Out:       logs, ErrOut: logs,
		Parent:  parentUPID,
		Reports: reports,
	})
	if err != nil {
		t.Fatalf("装配 spawner 失败: %v", err)
	}
	t.Cleanup(func() { spawner.KillAll("判据 2 收尾") })

	params := validSpawnParams(t, parent.sessionID, "impl", "wi-m2-verify", parentUPID.Key())
	if err := params.Validate(); err != nil {
		t.Fatalf("spawn 参数不合法: %v", err)
	}
	spawned, spawnErr := spawner.SpawnCommand(context.Background(), params)
	if spawnErr != nil {
		t.Fatalf("SpawnCommand 失败: %v\n回显:\n%s", spawnErr, logs.String())
	}
	if row, alive := readProcessRow(t, spawned.PID); !alive {
		t.Fatalf("子进程 pid=%d 起来就不在进程表里（进度没有承载者）", spawned.PID)
	} else {
		t.Logf("判据 2 前置：真子进程 pid=%d 在进程表里，命令行含 %q",
			row.PID, firstLineContaining(row.CommandLine, "--role=subsession"))
	}

	// 前置：父会话索引行里已经有这条子进程摘要（spawned 或子进程 register 建的那一条）。
	// 进度**不建**摘要（口径：进度不许参与计数），所以没有它这一帧会被丢弃。
	before, found := sessionEntryWithin(t, driver, parent.sessionID, 30*time.Second,
		func(entry contracthub.SessionEntry) bool {
			for _, summary := range entry.Subsessions {
				if summary.SubID == params.SubSessionID {
					return true
				}
			}
			return false
		})
	if !found {
		t.Fatalf("父会话 %s 名下没有子进程 %q 的摘要（进度无处落地）；投影=%s；回显:\n%s",
			parent.sessionID, params.SubSessionID,
			describeSubsessionSummaries(before.Subsessions), strings.TrimSpace(tail(logs.String(), 2000)))
	}

	// —— 子进程那条上行通道的替身：同一个 (父会话, sub_id) 走同一条 register ——
	probe := dialPipeClient(t, rig.pipe)
	if _, helloErr := probe.call(contracthub.MethodHello, map[string]any{
		"install_id":   installID(filepath.Join(rig.dataRoot, "state")),
		"driver_id":    "m2-progress-probe",
		"kind":         "tui",
		"expected_hub": nil,
	}); helloErr != nil {
		t.Fatalf("探针 hello 失败: %v", helloErr)
	}
	if _, registerErr := probe.call(contracthub.MethodHostRegister, map[string]any{
		"upid": contracthub.UPID{
			SessionID: params.SubSessionID + "-progressprobe",
			PID:       spawned.PID, // 与子进程同一个 PID：register 的身份合并不会改写投影里的 pid
			StartedAt: time.Now().UTC(),
		},
		"parent": contracthub.SubsessionIdentity{
			SubID: params.SubSessionID, ParentUPID: parentUPID.Key(),
		},
	}); registerErr != nil {
		t.Fatalf("探针 host.register（带 parent 块）失败: %v", registerErr)
	}

	// —— 判据 2：三帧工具步，最终摘要取 seq 最大的那一帧 ——
	steps := []progressStep{{seq: 1, step: "read_file"}, {seq: 2, step: "grep_search"}, {seq: 3, step: "bash"}}
	for _, step := range steps {
		reply, pushErr := probe.pushProgress(params.SubSessionID, step.seq, step.step)
		if pushErr != nil {
			t.Fatalf("推第 %d 帧（step=%s）失败: %v", step.seq, step.step, pushErr)
		}
		if !reply.Accepted || !reply.Applied || reply.Duplicate {
			t.Fatalf("第 %d 帧应当落地（accepted+applied，非重投），实得 %+v", step.seq, reply)
		}
	}

	final, landed := sessionEntryWithin(t, driver, parent.sessionID, 10*time.Second,
		func(entry contracthub.SessionEntry) bool {
			for _, summary := range entry.Subsessions {
				if summary.SubID == params.SubSessionID {
					return summary.Seq == steps[len(steps)-1].seq
				}
			}
			return false
		})
	if !landed {
		t.Fatalf("三帧推完之后父会话行的摘要没有取到 seq=%d；投影=%s",
			steps[len(steps)-1].seq, describeSubsessionSummaries(final.Subsessions))
	}
	var summary contracthub.SubsessionSummary
	for _, candidate := range final.Subsessions {
		if candidate.SubID == params.SubSessionID {
			summary = candidate
		}
	}
	if summary.State != contracthub.SubsessionStateRunning {
		t.Fatalf("摘要状态应为 running（帧里的状态），实得 %q", summary.State)
	}
	// 身份段不许被进度改花（进度只带 sub_id）。
	if summary.PID != spawned.PID {
		t.Fatalf("进度改花了身份段：摘要 pid=%d（子进程 pid=%d）", summary.PID, spawned.PID)
	}
	t.Logf("判据 2 实测（详情）：三帧 seq=%d/%d/%d（step=%s/%s/%s）；最终摘要 = %s",
		steps[0].seq, steps[1].seq, steps[2].seq, steps[0].step, steps[1].step, steps[2].step,
		mustJSON(t, summary))

	// —— 判据 3a：重投同一 (sub_id, seq) 后投影逐字不变 ——
	beforeReplay := string(mustJSON(t, final))
	replay, replayErr := probe.pushProgress(params.SubSessionID, steps[len(steps)-1].seq, "重投的那一帧")
	if replayErr != nil {
		t.Fatalf("重投同一 (sub_id,seq) 失败: %v", replayErr)
	}
	if !replay.Accepted || replay.Applied || !replay.Duplicate {
		t.Fatalf("重投应当 accepted+duplicate、不改投影，实得 %+v", replay)
	}
	// 旧帧（更小 seq）同样不许回退"最新一格"。
	old, oldErr := probe.pushProgress(params.SubSessionID, steps[0].seq, "更旧的一帧")
	if oldErr != nil {
		t.Fatalf("重投旧 seq 失败: %v", oldErr)
	}
	if old.Applied || !old.Duplicate {
		t.Fatalf("更小的 seq 应当按重投丢弃、不改投影，实得 %+v", old)
	}
	afterReplayEntry, afterOK := sessionEntryWithin(t, driver, parent.sessionID, 5*time.Second, nil)
	if !afterOK {
		t.Fatalf("hub 的 session.list 里没有父会话 %q", parent.sessionID)
	}
	afterReplay := string(mustJSON(t, afterReplayEntry))
	if afterReplay != beforeReplay {
		t.Fatalf("重投之后父会话索引行变了（幂等被破坏）\n前: %s\n后: %s", beforeReplay, afterReplay)
	}
	t.Logf("判据 3a 实测（幂等）：重投 (sub_id=%s, seq=%d) 回执 = %s；索引行逐字不变（%d 字节）",
		params.SubSessionID, steps[len(steps)-1].seq, mustJSON(t, replay), len(afterReplay))

	// —— 判据 3b：进度通道出错时，子进程这一侧不被连坐 ——
	//
	// 出错的口径取板上真会拒的那一帧：seq=0（去重键 (sub_id,seq) 会退化成 (sub_id)，
	// 所以必须拒）。这里量的是"一帧被拒之后，宿主/子进程的其余事实照旧走完"：
	// 子进程还在、Shutdown 照样回报 exited、PID 照样被收走。
	if _, badErr := probe.pushProgress(params.SubSessionID, 0, "非法的一帧"); badErr == nil {
		t.Fatalf("seq=0 的帧居然被受理了（幂等键退化）")
	} else {
		t.Logf("判据 3b 实测（通道出错）：seq=0 被板拒绝，回执原文 = %v", badErr)
	}
	if _, stillAlive := readProcessRow(t, spawned.PID); !stillAlive {
		t.Fatalf("一帧进度被拒之后子进程 pid=%d 就没了（连坐）", spawned.PID)
	}
	// 拒绝之后通道仍在：下一帧（更大 seq）照样落地——"丢一帧"不是"断一条流"。
	next, nextErr := probe.pushProgress(params.SubSessionID, steps[len(steps)-1].seq+1, "拒绝之后的下一帧")
	if nextErr != nil {
		t.Logf("判据 3b 备注：板在拒帧之后摘掉了这条连接（%v）——进度是流，宿主下一条连接会接上，"+
			"本判据只要求子进程不被连坐", nextErr)
	} else if !next.Applied {
		t.Fatalf("拒帧之后的下一帧没有落地，实得 %+v", next)
	} else {
		t.Logf("判据 3b 实测（流不中断）：拒帧之后的 seq=%d 仍落地", steps[len(steps)-1].seq+1)
	}

	// 收尸照常：exited 回报、PID 从进程表消失（进度出过错不改变这条事实）。
	shutdownErr := spawner.Shutdown("m2-verify: 判据 3b 收尸", 20*time.Second)
	if shutdownErr != nil {
		t.Fatalf("进度通道出过错之后 Shutdown 失败（连坐）: %v\n回显:\n%s", shutdownErr, logs.String())
	}
	childInstance := processInstance{pid: spawned.PID, marker: "--session-id=" + params.SubSessionID}
	gone, goneAfter, survivor := childInstance.goneWithin(t, 5*time.Second)
	if !gone {
		t.Fatalf("Shutdown 之后 5s 内子进程 pid=%d 仍在进程表里（命令行=%q）", spawned.PID, survivor.CommandLine)
	}
	_, exitedCount := reports.counts()
	if exitedCount < 1 {
		t.Fatalf("exited 一次都没上报（进度通道出过错之后收尸事实丢了）")
	}
	t.Logf("判据 3b 实测（不连坐）：子进程 pid=%d 在 %s 内被收走，exited 上报=%d 次",
		spawned.PID, goneAfter.Round(10*time.Millisecond), exitedCount)
}

// probeSummaryJSON 只为日志里"一行看得清的摘要"（认证字段逐个列出）。
func probeSummaryJSON(t *testing.T, summary contracthub.SubsessionSummary) string {
	t.Helper()
	raw, err := json.Marshal(summary)
	if err != nil {
		t.Fatalf("编码摘要失败: %v", err)
	}
	return string(raw)
}
