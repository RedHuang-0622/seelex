package sessiondapp

// subsession_readback_test.go — 阶段 4 **父侧**（wi-m4-parent-read）的验收判据。
//
// 六条用例，逐条对着工作项写下的验收：
//
//	1. TestSubsessionReadbackTerminalMatchesDisk
//	    正常收口 → 父读到的 Status/Summary/EndedAt 与盘上**逐字一致**，且父一个字没改；
//	2. TestSubsessionReadbackBackfillsWhenChildWroteNothing
//	    子崩在写记录之前（`ErrNotFound`）→ 父用 **Save（= Write）** 补写最小终态 failed，
//	    且 `Error` 里带 `exit=`；
//	3. TestSubsessionReadbackBackfillsRunningWithoutTouchingIdentity
//	    子写了 running 就被杀 → 父按 `MarkTerminal` 纪律补终态，**身份栏前后逐字不变**；
//	4. TestSubsessionReadbackStoreFailureIsReportedSeparately
//	    `Load` 返 IO 错（非 `ErrNotFound`）→ 显式报**环境故障**，且**不**去补写（与"子没写"分开）；
//	5. TestSubsessionReadbackKeyIsChildSessionKey
//	    键对齐：父用的键 = 子进程写时那个 `--session-id`（= `SubSessionID`），
//	    换成 `RoleSessionID` 那个文件名就是 `ErrNotFound`（子侧实测发现的那条接缝）；
//	6. TestSubsessionReadbackOnlyHappensAfterWait
//	    读点时机：`Wait()` **之前**不读（账本一次都没被问过、现场是 `live`），
//	    `Wait()` **之后**读一次（重复 Wait 不再读），并在真进程上把补写落盘。
//
// 什么是真的、什么是替身（不含糊）：
//   - 真：`subsessionReadbackPlan.read` 的全部判定、`store/workunit` 的落盘与缺失语义
//     （替身账本只是把 `SessionStore` 的两步（Load→`Store.Read` / Save→`Store.Write`）
//     直连到真目录上，语义逐条相同）、第 6 条里的**真子进程**（`buildSubsessionHelper`）；
//   - 替身：子进程写记录这一步（前五条直接把"子会写下的那份"落盘），
//     以及子进程本身（第 6 条用一个只睡不写的程序——它不写记录正好让 Missing 那一行走一遍）。

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/RedHuang-0622/seelex/backend/workunit"
	"github.com/RedHuang-0622/seelex/contract/dto"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
	storeworkunit "github.com/RedHuang-0622/seelex/store/workunit"
)

const (
	readbackMain    = "sess-m4-parent"
	readbackChild   = "impl-wi-m4-parent-read"
	readbackProject = "proj-m4"
)

// readbackDiskLedger 是**真盘上的账本**：`Load`/`Save` 与 `*storeworkunit.SessionStore`
// 的两步逐条相同（Load → `Store.Read`、Save → `Store.Write`），只是不做会话根解析
// （用例里根就是临时目录，解析那一层是 store 的既有判据，不在这里重复测）。
//
// 额外记两件事，都是判据要的：每次 `Load` 用的是哪个键（钉键对齐）、`Save` 被叫了几次
// （钉"IO 错时不许去补写"）。`loadErr`/`saveErr` 让用例能造出环境故障那一行。
type readbackDiskLedger struct {
	root      string
	projectID string

	mu      sync.Mutex
	loads   []string
	saves   int
	loadErr error
	saveErr error
}

func newReadbackLedger(t *testing.T) *readbackDiskLedger {
	t.Helper()
	return &readbackDiskLedger{
		root:      filepath.Join(t.TempDir(), "session-"+readbackMain),
		projectID: readbackProject,
	}
}

func (l *readbackDiskLedger) ProjectID() string { return l.projectID }

func (l *readbackDiskLedger) Load(projectID, mainSessionID, nodeSessionID string) (storeworkunit.Record, error) {
	l.mu.Lock()
	l.loads = append(l.loads, nodeSessionID)
	failure := l.loadErr
	l.mu.Unlock()
	if failure != nil {
		return storeworkunit.Record{}, failure
	}
	return storeworkunit.New(l.root).Read(strings.TrimSpace(mainSessionID), nodeSessionID)
}

func (l *readbackDiskLedger) Save(projectID, mainSessionID string, record storeworkunit.Record) error {
	l.mu.Lock()
	l.saves++
	failure := l.saveErr
	l.mu.Unlock()
	if failure != nil {
		return failure
	}
	if record.MainSessionID == "" {
		record.MainSessionID = strings.TrimSpace(mainSessionID)
	}
	return storeworkunit.New(l.root).Write(record)
}

// loadKeys 返回账本被问过的键（按调用顺序）。
func (l *readbackDiskLedger) loadKeys() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([]string(nil), l.loads...)
}

// saveCount 返回落盘次数。
func (l *readbackDiskLedger) saveCount() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.saves
}

// diskRead 直接从盘上读那份记录（判"父读到的 == 盘上的"时的另一侧）。
func (l *readbackDiskLedger) diskRead(t *testing.T, mainSessionID, nodeSessionID string) storeworkunit.Record {
	t.Helper()
	record, err := storeworkunit.New(l.root).Read(mainSessionID, nodeSessionID)
	if err != nil {
		t.Fatalf("盘上读不到 %s/%s：%v", mainSessionID, nodeSessionID, err)
	}
	return record
}

// plan 把账本折成父侧回读的坐标系（生产里由 `SubsessionSpawner.readbackPlanFor` 折）。
func (l *readbackDiskLedger) plan() subsessionReadbackPlan {
	return subsessionReadbackPlan{Ledger: l, ProjectID: l.projectID, MainSessionID: readbackMain}
}

// readbackNow 是用例里的"此刻"（固定值：判据要判 EndedAt 等于它，而不是"差不多"）。
var readbackNow = time.Date(2026, 11, 9, 9, 15, 0, 0, time.UTC)

// readbackChildRecord 是"子进程收口时会写下的那一份"（身份栏齐全，便于判"一个字不动"）。
func readbackChildRecord(status string, endedAt time.Time) storeworkunit.Record {
	return storeworkunit.Record{
		SchemaVersion: storeworkunit.SchemaVersion,
		NodeID:        readbackChild,
		SessionID:     readbackChild, // = --session-id（与父侧 SubSessionID 同一个键）
		MainSessionID: readbackMain,
		Goal:          "父在子退出后读得到结果",
		Status:        status,
		Unit:          storeworkunit.UnitRecord{Kind: "teammate", Role: "impl", Plugins: []string{"backend"}},
		Subsession: &storeworkunit.SubsessionStamp{
			PID: 4321, Role: "impl", Kind: "teammate",
			ParentUPID: readbackMain + "|e2|p999|2026-11-09T08:00:00Z",
			WorkItemID: "wi-m4-parent-read", ExitCode: 0,
		},
		Summary:    "结论：四类现场分开了",
		Error:      "",
		ResultJSON: []byte(`{"rounds":2,"bytes":18,"text":"结论：四类现场分开了"}`),
		Worktree:   storeworkunit.WorktreeRecord{Path: `G:\wt\m4`, Branch: "feat/m4", MainBranch: "main", BaseCommit: "abc123"},
		StartedAt:  time.Date(2026, 11, 9, 8, 0, 0, 0, time.UTC),
		EndedAt:    endedAt,
		UpdatedAt:  endedAt,
	}
}

// ---------------------------------------------------------------------------
// ① 正常收口：父读到的 Status/Summary/EndedAt 与盘上逐字一致
// ---------------------------------------------------------------------------

func TestSubsessionReadbackTerminalMatchesDisk(t *testing.T) {
	ledger := newReadbackLedger(t)
	endedAt := readbackNow.Add(-time.Minute)
	seed := readbackChildRecord(dto.SubAgentDone.String(), endedAt)
	if err := ledger.Save(ledger.projectID, readbackMain, seed); err != nil {
		t.Fatalf("落盘（子收口那份）失败: %v", err)
	}

	got := ledger.plan().read(readbackChild, workunit.SubsessionExit{PID: 4321, ExitCode: 0}, readbackNow)
	if got.Scene != subsessionSceneTerminal {
		t.Fatalf("子写了终态时现场 = %v（%s），want 子已收口；err=%v", got.Scene, got.Scene, got.Err)
	}
	if got.Backfilled {
		t.Fatalf("子自己收了口，父不该补写任何东西（Backfilled=true）")
	}
	if got.Err != nil {
		t.Fatalf("子已收口不该带错误: %v", got.Err)
	}

	disk := ledger.diskRead(t, readbackMain, readbackChild)
	if got.Record.Status != disk.Status || got.Record.Summary != disk.Summary || !got.Record.EndedAt.Equal(disk.EndedAt) {
		t.Fatalf("父读到的三格与盘上不一致：\n父读到 status=%q summary=%q ended_at=%s\n盘上   status=%q summary=%q ended_at=%s",
			got.Record.Status, got.Record.Summary, formatReadbackTime(got.Record.EndedAt),
			disk.Status, disk.Summary, formatReadbackTime(disk.EndedAt))
	}
	// 逐字：与"子收口时写下的那份"整份相同（父只读，不改）。
	if !reflect.DeepEqual(got.Record, seed) {
		t.Fatalf("父读到的整份记录与子写下那份不同（父动了它）：\n父读到 %+v\n子写下 %+v", got.Record, seed)
	}
	if saves := ledger.saveCount(); saves != 1 {
		t.Fatalf("终态现场父只该读、不该写：Save 次数 = %d，want 1（只有用例自己的种子那一次）", saves)
	}
	t.Logf("① 父读到的终态（与盘上逐字一致）：status=%q summary=%q ended_at=%s",
		got.Record.Status, got.Record.Summary, formatReadbackTime(got.Record.EndedAt))
}

// ---------------------------------------------------------------------------
// ② 子崩在写记录之前：父用 Save（不是 MarkTerminal）补写最小终态
// ---------------------------------------------------------------------------

func TestSubsessionReadbackBackfillsWhenChildWroteNothing(t *testing.T) {
	ledger := newReadbackLedger(t)
	exit := workunit.SubsessionExit{PID: 4322, ExitCode: 3, Err: errors.New("exit status 3")}

	got := ledger.plan().read(readbackChild, exit, readbackNow)
	if got.Scene != subsessionSceneMissing {
		t.Fatalf("盘上没有记录时现场 = %v（%s），want 子未写记录；err=%v", got.Scene, got.Scene, got.Err)
	}
	if !got.Backfilled || got.Err != nil {
		t.Fatalf("补写路径必须成功且标记为父补：Backfilled=%v err=%v", got.Backfilled, got.Err)
	}
	if saves := ledger.saveCount(); saves != 1 {
		t.Fatalf("补写应当正好落一次盘（Save 次数 = %d，want 1）", saves)
	}

	disk := ledger.diskRead(t, readbackMain, readbackChild)
	if disk.Status != dto.SubAgentFailed.String() {
		t.Fatalf("补写的最小终态 Status = %q，want %q", disk.Status, dto.SubAgentFailed.String())
	}
	if !strings.Contains(disk.Error, "exit=3") {
		t.Fatalf("补写的 Error 必须带 exit=（退出码是唯一不能靠文本复现的那一格）：%q", disk.Error)
	}
	if disk.EndedAt.IsZero() || !disk.EndedAt.Equal(readbackNow) {
		t.Fatalf("补写的 EndedAt = %s，want %s（终态判据的一半）", formatReadbackTime(disk.EndedAt), formatReadbackTime(readbackNow))
	}
	// 会话坐标是真来源（`--session-id` 与 `--parent-upid` 第一段）；NodeID/Goal 没有来源 = 空着。
	if disk.SessionID != readbackChild || disk.MainSessionID != readbackMain {
		t.Fatalf("补写记录的会话坐标不对：session=%q main=%q", disk.SessionID, disk.MainSessionID)
	}
	if disk.NodeID != "" || disk.Goal != "" {
		t.Fatalf("补写不许编身份栏：NodeID=%q Goal=%q（父手上没有这一格）", disk.NodeID, disk.Goal)
	}
	if got.Record.Status != disk.Status || !got.Record.EndedAt.Equal(disk.EndedAt) {
		t.Fatalf("父交出的结论与它写下的那份不一致：%+v vs %+v", got.Record, disk)
	}
	t.Logf("② 补写的最小终态（盘上原文）：status=%q error=%q ended_at=%s",
		disk.Status, disk.Error, formatReadbackTime(disk.EndedAt))
}

// ---------------------------------------------------------------------------
// ③ 子写了 running 就被杀：父补终态，身份栏前后逐字不变
// ---------------------------------------------------------------------------

func TestSubsessionReadbackBackfillsRunningWithoutTouchingIdentity(t *testing.T) {
	ledger := newReadbackLedger(t)
	// 子写下的"开跑"那一笔：EndedAt 是零（所以它不是终态），身份栏已齐全。
	seed := readbackChildRecord(dto.SubAgentRunning.String(), time.Time{})
	seed.UpdatedAt = readbackNow.Add(-30 * time.Minute)
	if err := ledger.Save(ledger.projectID, readbackMain, seed); err != nil {
		t.Fatalf("落盘（子开跑那份）失败: %v", err)
	}
	before := ledger.diskRead(t, readbackMain, readbackChild)

	got := ledger.plan().read(readbackChild, workunit.SubsessionExit{PID: 4321, ExitCode: 1}, readbackNow)
	if got.Scene != subsessionSceneRunning {
		t.Fatalf("盘上是 running 时现场 = %v（%s），want 子未收口；err=%v", got.Scene, got.Scene, got.Err)
	}
	if !got.Backfilled || got.Err != nil {
		t.Fatalf("补终态路径必须成功且标记为父补：Backfilled=%v err=%v", got.Backfilled, got.Err)
	}

	after := ledger.diskRead(t, readbackMain, readbackChild)
	if after.Status != dto.SubAgentFailed.String() {
		t.Fatalf("补终态 Status = %q，want %q", after.Status, dto.SubAgentFailed.String())
	}
	if !strings.Contains(after.Error, "exit=1") {
		t.Fatalf("补终态的 Error 必须带 exit=：%q", after.Error)
	}
	if !after.EndedAt.Equal(readbackNow) {
		t.Fatalf("补终态的 EndedAt = %s，want %s", formatReadbackTime(after.EndedAt), formatReadbackTime(readbackNow))
	}

	// 身份栏：一条一条比（不是"大概相同"）。
	if after.NodeID != before.NodeID || after.SessionID != before.SessionID ||
		after.MainSessionID != before.MainSessionID || after.Goal != before.Goal {
		t.Fatalf("补终态改了身份栏：\nbefore node=%q session=%q main=%q goal=%q\nafter  node=%q session=%q main=%q goal=%q",
			before.NodeID, before.SessionID, before.MainSessionID, before.Goal,
			after.NodeID, after.SessionID, after.MainSessionID, after.Goal)
	}
	if !reflect.DeepEqual(after.Subsession, before.Subsession) {
		t.Fatalf("补终态改了子进程身份块：\nbefore %+v\nafter  %+v", before.Subsession, after.Subsession)
	}
	if !reflect.DeepEqual(after.Unit, before.Unit) || !reflect.DeepEqual(after.Worktree, before.Worktree) {
		t.Fatalf("补终态改了 Unit/Worktree：\nbefore %+v / %+v\nafter  %+v / %+v",
			before.Unit, before.Worktree, after.Unit, after.Worktree)
	}
	if string(after.ResultJSON) != string(before.ResultJSON) || !after.StartedAt.Equal(before.StartedAt) {
		t.Fatalf("补终态改了 ResultJSON/StartedAt：\nbefore %s / %s\nafter  %s / %s",
			before.ResultJSON, formatReadbackTime(before.StartedAt),
			after.ResultJSON, formatReadbackTime(after.StartedAt))
	}
	// Summary 也不动：父手上没有正文，拿空串盖掉子写下的中途预览 = 销毁证据。
	if after.Summary != before.Summary {
		t.Fatalf("补终态把 Summary 盖掉了（父没有正文可写）：before %q after %q", before.Summary, after.Summary)
	}
	t.Logf("③ 补终态后（身份栏逐字不变）：status=%q error=%q summary=%q ended_at=%s",
		after.Status, after.Error, after.Summary, formatReadbackTime(after.EndedAt))
}

// ---------------------------------------------------------------------------
// ④ Load 返 IO 错：显式报环境故障，与"子没写"分开
// ---------------------------------------------------------------------------

func TestSubsessionReadbackStoreFailureIsReportedSeparately(t *testing.T) {
	ledger := newReadbackLedger(t)
	ledger.loadErr = errors.New("磁盘读失败: The device is not ready")
	plan := ledger.plan()

	got := plan.read(readbackChild, workunit.SubsessionExit{PID: 4323, ExitCode: 0}, readbackNow)
	if got.Scene != subsessionSceneStoreFailure {
		t.Fatalf("Load 返 IO 错时现场 = %v（%s），want 存储故障；err=%v", got.Scene, got.Scene, got.Err)
	}
	if got.Err == nil {
		t.Fatalf("环境故障必须显式报错（不许静默当成功）")
	}
	if errors.Is(got.Err, storeworkunit.ErrNotFound) {
		t.Fatalf("环境故障不许被折成 ErrNotFound（那就与「子没写」混成一件事了）：%v", got.Err)
	}
	for _, want := range []string{"环境故障", "不是子没写", "The device is not ready"} {
		if !strings.Contains(got.Err.Error(), want) {
			t.Fatalf("环境故障的文案缺 %q：%v", want, got.Err)
		}
	}
	if saves := ledger.saveCount(); saves != 0 {
		t.Fatalf("读不动的时候**不许**去补写（那会把存储故障写成一条假的子终态）：Save 次数 = %d", saves)
	}
	if got.Backfilled {
		t.Fatalf("环境故障不是「父补了终态」：Backfilled=true")
	}

	// 与"子没写"分开报：同一份输入换成 ErrNotFound 就是另一类现场。
	missingLedger := newReadbackLedger(t)
	missing := missingLedger.plan().read(readbackChild, workunit.SubsessionExit{PID: 4324, ExitCode: 0}, readbackNow)
	if missing.Scene != subsessionSceneMissing {
		t.Fatalf("ErrNotFound 的现场 = %v（%s），want 子未写记录", missing.Scene, missing.Scene)
	}
	if got.Scene.String() == missing.Scene.String() {
		t.Fatalf("两类现场的回显文案撞了：%q", got.Scene.String())
	}
	t.Logf("④ 环境故障原文：%v（与「子没写」分属 %s / %s）", got.Err, got.Scene, missing.Scene)
}

// ---------------------------------------------------------------------------
// ⑤ 键对齐：父用的键 = 子进程自己那个 `--session-id`
// ---------------------------------------------------------------------------

func TestSubsessionReadbackKeyIsChildSessionKey(t *testing.T) {
	ledger := newReadbackLedger(t)
	endedAt := readbackNow.Add(-time.Minute)
	if err := ledger.Save(ledger.projectID, readbackMain, readbackChildRecord(dto.SubAgentDone.String(), endedAt)); err != nil {
		t.Fatalf("落盘失败: %v", err)
	}

	// 判据 1：父回读用的键就是 `SubSessionID` 本人（账本被问过的那个键，逐字）。
	got := ledger.plan().read(readbackChild, workunit.SubsessionExit{PID: 4321, ExitCode: 0}, readbackNow)
	if got.Scene != subsessionSceneTerminal {
		t.Fatalf("用子会话键读不到记录（场景 = %v / %s）：%v", got.Scene, got.Scene, got.Err)
	}
	if keys := ledger.loadKeys(); len(keys) != 1 || keys[0] != readbackChild {
		t.Fatalf("父回读用的键 = %v，want [%q]（= `--session-id` = SubSessionID）", keys, readbackChild)
	}
	usedKeys := ledger.loadKeys()

	// 判据 2：那个键的来源在 argv 上——`--session-id=<SubSessionID>`，与父手里是同一个变量。
	parent := contracthub.UPID{
		SessionID: readbackMain, Epoch: 2, PID: os.Getpid(), StartedAt: readbackNow.Add(-time.Hour),
	}.Normalize()
	spawner := newTestSpawner(t, SubsessionSpawnerOptions{
		Binary: buildSubsessionHelper(t), StorePath: filepath.Join(t.TempDir(), "sessions"),
		StateDir: t.TempDir(), Out: os.Stdout, ErrOut: os.Stderr,
		Parent: parent, Reports: &recordingSubsessionReports{},
	})
	args := spawner.argv(readbackChild, SessiondKindTeammate, filepath.Join(t.TempDir(), "spec.json"))
	if !containsArg(args, "--session-id="+readbackChild) {
		t.Fatalf("argv 里没有 `--session-id=%s`（子进程写记录的键就是这一格）：%v", readbackChild, args)
	}

	// 判据 3：**不是** RoleSessionID。它的形状是 `<main>-<team>-<role>`，落在另一个文件名上：
	// 拿它去读，一辈子 ErrNotFound（子侧实测发现的那条接缝，这里钉住）。
	roleSessionID := readbackMain + "-team-m4-impl"
	if roleSessionID == readbackChild {
		t.Fatalf("用例自己的两个键撞了（判据不成立）")
	}
	if _, err := storeworkunit.New(ledger.root).Read(readbackMain, roleSessionID); !errors.Is(err, storeworkunit.ErrNotFound) {
		t.Fatalf("用 RoleSessionID 去读本该是 ErrNotFound（另一个文件），实际 err=%v", err)
	}

	// 判据 4：主会话坐标同源——子进程按 `--parent-upid` 第一段折，父侧同一个函数同一个输入。
	plan := spawner.readbackPlanFor(parent)
	if plan.MainSessionID != readbackMain {
		t.Fatalf("父侧折出的主会话 ID = %q，want %q（与子进程 `--parent-upid` 第一段同一个值）",
			plan.MainSessionID, readbackMain)
	}
	if !containsArg(args, "--parent-upid="+parent.Key()) {
		t.Fatalf("argv 的 --parent-upid 不是 UPID.Key()：%v", args)
	}
	t.Logf("⑤ 父回读用的键 = %q（argv：--session-id=%s）；RoleSessionID %q 是另一个文件",
		usedKeys[0], readbackChild, roleSessionID)
}

// ---------------------------------------------------------------------------
// ⑥ 读点时机：Wait() 之前不读、之后读（真进程）
// ---------------------------------------------------------------------------

func TestSubsessionReadbackOnlyHappensAfterWait(t *testing.T) {
	ledger := newReadbackLedger(t)
	spawner := newTestSpawner(t, SubsessionSpawnerOptions{
		Binary: buildSubsessionHelper(t), StorePath: filepath.Join(t.TempDir(), "sessions"),
		StateDir: t.TempDir(), Env: append(os.Environ(), "SEELEX_TEST_SUBSESSION_OUT="+t.TempDir()),
		WorkUnits: ledger, Out: os.Stdout, ErrOut: os.Stderr,
	})
	parent := contracthub.UPID{
		SessionID: readbackMain, Epoch: 2, PID: os.Getpid(), StartedAt: readbackNow.Add(-time.Hour),
	}.Normalize()
	spawner.attach(parent, &recordingSubsessionReports{})

	process, err := spawner.Spawn(context.Background(), workunit.SubsessionSpawnRequest{
		ParentSessionID: readbackMain, SubSessionID: readbackChild,
		Kind: workunit.KindSubagent, RoleName: "impl",
		Member: dto.TeamMember{RoleName: "impl"},
	})
	if err != nil {
		t.Fatalf("Spawn: %v", err)
	}
	handle, ok := process.(*subsessionProcess)
	if !ok {
		t.Fatalf("Spawn 交回的句柄不是真进程实现：%T", process)
	}

	// —— Wait() 之前：子还活着 → 不读 ——
	if rb := handle.Readback(); rb.Scene != subsessionSceneLive {
		t.Fatalf("Wait() 还没返回，回读现场 = %v（%s），want 子还活着（未读）", rb.Scene, rb.Scene)
	}
	if keys := ledger.loadKeys(); len(keys) != 0 {
		t.Fatalf("子还活着时账本被问了 %v 次（读点必须只在 Wait() 之后）", keys)
	}

	// —— 杀掉 → Wait() → 读一次 ——
	_ = process.Kill("用例收尾")
	exit := process.Wait()
	if keys := ledger.loadKeys(); len(keys) != 1 || keys[0] != readbackChild {
		t.Fatalf("Wait() 之后应当正好读一次、且用子会话键：账本被问过 %v", keys)
	}
	rb := handle.Readback()
	if rb.Scene != subsessionSceneMissing {
		t.Fatalf("替身不写记录：现场 = %v（%s），want 子未写记录；err=%v", rb.Scene, rb.Scene, rb.Err)
	}
	if !rb.Backfilled {
		t.Fatalf("父没有补写终态（Backfilled=false）")
	}
	if !strings.Contains(rb.Record.Error, fmt.Sprintf("exit=%d", exit.ExitCode)) {
		t.Fatalf("补写的 Error 必须带本次真实退出码 exit=%d：%q", exit.ExitCode, rb.Record.Error)
	}

	// 幂等：再 Wait 一次不会再读（同一次退出只报一次、只读一次）。
	process.Wait()
	if keys := ledger.loadKeys(); len(keys) != 1 {
		t.Fatalf("重复 Wait 又读了一遍（账本被问过 %v）：读点必须落在 waitOnce 里", keys)
	}

	// fire-and-forget 那条路的读点（SpawnCommand 用 `go process.Wait()`，句柄当场丢掉）。
	if remembered, ok := spawner.ReadbackOf(readbackChild); !ok || remembered.Scene != rb.Scene.String() {
		t.Fatalf("spawner 没记下这份结果（那条 fire-and-forget 路径就取不到它）：%+v ok=%v", remembered, ok)
	}
	// 父补写的东西真落到盘上了（不是只在内存里）。
	disk := ledger.diskRead(t, readbackMain, readbackChild)
	if disk.Status != dto.SubAgentFailed.String() || disk.EndedAt.IsZero() {
		t.Fatalf("盘上没有父补写的那份终态：%+v", disk)
	}
	t.Logf("⑥ 读点时机实测：Wait 前 0 次读、Wait 后 1 次读；补写落盘 status=%q error=%q",
		disk.Status, disk.Error)
}

// ---------------------------------------------------------------------------
// 读点未接线时也要说话（装配缺一格 ≠ 成功）
// ---------------------------------------------------------------------------

func TestSubsessionReadbackUnwiredSaysSo(t *testing.T) {
	rb := subsessionReadbackPlan{}.read(readbackChild, workunit.SubsessionExit{PID: 1, ExitCode: 1}, readbackNow)
	if rb.Scene != subsessionSceneUnwired {
		t.Fatalf("没有账本时现场 = %v（%s），want 回读未接线", rb.Scene, rb.Scene)
	}
	if rb.Err == nil || !strings.Contains(rb.Err.Error(), "没有接上会话记录存储") {
		t.Fatalf("未接线必须显式报出缺的是哪一格：%v", rb.Err)
	}
	if face := subsessionReadbackFace(false); !strings.Contains(face, "未接线") {
		t.Fatalf("装配回显没说清未接线：%q", face)
	}
	if face := subsessionReadbackFace(true); !strings.Contains(face, "环境故障") {
		t.Fatalf("接上之后的回显必须写出四类处置：%q", face)
	}
	t.Logf("未接线回显：%s", subsessionReadbackFace(false))
}

// containsArg 判 argv 里有没有某一项（逐字）。
func containsArg(args []string, want string) bool {
	for _, arg := range args {
		if arg == want {
			return true
		}
	}
	return false
}
