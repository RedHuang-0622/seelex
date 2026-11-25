package integration

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	hubapp "github.com/RedHuang-0622/seelex/boot"
	. "github.com/RedHuang-0622/seelex/boot/sessiondapp"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
	"github.com/RedHuang-0622/seelex/internal/hubwire"
	"github.com/RedHuang-0622/seelex/internal/startup"
)

type lruClient struct {
	t      *testing.T
	conn   io.ReadWriteCloser
	writer *contracthub.FrameWriter
	reader *contracthub.FrameReader
	serial int
}

func newLruClient(t *testing.T, app *hubapp.HubApp, stateDir string) *lruClient {
	t.Helper()
	endpoint := app.Endpoint()
	conn, err := hubwire.Dial(context.Background(), endpoint.Pipe, 5*time.Second)
	if err != nil {
		t.Fatalf("Dial(%q): %v", endpoint.Pipe, err)
	}
	client := &lruClient{
		t: t, conn: conn,
		writer: contracthub.NewFrameWriter(conn),
		reader: contracthub.NewFrameReader(conn),
	}
	t.Cleanup(func() { _ = conn.Close() })
	client.ok(contracthub.MethodHello, map[string]any{
		"install_id": hubwire.InstallID(stateDir),
		"driver_id":  "sessiondapp-integration",
		"kind":       "test",
	}, nil)
	return client
}

func (c *lruClient) call(method string, params any) contracthub.Frame {
	c.t.Helper()
	c.serial++
	frame, err := contracthub.NewRequestFrame(fmt.Sprintf("d%d", c.serial), method, params)
	if err != nil {
		c.t.Fatalf("构造 %s: %v", method, err)
	}
	return writeAndRead(c.t, c.writer, c.reader, frame)
}

func (c *lruClient) ok(method string, params any, out any) {
	c.t.Helper()
	frame := c.call(method, params)
	if frame.Failed() {
		c.t.Fatalf("%s 失败: %s", method, frame.Error.Error())
	}
	if out != nil {
		if err := frame.DecodeResult(out); err != nil {
			c.t.Fatalf("%s 回执解码: %v", method, err)
		}
	}
}

func (c *lruClient) list() []contracthub.SessionEntry {
	c.t.Helper()
	var result struct {
		Sessions []contracthub.SessionEntry `json:"sessions"`
	}
	c.ok(contracthub.MethodSessionList, nil, &result)
	return result.Sessions
}

func (c *lruClient) boardState() []contracthub.SessionEntry {
	c.t.Helper()
	var result struct {
		Sessions []contracthub.SessionEntry `json:"sessions"`
	}
	c.ok(contracthub.MethodBoardState, nil, &result)
	return result.Sessions
}

func entryOf(t *testing.T, entries []contracthub.SessionEntry, sessionID string) contracthub.SessionEntry {
	t.Helper()
	for _, entry := range entries {
		if entry.SessionID == sessionID {
			return entry
		}
	}
	t.Fatalf("索引里没有会话 %q", sessionID)
	return contracthub.SessionEntry{}
}

func writeAndRead(t *testing.T, writer *contracthub.FrameWriter, reader *contracthub.FrameReader, frame contracthub.Frame) contracthub.Frame {
	t.Helper()
	if err := writer.WriteFrame(frame); err != nil {
		t.Fatalf("写 %q: %v", frame.Method, err)
	}
	type outcome struct {
		frame contracthub.Frame
		err   error
	}
	results := make(chan outcome, 1)
	go func() {
		reply, err := reader.ReadFrame()
		results <- outcome{reply, err}
	}()
	select {
	case result := <-results:
		if result.err != nil {
			t.Fatalf("读 %q 回执: %v", frame.Method, result.err)
		}
		return result.frame
	case <-time.After(10 * time.Second):
		t.Fatalf("读 %q 回执超时", frame.Method)
		return contracthub.Frame{}
	}
}

func testPipePath(t *testing.T) string {
	t.Helper()
	if os.PathSeparator == '\\' {
		return fmt.Sprintf(`\\.\pipe\seelex-test-%d-%d`, os.Getpid(), time.Now().UnixNano())
	}
	return filepath.Join(t.TempDir(), fmt.Sprintf("seelex-test-%d.sock", time.Now().UnixNano()))
}

func versionSurfaceRepoRoot(t *testing.T) string {
	t.Helper()
	dir, err := os.Getwd()
	if err != nil {
		t.Fatalf("取工作目录：%v", err)
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			t.Fatalf("从 %s 往上找不到 go.mod", dir)
		}
		dir = parent
	}
}

type syncBuffer struct {
	mu  sync.Mutex
	buf strings.Builder
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func processTableHasPID(t *testing.T, pid int) (bool, string) {
	t.Helper()
	_, findErr := os.FindProcess(pid)
	rows, listed, listErr := tasklistPID(pid)
	if listErr != nil {
		return findErr == nil, rows
	}
	return listed, rows
}

func tasklistPID(pid int) (string, bool, error) {
	command := exec.Command("tasklist", "/FI", fmt.Sprintf("PID eq %d", pid), "/NH", "/FO", "CSV")
	output, err := command.CombinedOutput()
	text := strings.TrimSpace(string(output))
	if err != nil {
		return text, false, err
	}
	return text, strings.Contains(text, fmt.Sprintf(`"%d"`, pid)), nil
}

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

var errStopWalk = errors.New("找到即止")

var (
	helperBuildOnce sync.Once
	helperBuildPath string
	helperBuildErr  error
)

func buildSubsessionHelper(t *testing.T) string {
	t.Helper()
	helperBuildOnce.Do(func() {
		helperBuildPath, helperBuildErr = buildHelperBinary()
	})
	if helperBuildErr != nil {
		t.Skipf("编不出 helper 二进制（%v）", helperBuildErr)
	}
	return helperBuildPath
}

func buildHelperBinary() (string, error) {
	goBin, err := exec.LookPath("go")
	if err != nil {
		return "", fmt.Errorf("找不到 go 命令: %w", err)
	}
	dir, err := os.MkdirTemp("", "seelex-subsession-helper-")
	if err != nil {
		return "", err
	}
	if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module subsessionhelper\n\ngo 1.26.1\n"), 0o600); err != nil {
		return "", err
	}
	source := `package main

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

func main() {
	out := os.Getenv("SEELEX_TEST_SUBSESSION_OUT")
	if out != "" {
		_ = os.WriteFile(filepath.Join(out, "argv.txt"), []byte(strings.Join(os.Args[1:], "\n")), 0o600)
		kept := make([]string, 0, len(os.Environ()))
		for _, item := range os.Environ() {
			if strings.HasPrefix(item, "SEELEX_SUBSESSION_DEPTH=") ||
				strings.HasPrefix(strings.ToLower(item), "seelex_subsession_depth=") ||
				strings.HasPrefix(item, "SEELEX_SUBSESSION_PROCESS=") ||
				strings.HasPrefix(item, "SEELEX_TEST_SUBSESSION_OUT=") {
				kept = append(kept, item)
			}
		}
		_ = os.WriteFile(filepath.Join(out, "env.txt"), []byte(strings.Join(kept, "\n")), 0o600)
		_ = os.WriteFile(filepath.Join(out, "pid.txt"), []byte(strconv.Itoa(os.Getpid())), 0o600)
		for _, arg := range os.Args[1:] {
			if path, ok := strings.CutPrefix(arg, "--spec="); ok {
				if raw, readErr := os.ReadFile(path); readErr == nil {
					_ = os.WriteFile(filepath.Join(out, "spec.json"), raw, 0o600)
				}
			}
		}
	}
	time.Sleep(60 * time.Second)
}
`
	if err := os.WriteFile(filepath.Join(dir, "main.go"), []byte(source), 0o600); err != nil {
		return "", err
	}
	binary := filepath.Join(dir, "subsession-helper"+startup.ExeSuffix())
	command := exec.Command(goBin, "build", "-o", binary, ".")
	command.Dir = dir
	command.Env = append(os.Environ(), "GO111MODULE=on", "GOWORK=off", "GOFLAGS=")
	if output, err := command.CombinedOutput(); err != nil {
		return "", fmt.Errorf("go build 失败: %w\n%s", err, output)
	}
	return binary, nil
}

func newTestSpawner(t *testing.T, opts SubsessionSpawnerOptions) *SubsessionSpawner {
	t.Helper()
	if opts.Out == nil {
		opts.Out = os.Stdout
	}
	if opts.ErrOut == nil {
		opts.ErrOut = os.Stderr
	}
	spawner, err := NewSubsessionSpawner(opts)
	if err != nil {
		t.Fatalf("NewSubsessionSpawner: %v", err)
	}
	return spawner
}

type recordingSubsessionReports struct {
	mu      sync.Mutex
	spawned []contracthub.SubsessionIdentity
	exited  []contracthub.SubsessionIdentity
}

func (r *recordingSubsessionReports) ReportSubsessionSpawned(identity contracthub.SubsessionIdentity) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.spawned = append(r.spawned, identity)
	return nil
}

func (r *recordingSubsessionReports) ReportSubsessionExited(identity contracthub.SubsessionIdentity) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.exited = append(r.exited, identity)
	return nil
}

func (r *recordingSubsessionReports) require(t *testing.T, subID string, spawned, exited int) {
	t.Helper()
	r.mu.Lock()
	defer r.mu.Unlock()
	if countOf(r.spawned, subID) != spawned || countOf(r.exited, subID) != exited {
		t.Fatalf("上报点调用次数不对")
	}
}

func (r *recordingSubsessionReports) identityOf(t *testing.T, point, subID string) contracthub.SubsessionIdentity {
	t.Helper()
	r.mu.Lock()
	defer r.mu.Unlock()
	items := r.spawned
	if point == "exited" {
		items = r.exited
	}
	for _, identity := range items {
		if identity.SubID == subID {
			return identity
		}
	}
	t.Fatalf("%s 上报里没有 sub=%s", point, subID)
	return contracthub.SubsessionIdentity{}
}

func subIDsOf(items []contracthub.SubsessionIdentity) []string {
	ids := make([]string, 0, len(items))
	for _, identity := range items {
		ids = append(ids, identity.SubID)
	}
	return ids
}

func countOf(items []contracthub.SubsessionIdentity, want string) int {
	count := 0
	for _, identity := range items {
		if identity.SubID == want {
			count++
		}
	}
	return count
}

func readHelperFile(t *testing.T, dir, name string) []byte {
	t.Helper()
	path := filepath.Join(dir, name)
	deadline := time.Now().Add(15 * time.Second)
	for {
		raw, err := os.ReadFile(path)
		if err == nil {
			return raw
		}
		if time.Now().After(deadline) {
			t.Fatalf("等不到子进程写出的 %s：%v", path, err)
		}
		time.Sleep(20 * time.Millisecond)
	}
}
