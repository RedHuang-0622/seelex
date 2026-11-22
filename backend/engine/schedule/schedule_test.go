package schedule

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/RedHuang-0622/seelex/backend/limit/policy"
	"github.com/RedHuang-0622/seelex/contract"
	"github.com/RedHuang-0622/seelex/contract/dto"
)

// ── 定时周期任务（scheduler）测试 ────────────────────────────────────────
// 包级变量（tick 粒度/最小周期）由各测试下调并恢复；不用 t.Parallel。

// helperEnvMarker 标记白名单命令子进程入口（被调度的"外部脚本"）。
const helperEnvMarker = "SEELEX_SCHED_HELPER"

// TestScheduledCommandHelperProcess 是白名单命令测试的子进程入口：
// 正常测试运行直接返回；被调度器拉起时打印标记后退出（可配置失败/睡眠）。
func TestScheduledCommandHelperProcess(t *testing.T) {
	if os.Getenv(helperEnvMarker) != "1" {
		return
	}
	if sleep := os.Getenv("SEELEX_SCHED_SLEEP_MS"); sleep != "" {
		if ms, err := strconv.Atoi(sleep); err == nil && ms > 0 {
			time.Sleep(time.Duration(ms) * time.Millisecond)
		}
	}
	fmt.Println("helper-output-ok")
	if os.Getenv("SEELEX_SCHED_FAIL") == "1" {
		os.Exit(3)
	}
	os.Exit(0)
}

func newSchedulerTestState(t *testing.T) *State {
	t.Helper()
	return newSchedulerTestStateWithStore(t, nil)
}

// newSchedulerTestStateWithStore 是持久化用例的夹具：同样的 tick 下调 +
// 显式注入全局 JSONL 存储。
func newSchedulerTestStateWithStore(t *testing.T, store contract.ScheduledTaskPersistence) *State {
	t.Helper()
	oldTick, oldMin := schedulerTick, minScheduledInterval
	schedulerTick = 15 * time.Millisecond
	minScheduledInterval = 10 * time.Millisecond
	t.Cleanup(func() {
		schedulerTick = oldTick
		minScheduledInterval = oldMin
	})
	// 装配处注入的旧档位映射（生产路径在 backend/engine/assemble 注入；测试
	// 夹具直接给同一份实现，保证"旧记录只有 permission_tier"的用例走真实映射）。
	return NewStateWithStore(store).WithProfileResolver(policy.ResolveProfileValue)
}

// okPromptExecutor 是"总是成功"的提示词执行器桩（落点会话号由调用方给）。
func okPromptExecutor(message string) PromptExecutor {
	return func(context.Context, ScheduledTaskSpec) (PromptOutcome, error) {
		return PromptOutcome{Message: message}, nil
	}
}

// helperCommand 构造指向测试二进制的白名单命令（子进程入口见
// TestScheduledCommandHelperProcess）。标记环境变量随 exec 继承
// （SEELEX_SCHED_HELPER 不在凭据清洗名单内，会原样传给子进程）。
func helperCommand(t *testing.T, dir string) ScheduledCommand {
	t.Helper()
	t.Setenv(helperEnvMarker, "1")
	return ScheduledCommand{
		Key: "helper", Label: "测试助手", WorkingDir: dir,
		Argv: []string{os.Args[0], "-test.run=TestScheduledCommandHelperProcess", "-test.count=1"},
	}
}

func waitForStatus(t *testing.T, state *State, id string, want func(ScheduledTaskStatus) bool) ScheduledTaskStatus {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		for _, status := range state.Snapshot() {
			if status.ID == id && want(status) {
				return status
			}
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("timeout waiting for task %s", id)
	return ScheduledTaskStatus{}
}

func TestScheduledTaskValidation(t *testing.T) {
	state := newSchedulerTestState(t)
	defer state.Stop()
	if err := state.RegisterCommand(helperCommand(t, t.TempDir())); err != nil {
		t.Fatal(err)
	}

	base := ScheduledTaskSpec{Name: "任务", Kind: ScheduledTaskCommand, Command: "helper", Interval: time.Second, Enabled: true}
	if _, err := state.Schedule(context.Background(), base); err != nil {
		t.Fatalf("valid schedule rejected: %v", err)
	}

	emptyName := base
	emptyName.Name = "   "
	if _, err := state.Schedule(context.Background(), emptyName); err == nil {
		t.Fatal("empty name must be rejected")
	}

	shortInterval := base
	shortInterval.Interval = time.Millisecond
	if _, err := state.Schedule(context.Background(), shortInterval); err == nil {
		t.Fatal("interval below minimum must be rejected")
	}

	unknownKind := base
	unknownKind.Kind = "cron"
	if _, err := state.Schedule(context.Background(), unknownKind); err == nil {
		t.Fatal("unknown kind must be rejected")
	}

	unknownCommand := base
	unknownCommand.Command = "rm -rf"
	if _, err := state.Schedule(context.Background(), unknownCommand); err == nil {
		t.Fatal("command not in allowlist must be rejected")
	}

	prompt := ScheduledTaskSpec{Name: "P", Kind: ScheduledTaskPrompt, Prompt: "定时检查", Interval: time.Second, Enabled: true}
	if _, err := state.Schedule(context.Background(), prompt); err == nil {
		t.Fatal("prompt task without executor must be rejected")
	}

	promptEmpty := prompt
	promptEmpty.Prompt = "  "
	state.mu.Lock()
	state.executor = okPromptExecutor("ok")
	state.mu.Unlock()
	if _, err := state.Schedule(context.Background(), promptEmpty); err == nil {
		t.Fatal("empty prompt must be rejected")
	}
	if _, err := state.Schedule(context.Background(), prompt); err != nil {
		t.Fatalf("valid prompt schedule rejected: %v", err)
	}
}

func TestScheduledPeriodValidationAndStatus(t *testing.T) {
	state := newSchedulerTestState(t)
	defer state.Stop()
	if err := state.RegisterCommand(helperCommand(t, t.TempDir())); err != nil {
		t.Fatal(err)
	}

	badUnit := ScheduledTaskSpec{Name: "坏单位", Kind: ScheduledTaskCommand, Command: "helper",
		Interval: time.Second, PeriodUnit: "year", PeriodValue: 1, Enabled: true}
	if _, err := state.Schedule(context.Background(), badUnit); err == nil {
		t.Fatal("unknown period unit must be rejected")
	}

	zeroValue := ScheduledTaskSpec{Name: "零周期", Kind: ScheduledTaskCommand, Command: "helper",
		Interval: time.Second, PeriodUnit: "week", PeriodValue: 0, Enabled: true}
	if _, err := state.Schedule(context.Background(), zeroValue); err == nil {
		t.Fatal("period value below 1 must be rejected")
	}

	created, err := state.Schedule(context.Background(), ScheduledTaskSpec{
		Name: "每月任务", Kind: ScheduledTaskCommand, Command: "helper",
		PeriodUnit: "month", PeriodValue: 1, Enabled: true,
	})
	if err != nil {
		t.Fatalf("monthly schedule rejected: %v", err)
	}
	if created.PeriodUnit != "month" || created.PeriodValue != 1 {
		t.Fatalf("period fields not carried to status: %+v", created)
	}
	if created.IntervalSec != int64(30*24*time.Hour/time.Second) {
		t.Fatalf("monthly nominal interval = %d", created.IntervalSec)
	}
	want := addCalendarMonths(time.Now(), 1)
	if diff := created.NextRunAt.Sub(want); diff > time.Minute || diff < -time.Minute {
		t.Fatalf("next run = %v, want ~ %v", created.NextRunAt, want)
	}
	if snapshot := state.Snapshot(); len(snapshot) != 1 || snapshot[0].PeriodValue != 1 {
		t.Fatalf("snapshot period fields missing: %+v", snapshot)
	}
}

func TestScheduledOneShotTaskRunsOnceThenDisables(t *testing.T) {
	state := newSchedulerTestState(t)
	defer state.Stop()
	if err := state.RegisterCommand(helperCommand(t, t.TempDir())); err != nil {
		t.Fatal(err)
	}
	runAt := time.Now().Add(80 * time.Millisecond)
	created, err := state.Schedule(context.Background(), ScheduledTaskSpec{
		Name: "一次性任务", Kind: ScheduledTaskCommand, Command: "helper",
		RunAt: runAt, Enabled: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !created.OneShot || created.RunAt.IsZero() || !created.RunAt.Equal(runAt) {
		t.Fatalf("one-shot fields not carried: %+v", created)
	}
	if !created.Enabled || created.NextRunAt.IsZero() || !created.NextRunAt.Equal(runAt) {
		t.Fatalf("one-shot must be enabled with next run at RunAt: %+v", created)
	}

	status := waitForStatus(t, state, created.ID, func(status ScheduledTaskStatus) bool {
		return status.RunCount >= 1 && status.LastStatus == dto.ScheduleRunOK
	})
	if status.Enabled {
		t.Fatalf("one-shot must auto-disable after run: %+v", status)
	}
	if !status.NextRunAt.IsZero() {
		t.Fatalf("one-shot must clear next run after execution: %+v", status)
	}
	if status.RunCount != 1 {
		t.Fatalf("one-shot must run exactly once: %+v", status)
	}
	time.Sleep(150 * time.Millisecond)
	for _, snapshot := range state.Snapshot() {
		if snapshot.ID == created.ID && snapshot.RunCount != 1 {
			t.Fatalf("one-shot ran more than once: %+v", snapshot)
		}
	}
}

func TestScheduledOneShotValidation(t *testing.T) {
	state := newSchedulerTestState(t)
	defer state.Stop()
	if err := state.RegisterCommand(helperCommand(t, t.TempDir())); err != nil {
		t.Fatal(err)
	}
	past := ScheduledTaskSpec{
		Name: "过期定时", Kind: ScheduledTaskCommand, Command: "helper",
		RunAt: time.Now().Add(-time.Minute), Enabled: true,
	}
	if _, err := state.Schedule(context.Background(), past); err == nil {
		t.Fatal("one-shot in the past must be rejected")
	}
	future := ScheduledTaskSpec{
		Name: "未来定时", Kind: ScheduledTaskCommand, Command: "helper",
		RunAt: time.Now().Add(time.Hour), Enabled: false,
	}
	created, err := state.Schedule(context.Background(), future)
	if err != nil {
		t.Fatalf("future one-shot rejected: %v", err)
	}
	if !created.Enabled {
		t.Fatal("one-shot must be force-enabled regardless of input flag")
	}
}

func TestCalendarMonthClamping(t *testing.T) {
	loc := time.Local
	cases := []struct {
		from time.Time
		want time.Time
	}{
		{time.Date(2026, 1, 31, 10, 30, 0, 0, loc), time.Date(2026, 2, 28, 10, 30, 0, 0, loc)},
		{time.Date(2026, 8, 31, 10, 30, 0, 0, loc), time.Date(2026, 9, 30, 10, 30, 0, 0, loc)},
		{time.Date(2026, 12, 31, 23, 59, 59, 0, loc), time.Date(2027, 1, 31, 23, 59, 59, 0, loc)},
	}
	for _, tc := range cases {
		if got := addCalendarMonths(tc.from, 1); !got.Equal(tc.want) {
			t.Fatalf("addCalendarMonths(%v) = %v, want %v", tc.from, got, tc.want)
		}
	}
}

func TestNextScheduledAtPeriods(t *testing.T) {
	now := time.Date(2026, 8, 15, 12, 0, 0, 0, time.UTC)
	cases := []struct {
		unit dto.PeriodUnit
		n    int
		want time.Duration
	}{
		{dto.PeriodMinute, 5, 5 * time.Minute},
		{dto.PeriodHour, 3, 3 * time.Hour},
		{dto.PeriodDay, 2, 48 * time.Hour},
		{dto.PeriodWeek, 1, 7 * 24 * time.Hour},
	}
	for _, tc := range cases {
		got := nextScheduledAt(now, ScheduledTaskSpec{PeriodUnit: tc.unit, PeriodValue: tc.n})
		if !got.Equal(now.Add(tc.want)) {
			t.Fatalf("nextScheduledAt(%s, %d) = %v, want %v", tc.unit, tc.n, got, now.Add(tc.want))
		}
	}
	if got := nextScheduledAt(now, ScheduledTaskSpec{Interval: 5 * time.Minute}); !got.Equal(now.Add(5 * time.Minute)) {
		t.Fatalf("interval fallback = %v", got)
	}
}

func TestScheduledCommandTaskRunsAndRecordsResult(t *testing.T) {
	state := newSchedulerTestState(t)
	defer state.Stop()
	dir := t.TempDir()
	if err := state.RegisterCommand(helperCommand(t, dir)); err != nil {
		t.Fatal(err)
	}
	created, err := state.Schedule(context.Background(), ScheduledTaskSpec{
		Name: "抓职位", Kind: ScheduledTaskCommand, Command: "helper",
		Interval: 100 * time.Millisecond, Enabled: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if created.ID == "" || created.Kind != "command" || created.RunCount != 0 {
		t.Fatalf("created status = %+v", created)
	}

	status := waitForStatus(t, state, created.ID, func(status ScheduledTaskStatus) bool {
		return status.RunCount >= 1 && status.LastStatus == dto.ScheduleRunOK
	})
	if status.LastStatus != dto.ScheduleRunOK {
		t.Fatalf("last status = %q", status.LastStatus)
	}
	if status.LastResult == "" || !containsText(status.LastResult, "helper-output-ok") {
		t.Fatalf("last result = %q, want helper output", status.LastResult)
	}
	if status.NextRunAt.IsZero() || !status.NextRunAt.After(time.Now().Add(-time.Second)) {
		t.Fatalf("next run not scheduled: %v", status.NextRunAt)
	}
	if len(status.LogTail) == 0 {
		t.Fatal("log tail must record run events")
	}
	// 快照拷贝隔离：外部改动不得影响调度器内部状态。
	snapshot := state.Snapshot()
	snapshot[0].RunCount = 999
	if fresh := state.Snapshot(); fresh[0].RunCount != status.RunCount {
		t.Fatalf("snapshot copy is not isolated: %d vs %d", fresh[0].RunCount, status.RunCount)
	}
}

func TestScheduledCommandFailureExit(t *testing.T) {
	state := newSchedulerTestState(t)
	defer state.Stop()
	t.Setenv("SEELEX_SCHED_FAIL", "1")
	command := helperCommand(t, t.TempDir())
	command.Key = "failing"
	if err := state.RegisterCommand(command); err != nil {
		t.Fatal(err)
	}
	created, err := state.Schedule(context.Background(), ScheduledTaskSpec{
		Name: "失败任务", Kind: ScheduledTaskCommand, Command: "failing",
		Interval: 100 * time.Millisecond, Enabled: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	status := waitForStatus(t, state, created.ID, func(status ScheduledTaskStatus) bool {
		return status.RunCount >= 1 && status.LastStatus == dto.ScheduleRunFailed
	})
	if status.LastError == "" {
		t.Fatal("failure must record last error")
	}
}

func TestScheduledTaskSkipsWhileRunning(t *testing.T) {
	state := newSchedulerTestState(t)
	defer state.Stop()
	t.Setenv("SEELEX_SCHED_SLEEP_MS", "600")
	command := helperCommand(t, t.TempDir())
	command.Key = "slow"
	if err := state.RegisterCommand(command); err != nil {
		t.Fatal(err)
	}
	created, err := state.Schedule(context.Background(), ScheduledTaskSpec{
		Name: "慢任务", Kind: ScheduledTaskCommand, Command: "slow",
		Interval: 50 * time.Millisecond, Enabled: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	// 周期远小于执行时长：运行中到期的 tick 必须被跳过（不重叠执行）。
	// 首轮运行中 run_count 尚未递增；300ms（≈6 个周期）内若允许重叠，
	// 早已出现第二次运行。
	waitForStatus(t, state, created.ID, func(status ScheduledTaskStatus) bool {
		return status.Running
	})
	time.Sleep(300 * time.Millisecond)
	fresh := waitForStatus(t, state, created.ID, func(status ScheduledTaskStatus) bool { return true })
	if fresh.Running != true || fresh.RunCount != 0 {
		t.Fatalf("overlapping runs detected while busy: %+v", fresh)
	}
	waitForStatus(t, state, created.ID, func(status ScheduledTaskStatus) bool {
		return !status.Running && status.RunCount >= 1
	})
}

func TestScheduledPromptTaskDelegatesToExecutor(t *testing.T) {
	state := newSchedulerTestState(t)
	defer state.Stop()
	var gotTask ScheduledTaskSpec
	state.mu.Lock()
	state.executor = func(_ context.Context, task ScheduledTaskSpec) (PromptOutcome, error) {
		gotTask = task
		return PromptOutcome{Message: "submitted"}, nil
	}
	state.mu.Unlock()
	created, err := state.Schedule(context.Background(), ScheduledTaskSpec{
		Name: "周期提醒", Kind: ScheduledTaskPrompt, Prompt: "每隔一小时检查发布状态",
		Interval: 100 * time.Millisecond, SessionID: "sess_main", WorkspaceID: "ws_1", Enabled: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	status := waitForStatus(t, state, created.ID, func(status ScheduledTaskStatus) bool {
		return status.RunCount >= 1 && status.LastStatus == dto.ScheduleRunOK
	})
	if gotTask.Prompt != "每隔一小时检查发布状态" || gotTask.SessionID != "sess_main" || gotTask.WorkspaceID != "ws_1" {
		t.Fatalf("executor 收到的任务定义不对：%+v", gotTask)
	}
	// 装配随定义一起交给执行器（归一后的模式与插件）。
	if gotTask.PermissionProfile != string(dto.PermissionProfileConfirm) {
		t.Fatalf("执行器收到的权限模式 = %q，want confirm（空值的默认）", gotTask.PermissionProfile)
	}
	if status.LastResult != "submitted" {
		t.Fatalf("last result = %q, want executor return", status.LastResult)
	}
	if status.Kind != "prompt" || status.SessionID != "sess_main" || status.WorkspaceID != "ws_1" {
		t.Fatalf("status = %+v", status)
	}
}

func TestScheduledPromptTaskErrorPropagates(t *testing.T) {
	state := newSchedulerTestState(t)
	defer state.Stop()
	state.mu.Lock()
	state.executor = func(context.Context, ScheduledTaskSpec) (PromptOutcome, error) {
		return PromptOutcome{}, errors.New("会话已切换")
	}
	state.mu.Unlock()
	created, err := state.Schedule(context.Background(), ScheduledTaskSpec{
		Name: "绑定任务", Kind: ScheduledTaskPrompt, Prompt: "P",
		Interval: 100 * time.Millisecond, Enabled: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	status := waitForStatus(t, state, created.ID, func(status ScheduledTaskStatus) bool {
		return status.RunCount >= 1 && status.LastStatus == dto.ScheduleRunFailed
	})
	if !containsText(status.LastError, "会话已切换") {
		t.Fatalf("last error = %q", status.LastError)
	}
}

// TestScheduledTaskUpdateReplacesDefinition 钉住编辑语义：ID 不变、定义整体替换
// （名称/类型/周期锚点/工作区都按新入参走）、下次运行按新定义重算，而**运行账目
// 保留**（跑过几次不该因为改了个名字就归零）。
func TestScheduledTaskUpdateReplacesDefinition(t *testing.T) {
	state := newSchedulerTestState(t)
	defer state.Stop()
	state.SetPromptExecutor(okPromptExecutor("ok"))

	created, err := state.Schedule(context.Background(), ScheduledTaskSpec{
		Name: "旧名字", Kind: ScheduledTaskPrompt, Prompt: "旧提示词",
		Interval: 100 * time.Millisecond, Enabled: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	waitForStatus(t, state, created.ID, func(status ScheduledTaskStatus) bool {
		return status.RunCount >= 1
	})

	updated, err := state.Update(context.Background(), created.ID, ScheduledTaskSpec{
		Name: "新名字", Kind: ScheduledTaskPrompt, Prompt: "新提示词",
		PeriodUnit: dto.PeriodDay, PeriodValue: 1, StartClock: "09:00",
		WorkspaceID: "ws_1", Enabled: true,
	})
	if err != nil {
		t.Fatalf("Update: %v", err)
	}
	if updated.ID != created.ID {
		t.Fatalf("编辑换了 ID：%q → %q（ID 是操作键，不是展示名）", created.ID, updated.ID)
	}
	if updated.Name != "新名字" || updated.Prompt != "新提示词" || updated.WorkspaceID != "ws_1" {
		t.Fatalf("编辑没有整体替换定义：%+v", updated)
	}
	if updated.PeriodUnit != string(dto.PeriodDay) || updated.StartClock != "09:00" {
		t.Fatalf("编辑没有换周期口径：%+v", updated)
	}
	if updated.NextRunAt.Hour() != 9 || updated.NextRunAt.Minute() != 0 || !updated.NextRunAt.After(time.Now()) {
		t.Fatalf("编辑后没有按新定义重算下次运行：%v", updated.NextRunAt)
	}
	if updated.RunCount < 1 {
		t.Fatalf("编辑清掉了运行账目：%+v", updated)
	}
	snapshot := state.Snapshot()
	if len(snapshot) != 1 || snapshot[0].Name != "新名字" {
		t.Fatalf("快照不是编辑后的那一份：%+v", snapshot)
	}
}

// TestScheduledTaskUpdateSharesCreateValidation 钉住"编辑与创建同一份判据"：
// 创建时拦下的非法搭配，编辑时同样拦下，而且**不落任何改动**（内存保持原样）。
func TestScheduledTaskUpdateSharesCreateValidation(t *testing.T) {
	state := newSchedulerTestState(t)
	defer state.Stop()
	if err := state.RegisterCommand(helperCommand(t, t.TempDir())); err != nil {
		t.Fatal(err)
	}
	state.SetPromptExecutor(okPromptExecutor("ok"))
	created, err := state.Schedule(context.Background(), ScheduledTaskSpec{
		Name: "原名", Kind: ScheduledTaskPrompt, Prompt: "原提示词",
		PeriodUnit: dto.PeriodDay, PeriodValue: 1, StartClock: "09:00", Enabled: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	rejected := []struct {
		name string
		spec ScheduledTaskSpec
	}{
		{"空名称", ScheduledTaskSpec{Kind: ScheduledTaskPrompt, Prompt: "P", Interval: time.Hour}},
		{"空提示词", ScheduledTaskSpec{Name: "n", Kind: ScheduledTaskPrompt, Prompt: "  ", Interval: time.Hour}},
		{"未知命令", ScheduledTaskSpec{Name: "n", Kind: ScheduledTaskCommand, Command: "nope", Interval: time.Hour}},
		{"周期过短", ScheduledTaskSpec{Name: "n", Kind: ScheduledTaskPrompt, Prompt: "P", Interval: time.Millisecond}},
		{"子日周期带锚点", ScheduledTaskSpec{Name: "n", Kind: ScheduledTaskPrompt, Prompt: "P", PeriodUnit: dto.PeriodHour, PeriodValue: 1, StartClock: "09:00"}},
		{"一次性时间已过", ScheduledTaskSpec{Name: "n", Kind: ScheduledTaskPrompt, Prompt: "P", RunAt: time.Now().Add(-time.Minute)}},
		{"一次性带锚点", ScheduledTaskSpec{Name: "n", Kind: ScheduledTaskPrompt, Prompt: "P", RunAt: time.Now().Add(time.Hour), StartClock: "09:00"}},
	}
	for _, tc := range rejected {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := state.Update(context.Background(), created.ID, tc.spec); err == nil {
				t.Fatalf("编辑接受了非法定义：%+v", tc.spec)
			}
			snapshot := state.Snapshot()
			if len(snapshot) != 1 || snapshot[0].Name != "原名" || snapshot[0].Prompt != "原提示词" || snapshot[0].StartClock != "09:00" {
				t.Fatalf("被拒的编辑改了内存状态：%+v", snapshot)
			}
		})
	}
	if _, err := state.Update(context.Background(), "sched_missing", ScheduledTaskSpec{
		Name: "n", Kind: ScheduledTaskPrompt, Prompt: "P", Interval: time.Hour,
	}); err == nil {
		t.Fatal("编辑不存在的任务必须报错")
	}
	if _, err := state.Update(context.Background(), "  ", ScheduledTaskSpec{
		Name: "n", Kind: ScheduledTaskPrompt, Prompt: "P", Interval: time.Hour,
	}); err == nil {
		t.Fatal("空任务 ID 必须报错")
	}
}

// TestScheduledTaskAssemblyDefaultsAndValidation 钉住任务的**装配**口径：
//
//   - 权限档位：空 = 默认 full access（后台跑没人能在审批弹窗上点"同意"），
//     显式档位照收，未识别的档位显式拒绝（不静默降级成别的档位）；
//   - 插件：空 = 不覆盖（继承宿主当前激活插件），名字去空白、重复显式拒绝、
//     超上限显式拒绝（复用 dto.NormalizePlugins 那一份口径）；
//   - 两者都进状态快照（面板数据源），编辑可整体替换。
func TestScheduledTaskAssemblyDefaultsAndValidation(t *testing.T) {
	state := newSchedulerTestState(t)
	defer state.Stop()
	state.SetPromptExecutor(okPromptExecutor("ok"))

	// 空装配：模式落 confirm，插件留空。
	created, err := state.Schedule(context.Background(), ScheduledTaskSpec{
		Name: "默认装配", Kind: ScheduledTaskPrompt, Prompt: "P", Interval: time.Hour, Enabled: true,
	})
	if err != nil {
		t.Fatalf("Schedule: %v", err)
	}
	if created.PermissionProfile != string(dto.PermissionProfileConfirm) {
		t.Fatalf("空模式没有落成默认 confirm：%+v", created)
	}
	if len(created.Plugins) != 0 {
		t.Fatalf("空插件声明不该变成集合：%+v", created.Plugins)
	}

	// 显式装配：旧档位经唯一映射折算成模式 + 插件（去空白）进快照。
	assembled, err := state.Update(context.Background(), created.ID, ScheduledTaskSpec{
		Name: "显式装配", Kind: ScheduledTaskPrompt, Prompt: "P", Interval: time.Hour, Enabled: true,
		PermissionTier: dto.PermissionTierEdit,
		Plugins:        []string{" cad ", "docs"},
	})
	if err != nil {
		t.Fatalf("Update: %v", err)
	}
	if assembled.PermissionProfile != string(dto.PermissionProfileAutoHigh) {
		t.Fatalf("显式旧档位 edit 没有折成 auto_high：%+v", assembled)
	}
	if len(assembled.Plugins) != 2 || assembled.Plugins[0] != "cad" || assembled.Plugins[1] != "docs" {
		t.Fatalf("插件装配没有归一进快照：%+v", assembled.Plugins)
	}
	// 快照拷贝必须与内部切片断开（改快照不该改到任务定义）。
	snapshot := state.Snapshot()
	snapshot[0].Plugins[0] = "改了"
	if got := state.Snapshot()[0].Plugins[0]; got != "cad" {
		t.Fatalf("快照与任务定义共享了切片：%q", got)
	}

	rejected := []struct {
		name string
		spec ScheduledTaskSpec
	}{
		{"未知权限模式", ScheduledTaskSpec{PermissionProfile: "root"}},
		{"插件重复声明", ScheduledTaskSpec{Plugins: []string{"cad", "cad"}}},
		{"插件超过上限", ScheduledTaskSpec{Plugins: repeatNames(dto.MaxPluginsPerRole + 1)}},
	}
	for _, tc := range rejected {
		t.Run(tc.name, func(t *testing.T) {
			spec := ScheduledTaskSpec{
				Name: "非法装配", Kind: ScheduledTaskPrompt, Prompt: "P", Interval: time.Hour, Enabled: true,
				PermissionProfile: tc.spec.PermissionProfile, Plugins: tc.spec.Plugins,
			}
			if _, err := state.Schedule(context.Background(), spec); err == nil {
				t.Fatalf("非法装配被接受：%+v", spec)
			}
		})
	}
}

// repeatNames 造 n 个互不相同的插件名（上限用例用）。
func repeatNames(n int) []string {
	names := make([]string, 0, n)
	for i := 0; i < n; i++ {
		names = append(names, fmt.Sprintf("plugin-%d", i))
	}
	return names
}

func TestScheduledTaskCancelRemovesTask(t *testing.T) {
	state := newSchedulerTestState(t)
	defer state.Stop()
	if err := state.RegisterCommand(helperCommand(t, t.TempDir())); err != nil {
		t.Fatal(err)
	}
	created, err := state.Schedule(context.Background(), ScheduledTaskSpec{
		Name: "待取消", Kind: ScheduledTaskCommand, Command: "helper",
		Interval: time.Hour, Enabled: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(state.Snapshot()) != 1 {
		t.Fatalf("snapshot = %+v", state.Snapshot())
	}
	if err := state.CancelTask(created.ID); err != nil {
		t.Fatal(err)
	}
	if len(state.Snapshot()) != 0 {
		t.Fatal("cancelled task must disappear from snapshot")
	}
	if err := state.CancelTask(created.ID); err == nil {
		t.Fatal("double cancel must fail")
	}
}

func TestScheduledTaskDisabledDoesNotRun(t *testing.T) {
	state := newSchedulerTestState(t)
	defer state.Stop()
	if err := state.RegisterCommand(helperCommand(t, t.TempDir())); err != nil {
		t.Fatal(err)
	}
	created, err := state.Schedule(context.Background(), ScheduledTaskSpec{
		Name: "停用任务", Kind: ScheduledTaskCommand, Command: "helper",
		Interval: 30 * time.Millisecond, Enabled: false,
	})
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(150 * time.Millisecond)
	for _, status := range state.Snapshot() {
		if status.ID == created.ID && status.RunCount != 0 {
			t.Fatalf("disabled task ran: %+v", status)
		}
	}
}

// TestScheduledTaskRunNowFiresAheadOfSchedule 钉住 run_now 的语义：它只改
// "什么时候跑"（把这条任务的到期时刻拉到当前），执行与回写仍由既有的 tick +
// executeTask 完成——不存在第二条"手动执行"路径。
func TestScheduledTaskRunNowFiresAheadOfSchedule(t *testing.T) {
	state := newSchedulerTestState(t)
	defer state.Stop()
	if err := state.RegisterCommand(helperCommand(t, t.TempDir())); err != nil {
		t.Fatal(err)
	}
	created, err := state.Schedule(context.Background(), ScheduledTaskSpec{
		Name: "立即运行", Kind: ScheduledTaskCommand, Command: "helper",
		Interval: time.Hour, Enabled: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := state.RunNow(created.ID); err != nil {
		t.Fatal(err)
	}
	status := waitForStatus(t, state, created.ID, func(s ScheduledTaskStatus) bool {
		return s.RunCount == 1 && !s.Running
	})
	if status.LastStatus != scheduledStatusOK {
		t.Fatalf("run_now 的执行结果 = %q（want ok）: %+v", status.LastStatus, status)
	}
	// 周期任务的排期由同一次回写按定义重算（下一次仍是一小时后，不是"接着每秒跑"）。
	if status.NextRunAt.IsZero() || time.Until(status.NextRunAt) < 30*time.Minute {
		t.Fatalf("run_now 之后的下次运行时间没按定义重算: %+v", status.NextRunAt)
	}
}

// TestScheduledTaskRunNowRejectsUnrunnableStates 钉住 run_now 的三条显式拒绝：
// 空 ID / 不存在 / 已停用（停用态不进 tick 的到期扫描）；运行中的防重叠由
// tick 的 running 标志兜底。
func TestScheduledTaskRunNowRejectsUnrunnableStates(t *testing.T) {
	state := newSchedulerTestState(t)
	defer state.Stop()
	if err := state.RegisterCommand(helperCommand(t, t.TempDir())); err != nil {
		t.Fatal(err)
	}
	if err := state.RunNow("  "); err == nil {
		t.Fatal("空 ID 必须报错")
	}
	if err := state.RunNow("sched_missing"); err == nil {
		t.Fatal("不存在的任务必须报错")
	}
	disabled, err := state.Schedule(context.Background(), ScheduledTaskSpec{
		Name: "停用任务", Kind: ScheduledTaskCommand, Command: "helper",
		Interval: time.Hour, Enabled: false,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := state.RunNow(disabled.ID); err == nil || !containsText(err.Error(), "停用") {
		t.Fatalf("停用任务 run_now 必须显式拒绝并说明原因: %v", err)
	}
}

// TestScheduledSessionModeNormalization 钉住任务定义的**落点模式**（session_mode）：
// 词表封闭、默认 new_session、旧定义（只给 SessionID）按 continue_task 兼容，
// 以及"模式与目标会话"这一对的合法性只有一处判据。
func TestScheduledSessionModeNormalization(t *testing.T) {
	state := newSchedulerTestState(t)
	defer state.Stop()
	state.SetPromptExecutor(okPromptExecutor("done"))
	base := ScheduledTaskSpec{Name: "落点模式", Kind: ScheduledTaskPrompt, Prompt: "p", Interval: time.Hour, Enabled: true}

	created, err := state.Schedule(context.Background(), base)
	if err != nil {
		t.Fatalf("默认定义被拒: %v", err)
	}
	var fresh ScheduledTaskStatus
	for _, status := range state.Snapshot() {
		if status.ID == created.ID {
			fresh = status
		}
	}
	if fresh.SessionMode != string(dto.ScheduledSessionModeNew) || fresh.TargetSessionID != "" {
		t.Fatalf("默认模式 = %q / target %q（want new_session / 空）", fresh.SessionMode, fresh.TargetSessionID)
	}

	// 旧定义（只有 SessionID，没有 session_mode）：语义等同"继续这条会话"，
	// 归一后 TargetSessionID 必须被填上，执行面才只有一条判据。
	legacySpec := base
	legacySpec.SessionID = "sess-legacy"
	legacy, err := state.Schedule(context.Background(), legacySpec)
	if err != nil {
		t.Fatalf("旧定义被拒: %v", err)
	}
	if legacy.SessionMode != string(dto.ScheduledSessionModeContinue) || legacy.TargetSessionID != "sess-legacy" {
		t.Fatalf("旧定义归一 = %q / %q（want continue_task / sess-legacy）", legacy.SessionMode, legacy.TargetSessionID)
	}

	// continue_task + target_session_id：合法，状态带上两格。
	continueSpec := base
	continueSpec.SessionMode = string(dto.ScheduledSessionModeContinue)
	continueSpec.TargetSessionID = "sess-target"
	continued, err := state.Schedule(context.Background(), continueSpec)
	if err != nil {
		t.Fatalf("continue_task 被拒: %v", err)
	}
	if continued.SessionMode != string(dto.ScheduledSessionModeContinue) || continued.TargetSessionID != "sess-target" {
		t.Fatalf("continue_task 状态 = %q / %q", continued.SessionMode, continued.TargetSessionID)
	}

	rejected := []struct {
		name string
		spec ScheduledTaskSpec
	}{
		{"未知模式", ScheduledTaskSpec{SessionMode: "reuse"}},
		{"continue_task 缺目标会话", ScheduledTaskSpec{SessionMode: string(dto.ScheduledSessionModeContinue)}},
		{"new_session 却给了显式会话", ScheduledTaskSpec{
			SessionMode: string(dto.ScheduledSessionModeNew), SessionID: "sess-legacy",
		}},
		{"目标会话两格冲突", ScheduledTaskSpec{
			SessionMode:     string(dto.ScheduledSessionModeContinue),
			TargetSessionID: "sess-a", SessionID: "sess-b",
		}},
	}
	for _, tc := range rejected {
		t.Run(tc.name, func(t *testing.T) {
			spec := base
			spec.SessionMode = tc.spec.SessionMode
			spec.TargetSessionID = tc.spec.TargetSessionID
			spec.SessionID = tc.spec.SessionID
			if _, err := state.Schedule(context.Background(), spec); err == nil {
				t.Fatalf("非法落点被接受: %+v", spec)
			}
		})
	}
}

func TestSchedulerShutdownStopsExecution(t *testing.T) {
	state := newSchedulerTestState(t)
	if err := state.RegisterCommand(helperCommand(t, t.TempDir())); err != nil {
		t.Fatal(err)
	}
	created, err := state.Schedule(context.Background(), ScheduledTaskSpec{
		Name: "停机任务", Kind: ScheduledTaskCommand, Command: "helper",
		Interval: 30 * time.Millisecond, Enabled: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	waitForStatus(t, state, created.ID, func(status ScheduledTaskStatus) bool {
		return status.RunCount >= 1
	})
	state.Stop()
	time.Sleep(150 * time.Millisecond)
	for _, status := range state.Snapshot() {
		if status.ID == created.ID && status.RunCount > 1 {
			t.Fatalf("task kept running after shutdown: %+v", status)
		}
	}
}

func containsText(haystack, needle string) bool {
	return strings.Contains(haystack, needle)
}

// ── 周期锚点（起始时刻 / 星期几）────────────────────────────────────────
//
// 口径（2026-10-07 用户现场）：「时间可以说是一天的几点开始的周期，同样的一周
// 的星期几开始的几点开始的也可以添加限制条件；如果没明说，那么需要勾选一个
// 每个周期按当前时间」。于是周期有两个锚点口径：
//   - 给了开始时间 → 墙钟对齐：每天 09:00 / 每周一 09:00 / 每月同日 09:00；
//   - 没给开始时间 → 滚动：now + 周期，即"每个周期走当前时间"。
// 锚点算的是"严格晚于 now 的第一个锚点时刻"，所以创建的当刻不会立刻触发。

// TestNextScheduledAtAnchoredPeriods 是锚点排期的表驱动钉子。
// now 一律钉在 2026-10-07（星期三）这一天，期望值写成字面日历，
// 不用被测函数自己推出来的东西当期望。
func TestNextScheduledAtAnchoredPeriods(t *testing.T) {
	base := time.Date(2026, 10, 7, 8, 0, 0, 0, time.Local) // 星期三 08:00
	if base.Weekday() != time.Wednesday {
		t.Fatalf("基准日不是星期三：%v（日历口径变了，期望值需要重算）", base.Weekday())
	}
	at := func(spec ScheduledTaskSpec, now time.Time) time.Time { return nextScheduledAt(now, spec) }

	cases := []struct {
		name string
		now  time.Time
		spec ScheduledTaskSpec
		want time.Time
	}{
		{
			"每天 09:00：创建时还没到点，今天就跑",
			base,
			ScheduledTaskSpec{PeriodUnit: dto.PeriodDay, PeriodValue: 1, StartClock: "09:00"},
			time.Date(2026, 10, 7, 9, 0, 0, 0, time.Local),
		},
		{
			"每天 09:00：创建时已过点，顺延到明天",
			time.Date(2026, 10, 7, 10, 0, 0, 0, time.Local),
			ScheduledTaskSpec{PeriodUnit: dto.PeriodDay, PeriodValue: 1, StartClock: "09:00"},
			time.Date(2026, 10, 8, 9, 0, 0, 0, time.Local),
		},
		{
			"每 2 天 09:00：以锚点日历天为基准跳 2 天",
			time.Date(2026, 10, 7, 10, 0, 0, 0, time.Local),
			ScheduledTaskSpec{PeriodUnit: dto.PeriodDay, PeriodValue: 2, StartClock: "09:00"},
			time.Date(2026, 10, 9, 9, 0, 0, 0, time.Local),
		},
		{
			"每周一 09:00：本週一已过，取下周一的同一墙钟",
			time.Date(2026, 10, 7, 10, 0, 0, 0, time.Local),
			ScheduledTaskSpec{PeriodUnit: dto.PeriodWeek, PeriodValue: 1, StartClock: "09:00", StartWeekday: dto.WeekdayMonday},
			time.Date(2026, 10, 12, 9, 0, 0, 0, time.Local),
		},
		{
			"每周三 09:00：今天就是星期三、还没到点，今天跑",
			base,
			ScheduledTaskSpec{PeriodUnit: dto.PeriodWeek, PeriodValue: 1, StartClock: "09:00", StartWeekday: 3},
			time.Date(2026, 10, 7, 9, 0, 0, 0, time.Local),
		},
		{
			"每周三 09:00：今天已过点，顺延一周",
			time.Date(2026, 10, 7, 10, 0, 0, 0, time.Local),
			ScheduledTaskSpec{PeriodUnit: dto.PeriodWeek, PeriodValue: 1, StartClock: "09:00", StartWeekday: 3},
			time.Date(2026, 10, 14, 9, 0, 0, 0, time.Local),
		},
		{
			"每周日 09:00：星期天是 ISO 7，跨周边界要对",
			time.Date(2026, 10, 7, 10, 0, 0, 0, time.Local),
			ScheduledTaskSpec{PeriodUnit: dto.PeriodWeek, PeriodValue: 1, StartClock: "09:00", StartWeekday: dto.WeekdaySunday},
			time.Date(2026, 10, 11, 9, 0, 0, 0, time.Local),
		},
		{
			"每 2 周周一 09:00：首个锚点仍是最近的周一",
			time.Date(2026, 10, 7, 10, 0, 0, 0, time.Local),
			ScheduledTaskSpec{PeriodUnit: dto.PeriodWeek, PeriodValue: 2, StartClock: "09:00", StartWeekday: dto.WeekdayMonday},
			time.Date(2026, 10, 12, 9, 0, 0, 0, time.Local),
		},
		{
			"每周 09:00（不给星期）：按创建那一周的当天墙钟滚动",
			base,
			ScheduledTaskSpec{PeriodUnit: dto.PeriodWeek, PeriodValue: 1, StartClock: "09:00"},
			time.Date(2026, 10, 7, 9, 0, 0, 0, time.Local),
		},
		{
			"每月 09:00：本月同日还没到点，本月跑",
			base,
			ScheduledTaskSpec{PeriodUnit: dto.PeriodMonth, PeriodValue: 1, StartClock: "09:00"},
			time.Date(2026, 10, 7, 9, 0, 0, 0, time.Local),
		},
		{
			"每月 09:00：本月同日已过点，顺延到下月同日",
			time.Date(2026, 10, 7, 10, 0, 0, 0, time.Local),
			ScheduledTaskSpec{PeriodUnit: dto.PeriodMonth, PeriodValue: 1, StartClock: "09:00"},
			time.Date(2026, 11, 7, 9, 0, 0, 0, time.Local),
		},
		{
			"每月 09:00：1-31 加一月按月末钳制（复算 addCalendarMonths 的日历语义）",
			time.Date(2026, 1, 31, 10, 0, 0, 0, time.Local),
			ScheduledTaskSpec{PeriodUnit: dto.PeriodMonth, PeriodValue: 1, StartClock: "09:00"},
			time.Date(2026, 2, 28, 9, 0, 0, 0, time.Local),
		},
		{
			"没给开始时间：滚动口径（每天 = now + 24h）",
			time.Date(2026, 10, 7, 10, 0, 0, 0, time.Local),
			ScheduledTaskSpec{PeriodUnit: dto.PeriodDay, PeriodValue: 1},
			time.Date(2026, 10, 8, 10, 0, 0, 0, time.Local),
		},
		{
			"没给开始时间：滚动口径（每周 = now + 7 天，同墙钟）",
			time.Date(2026, 10, 7, 10, 0, 0, 0, time.Local),
			ScheduledTaskSpec{PeriodUnit: dto.PeriodWeek, PeriodValue: 1},
			time.Date(2026, 10, 14, 10, 0, 0, 0, time.Local),
		},
		{
			"每分钟：now + 1 分钟（子日周期不接受锚点）",
			time.Date(2026, 10, 7, 10, 0, 0, 0, time.Local),
			ScheduledTaskSpec{PeriodUnit: dto.PeriodMinute, PeriodValue: 1},
			time.Date(2026, 10, 7, 10, 1, 0, 0, time.Local),
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := at(tc.spec, tc.now)
			if !got.Equal(tc.want) {
				t.Fatalf("nextScheduledAt = %v, want %v（差 %v）", got, tc.want, got.Sub(tc.want))
			}
		})
	}
}

// TestScheduledAnchorContractValidation 钉住锚点与周期单位的搭配：
// 子日周期不收锚点、固定间隔不收锚点、星期只归周周期、星期必须配 HH:MM、
// HH:MM 必须真的是 HH:MM。
//
// 反面写法（"忽略不认识的就当没给"）在这里是**故意拒绝**：静默吞掉锚点会让
// 「每天 09:00」悄悄退化成「创建时刻起每 24 小时」，用户看不到任何提示。
func TestScheduledAnchorContractValidation(t *testing.T) {
	state := newSchedulerTestState(t)
	defer state.Stop()
	state.SetPromptExecutor(okPromptExecutor("ok"))

	base := ScheduledTaskSpec{Name: "锚点", Kind: ScheduledTaskPrompt, Prompt: "巡检", PeriodValue: 1, Enabled: true}
	rejected := []struct {
		name string
		spec ScheduledTaskSpec
	}{
		{"子日周期不给锚点", ScheduledTaskSpec{PeriodUnit: dto.PeriodDay, StartWeekday: dto.WeekdayMonday}},
		{"小时周期不给开始时间", ScheduledTaskSpec{PeriodUnit: dto.PeriodHour, StartClock: "09:00"}},
		{"分钟周期不给开始时间", ScheduledTaskSpec{PeriodUnit: dto.PeriodMinute, StartClock: "09:00"}},
		{"固定间隔不给开始时间", ScheduledTaskSpec{StartClock: "09:00"}},
		{"固定间隔不给星期", ScheduledTaskSpec{StartWeekday: dto.WeekdayMonday}},
		{"星期只归周周期（天）", ScheduledTaskSpec{PeriodUnit: dto.PeriodDay, StartClock: "09:00", StartWeekday: 1}},
		{"星期只归周周期（月）", ScheduledTaskSpec{PeriodUnit: dto.PeriodMonth, StartClock: "09:00", StartWeekday: 1}},
		{"给了星期却没给开始时间", ScheduledTaskSpec{PeriodUnit: dto.PeriodWeek, StartWeekday: 1}},
		{"星期越界", ScheduledTaskSpec{PeriodUnit: dto.PeriodWeek, StartClock: "09:00", StartWeekday: 8}},
		{"开始时间不是时刻", ScheduledTaskSpec{PeriodUnit: dto.PeriodDay, StartClock: "9点半"}},
		{"开始时间小时越界", ScheduledTaskSpec{PeriodUnit: dto.PeriodDay, StartClock: "25:00"}},
		{"开始时间分钟越界", ScheduledTaskSpec{PeriodUnit: dto.PeriodDay, StartClock: "09:60"}},
		{"开始时间带秒", ScheduledTaskSpec{PeriodUnit: dto.PeriodDay, StartClock: "09:00:00"}},
		{"一次性任务不给锚点", ScheduledTaskSpec{RunAt: time.Now().Add(time.Hour), StartClock: "09:00"}},
		{"一次性任务不给星期", ScheduledTaskSpec{RunAt: time.Now().Add(time.Hour), StartWeekday: dto.WeekdayMonday}},
	}
	for _, tc := range rejected {
		t.Run(tc.name, func(t *testing.T) {
			spec := base
			spec.PeriodUnit, spec.StartClock, spec.StartWeekday = tc.spec.PeriodUnit, tc.spec.StartClock, tc.spec.StartWeekday
			spec.RunAt = tc.spec.RunAt
			created, err := state.Schedule(context.Background(), spec)
			if err == nil {
				t.Fatalf("锚点搭配非法却排上了期：%+v（next=%v）", tc.spec, created.NextRunAt)
			}
		})
	}
}

// TestScheduledAnchoredTaskCarriesAnchor 钉住锚点真的进了状态快照：面板要按
// start_clock / start_weekday 显示「每 1 周 周一 09:00」这一行。
func TestScheduledAnchoredTaskCarriesAnchor(t *testing.T) {
	state := newSchedulerTestState(t)
	defer state.Stop()
	state.SetPromptExecutor(okPromptExecutor("ok"))

	created, err := state.Schedule(context.Background(), ScheduledTaskSpec{
		Name: "周一巡检", Kind: ScheduledTaskPrompt, Prompt: "巡检",
		PeriodUnit: dto.PeriodWeek, PeriodValue: 1, StartClock: "09:00", StartWeekday: dto.WeekdayMonday,
		Enabled: true,
	})
	if err != nil {
		t.Fatalf("周锚点任务被拒：%v", err)
	}
	if created.StartClock != "09:00" || created.StartWeekday != dto.WeekdayMonday {
		t.Fatalf("锚点没进状态快照：%+v", created)
	}
	if created.NextRunAt.Hour() != 9 || created.NextRunAt.Minute() != 0 {
		t.Fatalf("首个触发点没有落在 09:00：%v", created.NextRunAt)
	}
	if created.NextRunAt.Weekday() != time.Monday {
		t.Fatalf("首个触发点不是周一：%v", created.NextRunAt)
	}
	snapshot := state.Snapshot()
	if len(snapshot) != 1 || snapshot[0].StartClock != "09:00" || snapshot[0].StartWeekday != dto.WeekdayMonday {
		t.Fatalf("快照丢了锚点：%+v", snapshot)
	}

	// 宽松输入归一：`9:00` 与 `09:00` 在快照里只有一种写法。
	loose, err := state.Schedule(context.Background(), ScheduledTaskSpec{
		Name: "短横写法", Kind: ScheduledTaskPrompt, Prompt: "巡检",
		PeriodUnit: dto.PeriodDay, PeriodValue: 1, StartClock: "9:05", Enabled: true,
	})
	if err != nil {
		t.Fatalf("`9:05` 应当被接受（time.Parse 收紧放）：%v", err)
	}
	if loose.StartClock != "09:05" {
		t.Fatalf("锚点没有归一成 HH:MM：%q", loose.StartClock)
	}
}

// TestScheduledTaskRunParamsNormalization 钉住"执行参数"（思考强度 / 循环次数）在
// **契约层**的口径：
//
//   - 空 / 0 = **未声明**：调度器这一域**不落默认值**——默认来自 effort 档位表
//     （application/prompt 的默认档位读数），而档位表不属于这一域。装配层在创建/编辑
//     时把默认填进定义，冷启动读回的老记录由装配层在触发时按同一份判据兜底；
//   - 声明的值归一（去空白 + 大小写）后进定义与快照（面板数据源）；
//   - 未识别的强度（含账号配置侧的 "session"）、负的循环次数 **显式拒绝**——不静默
//     降级成默认值，那正是"面板说 low、实际按 high 跑"的形状。
func TestScheduledTaskRunParamsNormalization(t *testing.T) {
	state := newSchedulerTestState(t)
	defer state.Stop()
	state.SetPromptExecutor(okPromptExecutor("ok"))

	// 空 = 未声明：定义与快照都留空/0，由装配层落默认。
	bare, err := state.Schedule(context.Background(), ScheduledTaskSpec{
		Name: "未声明", Kind: ScheduledTaskPrompt, Prompt: "P", Interval: time.Hour, Enabled: true,
	})
	if err != nil {
		t.Fatalf("Schedule: %v", err)
	}
	if bare.ReasoningEffort != "" || bare.LoopLimit != 0 {
		t.Fatalf("未声明的执行参数不该由调度器落默认值：(%q, %d)", bare.ReasoningEffort, bare.LoopLimit)
	}

	// 声明了：归一后进定义与快照（面板数据源）。
	declared, err := state.Update(context.Background(), bare.ID, ScheduledTaskSpec{
		Name: "带参数", Kind: ScheduledTaskPrompt, Prompt: "P", Interval: time.Hour, Enabled: true,
		ReasoningEffort: " HIGH ", LoopLimit: 48,
	})
	if err != nil {
		t.Fatalf("Update: %v", err)
	}
	if declared.ReasoningEffort != dto.ReasoningEffortHigh || declared.LoopLimit != 48 {
		t.Fatalf("声明的执行参数没有归一进快照：(%q, %d)", declared.ReasoningEffort, declared.LoopLimit)
	}
	if got := state.Snapshot()[0]; got.ReasoningEffort != dto.ReasoningEffortHigh || got.LoopLimit != 48 {
		t.Fatalf("快照没有带上执行参数：(%q, %d)", got.ReasoningEffort, got.LoopLimit)
	}

	for _, tc := range []struct {
		name string
		spec ScheduledTaskSpec
	}{
		{"未识别的思考强度", ScheduledTaskSpec{ReasoningEffort: "ludicrous"}},
		{"跟随会话不是一条任务参数", ScheduledTaskSpec{ReasoningEffort: dto.ReasoningEffortSession}},
		{"循环次数为负", ScheduledTaskSpec{LoopLimit: -1}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			spec := ScheduledTaskSpec{
				Name: "非法执行参数", Kind: ScheduledTaskPrompt, Prompt: "P", Interval: time.Hour, Enabled: true,
				ReasoningEffort: tc.spec.ReasoningEffort, LoopLimit: tc.spec.LoopLimit,
			}
			if _, err := state.Schedule(context.Background(), spec); err == nil {
				t.Fatalf("非法执行参数被接受：%+v", spec)
			}
		})
	}
}
