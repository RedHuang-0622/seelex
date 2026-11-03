package supervisor

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// 本文件的用例跑**真进程**：假宿主/假板子是本测试二进制的子进程。
//
// 为什么非要真进程：本包管的是"谁该活着"，同进程内的对象测不出"它还在不在"；
// 而"进程活着 / 承载行在不在"正是本包全部判据的原料。写法与 `test/*_process_test.go`
// 一致（子进程用 `-test.run` 跑同一个二进制），因此**不需要先构建任何 infra 产物**——
// 默认 `go test` 就会跑，不是可选门禁。

const (
	// envFakeRole 是子进程的角色：host（会话宿主）/ hub（板子）。
	envFakeRole = "SEELEX_SUPERVISOR_FAKE_ROLE"
	// envFakeBoard 是"板子替身"的工作目录：承载行与 shutdown 事实都落在里面。
	envFakeBoard = "SEELEX_SUPERVISOR_FAKE_BOARD"
	// envFakeSession 是子进程承载的会话。
	envFakeSession = "SEELEX_SUPERVISOR_FAKE_SESSION"
	// envFakeSilent=1：宿主**不写**承载行（模拟"起来了但没注册成功"）。
	envFakeSilent = "SEELEX_SUPERVISOR_FAKE_SILENT"
	// envFakeStubborn=1：进程不理会 shutdown 事实（模拟"等被强杀"）。
	envFakeStubborn = "SEELEX_SUPERVISOR_FAKE_STUBBORN"
)

// TestSupervisorFakeProcess 是假宿主 / 假板子的**进程本体**。
//
// 它只做两件事：写承载行（相当于 host.register）、等 shutdown 事实（相当于 host.drain）。
// 它不认识编排面，也读不到台账——现场就只有这两件跨进程事实。
func TestSupervisorFakeProcess(t *testing.T) {
	role := os.Getenv(envFakeRole)
	if role == "" {
		t.Skip("真宿主替身：只在被编排面以子进程拉起时运行")
	}
	board := os.Getenv(envFakeBoard)
	sessionID := os.Getenv(envFakeSession)
	if role == "host" && os.Getenv(envFakeSilent) != "1" {
		if err := writePresence(board, sessionID, os.Getpid()); err != nil {
			t.Fatalf("假宿主写承载行失败: %v", err)
		}
	}
	if os.Getenv(envFakeStubborn) == "1" {
		// 不理会收尾：只能被兜底强杀。用 sleep 循环而不是 select{}——后者会触发
		// "all goroutines are asleep" 让进程自己死掉，那条强杀路径就测不到了。
		for {
			time.Sleep(time.Hour)
		}
	}
	for {
		if _, err := os.Stat(filepath.Join(board, "shutdown")); err == nil {
			clearPresence(board, sessionID)
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// presencePath 是板子替身里"这个会话由谁承载"的那一份事实。
func presencePath(board, sessionID string) string {
	return filepath.Join(board, "hosts", strings.ReplaceAll(sessionID, "/", "_")+".json")
}

func writePresence(board, sessionID string, pid int) error {
	path := presencePath(board, sessionID)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	payload, err := json.Marshal(map[string]any{"session_id": sessionID, "pid": pid, "phase": "idle"})
	if err != nil {
		return err
	}
	temporary := path + ".tmp"
	if err := os.WriteFile(temporary, payload, 0o644); err != nil {
		return err
	}
	return os.Rename(temporary, path)
}

func clearPresence(board, sessionID string) {
	_ = os.Remove(presencePath(board, sessionID))
}

// testProcess 是一个真子进程的句柄（判活看 Wait 有没有返回——问内核，不问 pid 占用）。
type testProcess struct {
	cmd    *exec.Cmd
	done   chan struct{}
	once   sync.Once
	onKill func()
}

func newTestProcess(cmd *exec.Cmd) *testProcess {
	process := &testProcess{cmd: cmd, done: make(chan struct{})}
	go func() {
		_ = cmd.Wait()
		process.once.Do(func() { close(process.done) })
	}()
	return process
}

func (p *testProcess) PID() int { return p.cmd.Process.Pid }

func (p *testProcess) Alive() bool {
	select {
	case <-p.done:
		return false
	default:
		return true
	}
}

func (p *testProcess) Kill() error {
	if p.onKill != nil {
		p.onKill()
	}
	return p.cmd.Process.Kill()
}
