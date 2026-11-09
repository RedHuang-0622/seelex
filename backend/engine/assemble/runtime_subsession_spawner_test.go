package assemble

// runtime_subsession_spawner_test.go — 钉住 RunWorker 的**两条分支**（M1 端口）与委派分支的
// **结果折回**（阶段 4）：
//
//	spawner == nil → 走原来那条进程内路径（一字不改）；
//	spawner != nil → 委派给端口（调用 Spawn、等退出、按端口上那份回读如实回报）。
//
// 用**假 spawner**，一个进程都不真起：这一层的工作是"要不要委派、委派时带什么事实、
// 委派完怎么把子写的那份结果折回父回合"，不是"进程怎么起、记录怎么读"
// （那是装配层的事，见 boot/subsession_spawn.go 与 boot/subsession_readback.go）。
//
// 但"盘上那份记录"用的是**真 store**（`storeworkunit.NewSessionStore` + 临时根）：
// 写进去再读回来当期望值，父回合交出来的每一格都拿它比——不是另编一份"应该是这样"。

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/RedHuang-0622/Seele/jobs"
	"github.com/RedHuang-0622/seelex/backend/multiagent/teamwork"
	"github.com/RedHuang-0622/seelex/backend/workunit"
	storeworkunit "github.com/RedHuang-0622/seelex/store/workunit"
)

// fakeSubsessionProcess 是假子进程句柄：Wait 立刻返回预置终态，Kill 只记次数。
type fakeSubsessionProcess struct {
	owner   *fakeSubsessionSpawner
	pid     int
	exit    workunit.SubsessionExit
	waitN   int
	killN   int
	killErr error
}

func (p *fakeSubsessionProcess) PID() int { return p.pid }

func (p *fakeSubsessionProcess) Wait() workunit.SubsessionExit {
	if p.owner != nil {
		p.owner.mu.Lock()
		p.waitN++
		p.owner.mu.Unlock()
	}
	exit := p.exit
	if exit.PID == 0 {
		exit.PID = p.pid
	}
	return exit
}

func (p *fakeSubsessionProcess) Kill(reason string) error {
	if p.owner != nil {
		p.owner.mu.Lock()
		p.killN++
		p.owner.mu.Unlock()
	}
	return p.killErr
}

// fakeSubsessionScene 复刻 boot 那套"四类现场"的最小形状（这里只需要它有个 String()）。
type fakeSubsessionScene int

const (
	fakeSceneTerminal fakeSubsessionScene = iota + 1
	fakeSceneStoreFailure
	fakeSceneUnwired
)

func (s fakeSubsessionScene) String() string {
	switch s {
	case fakeSceneTerminal:
		return "子已收口"
	case fakeSceneStoreFailure:
		return "存储故障（环境）"
	case fakeSceneUnwired:
		return "回读未接线"
	}
	return "未知现场"
}

// fakeSubsessionReadback 是 boot `subsessionReadback` 的**同形替身**（字段名逐个对齐）。
//
// 父侧是按**字段名**读它的（boot 的类型未导出，包外既写不出同签名接口也点不出字段，
// 见 runtime_subsession_spawner.go 的 readSubsessionResult），所以替身必须对齐字段名；
// 字段名一旦漂移，用例会以 `ErrSubsessionReadbackUnavailable` 的形式立刻红——那正是
// 想要的信号（形状变了要人看一眼），不是"改成不出声"。
type fakeSubsessionReadback = workunit.SubsessionReadback

// fakeSubsessionSpawner 记录每一次 Spawn 与每一条回读查询，不真起进程。
type fakeSubsessionSpawner struct {
	mu            sync.Mutex
	requests      []workunit.SubsessionSpawnRequest
	readbackCalls []string
	process       *fakeSubsessionProcess
	spawnErr      error
	// readback + hasReadback 是"子退出后端口上读到的那一份"：false = 端口上还没有结果。
	readback    fakeSubsessionReadback
	hasReadback bool
}

func (s *fakeSubsessionSpawner) Spawn(_ context.Context, req workunit.SubsessionSpawnRequest) (workunit.SubsessionProcess, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.requests = append(s.requests, req)
	if s.spawnErr != nil {
		return nil, s.spawnErr
	}
	if s.process == nil {
		s.process = &fakeSubsessionProcess{owner: s, pid: 4321, exit: workunit.SubsessionExit{ExitCode: 0}}
	}
	return s.process, nil
}

// ReadbackOf 是端口上"读子进程那份结果"的入口（与 boot 的同名同形）。
func (s *fakeSubsessionSpawner) ReadbackOf(subID string) (workunit.SubsessionReadback, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.readbackCalls = append(s.readbackCalls, subID)
	if !s.hasReadback {
		return workunit.SubsessionReadback{}, false
	}
	return s.readback, true
}

func (s *fakeSubsessionSpawner) calls() []workunit.SubsessionSpawnRequest {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]workunit.SubsessionSpawnRequest(nil), s.requests...)
}

func (s *fakeSubsessionSpawner) readbacks() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.readbackCalls...)
}

// spawnOnlySubsessionSpawner 是"只做到 Spawn"的端口：进程起得来，但**交不出正文**
// （没有回读入口）。这条分支仍然必须显式失败，且失败结论是可判定的。
type spawnOnlySubsessionSpawner struct{}

func (spawnOnlySubsessionSpawner) Spawn(context.Context, workunit.SubsessionSpawnRequest) (workunit.SubsessionProcess, error) {
	return &fakeSubsessionProcess{pid: 2468, exit: workunit.SubsessionExit{PID: 2468, ExitCode: 0}}, nil
}

func (spawnOnlySubsessionSpawner) ReadbackOf(string) (workunit.SubsessionReadback, bool) {
	return workunit.SubsessionReadback{}, false
}

// readbackSessionRoots 是会话存储路径端口的最小实现（用例拿一个临时目录当主会话根）。
type readbackSessionRoots struct {
	projectID string
	root      string
}

func (r readbackSessionRoots) CurrentProjectID() string { return r.projectID }

func (r readbackSessionRoots) WithSessionRoot(_, _ string, fn func(root string) error) error {
	return fn(r.root)
}

// onDiskSubsessionRecord 把一条记录写进**真 store** 再读回来：用例里"盘上那份"就是它。
//
// 写→读回来的那一份（而不是 Save 的入参）才是期望值：父回合要交的正是盘上那份，
// 中间经过一次序列化往返，逐字一致才算数。
func onDiskSubsessionRecord(t *testing.T, record storeworkunit.Record) storeworkunit.Record {
	t.Helper()
	store := storeworkunit.NewSessionStore(readbackSessionRoots{projectID: "proj-readback", root: t.TempDir()})
	if err := store.Save("proj-readback", "ws-main", record); err != nil {
		t.Fatalf("盘上那份记录写不进去（用例前置失败）：%v", err)
	}
	loaded, err := store.Load("proj-readback", "ws-main", record.SessionID)
	if err != nil {
		t.Fatalf("盘上那份记录读不回来（用例前置失败）：%v", err)
	}
	return loaded
}

// workerRequestForSpawner 是一份"够委派用"的作业载荷（字段值都能在请求里原样核对）。
func workerRequestForSpawner() teamwork.WorkerRequest {
	return teamwork.WorkerRequest{
		MainSessionID:    "ws-main",
		TeamID:           "g-1",
		Role:             "arch",
		RoleSessionID:    "ws-main-g-1-arch",
		WorkItemID:       "wi-m1-port",
		Worktree:         `C:\tmp\seelex\arch-wi-m1-port`,
		ToolsPolicy:      "read_write",
		PermissionGroups: map[string]uint8{"shell": 2},
		Plugins:          []string{"default"},
		SystemPrompt:     "你是架构",
		Goal:             "立端口",
	}
}

// nilSink 是 jobs.Sink 的最小实现。
type nilSink struct{ notes []string }

func (s *nilSink) Note(text string)                { s.notes = append(s.notes, text) }
func (s *nilSink) SignalBytes()                    {}
func (s *nilSink) Exit(code int)                   {}
func (s *nilSink) Complete(_ jobs.State, _ string) {}

var _ jobs.Sink = (*nilSink)(nil)

// TestRunWorkerWithoutSpawnerKeepsInProcessPath 钉**nil 分支**：没有 spawner 时，
// RunWorker 仍然走原来那条进程内路径（证据 = 进程内执行原语自己的错误文案）。
//
// 空 RoleSessionID 让进程内路径在"开角色会话之前"就显式失败：那条错误只可能来自
// runRoleRound，所以拿到它 = 这条请求真的进了进程内路径，而不是被委派分支吃掉。
func TestRunWorkerWithoutSpawnerKeepsInProcessPath(t *testing.T) {
	runtime := newTestRuntime(t)
	request := workerRequestForSpawner()
	request.RoleSessionID = ""
	sink := &nilSink{}

	err := runtime.RunWorker(context.Background(), request, sink)
	if err == nil {
		t.Fatal("进程内路径在缺角色会话时必须报错（这条用例靠它的错误文案判分支）")
	}
	if !strings.Contains(err.Error(), "角色会话 ID 是必填项") {
		t.Fatalf("nil 分支应当走进程内执行原语（runRoleRound），实际错误：%v", err)
	}
	if errors.Is(err, ErrSubsessionReadbackUnavailable) {
		t.Fatalf("没有 spawner 却报了委派分支的结论：%v", err)
	}
	if runtime.currentSubsessionSpawner() != nil {
		t.Fatal("未注入时端口必须保持 nil")
	}
}

// TestRunWorkerWithSpawnerDelegates 钉**非 nil 分支**：装了就调用 Spawn（带全事实），
// 等它退出，然后按端口上那份回读把结果折回父回合——子写的是成功，父回合就是成功。
func TestRunWorkerWithSpawnerDelegates(t *testing.T) {
	runtime := newTestRuntime(t)
	mainRoot := t.TempDir()
	if err := runtime.BindProjectRoot(mainRoot); err != nil {
		t.Fatalf("BindProjectRoot: %v", err)
	}
	onDisk := onDiskSubsessionRecord(t, storeworkunit.Record{
		SchemaVersion: storeworkunit.SchemaVersion,
		SessionID:     "arch-wi-m1-port",
		MainSessionID: "ws-main",
		Status:        "done",
		Summary:       "端口立完了",
		EndedAt:       time.Date(2026, 5, 1, 10, 0, 0, 0, time.UTC),
		UpdatedAt:     time.Date(2026, 5, 1, 10, 0, 0, 0, time.UTC),
	})
	spawner := &fakeSubsessionSpawner{hasReadback: true, readback: fakeSubsessionReadback{
		SubID: "arch-wi-m1-port", Scene: fakeSceneTerminal.String(), Status: onDisk.Status, Summary: onDisk.Summary, ErrorText: onDisk.Error, EndedAt: onDisk.EndedAt,
	}}
	runtime.WithSubsessionSpawner(spawner)

	err := runtime.RunWorker(context.Background(), workerRequestForSpawner(), &nilSink{})
	if err != nil {
		t.Fatalf("子正常收口时父回合必须成功（不许把子写下的成功当成失败）：%v", err)
	}

	calls := spawner.calls()
	if len(calls) != 1 {
		t.Fatalf("spawner 应当被调用恰好一次，实际 %d 次", len(calls))
	}
	got := calls[0]
	if got.ParentSessionID != "ws-main" {
		t.Errorf("ParentSessionID = %q，想要 ws-main", got.ParentSessionID)
	}
	if got.SubSessionID != "arch-wi-m1-port" {
		t.Errorf("SubSessionID = %q，想要既有约定 <role>-<itemID> = arch-wi-m1-port", got.SubSessionID)
	}
	if got.Kind != workunit.KindTeammate {
		t.Errorf("Kind = %q，想要 teammate", got.Kind)
	}
	if got.RoleName != "arch" || got.WorkItemID != "wi-m1-port" {
		t.Errorf("角色/工作项没有原样带过去：%+v", got)
	}
	if got.Member.RoleName != "arch" || got.Member.ToolsPolicy != "read_write" || got.Member.Plugins == nil {
		t.Errorf("成员行（权限/插件/提示词）没有随请求带过去：%+v", got.Member)
	}
	if !strings.EqualFold(filepath.Clean(got.Worktree), filepath.Clean(mainRoot)) {
		t.Errorf("Worktree = %q，想要主会话项目根 %q（请求里的值是指派名口径，不能原样当绝对路径）",
			got.Worktree, mainRoot)
	}
	if spawner.process.waitN != 1 {
		t.Errorf("委派后必须 Wait 一次收尸，实际 %d 次", spawner.process.waitN)
	}
	if len(spawner.requests) == 1 && spawner.process.pid == 0 {
		t.Error("进程句柄的 PID 丢了")
	}
	// 回读只经端口那一个入口，键与子写记录的是同一个（`<role>-<itemID>`）。
	if readbacks := spawner.readbacks(); len(readbacks) != 1 || readbacks[0] != onDisk.SessionID {
		t.Errorf("父侧回读必须用子写记录的那个键（%q）恰好读一次，实际 %v", onDisk.SessionID, readbacks)
	}
}

// TestRunWorkerDelegatedFoldsChildRecordVerbatim 是阶段 4 的**逐字一致**判据：
// 子正常收口时，父回合拿到的那四格（Status/Summary/Error/EndedAt）与盘上那份记录
// 一个字节都不许差——不重算 Summary、不补正文、不换行。
func TestRunWorkerDelegatedFoldsChildRecordVerbatim(t *testing.T) {
	onDisk := onDiskSubsessionRecord(t, storeworkunit.Record{
		SchemaVersion: storeworkunit.SchemaVersion,
		SessionID:     "arch-wi-m1-port",
		MainSessionID: "ws-main",
		Status:        "done",
		Summary:       "立完端口：\n  - Spawn 一句\n  - ReadbackOf 一句\n",
		EndedAt:       time.Date(2026, 5, 2, 3, 4, 5, 123456789, time.UTC),
		UpdatedAt:     time.Date(2026, 5, 2, 3, 4, 5, 123456789, time.UTC),
	})
	newSpawner := func() *fakeSubsessionSpawner {
		return &fakeSubsessionSpawner{hasReadback: true, readback: fakeSubsessionReadback{
			SubID: onDisk.SessionID, Scene: fakeSceneTerminal.String(), Status: onDisk.Status, Summary: onDisk.Summary, ErrorText: onDisk.Error, EndedAt: onDisk.EndedAt,
		}}
	}

	t.Run("父回合结果四格", func(t *testing.T) {
		runtime := newTestRuntime(t)
		result, err := runtime.delegateWorkerSubsession(context.Background(), newSpawner(), workerRequestForSpawner(), "ws-main")
		if err != nil {
			t.Fatalf("子正常收口时委派必须交回结果：%v", err)
		}
		t.Logf("盘上那份：status=%q summary=%q error=%q ended_at=%s",
			onDisk.Status, onDisk.Summary, onDisk.Error, onDisk.EndedAt.Format(time.RFC3339Nano))
		t.Logf("父回合拿到：status=%q summary=%q error=%q ended_at=%s",
			result.Status, result.Summary, result.ErrorText, result.EndedAt.Format(time.RFC3339Nano))
		if result.Status != onDisk.Status {
			t.Errorf("Status = %q，盘上是 %q（父回合不许重判状态）", result.Status, onDisk.Status)
		}
		if result.Summary != onDisk.Summary {
			t.Errorf("Summary = %q，盘上是 %q（父回合不许改写/补全/重算正文）", result.Summary, onDisk.Summary)
		}
		if result.ErrorText != onDisk.Error {
			t.Errorf("Error = %q，盘上是 %q", result.ErrorText, onDisk.Error)
		}
		if !result.EndedAt.Equal(onDisk.EndedAt) {
			t.Errorf("EndedAt = %s，盘上是 %s", result.EndedAt, onDisk.EndedAt)
		}
		if result.SubSessionID != onDisk.SessionID {
			t.Errorf("SubSessionID = %q，盘上是 %q", result.SubSessionID, onDisk.SessionID)
		}
	})

	t.Run("父回合的正文出口", func(t *testing.T) {
		runtime := newTestRuntime(t)
		runtime.WithSubsessionSpawner(newSpawner())
		outputPath := filepath.Join(t.TempDir(), "arch-wi-m1-port.md")
		request := workerRequestForSpawner()
		request.OutputPath = outputPath
		sink := &nilSink{}
		if err := runtime.RunWorker(context.Background(), request, sink); err != nil {
			t.Fatalf("子正常收口时父回合必须成功：%v", err)
		}
		body, readErr := os.ReadFile(outputPath)
		if readErr != nil {
			t.Fatalf("父回合必须把子写下的正文落进产品输出文件：%v", readErr)
		}
		t.Logf("盘上那份 summary=%q", onDisk.Summary)
		t.Logf("父回合写出的正文  =%q", string(body))
		if string(body) != onDisk.Summary {
			t.Fatalf("输出文件正文必须与盘上那份 Summary 逐字一致：%q != %q", string(body), onDisk.Summary)
		}
		if len(sink.notes) != 0 {
			t.Errorf("有产品输出文件时正文归文件，不该再往 sink 回显：%v", sink.notes)
		}
	})

	t.Run("没有输出文件时落到 sink", func(t *testing.T) {
		runtime := newTestRuntime(t)
		runtime.WithSubsessionSpawner(newSpawner())
		sink := &nilSink{}
		if err := runtime.RunWorker(context.Background(), workerRequestForSpawner(), sink); err != nil {
			t.Fatalf("子正常收口时父回合必须成功：%v", err)
		}
		if len(sink.notes) != 1 {
			t.Fatalf("没有输出文件时正文应当回显一次，实际 %d 次：%v", len(sink.notes), sink.notes)
		}
		if sink.notes[0] != strings.TrimSpace(onDisk.Summary)+"\n" {
			t.Errorf("sink 回显 = %q，想要盘上那份 Summary（首尾空白按回显格式修整）+ 一个换行", sink.notes[0])
		}
	})
}

// TestRunWorkerDelegatedChildFailureIsNotSuccess 钉**失败面不许裦成成功**：
// 子把这一轮记为 failed，父回合必须也是失败，并且带的就是子写的那句 Error（逐字）。
func TestRunWorkerDelegatedChildFailureIsNotSuccess(t *testing.T) {
	onDisk := onDiskSubsessionRecord(t, storeworkunit.Record{
		SchemaVersion: storeworkunit.SchemaVersion,
		SessionID:     "arch-wi-m1-port",
		MainSessionID: "ws-main",
		Status:        "failed",
		Summary:       "跑到一半",
		Error:         "子进程在写出收口前退出(exit=3)",
		EndedAt:       time.Date(2026, 5, 3, 1, 2, 3, 0, time.UTC),
		UpdatedAt:     time.Date(2026, 5, 3, 1, 2, 3, 0, time.UTC),
	})
	runtime := newTestRuntime(t)
	spawner := &fakeSubsessionSpawner{
		hasReadback: true,
		process:     &fakeSubsessionProcess{pid: 999, exit: workunit.SubsessionExit{PID: 999, ExitCode: 3}},
		readback: fakeSubsessionReadback{
			SubID: onDisk.SessionID, Scene: fakeSceneTerminal.String(), Status: onDisk.Status, Summary: onDisk.Summary, ErrorText: onDisk.Error, EndedAt: onDisk.EndedAt,
		},
	}
	runtime.WithSubsessionSpawner(spawner)
	outputPath := filepath.Join(t.TempDir(), "arch-wi-m1-port.md")
	request := workerRequestForSpawner()
	request.OutputPath = outputPath

	err := runtime.RunWorker(context.Background(), request, &nilSink{})
	if err == nil {
		t.Fatal("子记为 failed 时父回合必须是失败（裦成成功就是把失败写进账本当成功）")
	}
	var failure *subsessionFailure
	if !errors.As(err, &failure) {
		t.Fatalf("父回合应当拿到子那条记录的失败面（*subsessionFailure），实际：%T %v", err, err)
	}
	t.Logf("盘上那份：status=%q error=%q", onDisk.Status, onDisk.Error)
	t.Logf("父回合拿到：status=%q error=%q exit=%d", failure.Status, failure.ErrorText, failure.ExitCode)
	if failure.Status != onDisk.Status {
		t.Errorf("父回合 status = %q，盘上是 %q", failure.Status, onDisk.Status)
	}
	if strings.TrimSpace(failure.ErrorText) == "" {
		t.Fatal("失败必须带原因：子写的 Error 不能丢")
	}
	if failure.ErrorText != onDisk.Error {
		t.Errorf("父回合 error = %q，盘上是 %q（不许改写子写的失败原因）", failure.ErrorText, onDisk.Error)
	}
	if !strings.Contains(err.Error(), "exit=3") {
		t.Errorf("失败结论里必须能看见退出码（那是子进程为什么死的唯一一格），实际：%v", err)
	}
	// 失败正文也得落进产品输出文件：不写就等于"这一轮出过错"在正文里没有痕迹。
	body, readErr := os.ReadFile(outputPath)
	if readErr != nil {
		t.Fatalf("失败回合的正文没有被写出：%v", readErr)
	}
	if !strings.Contains(string(body), onDisk.Error) {
		t.Errorf("输出文件正文 = %q，必须带上子写的失败原因", string(body))
	}
}

// TestRunWorkerDelegatedReadbackEnvFailure 钉**回读本身失败**这一面：环境故障（存储读不动、
// 坐标缺一格、端口没有入口）时父回合必须显式失败并带原因——既不当成功，也不冒充"子失败了"。
func TestRunWorkerDelegatedReadbackEnvFailure(t *testing.T) {
	t.Run("回读报环境故障", func(t *testing.T) {
		runtime := newTestRuntime(t)
		spawner := &fakeSubsessionSpawner{hasReadback: true, readback: fakeSubsessionReadback{
			SubID: "arch-wi-m1-port", Scene: fakeSceneStoreFailure.String(),
			ReadErr: errors.New("子会话记录读不动（环境故障，不是子没写）"),
		}}
		runtime.WithSubsessionSpawner(spawner)
		outputPath := filepath.Join(t.TempDir(), "arch-wi-m1-port.md")
		request := workerRequestForSpawner()
		request.OutputPath = outputPath

		err := runtime.RunWorker(context.Background(), request, &nilSink{})
		if err == nil {
			t.Fatal("回读环境故障必须让父回合显式失败（不许当成功）")
		}
		if !strings.Contains(err.Error(), "结果回读失败") || !strings.Contains(err.Error(), "环境故障") {
			t.Fatalf("失败原因必须说清是回读坏了（不是子没干活），实际：%v", err)
		}
		var failure *subsessionFailure
		if errors.As(err, &failure) {
			t.Fatalf("回读失败不是「子记为失败」，不许混成同一个结论：%v", err)
		}
		body, readErr := os.ReadFile(outputPath)
		if readErr != nil {
			t.Fatalf("失败回合的正文没有被写出：%v", readErr)
		}
		if !strings.Contains(string(body), "worker 回合失败") {
			t.Errorf("输出文件正文 = %q，应当带上失败正文", string(body))
		}
	})

	t.Run("端口没有回读入口", func(t *testing.T) {
		runtime := newTestRuntime(t)
		runtime.WithSubsessionSpawner(spawnOnlySubsessionSpawner{})

		err := runtime.RunWorker(context.Background(), workerRequestForSpawner(), &nilSink{})
		if err == nil {
			t.Fatal("端口交不出正文时父回合必须显式失败")
		}
		if !errors.Is(err, ErrSubsessionReadbackUnavailable) {
			t.Fatalf("缺回读入口应当命中 ErrSubsessionReadbackUnavailable，实际：%v", err)
		}
		if !strings.Contains(err.Error(), "ReadbackOf") {
			t.Errorf("失败原因必须指到缺的那一格（ReadbackOf），实际：%v", err)
		}
	})

	t.Run("端口上没有那条结果", func(t *testing.T) {
		runtime := newTestRuntime(t)
		runtime.WithSubsessionSpawner(&fakeSubsessionSpawner{})

		err := runtime.RunWorker(context.Background(), workerRequestForSpawner(), &nilSink{})
		if err == nil {
			t.Fatal("子退出却读不到结果时父回合必须显式失败")
		}
		if !errors.Is(err, ErrSubsessionReadbackUnavailable) {
			t.Fatalf("读不到结果应当命中 ErrSubsessionReadbackUnavailable，实际：%v", err)
		}
	})
}

// TestRunWorkerSpawnerFailureSurfaces 证明委派分支的**失败面**不会被吞成成功：
// 起不来、非零退出各自交回原文，且都不冒用"回读入口缺一格"那一格。
func TestRunWorkerSpawnerFailureSurfaces(t *testing.T) {
	t.Run("起不来", func(t *testing.T) {
		runtime := newTestRuntime(t)
		spawner := &fakeSubsessionSpawner{spawnErr: errors.New("可执行文件不存在")}
		runtime.WithSubsessionSpawner(spawner)
		err := runtime.RunWorker(context.Background(), workerRequestForSpawner(), &nilSink{})
		if err == nil || !strings.Contains(err.Error(), "可执行文件不存在") {
			t.Fatalf("起进程失败必须带上原文，实际：%v", err)
		}
		if errors.Is(err, ErrSubsessionReadbackUnavailable) {
			t.Fatalf("起不来的进程不许报成「跑完了但读不回来」：%v", err)
		}
		if readbacks := spawner.readbacks(); len(readbacks) != 0 {
			t.Errorf("进程都没起来，不该去读结果：%v", readbacks)
		}
	})

	t.Run("非零退出", func(t *testing.T) {
		onDisk := onDiskSubsessionRecord(t, storeworkunit.Record{
			SchemaVersion: storeworkunit.SchemaVersion,
			SessionID:     "arch-wi-m1-port",
			MainSessionID: "ws-main",
			Status:        "failed",
			Error:         "子进程在写出收口前退出(exit=3)",
			EndedAt:       time.Date(2026, 5, 4, 0, 0, 0, 0, time.UTC),
			UpdatedAt:     time.Date(2026, 5, 4, 0, 0, 0, 0, time.UTC),
		})
		runtime := newTestRuntime(t)
		spawner := &fakeSubsessionSpawner{
			hasReadback: true,
			process:     &fakeSubsessionProcess{pid: 999, exit: workunit.SubsessionExit{PID: 999, ExitCode: 3}},
			readback:    fakeSubsessionReadback{SubID: onDisk.SessionID, Scene: fakeSceneTerminal.String(), Status: onDisk.Status, Summary: onDisk.Summary, ErrorText: onDisk.Error, EndedAt: onDisk.EndedAt},
		}
		runtime.WithSubsessionSpawner(spawner)
		err := runtime.RunWorker(context.Background(), workerRequestForSpawner(), &nilSink{})
		if err == nil || !strings.Contains(err.Error(), "exit=3") {
			t.Fatalf("非零退出必须带上退出码，实际：%v", err)
		}
		if errors.Is(err, ErrSubsessionReadbackUnavailable) {
			t.Fatalf("非零退出不是「端口交不出正文」，不许混成同一个结论：%v", err)
		}
	})
}

// TestRunWorkerDialogueRoundStaysInProcess 钉**对话轮次的例外**：team_message 那一轮
// 的返回值就是答复本身，必须在同一次调用里交回；子进程那条路只在作业收口时折回结果，
// 答复型回合没有那个落点，委派出去等于把"员工没回话"当成答复（静默回空）。
func TestRunWorkerDialogueRoundStaysInProcess(t *testing.T) {
	runtime := newTestRuntime(t)
	spawner := &fakeSubsessionSpawner{}
	runtime.WithSubsessionSpawner(spawner)

	request := workerRequestForSpawner()
	request.DialogueOnly = true
	request.RoleSessionID = "" // 让进程内路径在开角色会话前显式失败（判分支用）

	err := runtime.RunWorker(context.Background(), request, &nilSink{})
	if err == nil || !strings.Contains(err.Error(), "角色会话 ID 是必填项") {
		t.Fatalf("对话轮次必须留在进程内（runRoleRound 的错误），实际：%v", err)
	}
	if calls := spawner.calls(); len(calls) != 0 {
		t.Fatalf("对话轮次不许委派，实际 Spawn 了 %d 次", len(calls))
	}
}

// TestSubsessionIDFor 钉稳定标识的换算：Work Item 口径 = `<role>-<itemID>`（既有约定），
// 非 Work Item 口径 = 角色名（不拼出 `<role>-` 这种尾巴）。
func TestSubsessionIDFor(t *testing.T) {
	cases := []struct{ role, item, want string }{
		{"arch", "wi-m1-port", "arch-wi-m1-port"},
		{"arch", "", "arch"},
		{" arch ", " wi-2 ", "arch-wi-2"},
		{"exec", "wi/1", "exec-wi-1"},
	}
	for _, c := range cases {
		if got := subsessionIDFor(c.role, c.item); got != c.want {
			t.Errorf("subsessionIDFor(%q, %q) = %q，想要 %q", c.role, c.item, got, c.want)
		}
	}
}
