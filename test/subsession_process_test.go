package test

// subsession_process_test.go — 阶段 1（m1-spawn）的**进程级**判据（判据 1/2/3/4/5 的实测面）。
//
// 与 boot/subsession_spawn_test.go 的分工：那组用「测试用 helper 二进制」钉住 spawner 的
// argv/env/spec 形状与收尸；本组**只认真产物**——`go build ./infra/hub` 与
// `go build ./infra/sessiond` 出来的两个 exe，从进程表与 hub 读面取证。
//
// 判据与用例的对应：
//
//	判据 3（深度闸）   TestSubsessionDepthGateRefusesNestedLayer
//	判据 4（归属）     TestSubsessionChildRegistersWithHubAndAttribution
//	判据 5（开关两侧） TestSubsessionProcessSwitchGovernsDelegation
//	判据 1/2（独立 PID / 不残留孤儿） 见 TestSubsessionSpawnOriginIsReachable 的失败原因
//	                                  （本阶段**没有**可驱动的起进程入口，如实记录）
//
// 默认跳过（要构建两个二进制并起子进程，约 40s）：显式跑
//
//	SEELEX_PROCESS_TEST=1 go test ./test/ -run TestSubsession -count=1 -v
//
// 进程表读数只在 Windows 上实现（本机与 CI 口径一致）：非 Windows 直接 skip，
// 而不是换成另一种读数让判据悄悄变宽。

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
	"github.com/RedHuang-0622/seelex/internal/pluginstest"
	"github.com/RedHuang-0622/seelex/internal/testutil"
)

// subsessionProcessEnvName 是委派开关的环境变量名（判据 5 两侧）。
// 刻意写死字面量而不是从 boot 引常量：判据要钉的是**契约上的名字**，
// 不是某个包的私有常量（常量改名而环境变量名漂移，正是要拦的那种事）。
const subsessionProcessEnvName = "SEELEX_SUBSESSION_PROCESS"

// subsessionDepthEnvName 是层数环境变量名（判据 3 的闸门读的就是它）。
const subsessionDepthEnvName = "SEELEX_SUBSESSION_DEPTH"

// ---------------------------------------------------------------------------
// 进程表读数（Windows：Get-CimInstance，不走 wmic 的弃用面）
// ---------------------------------------------------------------------------

// processRow 是一次进程表读数：活着吗、命令行是什么。
type processRow struct {
	PID         int    `json:"ProcessId"`
	ParentPID   int    `json:"ParentProcessId"`
	CommandLine string `json:"CommandLine"`
}

// readProcessRow 按 PID 读一行进程表；查不到 = 进程不在了（这是判据 2 的唯一口径）。
func readProcessRow(t *testing.T, pid int) (processRow, bool) {
	t.Helper()
	script := fmt.Sprintf(
		"$p = Get-CimInstance Win32_Process -Filter 'ProcessId=%d'; "+
			"if ($p) { $p | Select-Object ProcessId,ParentProcessId,CommandLine | ConvertTo-Json -Compress }", pid)
	out, err := exec.Command("powershell", "-NoProfile", "-Command", script).Output()
	if err != nil {
		t.Fatalf("读进程表失败（pid=%d）: %v", pid, err)
	}
	text := strings.TrimSpace(string(out))
	if text == "" {
		return processRow{}, false
	}
	var row processRow
	if err := json.Unmarshal([]byte(text), &row); err != nil {
		t.Fatalf("进程表读数解析失败（pid=%d，原文 %q）: %v", pid, text, err)
	}
	return row, row.PID == pid
}

// childrenOf 返回某 PID 的直接子进程（判据 5 的"零子进程"与判据 1 的归属取证都靠它）。
func childrenOf(t *testing.T, pid int) []processRow {
	t.Helper()
	script := fmt.Sprintf(
		"$rows = Get-CimInstance Win32_Process -Filter 'ParentProcessId=%d'; "+
			"if ($rows) { @($rows | Select-Object ProcessId,ParentProcessId,CommandLine) | ConvertTo-Json -Compress }", pid)
	out, err := exec.Command("powershell", "-NoProfile", "-Command", script).Output()
	if err != nil {
		t.Fatalf("读子进程表失败（ppid=%d）: %v", pid, err)
	}
	text := strings.TrimSpace(string(out))
	if text == "" {
		return nil
	}
	var rows []processRow
	if err := json.Unmarshal([]byte(text), &rows); err != nil {
		var single processRow
		if singleErr := json.Unmarshal([]byte(text), &single); singleErr != nil {
			t.Fatalf("子进程读数解析失败（ppid=%d，原文 %q）: %v", pid, text, err)
		}
		rows = []processRow{single}
	}
	return rows
}

// subsessionChildren 只挑出"真的是 subsession 进程"的子进程（argv 里带 --role=subsession）。
//
// 只数直接子进程不够也不对：判据 5 要的是"没起任何子进程"，而判据 1 要的是
// "起来的那个是 subsession"。两个口径都从这里取，差别只是过滤条件。
func subsessionChildren(t *testing.T, pid int) []processRow {
	t.Helper()
	var out []processRow
	for _, row := range childrenOf(t, pid) {
		if strings.Contains(row.CommandLine, "--role=subsession") {
			out = append(out, row)
		}
	}
	return out
}

// ---------------------------------------------------------------------------
// 进程夹具：构建 → 起 hub → 起宿主 → 等它自己打出"已注册"
// ---------------------------------------------------------------------------

// buildProcessBinaries 把两个真入口构建到临时目录（不碰 dist/，那是阶段 5 的活）。
func buildProcessBinaries(t *testing.T) (hubBin, sessiondBin string) {
	t.Helper()
	dir := t.TempDir()
	return buildInfraBinary(t, dir, "seelex-hub", "./infra/hub"),
		buildInfraBinary(t, dir, "seelex-sessiond", "./infra/sessiond")
}

// processRig 是一套"真 hub + 真宿主要用的数据根与管道"。
type processRig struct {
	dataRoot string
	pipe     string
}

// newProcessRig 起一个真 hub 进程并等它发布 endpoint。
func newProcessRig(t *testing.T, hubBin string) *processRig {
	t.Helper()
	dataRoot := filepath.Join(t.TempDir(), "data")
	for _, dir := range []string{filepath.Join(dataRoot, "sessions"), filepath.Join(dataRoot, "state")} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatalf("建数据根失败: %v", err)
		}
	}
	rig := &processRig{
		dataRoot: dataRoot,
		pipe:     fmt.Sprintf(`\\.\pipe\seelex-m1-proc-%d-%d`, os.Getpid(), time.Now().UnixNano()),
	}
	hubLog, err := os.Create(filepath.Join(dataRoot, "hub.log"))
	if err != nil {
		t.Fatalf("建 hub 日志失败: %v", err)
	}
	hubCmd := exec.Command(hubBin,
		"--store-path", filepath.Join(dataRoot, "sessions"),
		"--state-dir", filepath.Join(dataRoot, "state"),
		"--pipe-path", rig.pipe)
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
	return rig
}

// hostProcess 是一个起着的 sessiond 进程（父或子，同一个夹具）。
type hostProcess struct {
	cmd        *exec.Cmd
	sessionID  string
	stdoutPath string
	stderrPath string
}

// startHostProcess 起一个 sessiond，等它打出"已注册"（等它自己的读数，不猜时间）。
//
// extraEnv 逐条覆盖同名项：宿主的开关与层数都从这里进，父/子两侧因此走同一个入口。
func startHostProcess(t *testing.T, rig *processRig, bin, sessionID string, args, extraEnv []string) *hostProcess {
	pluginstest.SkipIfMissing(t)
	t.Helper()
	stdoutPath := filepath.Join(rig.dataRoot, sessionID+".log")
	stderrPath := filepath.Join(rig.dataRoot, sessionID+".err")
	logFile, err := os.Create(stdoutPath)
	if err != nil {
		t.Fatalf("建日志文件失败: %v", err)
	}
	errFile, err := os.Create(stderrPath)
	if err != nil {
		t.Fatalf("建错误日志失败: %v", err)
	}
	argv := []string{
		"--session-id=" + sessionID,
		"-store", filepath.Join(rig.dataRoot, "sessions"),
		"--state-dir", filepath.Join(rig.dataRoot, "state"),
		"--pipe-path", rig.pipe,
	}
	argv = append(argv, args...)
	cmd := exec.Command(bin, argv...)
	cmd.Dir = rig.dataRoot
	cmd.Stdout = logFile
	cmd.Stderr = errFile
	cmd.Env = append(envWithout(os.Environ(), subsessionDepthEnvName, subsessionProcessEnvName),
		append([]string{"SEELEX_PLUGINS=" + filepath.Join(testutil.RepoRoot(), "plugins")}, extraEnv...)...)
	if err := cmd.Start(); err != nil {
		t.Fatalf("起宿主 %s 失败: %v", sessionID, err)
	}
	process := &hostProcess{cmd: cmd, sessionID: sessionID, stdoutPath: stdoutPath, stderrPath: stderrPath}
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		_, _ = cmd.Process.Wait()
		_ = logFile.Close()
		_ = errFile.Close()
	})
	if !waitForLogLine(t, stdoutPath, "已注册", 90*time.Second) {
		stderr, _ := os.ReadFile(stderrPath)
		t.Fatalf("宿主 %s 没有完成 host.register；stderr 末段:\n%s", sessionID, tail(string(stderr), 2000))
	}
	return process
}

// envWithout 返回剔除指定键后的环境（判据 5 的"未设"一侧必须是真的未设）。
func envWithout(base []string, keys ...string) []string {
	out := make([]string, 0, len(base))
	for _, entry := range base {
		name := entry
		if index := strings.Index(entry, "="); index >= 0 {
			name = entry[:index]
		}
		drop := false
		for _, key := range keys {
			if strings.EqualFold(name, key) {
				drop = true
				break
			}
		}
		if !drop {
			out = append(out, entry)
		}
	}
	return out
}

// waitForLogLine 等日志里出现某一行（有界轮询，不用固定 sleep 猜时间）。
func waitForLogLine(t *testing.T, path, contains string, timeout time.Duration) bool {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if logContains(t, path, contains) {
			return true
		}
		time.Sleep(50 * time.Millisecond)
	}
	return false
}

// logContains 只读一行：日志里有没有这个子串。
func logContains(t *testing.T, path, contains string) bool {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		return false
	}
	return strings.Contains(string(data), contains)
}

// logLinesOf 取日志里包含某子串的行（失败信息里要贴原文）。
func logLinesOf(t *testing.T, path, contains string) []string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	var out []string
	for _, line := range strings.Split(string(data), "\n") {
		if strings.Contains(line, contains) {
			out = append(out, line)
		}
	}
	return out
}

// writeSubsessionSpec 写一份**最小合法**的 spec（子进程的装配面只从这里来）。
//
// 落到 0600：这是 D4 的要求（提示词与权限同源落在治理面里），用例跟着写成 0600，
// 免得"生产要 0600、用例给 0644"这种差异在 Linux 上把用例本身变成假红。
func writeSubsessionSpec(t *testing.T, dir, sessionID, parentUPID, roleName string) string {
	t.Helper()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatalf("建 spec 目录失败: %v", err)
	}
	spec := map[string]any{
		"role_name":     roleName,
		"tools_policy":  "readonly",
		"system_prompt": "你是 " + roleName,
		"execution": map[string]any{
			"session_id":  sessionID,
			"parent_upid": parentUPID,
			// subsession 必须为 0（单层分工是模型边界）：写成非 0 会被闸门拒，
			// 那是另一条判据，不在本文件的阈值里。
			"max_subsessions": 0,
		},
	}
	raw, err := json.Marshal(spec)
	if err != nil {
		t.Fatalf("序列化 spec 失败: %v", err)
	}
	path := filepath.Join(dir, "spec-"+sessionID+".json")
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatalf("写 spec 失败: %v", err)
	}
	return path
}

// requireWindowsProcessTable 把"进程表读数只在 Windows 上成立"这件事明说。
func requireWindowsProcessTable(t *testing.T) {
	t.Helper()
	if runtime.GOOS != "windows" {
		t.Skip("进程表判据在本仓库只实现 Windows 口径（Get-CimInstance）；非 Windows 不做另一种读数以免判据变宽")
	}
}

// requireProcessGate 是本文件全部用例的总开关（与 sessiond_process_test.go 同一口径）。
func requireProcessGate(t *testing.T) {
	t.Helper()
	if testing.Short() {
		t.Skip("进程级判据在 -short 下跳过（要构建两个二进制并起子进程）")
	}
	if os.Getenv("SEELEX_PROCESS_TEST") == "" {
		t.Skip("进程级判据需显式开启：SEELEX_PROCESS_TEST=1 go test ./test/ -run TestSubsession -v")
	}
}

// ---------------------------------------------------------------------------
// 判据 3：深度闸——第 2 层启动即拒，错误文案指名层数
// ---------------------------------------------------------------------------

// TestSubsessionDepthGateRefusesNestedLayer 是判据 3 的实测面。
//
// 三条一起测，因为它们是同一个闸门的三种输入：
//   - 对照组（层数未设）：**不是**被嵌套闸门拒的（证明闸门只在第 2 层生效，
//     否则"拒了"这个结论可能来自任何别的参数校验）；
//   - 第 2 层（SEELEX_SUBSESSION_DEPTH=1）：启动即拒，退出码非 0，文案说清"第 2 层"；
//   - 脏值（=abc）：fail-closed 拒，且把原值原样打进文案（否则人只能猜）。
func TestSubsessionDepthGateRefusesNestedLayer(t *testing.T) {
	requireProcessGate(t)
	_, sessiondBin := buildProcessBinaries(t)

	const parentUPID = "sess-parent|e3|p4242|2026-11-02T00:00:00Z"
	workDir := t.TempDir()

	run := func(name string, extraEnv []string) (exitCode int, stdout, stderr string) {
		t.Helper()
		sessionID := "sub-" + name
		// spec 被读后即删（D21），每次运行写一份新的。
		specPath := writeSubsessionSpec(t, filepath.Join(workDir, name), sessionID, parentUPID, "impl")
		cmd := exec.Command(sessiondBin,
			"--role=subsession",
			"--kind=teammate",
			"--session-id="+sessionID,
			"--parent-upid="+parentUPID,
			"--spec="+specPath,
			"--store="+filepath.Join(workDir, "sessions"),
			"--state-dir="+filepath.Join(workDir, "state"),
			// 指向一个不存在的管道：对照组要在闸门之后**死在这里**（证明它过了闸）。
			"--pipe-path="+fmt.Sprintf(`\\.\pipe\seelex-m1-depth-absent-%d-%s`, os.Getpid(), name),
		)
		cmd.Dir = workDir
		cmd.Env = append(envWithout(os.Environ(), subsessionDepthEnvName, subsessionProcessEnvName), extraEnv...)
		var outBuf, errBuf strings.Builder
		cmd.Stdout = &outBuf
		cmd.Stderr = &errBuf
		err := cmd.Run()
		code := 0
		if err != nil {
			var exitErr *exec.ExitError
			if !asExitError(err, &exitErr) {
				t.Fatalf("%s：起不来（不是被拒）: %v", name, err)
			}
			code = exitErr.ExitCode()
		}
		return code, outBuf.String(), errBuf.String()
	}

	// 对照组：层数未设 → 不被嵌套闸门拒（它死在"连不上 hub"，那是另一条事实）。
	controlCode, controlOut, controlErr := run("layer1", nil)
	controlAll := controlOut + controlErr
	if strings.Contains(controlAll, "不得再嵌套") {
		t.Fatalf("层数未设却被嵌套闸门拒了（闸门把第 1 层也拦了）:\n%s", tail(controlAll, 1500))
	}
	if controlCode == 0 {
		t.Fatalf("对照组零退出：它没有连上任何 hub，不该成功（说明进程根本没跑到 register）")
	}
	t.Logf("判据 3 对照组（层数未设）：退出码=%d，未被嵌套闸门拦；它真正的失败原因是: %q",
		controlCode, strings.TrimSpace(tail(controlAll, 200)))

	// 第 2 层：启动即拒。
	nestedCode, nestedOut, nestedErr := run("layer2", []string{subsessionDepthEnvName + "=1"})
	nestedAll := nestedOut + nestedErr
	if nestedCode == 0 {
		t.Fatalf("第 2 层（%s=1）居然起来了：深度闸没有生效", subsessionDepthEnvName)
	}
	for _, want := range []string{"不得再嵌套", "第 2 层", subsessionDepthEnvName + `="1"`} {
		if !strings.Contains(nestedAll, want) {
			t.Fatalf("第 2 层的拒绝文案缺 %q；实测输出:\n%s", want, tail(nestedAll, 1500))
		}
	}
	t.Logf("判据 3 第 2 层实测：退出码=%d，拒绝原文=%q",
		nestedCode, strings.TrimSpace(firstLineContaining(nestedAll, "不得再嵌套")))

	// 脏值：读不懂按 >= 1 算，原值进文案。
	dirtyCode, dirtyOut, dirtyErr := run("dirty", []string{subsessionDepthEnvName + "=abc"})
	dirtyAll := dirtyOut + dirtyErr
	if dirtyCode == 0 {
		t.Fatalf("脏层数（%s=abc）居然起来了：闸门没有 fail-closed", subsessionDepthEnvName)
	}
	for _, want := range []string{"不得再嵌套", `="abc"`} {
		if !strings.Contains(dirtyAll, want) {
			t.Fatalf("脏层数的拒绝文案缺 %q；实测输出:\n%s", want, tail(dirtyAll, 1500))
		}
	}
	t.Logf("判据 3 脏值实测：退出码=%d，拒绝原文=%q",
		dirtyCode, strings.TrimSpace(firstLineContaining(dirtyAll, "不得再嵌套")))
}

// writeScratch 把一段输出落到临时文件再交给 logLinesOf（只为了贴证据，不参与判定）。
func writeScratch(t *testing.T, name, text string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatalf("写证据文件失败: %v", err)
	}
	return path
}

// firstLineContaining 取第一条含子串的行（拒绝原文要原样贴出来）。
func firstLineContaining(text, contains string) string {
	for _, line := range strings.Split(text, "\n") {
		if strings.Contains(line, contains) {
			return line
		}
	}
	return ""
}

// asExitError 是一层薄封装（这个文件里只在 run 里用一次，但要给出明确失败语义）。
func asExitError(err error, target **exec.ExitError) bool {
	exitErr, ok := err.(*exec.ExitError)
	if ok {
		*target = exitErr
	}
	return ok
}

// ---------------------------------------------------------------------------
// 判据 4：归属——子进程 register 后，hub 侧能列出该会话下的子进程
// ---------------------------------------------------------------------------

// TestSubsessionChildRegistersWithHubAndAttribution 是判据 4 的实测面。
//
// 两件事分开断言，因为它们是两个不同的实现点：
//   - 子进程**自己**以 subsession 身份注册进真 hub（真 exe + 真 pipe + 真 lease）；
//   - hub 把这条注册算在**父会话名下**（`session.list` 里父行的 subsessions 有它）。
//
// 第二件事由两层生产者共同保证：父宿主的 host.subsession.spawned 给出子身份，
// 子进程 register 的 parent 块把连接挂回父会话。这里直接断真 hub 的最终投影，
// 不再把历史缺口当作允许态。
func TestSubsessionChildRegistersWithHubAndAttribution(t *testing.T) {
	requireProcessGate(t)
	requireWindowsProcessTable(t)
	hubBin, sessiondBin := buildProcessBinaries(t)
	rig := newProcessRig(t, hubBin)

	// 父宿主：默认关（判据 5 的 off 侧有单独用例，这里只要一条"父会话存在"的事实）。
	parent := startHostProcess(t, rig, sessiondBin, "sess-parent", nil, nil)

	// 子进程：argv 与生产 spawner 同形（见 boot/subsession_spawn.go 的 argv()），
	// 差别只有"谁 exec 它"——本用例由测试代劳，因为阶段 1 还没有可驱动的起进程入口
	// （见 TestSubsessionSpawnOriginIsReachable）。
	const childSessionID = "impl-wi-m1-proc"
	parentUPID := fmt.Sprintf("sess-parent|e1|p%d|%s",
		parent.cmd.Process.Pid, time.Now().UTC().Format("2006-01-02T15:04:05Z"))
	specPath := writeSubsessionSpec(t, filepath.Join(rig.dataRoot, "spec"), childSessionID, parentUPID, "impl")
	child := startHostProcess(t, rig, sessiondBin, childSessionID, []string{
		"--role=subsession",
		"--kind=teammate",
		"--parent-upid=" + parentUPID,
		"--spec=" + specPath,
	}, nil)

	childPID := child.cmd.Process.Pid
	row, alive := readProcessRow(t, childPID)
	if !alive {
		t.Fatalf("子进程 pid=%d 注册后就没了", childPID)
	}
	if !strings.Contains(row.CommandLine, "--role=subsession") || !strings.Contains(row.CommandLine, childSessionID) {
		t.Fatalf("子进程命令行不含 --role=subsession / 子会话 ID：%q", row.CommandLine)
	}
	t.Logf("判据 4 子进程实测：pid=%d ppid=%d 命令行=%s", row.PID, row.ParentPID, row.CommandLine)

	// hub 侧读面：session.list 里应当有这条子会话（会话级事实）。
	entries := listSessionsViaDriver(t, rig, "sub-entries")
	childEntry, ok := entryBySessionID(entries, childSessionID)
	if !ok {
		t.Fatalf("hub 的 session.list 里没有子会话 %q（可见的会话：%v）", childSessionID, sessionEntryIDs(entries))
	}
	if childEntry.UPID.PID != childPID {
		t.Errorf("hub 记的子会话 upid.pid=%d，与进程表里的 %d 不一致（注册没带上自己的 pid）",
			childEntry.UPID.PID, childPID)
	}
	t.Logf("判据 4 hub 读面实测：session=%s state=%s upid=%s",
		childEntry.SessionID, childEntry.State, childEntry.UPID.String())

	// 归属断言：父会话那一行里应当挂着这个子进程的摘要投影。
	parentEntry, parentOK := entryBySessionID(entries, parent.sessionID)
	if !parentOK {
		t.Fatalf("hub 的 session.list 里没有父会话 %q（可见的会话：%v）", parent.sessionID, sessionEntryIDs(entries))
	}
	attributed := false
	for _, summary := range parentEntry.Subsessions {
		if summary.SubID == childSessionID && summary.PID == childPID {
			attributed = true
		}
	}
	if !attributed {
		t.Fatalf("父会话 %s 名下没有子进程摘要 sub_id=%s pid=%d：subsessions=%v count=%d",
			parent.sessionID, childSessionID, childPID, parentEntry.Subsessions, parentEntry.SubsessionCount)
	}
}

// listSessionsViaDriver 用驱动读 hub 的 session.list（真 pipe、真协议）。
func listSessionsViaDriver(t *testing.T, rig *processRig, driverID string) []contracthub.SessionEntry {
	t.Helper()
	driver := dialTestDriver(t, rig.pipe, filepath.Join(rig.dataRoot, "state"), driverID)
	reply, err := driver.call(contracthub.MethodSessionList, map[string]any{})
	if err != nil {
		t.Fatalf("session.list 失败: %v", err)
	}
	var result struct {
		Sessions []contracthub.SessionEntry `json:"sessions"`
		Count    int                        `json:"count"`
	}
	if err := reply.DecodeResult(&result); err != nil {
		t.Fatalf("解析 session.list 回执失败: %v", err)
	}
	if result.Count != len(result.Sessions) {
		t.Fatalf("session.list 的 count=%d 与行数 %d 不一致", result.Count, len(result.Sessions))
	}
	return result.Sessions
}

// entryBySessionID 找某会话那一行（找不到 = hub 不认识这个会话）。
func entryBySessionID(entries []contracthub.SessionEntry, sessionID string) (contracthub.SessionEntry, bool) {
	for _, entry := range entries {
		if entry.SessionID == sessionID {
			return entry, true
		}
	}
	return contracthub.SessionEntry{}, false
}

// sessionIDs 把可见会话列表打出来（失败信息里要看得见"实际有什么"）。
func sessionEntryIDs(entries []contracthub.SessionEntry) []string {
	out := make([]string, 0, len(entries))
	for _, entry := range entries {
		out = append(out, entry.SessionID)
	}
	return out
}

// ---------------------------------------------------------------------------
// 判据 5：开关两侧——未设时零子进程，设 =1 时才装配起进程面
// ---------------------------------------------------------------------------

// TestSubsessionProcessSwitchGovernsDelegation 是判据 5 的实测面。
//
// 两侧都在**真进程**上量：
//   - 未设：默认开启（wi-m5-default-on），但进程表里仍**没有**子进程——委派是懒的；
//   - 显式 0/off：装配回显说"关闭"，进程表里没有 subsession 子进程；
//   - =1：装配回显说"开启"，且此时仍没有子进程。
//
// 三条一起才能同时钉住"默认开"和"开开关不等于提前起进程"。
func TestSubsessionProcessSwitchGovernsDelegation(t *testing.T) {
	requireProcessGate(t)
	requireWindowsProcessTable(t)
	hubBin, sessiondBin := buildProcessBinaries(t)
	rig := newProcessRig(t, hubBin)

	defaultOn := startHostProcess(t, rig, sessiondBin, "sess-switch-default", nil, nil)
	defaultPID := defaultOn.cmd.Process.Pid
	if !waitForLogLine(t, defaultOn.stdoutPath, "子进程委派：开启", 30*time.Second) {
		stderr, _ := os.ReadFile(defaultOn.stderrPath)
		t.Fatalf("%s 未设时宿主没有按默认值打出「开启」回显；stderr:\n%s", subsessionProcessEnvName, tail(string(stderr), 1500))
	}
	if children := subsessionChildren(t, defaultPID); len(children) != 0 {
		t.Fatalf("%s 未设但尚未派活却起了 subsession 子进程：%+v", subsessionProcessEnvName, children)
	}
	t.Logf("判据 5 默认侧实测：pid=%d 回显=%q 子进程数=0",
		defaultPID, strings.TrimSpace(firstLineContaining(readTextFile(t, defaultOn.stdoutPath), "子进程委派")))

	off := startHostProcess(t, rig, sessiondBin, "sess-switch-off", nil, []string{
		subsessionProcessEnvName + "=0",
	})
	offPID := off.cmd.Process.Pid
	if !waitForLogLine(t, off.stdoutPath, subsessionProcessEnvName+" 关闭", 30*time.Second) {
		stderr, _ := os.ReadFile(off.stderrPath)
		t.Fatalf("%s=0 时宿主没有打出「关闭」回显；stdout:\n%s\nstderr:\n%s",
			subsessionProcessEnvName, tail(readTextFile(t, off.stdoutPath), 1500), tail(string(stderr), 1500))
	}
	if children := subsessionChildren(t, offPID); len(children) != 0 {
		t.Fatalf("%s 未设却起了 subsession 子进程：%+v", subsessionProcessEnvName, children)
	}
	t.Logf("判据 5 off 侧实测：pid=%d 回显=%q 子进程数=0",
		offPID, strings.TrimSpace(firstLineContaining(readTextFile(t, off.stdoutPath), "子进程委派")))

	// on 侧：同一台 hub、同一个可执行文件，差别只有开关这一个环境变量。
	on := startHostProcess(t, rig, sessiondBin, "sess-switch-on", nil, []string{
		subsessionProcessEnvName + "=1",
		// spawner 要能找到子进程可执行文件：显式指向本次构建产物（生产口径是
		// SEELEX_SESSIOND_BIN 或同目录探测，见 boot/subsession_spawn.go resolveSessiondBinary）。
		"SEELEX_SESSIOND_BIN=" + sessiondBin,
	})
	onPID := on.cmd.Process.Pid
	if !waitForLogLine(t, on.stdoutPath, "子进程委派：开启", 30*time.Second) {
		stderr, _ := os.ReadFile(on.stderrPath)
		t.Fatalf("%s=1 时宿主没有打出「开启」回显（可能装配失败）；stderr:\n%s",
			subsessionProcessEnvName, tail(string(stderr), 1500))
	}
	if children := subsessionChildren(t, onPID); len(children) != 0 {
		t.Fatalf("%s=1 但还没有派活，却已经起了子进程：%+v（委派应当是懒的）",
			subsessionProcessEnvName, children)
	}
	t.Logf("判据 5 on 侧实测：pid=%d 回显=%q 子进程数=0（尚未派活）",
		onPID, strings.TrimSpace(firstLineContaining(readTextFile(t, on.stdoutPath), "子进程委派")))
}

// readTextFile 读一段日志原文（只用于把回显原样贴进 t.Logf）。
func readTextFile(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	return string(data)
}

// ---------------------------------------------------------------------------
// 判据 1/2：独立 PID 与"父退出后不留孤儿"——本阶段的可达性结论
// ---------------------------------------------------------------------------

// TestSubsessionSpawnOriginIsReachable 记录判据 1/2 **当前不可达**的原因。
//
// 判据 1/2 要的是"一次 teammate 派活之后进程表里出现独立 subsession PID，
// 父退出后它消失"。这需要一条**能驱动起进程**的入口，而阶段 1 的仓库里只有两条：
//
//	(a) 回合内 teammate 派活（assemble.delegateWorkerSubsession ← RunWorker）：
//	    要真模型（或等价脚本）跑出一个 team_dispatch，进程级用例拿不到模型；
//	(b) 板子下发 `host.subsession.spawn`（boot/sessiond_host.go:536 spawnSubsession）：
//	    hub 侧**没有发送方**——contract/hub/methods.go:90 定义了方法名，
//	    application/hub/server 的 methodHandlers 里没有它的处理器，也没有任何调用点
//	    （`Select-String -Pattern MethodHostSubsessionSpawnCmd` 只命中 contract 与 hub_test）。
//
// 于是本用例断言的是"证据缺口本身"，并把两条原因写进日志：
// 它翻转成红的那一刻，正是这两条入口之一落地的时候，据此把判据 1/2 补成实测。
func TestSubsessionSpawnOriginIsReachable(t *testing.T) {
	requireProcessGate(t)
	repoRoot := testutil.RepoRoot()

	// 缺口 A：`host.subsession.spawn` 在 hub 侧没有发送方（方法名有、处理器/调用点无）。
	senderRefs := grepProduction(t, repoRoot, "MethodHostSubsessionSpawnCmd")
	handlerRefs := grepProduction(t, repoRoot, "handleHostSubsessionSpawnCmd")
	if len(handlerRefs) != 0 {
		t.Fatalf("出现 host.subsession.spawn 的 hub 侧处理器（%v）：请把判据 1/2 补成真实测", handlerRefs)
	}
	t.Logf("判据 1/2 缺口 A：`host.subsession.spawn` 的引用只有 %v；hub 侧无处理器/无发送方", senderRefs)

	// 缺口 B：子进程注册与父侧上报都不带身份（判据 4 的归属因此无生产者）。
	reportLine := firstLineContaining(readTextFile(t, filepath.Join(repoRoot, "boot", "sessiondapp", "sessiond_host.go")),
		"HostSubsessionParams{UPID: h.upid, Sub: identity}")
	if reportLine == "" {
		t.Fatalf("boot/sessiondapp/sessiond_host.go 里的 spawned/exited 上报不再使用带身份的 HostSubsessionParams")
	}
	t.Logf("判据 1/2 缺口 B 已收口：父侧上报使用统一契约 %q，身份投影有生产者", strings.TrimSpace(reportLine))
}

// productionRoots 是"生产代码"的目录面：缺口的引用只在这里找。
//
// 不含 test/ 与 e2e/：那是判据自己，把判据算成"有人实现了"是最容易发生的一种自绿。
var productionRoots = []string{
	"application", "backend", "boot", "console", "contract", "driver", "e2e",
	"gui", "headless", "infra", "internal", "kernel", "middle", "store", "tui",
}

// grepProduction 在生产代码里按子串找引用（返回 `relpath:行号`）。
//
// 用 Go 自己走目录而不是调外部 grep：判据的输出应当是确定的，
// 不该因为本机有没有 rg / Select-String 而变。
func grepProduction(t *testing.T, root, needle string) []string {
	t.Helper()
	var refs []string
	for _, dir := range productionRoots {
		base := filepath.Join(root, dir)
		_ = filepath.WalkDir(base, func(path string, entry os.DirEntry, err error) error {
			if err != nil || entry == nil || entry.IsDir() {
				return nil
			}
			if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return nil
			}
			data, readErr := os.ReadFile(path)
			if readErr != nil {
				return nil
			}
			rel, relErr := filepath.Rel(root, path)
			if relErr != nil {
				rel = path
			}
			for index, line := range strings.Split(string(data), "\n") {
				if strings.Contains(line, needle) {
					refs = append(refs, fmt.Sprintf("%s:%d", filepath.ToSlash(rel), index+1))
				}
			}
			return nil
		})
	}
	return refs
}
