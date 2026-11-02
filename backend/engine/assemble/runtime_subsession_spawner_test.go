package assemble

// runtime_subsession_spawner_test.go — 钉住 RunWorker 的**两条分支**（M1 端口）：
//
//	spawner == nil → 走原来那条进程内路径（一字不改）；
//	spawner != nil → 委派给端口（调用 Spawn、等退出、如实回报"结果回读未接线"）。
//
// 用**假 spawner**，一个进程都不真起：这一层的工作是"要不要委派、委派时带什么事实、
// 委派完怎么回报"，不是"进程怎么起"（那是装配层的事，见 boot）。

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"

	"github.com/RedHuang-0622/Seele/jobs"
	"github.com/RedHuang-0622/seelex/backend/multiagent/teamwork"
	"github.com/RedHuang-0622/seelex/backend/workunit"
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

// fakeSubsessionSpawner 记录每一次 Spawn 的请求与结果，不真起进程。
type fakeSubsessionSpawner struct {
	mu       sync.Mutex
	requests []workunit.SubsessionSpawnRequest
	process  *fakeSubsessionProcess
	spawnErr error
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

func (s *fakeSubsessionSpawner) calls() []workunit.SubsessionSpawnRequest {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]workunit.SubsessionSpawnRequest(nil), s.requests...)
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

// nilSink 是 jobs.Sink 的最小实现（两条分支都不该往里写正文——委派分支根本没有正文）。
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
	if errors.Is(err, ErrSubsessionReadbackUnwired) {
		t.Fatalf("没有 spawner 却报了委派分支的结论：%v", err)
	}
	if runtime.currentSubsessionSpawner() != nil {
		t.Fatal("未注入时端口必须保持 nil")
	}
}

// TestRunWorkerWithSpawnerDelegates 钉**非 nil 分支**：装了就调用 Spawn（带全事实），
// 等它退出，并交回"结果回读未接线"的显式结论（不是 nil、不是空正文）。
func TestRunWorkerWithSpawnerDelegates(t *testing.T) {
	runtime := newTestRuntime(t)
	spawner := &fakeSubsessionSpawner{}
	runtime.WithSubsessionSpawner(spawner)

	err := runtime.RunWorker(context.Background(), workerRequestForSpawner(), &nilSink{})
	if err == nil {
		t.Fatal("委派分支在结果回读未接线时必须显式失败（返回 nil 就是伪造成功）")
	}
	if !errors.Is(err, ErrSubsessionReadbackUnwired) {
		t.Fatalf("零退出的子进程应当交回 ErrSubsessionReadbackUnwired，实际：%v", err)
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
	if got.Worktree != `C:\tmp\seelex\arch-wi-m1-port` {
		t.Errorf("Worktree = %q，想要原样透传", got.Worktree)
	}
	if spawner.process.waitN != 1 {
		t.Errorf("委派后必须 Wait 一次收尸，实际 %d 次", spawner.process.waitN)
	}
	if len(spawner.requests) == 1 && spawner.process.pid == 0 {
		t.Error("进程句柄的 PID 丢了")
	}
}

// TestRunWorkerSpawnerFailureSurfaces 证明委派分支的**失败面**不会被吞成成功：
// 起不来、非零退出各自交回原文，且都不冒用"结果回读未接线"这一格。
func TestRunWorkerSpawnerFailureSurfaces(t *testing.T) {
	t.Run("起不来", func(t *testing.T) {
		runtime := newTestRuntime(t)
		spawner := &fakeSubsessionSpawner{spawnErr: errors.New("可执行文件不存在")}
		runtime.WithSubsessionSpawner(spawner)
		err := runtime.RunWorker(context.Background(), workerRequestForSpawner(), &nilSink{})
		if err == nil || !strings.Contains(err.Error(), "可执行文件不存在") {
			t.Fatalf("起进程失败必须带上原文，实际：%v", err)
		}
		if errors.Is(err, ErrSubsessionReadbackUnwired) {
			t.Fatalf("起不来的进程不许报成「跑完了但读不回来」：%v", err)
		}
	})

	t.Run("非零退出", func(t *testing.T) {
		runtime := newTestRuntime(t)
		spawner := &fakeSubsessionSpawner{
			process: &fakeSubsessionProcess{pid: 999, exit: workunit.SubsessionExit{PID: 999, ExitCode: 3}},
		}
		runtime.WithSubsessionSpawner(spawner)
		err := runtime.RunWorker(context.Background(), workerRequestForSpawner(), &nilSink{})
		if err == nil || !strings.Contains(err.Error(), "退出码 3") {
			t.Fatalf("非零退出必须带上退出码，实际：%v", err)
		}
		if errors.Is(err, ErrSubsessionReadbackUnwired) {
			t.Fatalf("非零退出不是「读路没接」，不许混成同一个结论：%v", err)
		}
	})
}

// TestRunWorkerDialogueRoundStaysInProcess 钉**对话轮次的例外**：team_message 那一轮
// 的返回值就是答复本身，必须在同一次调用里交回；结果回读未接之前委派出去等于把
// "员工没回话"当成答复（静默回空）。所以对话轮次即使装了 spawner 也不委派。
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
