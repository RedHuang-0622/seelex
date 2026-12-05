package sessiondapp

// sessiond_record_test.go — 阶段 4 子侧（wi-m4-child-write）的验收判据。
//
// 四条用例，逐条对着工作项写下的判据：
//
//	1. TestSubsessionRecordWritesRunningThenDone
//	   开跑前写 running + 身份栏（逐格非零）→ 收口写 done + EndedAt 非零；
//	   盘上真的出现那份 JSON（用例把文件原文打进日志）。
//	2. TestSubsessionRecordFailurePath
//	   回合报错 → Status=failed + Error 非空；主循环报错 → ExitCode 有值（1）。
//	3. TestSubsessionRecordKeepsIdentityAcrossTurns
//	   连续两个回合不改写身份栏（前后对比 `subsession` 那一段**逐字相同**）。
//	4. TestRealSubsessionProcessWritesItsOwnRecord
//	   真起 `infra/sessiond` 子进程：盘上那份记录的 `pid` 就是那个进程的 pid
//	   （"子进程自己写"这条主张，只有真进程能证明）。
//
// 什么是**真的**、什么是替身（不含糊）：
//   - 真：存储（`InitStoreScoped` + `SessionScope`，与 `RunSessionAssembly` 打开的是同一条路）、
//     记录写者（`attachSubsessionRecord` / begin / wrapTurn / finish）、
//     `--spec` 的读入即删（`resolveTeammateWiring`）、父侧写 spec 的那一份形状
//     （`teammateSpecFor`）、主会话坐标的折算（`UPID.Key()` 第一段）、第 4 条里的真二进制；
//   - 替身：前三条里的回合**正文**（模型调用不在用例里；`recordTestTurn` 只按生产帧形状
//     ——`application.event(message.delta)`——吐两段增量）。判据是"记录怎么写"，不是
//     "模型说了什么"。

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/RedHuang-0622/seelex/backend/workunit"
	"github.com/RedHuang-0622/seelex/contract/dto"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
	"github.com/RedHuang-0622/seelex/internal/pluginstest"
	storesession "github.com/RedHuang-0622/seelex/store/session"
	storeworkunit "github.com/RedHuang-0622/seelex/store/workunit"
)

// recordParentSession / recordChildSession 是本组判据的两个会话。
// 子进程的 `--session-id` 就是父宿主 `spawned` 时报的那个 sub_id
// （`subsession_spawn.go` 的 argv），所以记录里的 `Record.SessionID` 与它同一个键。
const (
	recordParentSession = "sess-m4-parent"
	recordChildSession  = "impl-wi-m4-child-write"
	recordWorkItemID    = "wi-m4-child-write"
	recordRoleName      = "impl"
)

// recordTestTurn 是回合执行器的替身：按生产帧形状吐增量，然后返回给定的错误。
type recordTestTurn struct {
	deltas []string
	err    error
	calls  int
}

func (t *recordTestTurn) RunTurn(_ context.Context, _, turnID, _ string, emit func(contracthub.HostEvent)) error {
	t.calls++
	for _, delta := range t.deltas {
		payload, marshalErr := json.Marshal(map[string]any{
			"message_id": "turn:" + turnID + ":assistant",
			"delta":      delta,
		})
		if marshalErr != nil {
			continue
		}
		envelope, marshalErr := json.Marshal(contracthub.ApplicationEventPayload{
			Kind:      "message.delta",
			RequestID: turnID,
			Payload:   payload,
		})
		if marshalErr != nil {
			continue
		}
		emit(contracthub.HostEvent{Kind: contracthub.HostEventApplication, Payload: envelope})
	}
	return t.err
}

// recordRig 是"一个真子进程会遇到的那套装配"的最小可驱动形态：真 store + 真装配面。
type recordRig struct {
	t         *testing.T
	storePath string
	dataRoot  string
	ledger    *storeworkunit.SessionStore
	app       *SessiondApp
	record    *subsessionRecord
	parent    contracthub.UPID
	log       *strings.Builder
}

// newRecordRig 走一遍生产路径把装配面搭起来：
// 父侧写 spec（`teammateSpecFor`）→ 子侧 `RunSessiond`（`--spec` 读入即删）→
// 真 store（`InitStoreScoped` + `SessionScope`，与 `RunSessionAssembly` 同一条路）。
func newRecordRig(t *testing.T) *recordRig {
	t.Helper()
	if depth := subsessionDepth(); depth >= 1 {
		t.Skipf("本测试进程已带 %s>=1（嵌套用例里跑）：subsession 的装配会被自己的闸拒掉", subsessionDepthEnv)
	}
	dataRoot := t.TempDir()
	storePath := filepath.Join(dataRoot, "sessions")
	if err := os.MkdirAll(storePath, 0o700); err != nil {
		t.Fatalf("建 store 目录失败: %v", err)
	}
	parent := contracthub.UPID{
		SessionID: recordParentSession, Epoch: 2, PID: os.Getpid(), StartedAt: time.Now().UTC(),
	}.Normalize()

	// ① 父侧：把这一轮派工折成 spec 文件（生产里由 SubsessionSpawner 写）。
	spec, err := teammateSpecFor(workunit.SubsessionSpawnRequest{
		ParentSessionID: recordParentSession,
		SubSessionID:    recordChildSession,
		Kind:            workunit.KindTeammate,
		RoleName:        recordRoleName,
		WorkItemID:      recordWorkItemID,
		Member: dto.TeamMember{
			RoleName: recordRoleName, ToolsPolicy: ToolsPolicyReadOnly,
			SystemPrompt: "你是 impl", Plugins: []string{"backend"},
		},
	}, parent, "")
	if err != nil {
		t.Fatalf("teammateSpecFor: %v", err)
	}
	raw, err := json.Marshal(spec)
	if err != nil {
		t.Fatalf("spec 编码失败: %v", err)
	}
	specPath := filepath.Join(t.TempDir(), "spec.json")
	if err := os.WriteFile(specPath, raw, 0o600); err != nil {
		t.Fatalf("写 spec 失败: %v", err)
	}

	// ② 子侧：`--spec` 读入即删（LoadTeammateSpec 里那一步），装配面因此定死。
	log := &strings.Builder{}
	app, err := RunSessiond(SessiondOptions{
		Version: "test", Role: SessiondRoleSubsession, Kind: SessiondKindTeammate,
		SpecPath: specPath, ParentUPID: parent.Key(), SessionID: recordChildSession,
		StorePath: storePath, StateDir: t.TempDir(), StartedAt: time.Now().UTC(),
		Out: io.Discard, ErrOut: log,
	})
	if err != nil {
		t.Fatalf("RunSessiond: %v\n%s", err, log.String())
	}
	if _, statErr := os.Stat(specPath); !os.IsNotExist(statErr) {
		t.Fatalf("--spec 必须读完即删（stat 结果 %v）", statErr)
	}
	if got := app.wiring.Execution.WorkItemID; got != recordWorkItemID {
		t.Fatalf("spec 带下来的 work_item_id = %q，want %q（记录那一格只有这一个来源）", got, recordWorkItemID)
	}

	// ③ 真 store：与 RunSessionAssembly 打开的是同一条路（写权边界按本会话收）。
	store, err := InitStoreScoped(storePath, storesession.SessionScope(recordChildSession))
	if err != nil {
		t.Fatalf("InitStoreScoped: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	// 装配产物自带那一格会话记录存储（M3-1：根 store 不再持有它，由组合根
	// 按角色打开）——手工搭的装配必须照样把它交进来。
	ledger := openWorkUnitSessionStore(store)
	rig := &recordRig{
		t: t, storePath: storePath, dataRoot: dataRoot,
		ledger: ledger, parent: parent, log: log,
	}
	rig.app = app
	rig.record = app.attachSubsessionRecord(&SessionAssembly{Store: store, WorkUnits: ledger})
	if rig.record == nil {
		t.Fatalf("attachSubsessionRecord 返回 nil（坐标/身份折不出来）：\n%s", log.String())
	}
	return rig
}

// load 读回本进程那条记录（走真存储的会话面）。
func (r *recordRig) load() storeworkunit.Record {
	r.t.Helper()
	record, err := r.ledger.Load(r.ledger.ProjectID(), recordParentSession, recordChildSession)
	if err != nil {
		r.t.Fatalf("读回记录失败: %v\n%s", err, r.log.String())
	}
	return record
}

// recordFile 找到盘上那份记录文件并读出原文（"盘上真的出现那份 JSON"的判据）。
func (r *recordRig) recordFile() (string, []byte) {
	r.t.Helper()
	path, payload, err := findRecordFile(r.dataRoot, storeworkunit.FileName(recordParentSession, recordChildSession))
	if err != nil {
		r.t.Fatalf("在数据根 %s 下找记录文件失败: %v", r.dataRoot, err)
	}
	return path, payload
}

// findRecordFile 在数据根下找一份指定文件名的记录（找不到 = 错误）。
//
// 为什么不拼路径：记录的落点由 store 的布局算（`project-<hash>/session-<hash>/subagents/`），
// 用例要判的是"盘上真的有那一份"，不是"布局公式与我抄的一致"。找不到本身就说明没落到盘上。
func findRecordFile(dataRoot, name string) (string, []byte, error) {
	var found string
	walkErr := filepath.WalkDir(dataRoot, func(path string, entry os.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return nil
		}
		if entry.Name() == name {
			found = path
			return errStopWalk
		}
		return nil
	})
	if walkErr != nil && !errors.Is(walkErr, errStopWalk) {
		return "", nil, walkErr
	}
	if found == "" {
		return "", nil, fmt.Errorf("找不到 %s（记录没落到盘上）", name)
	}
	payload, err := os.ReadFile(found)
	if err != nil {
		return "", nil, err
	}
	return found, payload, nil
}

// errStopWalk 是 findRecordFile 提前收走 WalkDir 的哨兵（不是对外错误）。
var errStopWalk = errors.New("找到即止")

// subsessionSegment 取出记录原文里 `subsession` 那一段的**逐字**字节（身份栏前后对比用）。
func subsessionSegment(t *testing.T, payload []byte) string {
	t.Helper()
	var decoded struct {
		Subsession json.RawMessage `json:"subsession"`
	}
	if err := json.Unmarshal(payload, &decoded); err != nil {
		t.Fatalf("记录不是合法 JSON: %v\n%s", err, payload)
	}
	return string(decoded.Subsession)
}

// runTurn 把一个回合跑过记录装饰层（生产里这层包在 TurnRunner 最外面）。
func (r *recordRig) runTurn(turn *recordTestTurn) error {
	return r.record.wrapTurn(turn).RunTurn(context.Background(), recordChildSession, "turn-1", "开工",
		func(contracthub.HostEvent) {})
}

// TestSubsessionRecordWritesRunningThenDone 是判据 1：开跑前 running + 身份栏，
// 收口 done + EndedAt 非零，盘上真的出现那份 JSON。
func TestSubsessionRecordWritesRunningThenDone(t *testing.T) {
	rig := newRecordRig(t)

	// ——— 开跑前：running + 身份栏 ———
	rig.record.begin()
	path, payload := rig.recordFile()
	t.Logf("开跑那一笔的盘上原文（%s）：\n%s", path, payload)

	running := rig.load()
	if running.Status != workunit.StatusRunning.String() {
		t.Fatalf("开跑后 Status = %q，want %q", running.Status, workunit.StatusRunning.String())
	}
	if running.SessionID != recordChildSession || running.MainSessionID != recordParentSession {
		t.Fatalf("会话坐标不对：session=%q main=%q", running.SessionID, running.MainSessionID)
	}
	if running.NodeID != recordChildSession {
		t.Fatalf("teammate 的 NodeID = %q，want 与 sub session id 同一个键 %q", running.NodeID, recordChildSession)
	}
	if running.Subsession == nil {
		t.Fatal("身份栏（Record.Subsession）是 nil：开跑前那一笔必须把它写上")
	}
	stamp := *running.Subsession
	if stamp.PID != os.Getpid() {
		t.Fatalf("Subsession.PID = %d，want 本进程 %d", stamp.PID, os.Getpid())
	}
	if stamp.Role != recordRoleName || stamp.Kind != SessiondKindSubagent {
		t.Fatalf("Subsession.Role/Kind = %q/%q，want %q/%q", stamp.Role, stamp.Kind, recordRoleName, SessiondKindSubagent)
	}
	if stamp.ParentUPID != rig.parent.Key() {
		t.Fatalf("Subsession.ParentUPID = %q，want 逐字等于父宿主 UPID.Key() = %q", stamp.ParentUPID, rig.parent.Key())
	}
	if stamp.WorkItemID != recordWorkItemID {
		t.Fatalf("Subsession.WorkItemID = %q，want spec 里那一格 %q", stamp.WorkItemID, recordWorkItemID)
	}
	if running.StartedAt.IsZero() {
		t.Fatal("StartedAt 为零：开跑时刻必须有真来源（本进程启动时刻）")
	}
	if !running.EndedAt.IsZero() {
		t.Fatalf("还在跑的时候 EndedAt 必须为零（它是终态判据），实际 %v", running.EndedAt)
	}

	// ——— 跑一个回合：状态仍是 running，产出进 Summary ———
	turn := &recordTestTurn{deltas: []string{"做完了", "第一件事"}}
	if err := rig.runTurn(turn); err != nil {
		t.Fatalf("回合失败（用例想要成功路径）: %v", err)
	}
	afterTurn := rig.load()
	if afterTurn.Status != workunit.StatusRunning.String() {
		t.Fatalf("回合跑完之后 Status = %q，want 仍是 running（收口才改终态）", afterTurn.Status)
	}
	if want := workunit.ClipPreview("做完了第一件事"); afterTurn.Summary != want {
		t.Fatalf("Summary = %q，want %q（有界预览，与父侧 ClipPreview 同一个口径）", afterTurn.Summary, want)
	}

	// ——— 收口：done + EndedAt 非零 + ResultJSON ———
	rig.record.finish(nil)
	path, payload = rig.recordFile()
	t.Logf("收口那一笔的盘上原文（%s）：\n%s", path, payload)

	done := rig.load()
	if done.Status != dto.SubAgentDone.String() {
		t.Fatalf("收口后 Status = %q，want %q", done.Status, dto.SubAgentDone.String())
	}
	if done.EndedAt.IsZero() {
		t.Fatal("收口后 EndedAt 为零：它是终态判据（docs/2026-11-09-subsession-dataflow §2.4）")
	}
	if done.Error != "" {
		t.Fatalf("成功路径的 Error 必须为空，实际 %q", done.Error)
	}
	if len(done.ResultJSON) == 0 {
		t.Fatal("ResultJSON 为空：收口必须带上这一轮的产出")
	}
	var result map[string]any
	if err := json.Unmarshal(done.ResultJSON, &result); err != nil {
		t.Fatalf("ResultJSON 不是合法 JSON: %v\n%s", err, done.ResultJSON)
	}
	if text, _ := result["text"].(string); text != "做完了第一件事" {
		t.Fatalf("ResultJSON.text = %q，want 逐字等于两段增量拼起来的那一句", text)
	}
	// 身份栏在收口那一笔里**一个字不动**（MarkTerminal 的纪律）：
	// 收口前记下的那一段与盘上现读的那一段逐字相同，说明终态只改了状态那几格。
	if got, want := subsessionSegment(t, payload), mustStampJSON(t, stamp); got != want {
		t.Fatalf("收口改动了身份栏（MarkTerminal 的纪律：身份栏一个字不动）：\n got=%s\nwant=%s", got, want)
	}
}

// TestSubsessionRecordFailurePath 是判据 2：失败路径写 failed + Error（+ ExitCode 的来源）。
func TestSubsessionRecordFailurePath(t *testing.T) {
	t.Run("回合报错", func(t *testing.T) {
		rig := newRecordRig(t)
		rig.record.begin()
		turn := &recordTestTurn{deltas: []string{"读文件失败"}, err: errors.New("回合炸了：改不动 worktree")}
		if err := rig.runTurn(turn); err == nil {
			t.Fatal("用例前提不成立：回合必须报错")
		}
		// 主循环本身没报错（回合失败只发 turn.failed 帧，见 sessiond_host.go 的 runTurn）。
		rig.record.finish(nil)

		_, payload := rig.recordFile()
		t.Logf("失败路径的盘上原文：\n%s", payload)
		failed := rig.load()
		if failed.Status != dto.SubAgentFailed.String() {
			t.Fatalf("Status = %q，want failed", failed.Status)
		}
		if !strings.Contains(failed.Error, "回合炸了") {
			t.Fatalf("Error = %q，want 承载回合的错误原文", failed.Error)
		}
		if failed.EndedAt.IsZero() {
			t.Fatal("失败路径同样要写 EndedAt（终态判据）")
		}
		if failed.Subsession == nil {
			t.Fatal("失败路径也必须留着身份栏（它不许被终态那一笔抹掉）")
		}
		// ExitCode：本进程随后按 0 退出（回合失败不改变 Serve 的返回值），而 0 在 wire 上
		// 缺席是既定口径（store/workunit/subsession.go 末段）——于是这一格在这里**明确为空**，
		// 失败原因由 Error 承载。要一个"有值的退出码"看下一条子用例。
		if failed.Subsession.ExitCode != 0 {
			t.Fatalf("ExitCode = %d，want 0（本进程仍按 0 退出：回合失败不改 Serve 的结论）",
				failed.Subsession.ExitCode)
		}
	})

	t.Run("主循环报错", func(t *testing.T) {
		rig := newRecordRig(t)
		rig.record.begin()
		// 主循环失败 = 进程将以 1 退出（infra/sessiond/main.go 的既有口径）。
		rig.record.finish(errors.New("host.register 失败：板子没起来"))

		_, payload := rig.recordFile()
		t.Logf("主循环失败路径的盘上原文：\n%s", payload)
		failed := rig.load()
		if failed.Status != dto.SubAgentFailed.String() {
			t.Fatalf("Status = %q，want failed", failed.Status)
		}
		if !strings.Contains(failed.Error, "register") {
			t.Fatalf("Error = %q，want 承载主循环的错误原文", failed.Error)
		}
		if failed.Subsession == nil || failed.Subsession.ExitCode != 1 {
			t.Fatalf("ExitCode = %+v，want 1（主循环报错 = 本进程将以 1 退出）", failed.Subsession)
		}
	})
}

// TestSubsessionRecordKeepsIdentityAcrossTurns 是判据 3：连续两个回合不改写身份栏。
func TestSubsessionRecordKeepsIdentityAcrossTurns(t *testing.T) {
	rig := newRecordRig(t)
	rig.record.begin()

	if err := rig.runTurn(&recordTestTurn{deltas: []string{"第一回合"}}); err != nil {
		t.Fatalf("第一回合: %v", err)
	}
	_, afterFirst := rig.recordFile()
	first := subsessionSegment(t, afterFirst)

	if err := rig.runTurn(&recordTestTurn{deltas: []string{"第二回合"}}); err != nil {
		t.Fatalf("第二回合: %v", err)
	}
	_, afterSecond := rig.recordFile()
	second := subsessionSegment(t, afterSecond)

	if first != second {
		t.Fatalf("两个回合之间身份栏被改写了：\n 第一回合=%s\n 第二回合=%s", first, second)
	}
	if strings.TrimSpace(first) == "" || first == "null" {
		t.Fatalf("身份栏是空/缺席：%q（本用例要比的是真的那一段）", first)
	}
	// 状态仍然是 running（回合不改状态），产出预览是**第二**回合的（后写覆盖前写是预期的）。
	record := rig.load()
	if record.Status != workunit.StatusRunning.String() {
		t.Fatalf("两个回合之后 Status = %q，want 仍是 running", record.Status)
	}
	if want := workunit.ClipPreview("第二回合"); record.Summary != want {
		t.Fatalf("Summary = %q，want %q（只换产出预览）", record.Summary, want)
	}
	t.Logf("身份栏在两个回合里逐字相同：%s", first)
}

// TestRealSubsessionProcessWritesItsOwnRecord 是**真起子进程**那一条：
// 现场编 `infra/sessiond`、以 `--role=subsession` 起一个真进程，然后断言盘上那份记录是
// **那个进程自己**写的（`Subsession.PID` = 子进程 pid，身份栏逐格与本进程给的 argv 对得上）。
//
// 为什么非要有这一条：前三条证明的是"记录怎么写"，它们跑在测试进程里；而本件的主张是
// **子进程自己写**（一文件一写者）。只有真进程能证明"记录不是父进程代笔的"——判据就是
// `subagents/` 下那份 JSON 里的 pid 与 `cmd.Process.Pid` 逐字相同。同理，这一条也钉住
// "缺来源就空着"：**没给 spec** 的装配里 `work_item_id` 必须是空的（编一个就是第二份事实）。
//
// 板子不在：子进程起来后会卡在 register（与 TestRealSessiondChildPassesDepthGate 同一个
// 现场），所以这里只判"开跑前那一笔"；终态是父侧按 §2.4 补写的事（另一件工作项）。
func TestRealSubsessionProcessWritesItsOwnRecord(t *testing.T) {
	pluginstest.SkipIfMissing(t)
	if testing.Short() {
		t.Skip("真二进制用例在 -short 下跳过（编 seelex-sessiond 要几秒）")
	}
	binary := buildRealSessiond(t)
	dataRoot := t.TempDir()
	storePath := filepath.Join(dataRoot, "sessions")
	if err := os.MkdirAll(storePath, 0o700); err != nil {
		t.Fatalf("建 store 目录失败: %v", err)
	}
	const childSession = "impl-real-m4"
	parent := contracthub.UPID{
		SessionID: recordParentSession, Epoch: 1, PID: os.Getpid(), StartedAt: time.Now().UTC(),
	}.Normalize()
	command := exec.Command(binary,
		"--role="+SessiondRoleSubsession,
		"--kind="+SessiondKindTeammate,
		"--session-id="+childSession,
		"--parent-upid="+parent.Key(),
		"--role-name="+recordRoleName,
		"--tools-policy="+ToolsPolicyReadOnly,
		"--store="+storePath,
		"--state-dir="+t.TempDir(),
	)
	// 真 sessiond 的装配面要求责任链上至少有一个插件根（零插件它会自己退出，
	// 那是装配依赖缺失、不是本件要判的事）：显式把仓库的 plugins/ 指给它。
	command.Env = append(os.Environ(), "SEELEX_PLUGINS="+repoPluginsDir(t))
	stderr := &syncBuffer{}
	command.Stderr = stderr
	command.Stdout = io.Discard
	if err := command.Start(); err != nil {
		t.Fatalf("起真 sessiond 失败: %v", err)
	}
	pid := command.Process.Pid
	defer func() {
		_ = command.Process.Kill()
		_ = command.Wait()
		t.Logf("真子进程 stderr：\n%s", stderr.String())
	}()

	// 轮询等那份 JSON 出现（子进程要先装配 store，再写 running 那一笔）。
	want := storeworkunit.FileName(recordParentSession, childSession)
	deadline := time.Now().Add(20 * time.Second)
	var path string
	var payload []byte
	for time.Now().Before(deadline) {
		if candidate, raw, err := findRecordFile(dataRoot, want); err == nil {
			path, payload = candidate, raw
			break
		}
		time.Sleep(200 * time.Millisecond)
	}
	if len(payload) == 0 {
		t.Fatalf("真子进程（pid=%d）20 秒内没写出记录 %s：盘上没有那份 JSON\nstderr:\n%s",
			pid, want, stderr.String())
	}
	t.Logf("真子进程写的记录原文（%s）：\n%s", path, payload)

	var decoded storeworkunit.Record
	if err := json.Unmarshal(payload, &decoded); err != nil {
		t.Fatalf("记录不是合法 JSON: %v\n%s", err, payload)
	}
	if decoded.Status != workunit.StatusRunning.String() {
		t.Fatalf("Status = %q，want running（开跑前那一笔）", decoded.Status)
	}
	if decoded.Subsession == nil {
		t.Fatal("身份栏缺席：子进程必须自己把 pid/role/kind/parent_upid 写全")
	}
	if decoded.Subsession.PID != pid {
		t.Fatalf("Subsession.PID = %d，但真子进程 pid = %d：这份记录不是那个进程写的",
			decoded.Subsession.PID, pid)
	}
	if decoded.SessionID != childSession || decoded.MainSessionID != recordParentSession {
		t.Fatalf("会话坐标不对：session=%q main=%q", decoded.SessionID, decoded.MainSessionID)
	}
	if decoded.Subsession.Role != recordRoleName || decoded.Subsession.Kind != SessiondKindSubagent {
		t.Fatalf("Subsession.Role/Kind = %q/%q", decoded.Subsession.Role, decoded.Subsession.Kind)
	}
	if decoded.Subsession.ParentUPID != parent.Key() {
		t.Fatalf("Subsession.ParentUPID = %q，want %q", decoded.Subsession.ParentUPID, parent.Key())
	}
	if decoded.Subsession.WorkItemID != "" {
		t.Fatalf("Subsession.WorkItemID = %q，但这一路没给 spec：缺来源必须空着，不占位",
			decoded.Subsession.WorkItemID)
	}
}

// mustStampJSON 把身份栏编码成 JSON（用例里做逐字对比的另一半）。
func mustStampJSON(t *testing.T, stamp storeworkunit.SubsessionStamp) string {
	t.Helper()
	encoded, err := json.Marshal(stamp)
	if err != nil {
		t.Fatalf("身份栏编码失败: %v", err)
	}
	return string(encoded)
}
