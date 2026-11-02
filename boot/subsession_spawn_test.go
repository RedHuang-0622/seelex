package boot

// subsession_spawn_test.go — 阶段 1（m1-spawn）的**进程级**判据。
//
// 这里不"声称"能起进程，而是真的起一个、在进程表里查到它、再让父收尸并确认它消失。
// 子进程用的是测试现场现编的一个小程序（只做三件事：把 argv/env/spec 抄到文件、
// 报告自己的 pid、一直活着等父来杀）——判据是 spawner 的机制（argv / spec 文件 /
// env 累加 / Kill / Wait），不是那个程序自己的语义，所以替身比真 sessiond 更稳
// （真 sessiond 要连板上的管道，一断链就自己退了，观察窗口不可控）。

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/RedHuang-0622/seelex/backend/workunit"
	"github.com/RedHuang-0622/seelex/contract/dto"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
)

// ---------------------------------------------------------------------------
// 判据 1：spawn 后 PID 在进程表里真实存在；父 Shutdown 后该 PID 消失
// ---------------------------------------------------------------------------

func TestSubsessionSpawnStartsRealProcessAndReapsIt(t *testing.T) {
	helper := buildSubsessionHelper(t)
	stateDir := t.TempDir()
	outDir := t.TempDir()
	reports := &recordingSubsessionReports{}
	// 父环境里塞一个"脏"的委派开关：子进程环境必须被 childEnv 重写（开关不继承）。
	base := append(os.Environ(),
		subsessionProcessEnv+"=1",
		"SEELEX_TEST_SUBSESSION_OUT="+outDir,
	)
	spawner := newTestSpawner(t, SubsessionSpawnerOptions{
		Binary: helper, StorePath: filepath.Join(t.TempDir(), "sessions"), StateDir: stateDir, Env: base,
	})
	parent := contracthub.UPID{
		SessionID: "sess-main", Epoch: 3, PID: os.Getpid(), StartedAt: time.Now().UTC(),
	}.Normalize()
	spawner.attach(parent, reports)

	worktree := filepath.Join(stateDir, "wt")
	process, err := spawner.Spawn(context.Background(), workunit.SubsessionSpawnRequest{
		ParentSessionID: "sess-main",
		SubSessionID:    "impl-wi-1",
		Kind:            workunit.KindTeammate,
		RoleName:        "impl",
		WorkItemID:      "wi-1",
		Member: dto.TeamMember{
			RoleName: "impl", ToolsPolicy: ToolsPolicyReadOnly,
			SystemPrompt: "你是 impl", Plugins: []string{"backend"},
		},
		Worktree: worktree,
	})
	if err != nil {
		t.Fatalf("Spawn: %v", err)
	}
	pid := process.PID()
	if pid <= 0 {
		t.Fatalf("Spawn 拿到的 PID = %d（必须 > 0）", pid)
	}
	handle, ok := process.(*subsessionProcess)
	if !ok {
		t.Fatalf("Spawn 交回的句柄不是真进程实现：%T", process)
	}
	if got := spawner.Live(); got != 1 {
		t.Fatalf("活着的子进程登记簿 = %d，want 1（收尸的全部事实来源）", got)
	}

	// —— 前一次实测：进程真的在 ——
	if alive, rows := processTableHasPID(t, pid); !alive {
		t.Fatalf("spawn 之后进程表里查不到 pid=%d：\n%s", pid, rows)
	}

	// 子进程抄回来的三份事实：argv / env / spec。
	argv := readHelperLines(t, outDir, "argv.txt")
	requireArg(t, argv, "--role="+SessiondRoleSubsession)
	requireArg(t, argv, "--kind="+SessiondKindTeammate)
	requireArg(t, argv, "--session-id=impl-wi-1")
	requireArg(t, argv, "--parent-upid="+parent.Key())
	requireArg(t, argv, "--store="+spawner.opts.StorePath)
	requireArg(t, argv, "--state-dir="+stateDir)
	specPath := requireArgPrefix(t, argv, "--spec=")
	if dir := filepath.Dir(specPath); dir != filepath.Join(stateDir, subsessionSpecDirName) {
		t.Fatalf("spec 临时文件落在 %s，要求落在 --state-dir 下的 %s", dir, subsessionSpecDirName)
	}
	if hasArgPrefix(argv, "--pipe-path=") {
		t.Fatal("没配管道时不该带 --pipe-path（子进程自己解析默认值）")
	}

	// 层数：父是顶层（没有这一项）→ 子得 1，且环境里只有一个同名项。
	env := readHelperLines(t, outDir, "env.txt")
	depthValues := valuesOfKey(env, subsessionDepthEnv)
	if len(depthValues) != 1 || depthValues[0] != "1" {
		t.Fatalf("%s 在子进程环境里 = %v，want 恰好一个 \"1\"（唯一累加点：父 0 → 子 1）",
			subsessionDepthEnv, depthValues)
	}
	if got := valuesOfKey(env, subsessionProcessEnv); len(got) != 0 {
		t.Fatalf("委派开关不该继承给子进程，实际 = %v", got)
	}

	// spec：父写下的那一份就是子读到的这一份（身份 / 成员行 / 场地 / 执行面）。
	specRaw := readHelperFile(t, outDir, "spec.json")
	if err != nil {
		t.Fatalf("子进程没抄到 spec：%v", err)
	}
	var spec TeammateSpec
	if err := json.Unmarshal(specRaw, &spec); err != nil {
		t.Fatalf("spec 不是合法 JSON: %v\n%s", err, specRaw)
	}
	if spec.RoleName != "impl" || spec.ToolsPolicy != ToolsPolicyReadOnly || spec.SystemPrompt != "你是 impl" {
		t.Fatalf("spec 的成员行不对：%+v", spec.TeamMember)
	}
	if spec.Execution.SessionID != "impl-wi-1" || spec.Execution.MaxSubsessions != 0 {
		t.Fatalf("spec 的执行面不对：%+v（max_subsessions 必须是 0）", spec.Execution)
	}
	if spec.Site.Worktree != worktree {
		t.Fatalf("spec 的场地 = %q，want %q", spec.Site.Worktree, worktree)
	}

	// —— 父 Shutdown：Kill 全部 → 等全部 Wait 返回 ——
	if err := spawner.Shutdown("测试收尾", 10*time.Second); err != nil {
		t.Fatalf("Shutdown（收尸）失败: %v", err)
	}
	// —— 后一次实测：该 PID 消失 ——
	if alive, rows := processTableHasPID(t, pid); alive {
		t.Fatalf("父 Shutdown 之后 pid=%d 仍在进程表里（孤儿）：\n%s", pid, rows)
	}
	if got := spawner.Live(); got != 0 {
		t.Fatalf("Shutdown 之后登记簿还剩 %d 个（没收干净）", got)
	}
	exit := handle.Exit()
	if exit.PID != pid || exit.Err == nil {
		t.Fatalf("被父 Kill 的终态必须带原因：%+v", exit)
	}
	// 两个上报点是同一个点：起一次、退一次，各一条。
	reports.require(t, "impl-wi-1", 1, 1)

	// spec 的清理：subagent 那条子进程不读 spec，父必须兜底删掉（提示词不许留盘）。
	if _, statErr := os.Stat(specPath); !os.IsNotExist(statErr) {
		t.Fatalf("子进程退出后 spec 残留在盘上（%s）: %v", specPath, statErr)
	}
}

// TestSpawnCommandWritesGivenSpecVerbatim 钉住板命令那条路：spec **原样**落盘。
func TestSpawnCommandWritesGivenSpecVerbatim(t *testing.T) {
	helper := buildSubsessionHelper(t)
	stateDir := t.TempDir()
	outDir := t.TempDir()
	spawner := newTestSpawner(t, SubsessionSpawnerOptions{
		Binary: helper, StorePath: filepath.Join(t.TempDir(), "sessions"), StateDir: stateDir,
		PipePath: `\\.\pipe\seelex-test`, Env: append(os.Environ(), "SEELEX_TEST_SUBSESSION_OUT="+outDir),
	})
	spawner.attach(contracthub.UPID{
		SessionID: "sess-main", Epoch: 1, PID: os.Getpid(), StartedAt: time.Now().UTC(),
	}.Normalize(), &recordingSubsessionReports{})

	raw := []byte(`{"role_name":"impl","tools_policy":"readonly","execution":{"session_id":"impl-wi-2"}}`)
	result, err := spawner.SpawnCommand(context.Background(), contracthub.HostSubsessionSpawnParams{
		SessionID: "sess-main", SubSessionID: "impl-wi-2", Kind: SessiondKindTeammate,
		RoleName: "impl", Spec: raw, DeadlineMS: 0,
	})
	if err != nil {
		t.Fatalf("SpawnCommand: %v", err)
	}
	defer spawner.KillAll("测试收尾")
	if result.PID <= 0 || result.SessionID != "sess-main" || result.SubSessionID != "impl-wi-2" {
		t.Fatalf("回执不对：%+v", result)
	}
	got := readHelperFile(t, outDir, "spec.json")
	if err != nil {
		t.Fatalf("子进程没抄到 spec：%v", err)
	}
	if string(got) != string(raw) {
		t.Fatalf("板给的 spec 必须原样落盘（父不解释第二遍）：\n got=%s\nwant=%s", got, raw)
	}
	argv := readHelperLines(t, outDir, "argv.txt")
	requireArg(t, argv, "--pipe-path="+spawner.opts.PipePath)
}

// ---------------------------------------------------------------------------
// 判据 2：深度闸 fail-closed + 唯一累加点
// ---------------------------------------------------------------------------

func TestSubsessionDepthFailClosed(t *testing.T) {
	cases := []struct {
		raw  string
		want int
		note string
	}{
		{"", 0, "没有这一项 = 顶层"},
		{"0", 0, "顶层显式写 0"},
		{"1", 1, "第 1 层"},
		{"2", 2, "第 2 层"},
		{"abc", 1, "解析失败按 >= 1 保守算"},
		{"-1", 1, "负数按 >= 1 保守算"},
		{" 1 ", 1, "两侧空白不算脏值"},
	}
	for _, testCase := range cases {
		t.Run(fmt.Sprintf("%q", testCase.raw), func(t *testing.T) {
			t.Setenv(subsessionDepthEnv, testCase.raw)
			if got := subsessionDepth(); got != testCase.want {
				t.Fatalf("%s=%q → %d，want %d（%s）", subsessionDepthEnv, testCase.raw, got, testCase.want, testCase.note)
			}
		})
	}

	// 脏值必须**拒掉** subsession 启动，且错误文案里带着原值。
	// "1" 就是"手工把 env 设成 1 再起 subsession"那条验收。
	for _, raw := range []string{"1", "abc", "-1", "2"} {
		t.Run("refuse "+raw, func(t *testing.T) {
			t.Setenv(subsessionDepthEnv, raw)
			_, err := RunSessiond(SessiondOptions{
				Version: "test", Role: SessiondRoleSubsession, Kind: SessiondKindTeammate,
				RoleName: "impl", ParentUPID: "upid-parent",
			})
			if err == nil {
				t.Fatalf("%s=%q 必须拒绝 subsession 启动（失效方向朝少起进程）", subsessionDepthEnv, raw)
			}
			if !strings.Contains(err.Error(), "不得再嵌套") || !strings.Contains(err.Error(), raw) {
				t.Fatalf("拒绕文案必须点名原值：%v", err)
			}
			t.Logf("拒绕文案：%v", err)
		})
	}
}

func TestSubsessionDepthEnvHasOneAccumulationPoint(t *testing.T) {
	cases := []struct {
		name  string
		env   string
		base  []string
		want  string
		count int
	}{
		{
			name: "顶层 → 子得 1", env: "", want: "1", count: 1,
			base: []string{"PATH=/bin", subsessionDepthEnv + "=7"},
		},
		{
			name: "第 1 层 → 孙得 2", env: "1", want: "2", count: 1,
			base: []string{"PATH=/bin"},
		},
		{
			name: "脏值 → 保守算第 1 层，子得 2", env: "abc", want: "2", count: 1,
			base: []string{"PATH=/bin"},
		},
		{
			name: "同名项大小写不同也要被剔除", env: "0", want: "1", count: 1,
			base: []string{"path=/bin", "seelex_subsession_depth=9", subsessionProcessEnv + "=1"},
		},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Setenv(subsessionDepthEnv, testCase.env)
			env := childEnv(testCase.base)
			values := valuesOfKey(env, subsessionDepthEnv)
			if len(values) != testCase.count || values[0] != testCase.want {
				t.Fatalf("%s = %v，want 恰好一个 %q（剔除继承项 + 显式写本进程层数+1）",
					subsessionDepthEnv, values, testCase.want)
			}
			if got := valuesOfKey(env, subsessionProcessEnv); len(got) != 0 {
				t.Fatalf("委派开关不该继承：%v", got)
			}
		})
	}
}

// ---------------------------------------------------------------------------
// 判据 3：父 Shutdown 路径上的那一步（SessiondHost.reapSubsessions）
// ---------------------------------------------------------------------------

// TestHostReapSubsessionsKillsChildren 钉住"父 Shutdown → 先 Kill 全部子进程 →
// 等全部收尸"这条路径，且**不留孤儿**。
//
// 这里直接把 spawner 挂到宿主的字段上（不走 attachSubsessions）：attachSubsessions
// 会把宿主自己设成上报点，而宿主的上报要走板连接；本用例判的是收尸这一步，
// 不需要一条假管道，也不想为了它造一个假 client。
func TestHostReapSubsessionsKillsChildren(t *testing.T) {
	helper := buildSubsessionHelper(t)
	stateDir := t.TempDir()
	outDir := t.TempDir()
	spawner := newTestSpawner(t, SubsessionSpawnerOptions{
		Binary: helper, StorePath: filepath.Join(t.TempDir(), "sessions"), StateDir: stateDir,
		Env: append(os.Environ(), "SEELEX_TEST_SUBSESSION_OUT="+outDir),
	})
	parent := contracthub.UPID{
		SessionID: "sess-main", Epoch: 2, PID: os.Getpid(), StartedAt: time.Now().UTC(),
	}.Normalize()
	spawner.attach(parent, &recordingSubsessionReports{})

	host := &SessiondHost{
		opts: HostOptions{SessionID: "sess-main", Out: os.Stdout, ErrOut: os.Stderr},
		upid: parent,
	}
	host.subsessions = spawner

	process, err := spawner.Spawn(context.Background(), workunit.SubsessionSpawnRequest{
		ParentSessionID: "sess-main", SubSessionID: "impl-wi-3",
		Kind: workunit.KindSubagent, RoleName: "impl",
		Member: dto.TeamMember{RoleName: "impl"},
	})
	if err != nil {
		t.Fatalf("Spawn: %v", err)
	}
	pid := process.PID()
	if alive, rows := processTableHasPID(t, pid); !alive {
		t.Fatalf("收尸前进程表里查不到 pid=%d：\n%s", pid, rows)
	}
	if err := host.reapSubsessions("测试退出", 10*time.Second); err != nil {
		t.Fatalf("reapSubsessions: %v", err)
	}
	if alive, rows := processTableHasPID(t, pid); alive {
		t.Fatalf("父 Shutdown 路径之后 pid=%d 仍在（孤儿）：\n%s", pid, rows)
	}
}

// ---------------------------------------------------------------------------
// 判据 4：开关决定"委派 / 进程内原路"（默认关）
// ---------------------------------------------------------------------------

// fakeSubsessionPort 只在"装上了什么"这一格上记事（开关的判据就是它）。
type fakeSubsessionPort struct {
	installed workunit.SubsessionSpawner
	calls     int
}

func (f *fakeSubsessionPort) SetSubsessionSpawner(spawner workunit.SubsessionSpawner) {
	f.calls++
	f.installed = spawner
}

func TestSubsessionProcessSwitchGatesDelegation(t *testing.T) {
	helper := buildSubsessionHelper(t)
	app := &SessiondApp{opts: SessiondOptions{
		StorePath: filepath.Join(t.TempDir(), "sessions"), StateDir: t.TempDir(),
		Out: io.Discard, ErrOut: io.Discard,
	}}

	// 未设（默认）：不装端口 —— 执行面拿到 nil 就是原来那条进程内路径。
	t.Setenv(subsessionProcessEnv, "")
	port := &fakeSubsessionPort{}
	if got := app.attachSubsessionSpawner(port); got != nil || port.installed != nil || port.calls != 0 {
		t.Fatalf("开关未设时必须不委派：spawner=%v installed=%v calls=%d", got, port.installed, port.calls)
	}

	// 设成 1：装上真进程 spawner（二进制探测走 SEELEX_SESSIOND_BIN）。
	t.Setenv("SEELEX_SESSIOND_BIN", helper)
	t.Setenv(subsessionProcessEnv, "1")
	if got := app.attachSubsessionSpawner(port); got == nil || port.installed != got || port.calls != 1 {
		t.Fatalf("开关=1 时必须装上端口：spawner=%v installed=%v calls=%d", got, port.installed, port.calls)
	}

	// 认字面量而不是"非空"：写成 true 不算开（多一种拼法就多一种"看起来开了"）。
	port = &fakeSubsessionPort{}
	t.Setenv(subsessionProcessEnv, "true")
	if got := app.attachSubsessionSpawner(port); got != nil || port.installed != nil {
		t.Fatalf("%s=true 不该算开（只认 1）", subsessionProcessEnv)
	}
}

// ---------------------------------------------------------------------------
// 测试装置
// ---------------------------------------------------------------------------

var (
	helperBuildOnce sync.Once
	helperBuildPath string
	helperBuildErr  error
)

// buildSubsessionHelper 现场编一个"真进程子会话"的替身（整个包只编一次）。
func buildSubsessionHelper(t *testing.T) string {
	t.Helper()
	helperBuildOnce.Do(func() {
		helperBuildPath, helperBuildErr = buildHelperBinary()
	})
	if helperBuildErr != nil {
		t.Skipf("编不出 helper 二进制（%v）：本用例要真起进程，环境不支持时如实跳过而不是假装通过", helperBuildErr)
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

// 只做三件事：把 argv / env / spec 抄到文件、报自己的 pid、一直活着等父来收尸。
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
	binary := filepath.Join(dir, "subsession-helper"+exeSuffix())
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

// recordingSubsessionReports 记下两个上报点的调用（"同一个点"的判据）。
type recordingSubsessionReports struct {
	mu      sync.Mutex
	spawned []string
	exited  []string
}

func (r *recordingSubsessionReports) ReportSubsessionSpawned(subID string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.spawned = append(r.spawned, subID)
	return nil
}

func (r *recordingSubsessionReports) ReportSubsessionExited(subID string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.exited = append(r.exited, subID)
	return nil
}

func (r *recordingSubsessionReports) require(t *testing.T, subID string, spawned, exited int) {
	t.Helper()
	r.mu.Lock()
	defer r.mu.Unlock()
	if countOf(r.spawned, subID) != spawned || countOf(r.exited, subID) != exited {
		t.Fatalf("上报点调用次数不对：spawned=%v exited=%v（want spawned %d / exited %d）",
			r.spawned, r.exited, spawned, exited)
	}
}

func countOf(items []string, want string) int {
	count := 0
	for _, item := range items {
		if item == want {
			count++
		}
	}
	return count
}

// processTableHasPID 是"进程真的在不在"的**两条独立读数**：
// `os.FindProcess`（能拿到句柄）与系统进程表（tasklist）。
//
// 判据以进程表为准：Windows 上 Kill 之后句柄可能仍在，单看 FindProcess 会把
// "已死"读成"还在"。两条都打在日志里，人可以直接核。
func processTableHasPID(t *testing.T, pid int) (bool, string) {
	t.Helper()
	_, findErr := os.FindProcess(pid)
	rows, listed, listErr := tasklistPID(pid)
	t.Logf("进程表读数 pid=%d：os.FindProcess 可用=%v（err=%v） tasklist 命中=%v\n%s",
		pid, findErr == nil, findErr, listed, rows)
	if listErr != nil {
		// 没有 tasklist 的平台：退回 FindProcess（并如实说明用了哪条判据）。
		t.Logf("tasklist 不可用（%v）：本次判据退回 os.FindProcess", listErr)
		return findErr == nil, rows
	}
	return listed, rows
}

// tasklistPID 查系统进程表里有没有这个 PID（输出原样返回，贴进报告就是实测证据）。
func tasklistPID(pid int) (string, bool, error) {
	command := exec.Command("tasklist", "/FI", fmt.Sprintf("PID eq %d", pid), "/NH", "/FO", "CSV")
	output, err := command.CombinedOutput()
	text := strings.TrimSpace(string(output))
	if err != nil {
		return text, false, err
	}
	return text, strings.Contains(text, fmt.Sprintf(`"%d"`, pid)), nil
}

// readHelperLines 读子进程抄回来的那份文件（等它写出来）。
func readHelperLines(t *testing.T, dir, name string) []string {
	t.Helper()
	text := strings.TrimSpace(string(readHelperFile(t, dir, name)))
	if text == "" {
		return nil
	}
	return strings.Split(text, "\n")
}

// readHelperFile 等子进程把某份文件写出来再读。
//
// 必须等：子进程是**异步**开始的——`Spawn` 返回只代表进程起来了，
// 不代表它已经把 argv / spec 抄完（读早了就是一条假失败）。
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

// valuesOfKey 取 env 里某个键的全部取值（键名大小写不敏感：Windows 口径）。
func valuesOfKey(env []string, key string) []string {
	var values []string
	for _, item := range env {
		name, value, ok := strings.Cut(item, "=")
		if ok && strings.EqualFold(name, key) {
			values = append(values, value)
		}
	}
	return values
}

func requireArg(t *testing.T, argv []string, want string) {
	t.Helper()
	for _, arg := range argv {
		if arg == want {
			return
		}
	}
	t.Fatalf("子进程 argv 缺少 %q，实际：\n%s", want, strings.Join(argv, "\n"))
}

func requireArgPrefix(t *testing.T, argv []string, prefix string) string {
	t.Helper()
	for _, arg := range argv {
		if rest, ok := strings.CutPrefix(arg, prefix); ok {
			return rest
		}
	}
	t.Fatalf("子进程 argv 缺少前缀 %q，实际：\n%s", prefix, strings.Join(argv, "\n"))
	return ""
}

func hasArgPrefix(argv []string, prefix string) bool {
	for _, arg := range argv {
		if strings.HasPrefix(arg, prefix) {
			return true
		}
	}
	return false
}
