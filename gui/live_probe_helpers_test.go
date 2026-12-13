package gui

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/RedHuang-0622/seelex/middle/protocol/model"
)

// forkLiveRPCResponse 是 headless /rpc 的本地解码形状（Result 保留原文）。
type forkLiveRPCResponse struct {
	OK     bool            `json:"ok"`
	Result json.RawMessage `json:"result,omitempty"`
	Error  string          `json:"error,omitempty"`
}

type forkLiveProc struct {
	base   string
	client *http.Client
	cmd    *exec.Cmd
	exit   chan error
	stderr bytes.Buffer
}

func forkLiveRepoRoot(t *testing.T) string {
	t.Helper()
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("runtime.Caller failed")
	}
	dir := filepath.Dir(file)
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			t.Fatal("repo root not found")
		}
		dir = parent
	}
}

func forkLiveFreePort(t *testing.T) string {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("free port: %v", err)
	}
	port := strconv.Itoa(listener.Addr().(*net.TCPAddr).Port)
	_ = listener.Close()
	return port
}

func forkLiveEnvPath(name, fallback string) string {
	if value := strings.TrimSpace(os.Getenv(name)); value != "" {
		return value
	}
	return fallback
}

func forkLiveEnvInt(name string, fallback int) int {
	value, err := strconv.Atoi(strings.TrimSpace(os.Getenv(name)))
	if err != nil || value <= 0 {
		return fallback
	}
	return value
}

func forkLiveSpawn(t *testing.T, target, repoRoot, storeDir, port, pprofAddr string) *forkLiveProc {
	t.Helper()
	cmd := exec.Command(target,
		"-frontend", "headless",
		"-permission", "full_access",
		"-store", filepath.Join(storeDir, "sessions"),
	)
	cmd.Dir = repoRoot
	env := append(os.Environ(), "SEELEX_HEADLESS_PORT="+port)
	if pprofAddr != "" {
		env = append(env, "SEELEX_PPROF_ADDR="+pprofAddr)
	}
	cmd.Env = env
	proc := &forkLiveProc{
		base:   "http://127.0.0.1:" + port,
		client: &http.Client{Timeout: 90 * time.Second},
		cmd:    cmd,
		exit:   make(chan error, 1),
	}
	cmd.Stderr = &proc.stderr
	if err := cmd.Start(); err != nil {
		t.Fatalf("start target %s: %v", target, err)
	}
	go func() { proc.exit <- cmd.Wait() }()
	return proc
}

func (p *forkLiveProc) stop() {
	if p == nil || p.cmd == nil || p.cmd.Process == nil {
		return
	}
	select {
	case <-p.exit:
		return
	default:
	}
	_ = p.cmd.Process.Kill()
	select {
	case <-p.exit:
	case <-time.After(8 * time.Second):
	}
}

func (p *forkLiveProc) waitHealthy(ctx context.Context, t *testing.T, deadline time.Time) {
	t.Helper()
	client := &http.Client{Timeout: 2 * time.Second}
	for time.Now().Before(deadline) {
		select {
		case err := <-p.exit:
			t.Fatalf("进程提前退出: %v\nstderr:\n%s", err, p.stderr.String())
		default:
		}
		request, _ := http.NewRequestWithContext(ctx, http.MethodGet, p.base+"/healthz", nil)
		response, err := client.Do(request)
		if err == nil {
			_ = response.Body.Close()
			if response.StatusCode == http.StatusOK {
				return
			}
		}
		time.Sleep(300 * time.Millisecond)
	}
	t.Fatalf("启动超时，stderr:\n%s", p.stderr.String())
}

func (p *forkLiveProc) rpc(ctx context.Context, method string, args ...any) (json.RawMessage, error) {
	raw := make([]json.RawMessage, 0, len(args))
	for _, arg := range args {
		encoded, _ := json.Marshal(arg)
		raw = append(raw, encoded)
	}
	body, _ := json.Marshal(map[string]any{"method": method, "args": raw})
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, p.base+"/rpc", bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	request.Header.Set("Content-Type", "application/json")
	response, err := p.client.Do(request)
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	var out forkLiveRPCResponse
	if err := json.NewDecoder(response.Body).Decode(&out); err != nil {
		return nil, err
	}
	if !out.OK {
		return nil, fmt.Errorf("%s: %s", method, out.Error)
	}
	return out.Result, nil
}

func (p *forkLiveProc) snapshot(ctx context.Context) (model.Snapshot, error) {
	raw, err := p.rpc(ctx, "Snapshot")
	if err != nil {
		return model.Snapshot{}, err
	}
	var snap model.Snapshot
	if err := json.Unmarshal(raw, &snap); err != nil {
		return model.Snapshot{}, err
	}
	return snap, nil
}

func forkLiveDumpGoroutines(t *testing.T, pprofAddr, repoRoot, suffix string) {
	t.Helper()
	client := &http.Client{Timeout: 20 * time.Second}
	response, err := client.Get("http://" + pprofAddr + "/debug/pprof/goroutine?debug=2")
	if err != nil {
		t.Logf("[pprof] 抓取失败: %v", err)
		return
	}
	defer response.Body.Close()
	body, _ := io.ReadAll(response.Body)
	path := filepath.Join(repoRoot, "tmp", "headless-smoke", "reports",
		fmt.Sprintf("fork-live-goroutine-%s-%d.txt", suffix, os.Getpid()))
	_ = os.WriteFile(path, body, 0o644)
	t.Logf("[pprof] goroutine dump: %s (%d bytes)", path, len(body))
}
