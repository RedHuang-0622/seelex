package supervisor

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

// recordingDriver 是**只发命令**的假驱动：记下每条动作，用事实文件回答承载行。
type recordingDriver struct {
	mu       sync.Mutex
	orders   []Order
	readyErr error
	board    string
}

func (d *recordingDriver) Ready(context.Context) error { return d.readyErr }

func (d *recordingDriver) Send(_ context.Context, order Order) error {
	d.mu.Lock()
	d.orders = append(d.orders, order)
	d.mu.Unlock()
	if order.Action != ActionBoardShutdown {
		return nil
	}
	// 板子收到动作 → 逐宿主下发（真链路是 host.drain）；替身用一份事实文件表达，
	// 好让"宿主自己退"这条路真的跨进程发生，而不是编排面替它退。
	if err := os.MkdirAll(d.board, 0o755); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(d.board, "shutdown"), []byte("1"), 0o644)
}

func (d *recordingDriver) Presence(_ context.Context, sessionID string) (Presence, bool, error) {
	data, err := os.ReadFile(presencePath(d.board, sessionID))
	if errors.Is(err, os.ErrNotExist) {
		return Presence{}, false, nil
	}
	if err != nil {
		return Presence{}, false, err
	}
	var parsed struct {
		SessionID string `json:"session_id"`
		PID       int    `json:"pid"`
		Phase     string `json:"phase"`
	}
	if json.Unmarshal(data, &parsed) != nil || parsed.SessionID == "" {
		return Presence{}, false, nil
	}
	return Presence{SessionID: parsed.SessionID, PID: parsed.PID, Phase: parsed.Phase}, true, nil
}

func (d *recordingDriver) snapshotOrders() []Order {
	d.mu.Lock()
	defer d.mu.Unlock()
	return append([]Order(nil), d.orders...)
}

// fakeLauncher 是"传输面"的替身：只起进程、按 pid 造句柄，不决定什么时候起。
type fakeLauncher struct {
	t     *testing.T
	board string
	// silentHosts / stubborn 是下一次拉起的进程脾气（用例按场景拧）。
	silentHosts bool
	stubborn    bool

	mu        sync.Mutex
	procs     map[int]*testProcess
	spawned   []int
	lookups   []int
	killOrder []int
}

func newFakeLauncher(t *testing.T, board string) *fakeLauncher {
	return &fakeLauncher{t: t, board: board, procs: map[int]*testProcess{}}
}

// Spawn 起一个真子进程（role=host|hub），并按 pid 登记句柄。
func (l *fakeLauncher) Spawn(role, sessionID string) *testProcess {
	l.t.Helper()
	extra := []string{}
	if l.silentHosts {
		extra = append(extra, envFakeSilent+"=1")
	}
	if l.stubborn {
		extra = append(extra, envFakeStubborn+"=1")
	}
	command := exec.Command(os.Args[0], "-test.run=^TestSupervisorFakeProcess$")
	command.Env = append(append(os.Environ(),
		envFakeRole+"="+role,
		envFakeBoard+"="+l.board,
		envFakeSession+"="+sessionID,
	), extra...)
	command.Stdout = os.Stdout
	command.Stderr = os.Stderr
	if err := command.Start(); err != nil {
		l.t.Fatalf("起假 %s 进程失败: %v", role, err)
	}
	process := newTestProcess(command)
	process.onKill = func() {
		l.mu.Lock()
		l.killOrder = append(l.killOrder, process.PID())
		l.mu.Unlock()
	}
	l.mu.Lock()
	l.procs[process.PID()] = process
	l.spawned = append(l.spawned, process.PID())
	l.mu.Unlock()
	// 进程一退出就清掉承载行（真链路里是 host.deregister）。
	go func() {
		<-process.done
		clearPresence(l.board, sessionID)
	}()
	return process
}

func (l *fakeLauncher) SpawnHost(_ context.Context, sessionID string) (Process, error) {
	return l.Spawn("host", sessionID), nil
}

// process 是 Options.Process：按 pid 造句柄，并记下**查序**——级联顺序就是查序。
func (l *fakeLauncher) process(pid int) Process {
	l.mu.Lock()
	l.lookups = append(l.lookups, pid)
	process := l.procs[pid]
	l.mu.Unlock()
	if process == nil {
		return nil
	}
	return process
}

func (l *fakeLauncher) byPID(pid int) *testProcess {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.procs[pid]
}

func (l *fakeLauncher) snapshotSpawned() []int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([]int(nil), l.spawned...)
}

func (l *fakeLauncher) snapshotLookups() []int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([]int(nil), l.lookups...)
}

func (l *fakeLauncher) snapshotKills() []int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([]int(nil), l.killOrder...)
}

// killAll 是兜底清理：用例中途失败也要把真进程收掉，否则下一个用例看到残留 pid。
func (l *fakeLauncher) killAll() {
	for _, pid := range l.snapshotSpawned() {
		if process := l.byPID(pid); process != nil && process.Alive() {
			_ = process.Kill()
		}
	}
}

// testLogWriter 把编排面的读数转进测试日志（判据要能看到"它自己说了什么"）。
type testLogWriter struct{ t *testing.T }

func (w testLogWriter) Write(p []byte) (int, error) {
	w.t.Logf("%s", strings.TrimRight(string(p), "\n"))
	return len(p), nil
}

// 编译期断言：假驱动/假拉起器/假进程就是本包要的那三副端口。
var (
	_ Driver   = (*recordingDriver)(nil)
	_ Launcher = (*fakeLauncher)(nil)
	_ Process  = (*testProcess)(nil)
)
