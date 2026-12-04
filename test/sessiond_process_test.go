package test

import (
	"bufio"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
	"github.com/RedHuang-0622/seelex/internal/pluginstest"
	"github.com/RedHuang-0622/seelex/internal/testutil"
)

// 本文件是 wi-p2-host 的**进程级**判据（判据 1/2/3）：
// 真的起 seelex-hub.exe + seelex-sessiond.exe，从它们自己的 stdout 读
// "冷启动毫秒数"与"常驻 RSS"，再用真驱动经管道发 turn.on 看事件序列。
//
// 为什么不在 `go test` 里直接装配（而在子进程里）：判据 2/3 要的是**进程**读数
// （启动到 register 的墙钟、进程 RSS），同进程内量不出这两件事。
//
// 默认跳过：它要构建两个二进制并起子进程。显式跑：
//
//	SEELEX_PROCESS_TEST=1 go test ./test/ -run TestSessiondHostProcess -count=1 -v

// sessiondProcess 是一个起着的宿主进程。
type sessiondProcess struct {
	cmd        *exec.Cmd
	stdoutPath string
	sessionID  string
}

// buildInfraBinary 把 infra 下的入口构建到临时目录（用例自给自足，不依赖 dist/）。
func buildInfraBinary(t *testing.T, dir, name, pkg string) string {
	t.Helper()
	out := filepath.Join(dir, name+".exe")
	build := exec.Command("go", "build", "-o", out, pkg)
	build.Dir = testutil.RepoRoot()
	build.Env = os.Environ()
	if output, err := build.CombinedOutput(); err != nil {
		t.Fatalf("构建 %s 失败: %v\n%s", pkg, err, output)
	}
	return out
}

// startSessiond 起一个宿主并等它打出 register 读数。
//
// extra 是追加给宿主的参数（例如 `--idle-suspend=2s`）：判据要能摆出"休眠阈值很短"
// 的现场，而"怎么起宿主"这件事只该有一份写法。
func startSessiond(t *testing.T, bin, dataRoot, pipe, sessionID string, extra ...string) *sessiondProcess {
	pluginstest.SkipIfMissing(t)
	t.Helper()
	stdoutPath := filepath.Join(dataRoot, sessionID+".log")
	logFile, err := os.Create(stdoutPath)
	if err != nil {
		t.Fatalf("建日志文件失败: %v", err)
	}
	stderrPath := filepath.Join(dataRoot, sessionID+".err")
	errFile, err := os.Create(stderrPath)
	if err != nil {
		t.Fatalf("建错误日志失败: %v", err)
	}
	args := append([]string{
		"-store", filepath.Join(dataRoot, "sessions"),
		"--session-id", sessionID,
		"--state-dir", filepath.Join(dataRoot, "state"),
		"--pipe-path", pipe,
	}, extra...)
	cmd := exec.Command(bin, args...)
	cmd.Dir = dataRoot
	cmd.Stdout = logFile
	cmd.Stderr = errFile
	cmd.Env = append(os.Environ(), "SEELEX_PLUGINS="+filepath.Join(testutil.RepoRoot(), "plugins"))
	if err := cmd.Start(); err != nil {
		t.Fatalf("起宿主失败: %v", err)
	}
	process := &sessiondProcess{cmd: cmd, stdoutPath: stdoutPath, sessionID: sessionID}
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		_, _ = cmd.Process.Wait()
		_ = logFile.Close()
		_ = errFile.Close()
	})
	if !process.waitForLine(t, "*host.register*", 90*time.Second) {
		stderr, _ := os.ReadFile(stderrPath)
		t.Fatalf("宿主没有完成 host.register；stderr 末段:\n%s", tail(string(stderr), 2000))
	}
	return process
}

// waitForLine 等某一行出现（判据里不用固定 sleep 猜时间）。
func (p *sessiondProcess) waitForLine(t *testing.T, pattern string, timeout time.Duration) bool {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		data, err := os.ReadFile(p.stdoutPath)
		if err == nil {
			scanner := bufio.NewScanner(strings.NewReader(string(data)))
			for scanner.Scan() {
				if ok, _ := filepath.Match("*host.register*", scanner.Text()); ok {
					return true
				}
			}
		}
		time.Sleep(50 * time.Millisecond)
	}
	return false
}

// lines 返回日志里匹配子串的行。
func (p *sessiondProcess) lines(t *testing.T, contains string) []string {
	t.Helper()
	data, err := os.ReadFile(p.stdoutPath)
	if err != nil {
		return nil
	}
	var out []string
	scanner := bufio.NewScanner(strings.NewReader(string(data)))
	for scanner.Scan() {
		if strings.Contains(scanner.Text(), contains) {
			out = append(out, scanner.Text())
		}
	}
	return out
}

var coldStartPattern = regexp.MustCompile(`host\.register[^0-9]*(\d+)ms`)

// coldStartMillis 从宿主自己的读数里取冷启动毫秒数。
func (p *sessiondProcess) coldStartMillis(t *testing.T) int64 {
	t.Helper()
	for _, line := range p.lines(t, "host.register") {
		if match := coldStartPattern.FindStringSubmatch(line); len(match) == 2 {
			value, err := strconv.ParseInt(match[1], 10, 64)
			if err == nil {
				return value
			}
		}
	}
	t.Fatalf("宿主日志里没有冷启动读数：%v", p.lines(t, "host.register"))
	return 0
}

var rssPattern = regexp.MustCompile(`([0-9]+(?:\.[0-9]+)?)MB`)

// rssMB 从宿主自己打印的读数里取常驻内存（MB）。
func (p *sessiondProcess) rssMB(t *testing.T) float64 {
	t.Helper()
	for _, line := range p.lines(t, "RSS") {
		if match := rssPattern.FindStringSubmatch(line); len(match) == 2 {
			value, err := strconv.ParseFloat(match[1], 64)
			if err == nil {
				return value
			}
		}
	}
	t.Fatalf("宿主日志里没有 RSS 读数：%v", p.lines(t, "RSS"))
	return 0
}

// tail 取字符串末段（错误日志展示用）。
func tail(text string, limit int) string {
	if len(text) <= limit {
		return text
	}
	return text[len(text)-limit:]
}

// TestSessiondHostProcessColdStartMemoryAndTurn 是判据 1/2/3 的进程级用例。
func TestSessiondHostProcessColdStartMemoryAndTurn(t *testing.T) {
	if testing.Short() {
		t.Skip("进程级判据在 -short 下跳过（要起两个子进程）")
	}
	// 需要显式开门：它要构建两个二进制并起子进程（约 35s），不该拖慢默认集合。
	if os.Getenv("SEELEX_PROCESS_TEST") == "" {
		t.Skip("进程级判据需显式开启：SEELEX_PROCESS_TEST=1 go test ./test/ -run TestSessiondHostProcess -v")
	}
	binDir := t.TempDir()
	hubBin := buildInfraBinary(t, binDir, "seelex-hub", "./infra/hub")
	sessiondBin := buildInfraBinary(t, binDir, "seelex-sessiond", "./infra/sessiond")

	dataRoot := filepath.Join(t.TempDir(), "data")
	for _, dir := range []string{filepath.Join(dataRoot, "sessions"), filepath.Join(dataRoot, "state")} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatalf("建数据根失败: %v", err)
		}
	}
	pipe := fmt.Sprintf(`\\.\pipe\seelex-p2-proc-%d-%d`, os.Getpid(), time.Now().UnixNano())

	hubLog, err := os.Create(filepath.Join(dataRoot, "hub.log"))
	if err != nil {
		t.Fatalf("建 hub 日志失败: %v", err)
	}
	hubCmd := exec.Command(hubBin,
		"--store-path", filepath.Join(dataRoot, "sessions"),
		"--state-dir", filepath.Join(dataRoot, "state"),
		"--pipe-path", pipe)
	hubCmd.Dir = dataRoot
	hubCmd.Stdout = hubLog
	hubCmd.Stderr = hubLog
	if err := hubCmd.Start(); err != nil {
		t.Fatalf("起 hub 失败: %v", err)
	}
	t.Cleanup(func() {
		_ = hubCmd.Process.Kill()
		_, _ = hubCmd.Process.Wait()
		_ = hubLog.Close()
	})
	if !waitForFile(t, filepath.Join(dataRoot, "state", "hub.endpoint.json"), 30*time.Second) {
		data, _ := os.ReadFile(filepath.Join(dataRoot, "hub.log"))
		t.Fatalf("hub 没有发布 endpoint；日志:\n%s", tail(string(data), 2000))
	}

	// 判据 2：三组取中位数。
	var cold []int64
	for index := 1; index <= 3; index++ {
		process := startSessiond(t, sessiondBin, dataRoot, pipe, fmt.Sprintf("s-cold-%d", index))
		cold = append(cold, process.coldStartMillis(t))
		_ = process.cmd.Process.Kill()
		_, _ = process.cmd.Process.Wait()
		time.Sleep(200 * time.Millisecond)
	}
	sorted := append([]int64(nil), cold...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i] < sorted[j] })
	median := sorted[len(sorted)/2]
	if median > 3000 {
		t.Errorf("冷启动中位数 %dms 超过判据上限 3000ms（三组 %v）", median, cold)
	}

	// 判据 1 + 3：真宿主跑一个回合，并量常驻内存。
	live := startSessiond(t, sessiondBin, dataRoot, pipe, "s-live")
	rss := live.rssMB(t)
	if rss > 350 {
		t.Errorf("单宿主常驻 RSS=%.1fMB 超过判据上限 350MB（需在报告里给方案）", rss)
	}

	driver := dialTestDriver(t, pipe, filepath.Join(dataRoot, "state"), "driver-proc")
	driver.registerObserver("obs-proc")
	result := deliverTurn(t, driver, "s-live", "msg-live", "你好")
	kinds, seqs := driver.collectEvents(60*time.Second, func(kinds []string) bool {
		return len(kinds) > 0 && contracthub.IsTerminalTurnEvent(kinds[len(kinds)-1])
	})
	if len(kinds) == 0 {
		t.Fatalf("观察者没有收到任何事件（turn.on 回执: %+v）", result)
	}
	for index, seq := range seqs {
		if seq != uint64(index+1) {
			t.Fatalf("推送 seq 必须连续：%v", seqs)
		}
	}
	if !contracthub.IsTerminalTurnEvent(kinds[len(kinds)-1]) {
		t.Fatalf("回合没有终止事件：%v", kinds)
	}

	// 落盘证据：message event source 有真实内容行。实时 item.delta 与持久行
	// 不再一一对应，不能再用推送条数反推持久条数。
	stored, paths := countStoredMessageRows(t, dataRoot)
	if stored < 1 {
		t.Errorf("message event source 没有落盘内容行；文件=%v", paths)
	}

	t.Logf("判据 2 冷启动三组 = %v ms，中位数 = %d ms", cold, median)
	t.Logf("判据 3 单宿主常驻 RSS = %.1f MB（装完一个 Service + 空会话）", rss)
	t.Logf("判据 1 事件序列 seq=%v kinds=%v turn_id=%s", seqs, kinds, result.TurnID)
	t.Logf("判据 1 落盘条数 = %d（%v）", stored, paths)
}

// waitForFile 等文件出现（有界）。
func waitForFile(t *testing.T, path string, timeout time.Duration) bool {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(path); err == nil {
			return true
		}
		time.Sleep(50 * time.Millisecond)
	}
	return false
}

// countStoredMessageRows 数数据根下 message_*.jsonl 的行数（唯一恢复源证据）。
//
// 会话目录名是 `session-<hash(sessionID)>`（store 的布局），不包含会话 ID 字面量，
// 所以这里按文件名 + 内容过滤，而不是按路径里的 ID 猜。
func countStoredMessageRows(t *testing.T, dataRoot string) (int, []string) {
	t.Helper()
	found := 0
	var paths []string
	_ = filepath.Walk(dataRoot, func(path string, info os.FileInfo, err error) error {
		if err != nil || info == nil || info.IsDir() {
			return nil
		}
		base := filepath.Base(path)
		if !strings.HasPrefix(base, "message_") || !strings.HasSuffix(base, ".jsonl") {
			return nil
		}
		data, readErr := os.ReadFile(path)
		if readErr != nil {
			return nil
		}
		lines := 0
		for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
			if strings.TrimSpace(line) != "" {
				lines++
			}
		}
		if lines > 0 {
			found += lines
			paths = append(paths, path)
		}
		return nil
	})
	return found, paths
}

// deliverTurn 经驱动发一次 turn.on（进程级用例的薄封装）。
func deliverTurn(t *testing.T, driver *testDriver, sessionID, clientMsg, text string) contracthub.TurnOnResult {
	t.Helper()
	reply, err := driver.call(contracthub.MethodTurnOn, map[string]any{
		"session_id": sessionID, "client_msg_id": clientMsg,
		"input": map[string]any{"text": text},
	})
	if err != nil {
		t.Fatalf("turn.on 失败: %v", err)
	}
	var result contracthub.TurnOnResult
	if err := reply.DecodeResult(&result); err != nil {
		t.Fatalf("解析 turn.on 回执失败: %v", err)
	}
	return result
}
