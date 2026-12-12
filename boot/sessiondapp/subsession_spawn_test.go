package sessiondapp

// subsession_spawn_test.go — 阶段 1（m1-spawn）的**进程级**判据。
//
// 这里不"声称"能起进程，而是真的起一个、在进程表里查到它、再让父收尸并确认它消失。
// 子进程用的是测试现场现编的一个小程序（只做三件事：把 argv/env/spec 抄到文件、
// 报告自己的 pid、一直活着等父来杀）——判据是 spawner 的机制（argv / spec 文件 /
// env 累加 / Kill / Wait），不是那个程序自己的语义，所以替身比真 sessiond 更稳
// （真 sessiond 要连板上的管道，一断链就自己退了，观察窗口不可控）。
//
// **但深度闸那条判据必须用真二进制**（wi-m1d-depth）：闸在真 `seelex-sessiond` 的
// `normalizeSessiond` 里，替身永远"起得来"、证明不了放行。见
// TestRealSessiondChildPassesDepthGate（现场编 `infra/sessiond`，不是替身）。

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
	"github.com/RedHuang-0622/seelex/internal/pluginstest"
	"github.com/RedHuang-0622/seelex/internal/startup"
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

	// 层数：父是顶层（不是 subsession）→ 子进程的**祖先层数是 0**
	// （wi-m1d-depth：它自己是第 1 层 subsession，但它的父是 session 角色），
	// 且环境里只有一个同名项。写成 1 的话子进程会被自己的深度闸拒——那就是这次的 bug。
	env := readHelperLines(t, outDir, "env.txt")
	depthValues := valuesOfKey(env, subsessionDepthEnv)
	if len(depthValues) != 1 || depthValues[0] != "0" {
		t.Fatalf("%s 在子进程环境里 = %v，want 恰好一个 \"0\"（唯一累加点：顶层 session → 子得 0）",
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
		self  bool
		want  string
		count int
	}{
		{
			// wi-m1d-depth：顶层 session 起的子进程**祖先层数是 0**（它自己是第 1 层，
			// 但它的父是 session 角色）——这一格就是"生产路径能真起 subsession"。
			name: "顶层 → 子得 0", env: "", self: false, want: "0", count: 1,
			base: []string{"PATH=/bin", subsessionDepthEnv + "=7"},
		},
		{
			// subsession 起的孙进程祖先层数是 1 → 被 normalizeSessiond 拒（"第 2 层"）。
			name: "subsession → 子得 1", env: "", self: true, want: "1", count: 1,
			base: []string{"PATH=/bin"},
		},
		{
			// 已经带着祖先层数的进程（生产路径上不该出现）：累加仍然只发生一次。
			name: "祖先 1 且自己是 subsession → 子得 2", env: "1", self: true, want: "2", count: 1,
			base: []string{"PATH=/bin"},
		},
		{
			name: "脏值 → 保守算第 1 层，子得 1", env: "abc", self: false, want: "1", count: 1,
			base: []string{"PATH=/bin"},
		},
		{
			name: "同名项大小写不同也要被剔除", env: "0", self: false, want: "0", count: 1,
			base: []string{"path=/bin", "seelex_subsession_depth=9", subsessionProcessEnv + "=1"},
		},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Setenv(subsessionDepthEnv, testCase.env)
			env := childEnv(testCase.base, testCase.self)
			values := valuesOfKey(env, subsessionDepthEnv)
			if len(values) != testCase.count || values[0] != testCase.want {
				t.Fatalf("%s = %v，want 恰好一个 %q（剔除继承项 + 显式写子进程的祖先层数）",
					subsessionDepthEnv, values, testCase.want)
			}
			if got := valuesOfKey(env, subsessionProcessEnv); len(got) != 0 {
				t.Fatalf("委派开关不该继承：%v", got)
			}
		})
	}
}

// ---------------------------------------------------------------------------
// 判据 1b（wi-m1d-depth）：早拒 —— 本进程已是 subsession 时不许再派生
// ---------------------------------------------------------------------------

// TestSpawnRefusedWhenSelfIsSubsession 钉住 start 里的**早拒**：环境闸的报错发生在
// 孩子进程里（父只看得到一个立刻退出、只留几行 stderr 的子进程），早拒让父在自己
// 这一侧就拿到一条可归因的错误。
//
// 判据三件：① 两条入口都返回错误且文案点名原因与出口；② **没有**起出任何进程
// （登记簿为 0）；③ 没有留下 spec 临时文件（早拒发生在写盘之前）。
func TestSpawnRefusedWhenSelfIsSubsession(t *testing.T) {
	helper := buildSubsessionHelper(t)
	stateDir := t.TempDir()
	outDir := t.TempDir()
	spawner := newTestSpawner(t, SubsessionSpawnerOptions{
		Binary: helper, StorePath: filepath.Join(t.TempDir(), "sessions"), StateDir: stateDir,
		Env:              append(os.Environ(), "SEELEX_TEST_SUBSESSION_OUT="+outDir),
		SelfIsSubsession: true,
	})
	parent := contracthub.UPID{
		SessionID: "sess-parent", Epoch: 2, PID: os.Getpid(), StartedAt: time.Now().UTC(),
	}.Normalize()
	spawner.attach(parent, &recordingSubsessionReports{})

	_, err := spawner.Spawn(context.Background(), workunit.SubsessionSpawnRequest{
		ParentSessionID: "sess-parent", SubSessionID: "impl-wi-9",
		Kind: workunit.KindTeammate, RoleName: "impl",
		Member: dto.TeamMember{RoleName: "impl"},
	})
	requireDeriveRefusal(t, "Spawn", err)

	_, cmdErr := spawner.SpawnCommand(context.Background(), contracthub.HostSubsessionSpawnParams{
		SessionID: "sess-parent", SubSessionID: "impl-wi-10", Kind: SessiondKindTeammate,
		RoleName: "impl", Spec: []byte(`{"role_name":"impl"}`),
	})
	requireDeriveRefusal(t, "SpawnCommand", cmdErr)

	if got := spawner.Live(); got != 0 {
		t.Fatalf("早拒必须发生在起进程之前：登记簿 = %d，want 0", got)
	}
	specDir := filepath.Join(stateDir, subsessionSpecDirName)
	if entries, readErr := os.ReadDir(specDir); readErr == nil && len(entries) > 0 {
		names := make([]string, 0, len(entries))
		for _, entry := range entries {
			names = append(names, entry.Name())
		}
		t.Fatalf("早拒不该写 spec 临时文件，实际留下 %v（早拒必须在写盘之前）", names)
	}
}

// requireDeriveRefusal 断言"派生被拒"这条错误：文案必须点名原因与出口，而不是一句泛泛的失败。
func requireDeriveRefusal(t *testing.T, entry string, err error) {
	t.Helper()
	if err == nil {
		t.Fatalf("%s 在 subsession 里必须报错拒绝（单层分工：D2）", entry)
	}
	for _, want := range []string{"不得再派生", "回父会话派生"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("%s 的拒绕文案缺少 %q：%v", entry, want, err)
		}
	}
	t.Logf("%s 早拒文案：%v", entry, err)
}

// ---------------------------------------------------------------------------
// 判据 1c（wi-m1d-depth）：**真 seelex-sessiond** 在顶层会话下起得来，不因深度闸退出
// ---------------------------------------------------------------------------

// TestRealSessiondChildPassesDepthGate 用**真二进制**（现场编 `infra/sessiond`，不是替身）
// 走一遍生产路径：顶层 session 装配 spawner → Spawn → 子进程真启动、真活着、stderr 里
// **没有**闸门报错。
//
// 为什么非要有这一条：替身永远"起得来"，它证明不了深度闸放行——闸在真
// `seelex-sessiond` 的 `normalizeSessiond` 里。wi-m1d-depth 这个 bug 的表现正是
// "顶层起的子进程拿到 1 → 启动即被自己的闸拒"，替身用例全程绿灯也发现不了。
func TestRealSessiondChildPassesDepthGate(t *testing.T) {
	pluginstest.SkipIfMissing(t)
	if testing.Short() {
		t.Skip("真二进制用例：-short 下跳过（编 seelex-sessiond 要几秒）")
	}
	binary := buildRealSessiond(t)
	stateDir := t.TempDir()
	storePath := filepath.Join(t.TempDir(), "sessions")
	if err := os.MkdirAll(storePath, 0o700); err != nil {
		t.Fatalf("建 store 目录失败: %v", err)
	}
	var outBuf, errBuf syncBuffer
	spawner := newTestSpawner(t, SubsessionSpawnerOptions{
		Binary: binary, StorePath: storePath, StateDir: stateDir,
		// 真 sessiond 的装配面要求"责任链上至少有一个插件根"（零插件它会自己退出，
		// 那是装配依赖缺失、不是深度闸）：显式把仓库的 plugins/ 指给它，免把
		// "环境里没插件"读成"闸放行了但进程还是死了"。
		Env: append(os.Environ(), "SEELEX_PLUGINS="+repoPluginsDir(t)),
		// 父侧回显一起收进缓冲：子进程的 stderr 与父的告警都在这一份文本里。
		Out: &outBuf, ErrOut: &errBuf,
	})
	parent := contracthub.UPID{
		SessionID: "sess-main", Epoch: 1, PID: os.Getpid(), StartedAt: time.Now().UTC(),
	}.Normalize()
	spawner.attach(parent, &recordingSubsessionReports{})

	process, err := spawner.Spawn(context.Background(), workunit.SubsessionSpawnRequest{
		ParentSessionID: "sess-main", SubSessionID: "impl-real-1",
		Kind: workunit.KindSubagent, RoleName: "impl",
		Member: dto.TeamMember{RoleName: "impl"},
	})
	if err != nil {
		t.Fatalf("Spawn 真 sessiond 失败: %v", err)
	}
	pid := process.PID()
	defer func() {
		_ = process.Kill("用例收尾")
		exit := process.Wait()
		t.Logf("真 sessiond 子进程收尸读数：pid=%d exit=%d err=%v", exit.PID, exit.ExitCode, exit.Err)
	}()

	// 真 sessiond 起来后要读 spec、装装配、连板：给它一段稳定的观察窗口。
	time.Sleep(3 * time.Second)
	stderr := errBuf.String()
	alive, rows := processTableHasPID(t, pid)
	t.Logf("子进程 stderr（原样）：\n%s\n进程存活读数：alive=%v\n%s", stderr, alive, rows)

	// 闸门文案直接用 `normalizeSessiond` 的原话（boot/sessiond.go，一字不改）当判据。
	for _, gateText := range []string{"不得再嵌套", "需要更深的分工请回父会话派生"} {
		if strings.Contains(stderr, gateText) {
			t.Fatalf("真 sessiond 子进程被深度闸拒了（childEnv 又把层数加多了）：含 %q\nstderr:\n%s",
				gateText, stderr)
		}
	}
	if !alive {
		t.Fatalf("真 sessiond 子进程没在跑（pid=%d）：stderr 无闸门报错但进程已退出，需要人看退出原因\nstderr:\n%s\n%s",
			pid, stderr, rows)
	}
	// 父侧"子进程已起"那一行是同一事实的父视角。
	if !strings.Contains(outBuf.String(), "子进程已起：sub=impl-real-1") {
		t.Fatalf("父侧没有落下起进程的回显：\n%s", outBuf.String())
	}
}

var (
	realSessiondOnce sync.Once
	realSessiondPath string
	realSessiondErr  error
)

// buildRealSessiond 现场编 `infra/sessiond`（整个包只编一次）。
//
// 用 `go build <import path>` 而不是拼相对输出路径：测试的 cwd 是 boot/，包路径形式
// 由模块解析、与 cwd 无关。编不出来就如实跳过（环境不支持时别假装通过）。
func buildRealSessiond(t *testing.T) string {
	t.Helper()
	realSessiondOnce.Do(func() {
		goBin, err := exec.LookPath("go")
		if err != nil {
			realSessiondErr = fmt.Errorf("找不到 go 命令: %w", err)
			return
		}
		out := filepath.Join(os.TempDir(),
			fmt.Sprintf("seelex-sessiond-realtest-%d%s", os.Getpid(), startup.ExeSuffix()))
		command := exec.Command(goBin, "build", "-o", out, "github.com/RedHuang-0622/seelex/infra/sessiond")
		command.Env = append(os.Environ(), "GO111MODULE=on", "GOWORK=off", "GOFLAGS=")
		if output, buildErr := command.CombinedOutput(); buildErr != nil {
			realSessiondErr = fmt.Errorf("go build infra/sessiond 失败: %w\n%s", buildErr, output)
			return
		}
		realSessiondPath = out
	})
	if realSessiondErr != nil {
		t.Skipf("编不出真 seelex-sessiond（%v）：本用例要真二进制，环境不支持时如实跳过", realSessiondErr)
	}
	return realSessiondPath
}

// repoPluginsDir 找仓库的 plugins/ 根（本包目录 boot/ → ../plugins）。
//
// 找不到就跳过用例：真 sessiond 没有插件根会自己退出，那样"进程活着"这条判据
// 会拿一个装配缺失去冤枉深度闸。
func repoPluginsDir(t *testing.T) string {
	t.Helper()
	dir, err := filepath.Abs(filepath.Join("..", "plugins"))
	if err != nil {
		t.Skipf("解析仓库 plugins/ 目录失败（%v）", err)
	}
	if info, statErr := os.Stat(dir); statErr != nil || !info.IsDir() {
		t.Skipf("仓库 plugins/ 目录不可用（%s）：真 sessiond 需要插件根", dir)
	}
	return dir
}

// syncBuffer 是并发安全的 writer：父侧回显与子进程的 stderr 由不同 goroutine 写，
// 用例读的时候必须加锁（不加就是数据竞争，`-race` 下直接失败）。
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
		// B9：session 角色已不装本地派生器；「默认开、旧开关退役」的判据落在仍装它的
		// subsession 角色上（B10 删除派生器时本用例随实现同批删除）。
		Role:      SessiondRoleSubsession,
		StorePath: filepath.Join(t.TempDir(), "sessions"), StateDir: t.TempDir(),
		Out: io.Discard, ErrOut: io.Discard,
	}}
	t.Setenv("SEELEX_SESSIOND_BIN", helper)

	// 默认（不设）= **开**：teammate 那条委派路径默认就交给真子进程。
	t.Setenv(subsessionProcessEnv, "")
	port := &fakeSubsessionPort{}
	if got := app.attachSubsessionSpawner(port, nil); got == nil || port.installed != got || port.calls != 1 {
		t.Fatalf("不设 %s 时应当默认装配端口（默认开）：spawner=%v installed=%v calls=%d",
			subsessionProcessEnv, got, port.installed, port.calls)
	}

	// M2 D18：跨进程派生为强制产品路径，旧开关 SEELEX_SUBSESSION_PROCESS=0/false/off/no 退役，
	// 无论设为任何值都必须装配 SubsessionSpawner，不再回退同进程。
	for _, off := range []string{"0", "false", "off", "no", "OFF"} {
		port := &fakeSubsessionPort{}
		t.Setenv(subsessionProcessEnv, off)
		if got := app.attachSubsessionSpawner(port, nil); got == nil || port.installed != got || port.calls != 1 {
			t.Fatalf("M2 强制跨进程：%s=%s 不得再关闭端口装配：spawner=%v installed=%v calls=%d",
				subsessionProcessEnv, off, got, port.installed, port.calls)
		}
	}

	// 显式开：1/true/on/yes 都算。
	for _, on := range []string{"1", "true", "on", "yes"} {
		port := &fakeSubsessionPort{}
		t.Setenv(subsessionProcessEnv, on)
		if got := app.attachSubsessionSpawner(port, nil); got == nil || port.installed != got {
			t.Fatalf("%s=%s 应当装配端口：spawner=%v installed=%v",
				subsessionProcessEnv, on, got, port.installed)
		}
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

// recordingSubsessionReports 记下两个上报点的调用（"同一个点"的判据）。
//
// wi-m2-identity 起它记的是**整段身份**：不上身份就没法证明 pid/role/kind 等逐格
// 真的有来源（只有 sub_id 的版本正是这次要修的那半绿）。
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
		t.Fatalf("上报点调用次数不对：spawned=%v exited=%v（want spawned %d / exited %d）",
			subIDsOf(r.spawned), subIDsOf(r.exited), spawned, exited)
	}
}

// identityOf 取某个 sub_id 在某个上报点上的身份段（找不到即失败）。
func (r *recordingSubsessionReports) identityOf(t *testing.T, point string, subID string) contracthub.SubsessionIdentity {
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
	t.Fatalf("%s 上报里没有 sub=%s 的身份段（现有 %v）", point, subID, subIDsOf(items))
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

// TestHostInterruptPausesSubsessionsWithoutKilling 钉住 2026-12-03 重构后的急停语义：
// host.interrupt 只停当前回合（cancel 主 ctx）、写暂停位，**不杀**委派出去的子进程——
// 子代理是"暂停"，上下文与进程保留；只有全局退出（Shutdown/Kill）才终止进程。
//
// 与它配套的两条语义在别处钉：
//   - 子宿主自己的暂停由板级级联 host.interrupt 完成（application/hub/server 的用例）；
//   - 全局退出的 Kill 语义不变（subsession_reap_test.go 的 Shutdown 收尸用例）。
func TestHostInterruptPausesSubsessionsWithoutKilling(t *testing.T) {
	helper := buildSubsessionHelper(t)
	spawner := newTestSpawner(t, SubsessionSpawnerOptions{
		Binary: helper, StorePath: filepath.Join(t.TempDir(), "sessions"), StateDir: t.TempDir(),
		Env: append(os.Environ(), "SEELEX_TEST_SUBSESSION_OUT="+t.TempDir()),
	})
	defer spawner.KillAll("用例收尾")
	parent := contracthub.UPID{
		SessionID: "sess-main", Epoch: 2, PID: os.Getpid(), StartedAt: time.Now().UTC(),
	}.Normalize()
	spawner.attach(parent, &recordingSubsessionReports{})

	stopCalls := 0
	host := &SessiondHost{
		opts: HostOptions{
			SessionID: "sess-main", Out: io.Discard, ErrOut: io.Discard,
			// 停止端口：应用层的队列两阶段 + 暂停位（这里只要证明宿主**先**调它）。
			StopTurn: func(sessionID string, clearQueue bool) bool {
				stopCalls++
				if sessionID != "sess-main" {
					t.Errorf("StopTurn sessionID = %q, want sess-main", sessionID)
				}
				return true
			},
		},
		upid: parent,
	}
	host.subsessions = spawner
	turnCtx, cancelTurn := context.WithCancel(context.Background())
	host.running = "turn-1"
	host.cancel = cancelTurn

	process, err := spawner.Spawn(context.Background(), workunit.SubsessionSpawnRequest{
		ParentSessionID: "sess-main", SubSessionID: "impl-wi-stop",
		Kind: workunit.KindSubagent, RoleName: "impl",
		Member: dto.TeamMember{RoleName: "impl"},
	})
	if err != nil {
		t.Fatalf("Spawn: %v", err)
	}
	pid := process.PID()
	if alive, _ := processTableHasPID(t, pid); !alive {
		t.Fatalf("急停前进程表里查不到 pid=%d", pid)
	}

	host.interrupt("", false)
	select {
	case <-turnCtx.Done():
	case <-time.After(time.Second):
		t.Fatal("急停后主回合 ctx 没有被取消")
	}
	if stopCalls != 1 {
		t.Fatalf("StopTurn 调用次数 = %d, want 1（暂停位必须先于打断本轮写入）", stopCalls)
	}
	if !host.Paused() {
		t.Fatal("急停后宿主应处于暂停态（可读事实，不靠“没在跑”推断）")
	}
	// 子进程必须**仍然活着**（暂停不杀）。
	time.Sleep(300 * time.Millisecond)
	if alive, rows := processTableHasPID(t, pid); !alive {
		t.Fatalf("急停后子进程 pid=%d 已被杀死（应是只暂停）：\n%s", pid, rows)
	}
	// 全局退出才终止进程：KillAll 之后登记簿与进程表都收敛。
	spawner.KillAll("全局退出")
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if alive, _ := processTableHasPID(t, pid); !alive {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	alive, rows := processTableHasPID(t, pid)
	t.Fatalf("全局退出后子进程 pid=%d 仍存活（alive=%v）：\n%s", pid, alive, rows)
}
