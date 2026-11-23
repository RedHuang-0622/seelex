package sessiondapp

// subsession_reap_test.go — 强杀路径的收尸（wi-m1c-reap）与"可驱动面"的判据。
//
// 三个判据，三个都用**真进程**量（子进程是 subsession_spawn_test.go 里那个替身：
// 只抄 argv/env/spec、报 pid、然后一直活着等父来杀）：
//
//	1. `TestSubsessionSpawnerOptionsDriveSpawnCommand`：装配面（`SubsessionSpawnerOptions`
//	   的 Parent/Reports）能给父身份 —— 这正是 test 包过去拿不到的那条缝；
//	2. `TestSubsessionJobCloseKillsChildWithoutKill`：**父死子亡**的 OS 级保证——
//	   只关 Job 句柄、不发 Kill，子进程就得从进程表消失（父被 taskkill /F 时唯一还会
//	   发生的事就是"句柄随进程关闭"）；
//	3. `TestSubsessionReapingFaceTellsTruth` / `TestParentPIDFromUPIDKey`：退化面与
//	   父 PID 解析是**说真话**的纯函数（判错方向的后果是"对外主张了一个不成立的保证"）。

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/RedHuang-0622/seelex/backend/workunit"
	"github.com/RedHuang-0622/seelex/contract/dto"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
)

// spawnerParentUPID 造一个"本进程即父"的 UPID（与生产路径同形：Key() 里带 pid）。
func spawnerParentUPID(epoch uint64) contracthub.UPID {
	return contracthub.UPID{
		SessionID: "sess-reap", Epoch: epoch, PID: os.Getpid(), StartedAt: time.Now().UTC(),
	}.Normalize()
}

// TestSubsessionSpawnerOptionsDriveSpawnCommand 是判据 3（可驱动面）的判据。
//
// 断言的是**装配面能接上父身份**，不是"某个内部函数能被调用"：
// 全程不碰未导出的 attach（本测试同包，真要绕过缝直接调它太容易了——那就等于什么都没测）。
func TestSubsessionSpawnerOptionsDriveSpawnCommand(t *testing.T) {
	helper := buildSubsessionHelper(t)
	stateDir := t.TempDir()
	outDir := t.TempDir()
	reports := &recordingSubsessionReports{}
	parent := spawnerParentUPID(1)

	// 关键：父身份与上报口**只从选项来**。
	spawner := newTestSpawner(t, SubsessionSpawnerOptions{
		Binary: helper, StorePath: filepath.Join(t.TempDir(), "sessions"), StateDir: stateDir,
		Env:     append(os.Environ(), "SEELEX_TEST_SUBSESSION_OUT="+outDir),
		Parent:  parent,
		Reports: reports,
	})
	defer spawner.KillAll("测试收尾")

	raw := []byte(`{"role_name":"impl","tools_policy":"readonly","execution":{"session_id":"impl-wi-reap"}}`)
	result, err := spawner.SpawnCommand(context.Background(), contracthub.HostSubsessionSpawnParams{
		SessionID: "sess-reap", SubSessionID: "impl-wi-reap", Kind: SessiondKindTeammate,
		RoleName: "impl", Spec: raw,
	})
	if err != nil {
		t.Fatalf("装配面给了父身份，SpawnCommand 仍然拒绝（缝没开）: %v", err)
	}
	if result.PID <= 0 {
		t.Fatalf("SpawnCommand 回执 pid=%d（>0 才算真起了进程）", result.PID)
	}
	t.Logf("可驱动面实测：Options.Parent/Reports 装配后 SpawnCommand 成立（sub=%s pid=%d）",
		result.SubSessionID, result.PID)

	// argv 里父身份与 UPID.Key() 逐字相同（选项里的 Parent 真的传下去了）。
	argv := readHelperLines(t, outDir, "argv.txt")
	requireArg(t, argv, "--parent-upid="+parent.Key())

	// 上报口也是选项接上的那一个：起一次。
	reports.require(t, "impl-wi-reap", 1, 0)

	if err := spawner.Shutdown("测试收尾", 10*time.Second); err != nil {
		t.Fatalf("Shutdown（收尸）失败: %v", err)
	}
	if got := spawner.Live(); got != 0 {
		t.Fatalf("Shutdown 之后登记簿还剩 %d 个", got)
	}
	reports.require(t, "impl-wi-reap", 1, 1)
}

// TestSubsessionJobCloseKillsChildWithoutKill 是**父死子亡**的 OS 级判据。
//
// 复现的正是 `taskkill /F` 那一刻：父进程不会执行任何 Go 代码，会发生的事只有
// "父持有的句柄随进程关闭"。所以这里**只**调 closeTree（不 Kill、不 Wait），
// 然后看子进程是不是自己从进程表消失了——那就是 KILL_ON_JOB_CLOSE 在起作用。
//
// 只在 Job 真的可用时判定（非 Windows / Job 退化则 skip 并说明）：
// 那不成立时"父死子亡"本来就没有 OS 级保证，用例不该假装有。
func TestSubsessionJobCloseKillsChildWithoutKill(t *testing.T) {
	helper := buildSubsessionHelper(t)
	if runtime.GOOS != "windows" {
		t.Skip("KILL_ON_JOB_CLOSE 是 Windows 的 Job 语义；POSIX 上 Close 是空操作，" +
			"父死子亡只能靠子侧父存活监控（见 subsession_parentwatch.go）")
	}
	spawner := newTestSpawner(t, SubsessionSpawnerOptions{
		Binary: helper, StorePath: filepath.Join(t.TempDir(), "sessions"), StateDir: t.TempDir(),
		Env:    append(os.Environ(), "SEELEX_TEST_SUBSESSION_OUT="+t.TempDir()),
		Parent: spawnerParentUPID(3),
	})
	if !spawner.jobBackstop {
		t.Skip("本机建不出 Job（受限环境/组策略）：这条判据的前提不成立，不假装通过")
	}
	defer spawner.KillAll("测试收尾")

	process, err := spawner.Spawn(context.Background(), workunit.SubsessionSpawnRequest{
		ParentSessionID: "sess-reap", SubSessionID: "impl-wi-close",
		Kind: workunit.KindSubagent, RoleName: "impl",
		Member: dto.TeamMember{RoleName: "impl"},
	})
	if err != nil {
		t.Fatalf("Spawn: %v", err)
	}
	pid := process.PID()
	// 它不能自己退出：替身睡 60 秒。查不到就是前置不成立（不是本用例的结论）。
	time.Sleep(200 * time.Millisecond)
	if alive, rows := processTableHasPID(t, pid); !alive {
		t.Fatalf("子进程 pid=%d 起来就没了，前置不成立：\n%s", pid, rows)
	}

	// —— 只关句柄，不发 Kill ——
	spawner.closeTree()
	// 判据注记（2026-11-21）：这里**不再**用 `tree.Degraded()==true` 当"句柄已关"
	// 的探针。Degraded 的语义是"这棵树只配按 PID 杀"（挂载事实判据），2026-11-20
	// 起以 attachSucceeded 为锚、Close 后读数稳定——拿它当 Close 探针是判据误用
	// （健康树 Close 后 Degraded 仍是 false，这才是对的）。"句柄关没关"的 OS 级
	// 验收就是下面这条：KILL_ON_JOB_CLOSE 生效 ⇒ 子进程从进程表消失。
	gone := false
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if alive, _ := processTableHasPID(t, pid); !alive {
			gone = true
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if !gone {
		rows, _, _ := tasklistPID(pid)
		t.Fatalf("关掉 Job 句柄 5 秒后子进程 pid=%d 仍在进程表里（父死子亡不成立）：\n%s", pid, rows)
	}
	t.Logf("父死子亡实测：只 closeTree（无 Kill）后 pid=%d 从进程表消失", pid)

	// 收尾：句柄已关，登记簿靠 Wait 才能清（这就是为什么 KillAll 与 Close 两道都要）。
	_ = process.Kill("测试收尾")
	process.Wait()
}

// TestSubsessionReapingFaceTellsTruth 钉住"退化面说真话"。
//
// 两个方向都断言：Job 可用时回显**必须**说 Job；不可用时**必须**说"没有 OS 级兜底"。
// 只断言前者会漏掉最坏的失效方向——把"没有保证"说成"有保证"。
func TestSubsessionReapingFaceTellsTruth(t *testing.T) {
	cases := []struct {
		name     string
		goos     string
		degraded bool
		backstop bool
		must     []string
		mustNot  []string
	}{
		{
			name: "windows + Job 建成", goos: "windows", degraded: false, backstop: true,
			must:    []string{"Job Object（KILL_ON_JOB_CLOSE）", "子侧父存活监控"},
			mustNot: []string{"退化"},
		},
		{
			name: "windows + Job 建不出来", goos: "windows", degraded: true, backstop: false,
			must:    []string{"退化", "**没有** OS 级兜底", "drain/Shutdown"},
			mustNot: []string{"KILL_ON_JOB_CLOSE"},
		},
		{
			name: "非 windows（无 Job 语义）", goos: "linux", degraded: false, backstop: false,
			must:    []string{"退化", "非 Windows", "**没有** OS 级兜底"},
			mustNot: []string{"KILL_ON_JOB_CLOSE"},
		},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			if got := subsessionJobBackstop(testCase.goos, testCase.degraded); got != testCase.backstop {
				t.Fatalf("subsessionJobBackstop(%q, degraded=%v) = %v，want %v",
					testCase.goos, testCase.degraded, got, testCase.backstop)
			}
			face := subsessionReapingFace(testCase.goos, testCase.degraded)
			for _, want := range testCase.must {
				if !strings.Contains(face, want) {
					t.Fatalf("收尸面回显缺 %q：%s", want, face)
				}
			}
			for _, banned := range testCase.mustNot {
				if strings.Contains(face, banned) {
					t.Fatalf("收尸面回显不该出现 %q（会让人以为有保证）：%s", banned, face)
				}
			}
			t.Logf("%s → %s", testCase.name, face)
		})
	}
}

// TestSubsessionDegradedSpawnSaysSo 钉住逐次 spawn 的退化告警：
// Job 已经关掉（父正在退出）之后再起进程，必须**当场**说出来，不能靠装配那一刻的回显兜。
func TestSubsessionDegradedSpawnSaysSo(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("本判据测的是 Windows Job 关闭后的退化告警（POSIX 上 Close 是空操作）")
	}
	helper := buildSubsessionHelper(t)
	var errOut bytes.Buffer
	spawner := newTestSpawner(t, SubsessionSpawnerOptions{
		Binary: helper, StorePath: filepath.Join(t.TempDir(), "sessions"), StateDir: t.TempDir(),
		Env:    append(os.Environ(), "SEELEX_TEST_SUBSESSION_OUT="+t.TempDir()),
		Parent: spawnerParentUPID(2), ErrOut: &errOut, Out: &errOut,
	})
	if !spawner.jobBackstop {
		t.Skip("本机建不出 Job：这条判据的前提不成立")
	}
	// 父进入退出流程（Shutdown 关掉 Job）之后，再起一个进程 = Job 已经不在。
	if err := spawner.Shutdown("测试：先关 Job", time.Second); err != nil {
		t.Fatalf("Shutdown（零活进程）失败: %v", err)
	}
	_, err := spawner.Spawn(context.Background(), workunit.SubsessionSpawnRequest{
		ParentSessionID: "sess-reap", SubSessionID: "impl-wi-late",
		Kind: workunit.KindSubagent, RoleName: "impl",
		Member: dto.TeamMember{RoleName: "impl"},
	})
	if err != nil {
		t.Fatalf("Spawn: %v", err)
	}
	defer spawner.KillAll("测试收尾")
	text := errOut.String()
	if !strings.Contains(text, "收尸面退化") || !strings.Contains(text, "impl-wi-late") {
		t.Fatalf("Job 已关闭却仍起进程，回显必须明说退化（实际输出：\n%s）", text)
	}
	t.Logf("退化告警实测：%s", firstLineWith(text, "收尸面退化"))
}

// firstLineWith 取第一条含子串的行（把回显原文贴进日志）。
func firstLineWith(text, contains string) string {
	for _, line := range strings.Split(text, "\n") {
		if strings.Contains(line, contains) {
			return strings.TrimSpace(line)
		}
	}
	return ""
}

// TestSubsessionParentWatchExitsWhenParentGone 钉住子侧兜底的两个方向。
//
//   - 父 PID 不在了 → 监控**必须**退出（否则兜底②等于没接）；
//   - 父 PID 还在 → 监控**不许**退（误杀一个正常 subsession 比留孤儿更糟）。
//
// 这里不接宿主（`a.host` 为零值）：监控的判据是"发现父没了并把退出动作发出去"，
// 而退出动作本身是宿主既有的 Shutdown（另有用例钉它）。所以本用例只量轮询这一格。
func TestSubsessionParentWatchExitsWhenParentGone(t *testing.T) {
	t.Run("父已消失：监控退出并留下告警", func(t *testing.T) {
		var out bytes.Buffer
		app := &SessiondApp{opts: SessiondOptions{
			Role: SessiondRoleSubsession, Out: &out, ErrOut: &out,
			// 一个打不开的 PID（Windows 的 PID 是 4 的倍数且远小于这个数）。
			ParentUPID: "sess-gone|e1|p2147483632|2026-11-02T00:00:00Z",
		}}
		stop, done := app.watchParentProcess()
		defer stop()
		select {
		case <-done:
		case <-time.After(6 * subsessionParentPollInterval):
			t.Fatalf("父 PID 不在了，监控却还在转（兜底②没接上）；回显：\n%s", out.String())
		}
		if text := out.String(); !strings.Contains(text, "自我 drain 退出") {
			t.Fatalf("父消失时没有留下可核的告警；回显：\n%s", text)
		}
		t.Logf("兜底②实测：%s", firstLineWith(out.String(), "已不在进程表里"))
	})

	t.Run("父还活着：监控不许误退", func(t *testing.T) {
		var out bytes.Buffer
		app := &SessiondApp{opts: SessiondOptions{
			Role: SessiondRoleSubsession, Out: &out, ErrOut: &out,
			ParentUPID: spawnerParentUPID(4).Key(), // 父 = 本测试进程，活着
		}}
		stop, done := app.watchParentProcess()
		select {
		case <-done:
			stop()
			t.Fatalf("父进程还活着，监控却退出了（会误杀正常 subsession）；回显：\n%s", out.String())
		case <-time.After(3 * subsessionParentPollInterval):
		}
		stop() // 幂等：内部 sync.Once
		if strings.Contains(out.String(), "自我 drain 退出") {
			t.Fatalf("父还活着却打出了「父已消失」的告警：\n%s", out.String())
		}
	})
}

// TestParentPIDFromUPIDKey 钉住父 PID 的解析口径（读成 0 会被静默当成"不监控"）。
func TestParentPIDFromUPIDKey(t *testing.T) {
	cases := []struct {
		name string
		key  string
		want int
	}{
		{"生产口径（UPID.Key）", "sess-main|e3|p4321|2026-11-02T00:00:00Z", 4321},
		{"会话 ID 里有分隔符也不靠下标", "sess|weird|e1|p77|2026-11-02T00:00:00Z", 77},
		{"空串", "", 0},
		{"没有 pid 段", "sess-main|e3", 0},
		{"pid 段不是数字", "sess-main|e3|pabc|x", 0},
		{"pid 为 0 等于没有", "sess-main|e3|p0|x", 0},
		{"负数不认", "sess-main|e3|p-5|x", 0},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			if got := parentPIDFromUPIDKey(testCase.key); got != testCase.want {
				t.Fatalf("parentPIDFromUPIDKey(%q) = %d，want %d", testCase.key, got, testCase.want)
			}
		})
	}
}
