package sessiondapp

// sessiond_idle_test.go —— D27（空闲休眠）的两类判据：
//
//  1. **正向**：阈值只有一个、判据只有一个；一次空闲窗口只休眠一次，有活动就复位，
//     下一次空闲重新计时；休眠失败**不许**变成宿主退场（只报一句、下一轮再判）。
//  2. **反向（最关键）**：仓里没有 sessiond 的自退路径 —— 宿主包（`boot/`）里
//     一处 `os.Exit` / `syscall.Exit` / `log.Fatal*` 都没有，入口里唯一的出口是
//     `app.Serve()` 返回之后，且入口不长任何计时器（生命周期判断只有一处）。
//
// 进程级的那一半（超过阈值后进程还在、连接还在、能被一次投递唤醒）在
// `test/sessiond_idle_process_test.go`（`SEELEX_PROCESS_TEST=1`）。

import (
	"bytes"
	"errors"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
)

func TestParseIdleSuspendAcceptsOffAndDurations(t *testing.T) {
	cases := []struct {
		in      string
		want    time.Duration
		wantErr bool
	}{
		{in: "30m", want: 30 * time.Minute},
		{in: "90s", want: 90 * time.Second},
		{in: "0", want: 0},
		{in: "off", want: 0},
		{in: "OFF", want: 0},
		{in: "", want: 0},
		{in: "-5m", wantErr: true},
		{in: "半分钟", wantErr: true},
	}
	for _, testCase := range cases {
		got, err := ParseIdleSuspend(testCase.in)
		if testCase.wantErr {
			if err == nil {
				t.Fatalf("ParseIdleSuspend(%q) 应显式拒绝，却返回 %s", testCase.in, got)
			}
			continue
		}
		if err != nil {
			t.Fatalf("ParseIdleSuspend(%q): %v", testCase.in, err)
		}
		if got != testCase.want {
			t.Fatalf("ParseIdleSuspend(%q) = %s，want %s", testCase.in, got, testCase.want)
		}
	}
	// 缺省值只有一个来源：入口用它填 --idle-suspend。
	if DefaultIdleSuspend != 30*time.Minute {
		t.Fatalf("缺省休眠阈值 = %s，want 30m（D27 口径）", DefaultIdleSuspend)
	}
}

// idleLoopRig 是一个可读的休眠判据现场：phase 与动作都由用例摆。
type idleLoopRig struct {
	phase   string
	calls   int
	outcome idleSuspendOutcome
	err     error
	out     *bytes.Buffer
	errOut  *bytes.Buffer
	loop    *idleSuspendLoop
}

func newIdleLoopRig(threshold time.Duration) *idleLoopRig {
	rig := &idleLoopRig{
		phase:  contracthub.HostPhaseBusy,
		out:    &bytes.Buffer{},
		errOut: &bytes.Buffer{},
	}
	rig.loop = &idleSuspendLoop{
		threshold: threshold,
		now:       time.Now,
		phase:     func() string { return rig.phase },
		suspend: func() (idleSuspendOutcome, error) {
			rig.calls++
			return rig.outcome, rig.err
		},
		sessionID: "s-idle-loop",
		out:       rig.out,
		errOut:    rig.errOut,
	}
	return rig
}

// TestIdleSuspendFiresOncePerIdleWindow 钉住"一个判据、一个阈值、一次空闲只睡一次"。
func TestIdleSuspendFiresOncePerIdleWindow(t *testing.T) {
	rig := newIdleLoopRig(10 * time.Minute)
	base := time.Date(2026, 11, 9, 12, 0, 0, 0, time.UTC)

	// 忙着的时候，等多久都不睡。
	rig.loop.step(base)
	rig.loop.step(base.Add(2 * time.Hour))
	if rig.calls != 0 {
		t.Fatalf("有在跑回合（phase=%s）时不得休眠，实际动作 %d 次", rig.phase, rig.calls)
	}
	if !rig.loop.idleSince.IsZero() {
		t.Fatalf("忙的时候不得开始计空闲")
	}

	// 转空闲：第一次观测只起计，不到阈值不睡。
	rig.phase = contracthub.HostPhaseIdle
	rig.loop.step(base)
	if rig.calls != 0 {
		t.Fatalf("刚转入空闲就睡了（阈值还没到）")
	}
	rig.loop.step(base.Add(9 * time.Minute))
	if rig.calls != 0 {
		t.Fatalf("空闲 9m < 阈值 10m 就睡了")
	}

	// 到阈值：睡一次。
	rig.outcome = idleSuspendOutcome{EngineUnloaded: true}
	rig.loop.step(base.Add(10 * time.Minute))
	if rig.calls != 1 {
		t.Fatalf("空闲到阈值应休眠一次，实际 %d 次", rig.calls)
	}
	if !strings.Contains(rig.out.String(), "空闲休眠：已释放会话驻留") {
		t.Fatalf("休眠回显缺少口径说明：%q", rig.out.String())
	}
	// 休眠之后仍然"空闲"：不许每个检查周期都再睡一遍。
	rig.loop.step(base.Add(11 * time.Minute))
	rig.loop.step(base.Add(30 * time.Minute))
	if rig.calls != 1 {
		t.Fatalf("同一段空闲窗口只该休眠一次，实际 %d 次（%q）", rig.calls, rig.out.String())
	}

	// 有活动 = 唤醒：复位后下一次空闲要重新计时、再睡一次。
	rig.phase = contracthub.HostPhaseBusy
	rig.loop.step(base.Add(31 * time.Minute))
	rig.phase = contracthub.HostPhaseIdle
	rig.loop.step(base.Add(32 * time.Minute))
	rig.loop.step(base.Add(41 * time.Minute))
	if rig.calls != 1 {
		t.Fatalf("第二段空闲才过 9m 就睡了（计时没复位）")
	}
	rig.loop.step(base.Add(42 * time.Minute))
	if rig.calls != 2 {
		t.Fatalf("第二段空闲到阈值应再休眠一次，实际 %d 次", rig.calls)
	}
}

// TestIdleSuspendRefusalIsNotAnExit 钉住"释放面拒绝 / 动作失败都不是退场"：
// 判据只报一句、下一轮再判，宿主主循环的结论一个字节不变。
func TestIdleSuspendRefusalIsNotAnExit(t *testing.T) {
	rig := newIdleLoopRig(time.Minute)
	base := time.Date(2026, 11, 9, 12, 0, 0, 0, time.UTC)
	rig.phase = contracthub.HostPhaseIdle
	rig.loop.step(base)

	// ① 释放面拒绝（桥侧本体保持驻留）：报一句，不重复报。
	rig.outcome = idleSuspendOutcome{EngineUnloaded: true, Stranded: "仍是桥的活跃别名"}
	rig.loop.step(base.Add(time.Minute))
	if rig.calls != 1 {
		t.Fatalf("应尝试休眠一次，实际 %d 次", rig.calls)
	}
	if !strings.Contains(rig.errOut.String(), "仍是桥的活跃别名") {
		t.Fatalf("拒绝理由必须说出来：%q", rig.errOut.String())
	}

	// ② 动作直接失败（例如引擎还有调用在飞）：只报一句，不认成"已休眠"，下一轮再判。
	rig2 := newIdleLoopRig(time.Minute)
	rig2.phase = contracthub.HostPhaseIdle
	rig2.err = errors.New("engine: session \"s-idle-loop\" is busy")
	rig2.loop.step(base)
	rig2.loop.step(base.Add(time.Minute))
	if rig2.calls != 1 || rig2.loop.slept {
		t.Fatalf("失败那次不得认成已休眠：calls=%d slept=%v", rig2.calls, rig2.loop.slept)
	}
	if !strings.Contains(rig2.errOut.String(), "空闲休眠未成") {
		t.Fatalf("失败必须留一句原因：%q", rig2.errOut.String())
	}
}

// TestIdleSuspendTickIsResolutionNotThreshold 钉住"检查周期不是第二个阈值"。
func TestIdleSuspendTickIsResolutionNotThreshold(t *testing.T) {
	cases := []struct{ threshold, want time.Duration }{
		{threshold: 30 * time.Minute, want: time.Minute},
		{threshold: 8 * time.Minute, want: time.Minute},
		{threshold: 2 * time.Second, want: time.Second},
		{threshold: 400 * time.Millisecond, want: time.Second},
	}
	for _, testCase := range cases {
		if got := idleSuspendTick(testCase.threshold); got != testCase.want {
			t.Fatalf("idleSuspendTick(%s) = %s，want %s", testCase.threshold, got, testCase.want)
		}
	}
}

// TestIdleSuspendRunExitsOnlyOnStop 钉住循环的**唯一**退出条件：外部 stop。
// 它休眠多少次都不会自己结束（这就是"不主动退出"的本地形态）。
func TestIdleSuspendRunExitsOnlyOnStop(t *testing.T) {
	rig := newIdleLoopRig(30 * time.Millisecond)
	rig.phase = contracthub.HostPhaseIdle
	stop := make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		rig.loop.run(10*time.Millisecond, stop)
	}()
	time.Sleep(120 * time.Millisecond)
	select {
	case <-done:
		t.Fatalf("没有 stop 时循环自己结束了（这就是 self-exit）")
	default:
	}
	close(stop)
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatalf("stop 之后循环没有退出")
	}
	if rig.calls == 0 {
		t.Fatalf("这一段时间里一次休眠判据都没跑（循环没工作）")
	}
}

// astFacts 是一个源文件的静态事实：**只看代码，不看注释**。
//
// 为什么要走 AST 而不是文本搜索：`boot/sessiond_record.go` 的注释里就写着
// "os.Exit"（说明本进程没有它），文本搜索会把那句说明判成违规；而注释里提到的
// `ErrHostStopped` 同理。判据要咬的是**代码事实**。
type astFacts struct {
	idents map[string]bool
	calls  map[string]bool
}

func scanSource(t *testing.T, path string) astFacts {
	t.Helper()
	set := token.NewFileSet()
	file, err := parser.ParseFile(set, path, nil, parser.SkipObjectResolution)
	if err != nil {
		t.Fatalf("解析 %s: %v", path, err)
	}
	facts := astFacts{idents: map[string]bool{}, calls: map[string]bool{}}
	ast.Inspect(file, func(node ast.Node) bool {
		switch typed := node.(type) {
		case *ast.Ident:
			facts.idents[typed.Name] = true
		case *ast.CallExpr:
			switch fun := typed.Fun.(type) {
			case *ast.SelectorExpr:
				if pkg, ok := fun.X.(*ast.Ident); ok {
					facts.calls[pkg.Name+"."+fun.Sel.Name] = true
				} else {
					facts.calls["."+fun.Sel.Name] = true
				}
			case *ast.Ident:
				facts.calls[fun.Name] = true
			}
		}
		return true
	})
	return facts
}

// repoRootForBoot 从包目录向上找到 go.mod。
func repoRootForBoot(t *testing.T) string {
	t.Helper()
	root, err := os.Getwd()
	if err != nil {
		t.Fatalf("解析仓库根: %v", err)
	}
	for {
		if _, err := os.Stat(filepath.Join(root, "go.mod")); err == nil {
			return root
		}
		parent := filepath.Dir(root)
		if parent == root {
			t.Fatalf("从当前目录向上找不到 go.mod")
		}
		root = parent
	}
}

// bootSources 列出 sessiondapp 包的非测试源文件（判据要逐个扫）。
func bootSources(t *testing.T, repo string) []string {
	t.Helper()
	dir := filepath.Join(repo, "boot", "sessiondapp")
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("读 boot 目录: %v", err)
	}
	var paths []string
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		paths = append(paths, filepath.Join(dir, name))
	}
	if len(paths) < 20 {
		t.Fatalf("只扫到 %d 个 boot 源文件，判据没有真的扫到东西", len(paths))
	}
	return paths
}

// TestSessiondHasNoSelfExitPath 是**反向判据**：仓里没有 sessiond 的自退路径。
//
// 四条机器判据（任何一条红都说明 D27 被破）：
//
//  1. 宿主包 `boot/`（非测试文件）里**一处** `os.Exit` / `syscall.Exit` / `log.Fatal*`
//     都没有 —— 宿主进程本身没有「自己退」的能力；
//  2. 休眠实现（`boot/sessiond_idle.go`）不产生任何停止信号：不提 `ErrHostStopped` /
//     `ErrLeaseRevoked`、不 deregister、不关连接；
//  3. 入口 `infra/sessiond/main.go`：`app.Serve()` 只被调用一次，且文件里没有计时器
//     （`time.NewTicker` / `time.After`）—— 生命周期判断不长在入口里；
//  4. 触发点唯一：`startIdleSuspend` 在 boot 里只有"定义 + 一处调用"。
//
// 为什么这组判据够用：宿主的每一种"我不干了"最终都必须变成 `Serve()` 的返回值，
// 而 `Serve()` 的每种返回都来自外部事实（host.drain / host.kill / 写权被撤 /
// 连接断开 / 父进程消失）；`boot` 里没有 os.Exit，休眠路径也不产生停止信号，
// 所以"空闲 → 自己退"这条路在代码上不存在。
func TestSessiondHasNoSelfExitPath(t *testing.T) {
	repo := repoRootForBoot(t)

	// ① boot/ 里没有"自己退"的调用。
	//
	// 只咬**调用**（不是同名标识符）：`subsessionReadback.Exit` 是子进程退出码那一格
	// 字段，与"本进程怎么退"无关；`os.Exit` / `panic` / `runtime.Goexit` 才是退路。
	exitCalls := []string{
		"os.Exit", "syscall.Exit", "runtime.Goexit",
		"log.Fatal", "log.Fatalf", "log.Fatalln", "panic",
	}
	for _, path := range bootSources(t, repo) {
		facts := scanSource(t, path)
		for _, forbidden := range exitCalls {
			if facts.calls[forbidden] {
				t.Fatalf("%s 里调用了 %s：宿主包不该有「自己退」的能力（D27）", path, forbidden)
			}
		}
	}

	// ② 休眠实现不产生停止信号。
	suspend := scanSource(t, filepath.Join(repo, "boot", "sessiondapp", "sessiond_idle.go"))
	for _, forbidden := range []string{"ErrHostStopped", "ErrLeaseRevoked", "deregister", "BeginGracefulShutdown"} {
		if suspend.idents[forbidden] {
			t.Fatalf("boot/sessiond_idle.go 里出现 %s：休眠不是退出，不许产生停止信号", forbidden)
		}
	}
	if suspend.calls[".Close"] {
		t.Fatalf("boot/sessiond_idle.go 里关掉了连接/对象：休眠不许动连接")
	}

	// ③ 入口里没有第二处生命周期判断，也没有计时器。
	main := scanSource(t, filepath.Join(repo, "infra", "sessiond", "main.go"))
	serveCalls := 0
	for target := range main.calls {
		if strings.HasSuffix(target, ".Serve") {
			serveCalls++
		}
	}
	if serveCalls != 1 {
		t.Fatalf("infra/sessiond/main.go 里 Serve() 调用 %d 处（want 1）：退出决策只该有一处", serveCalls)
	}
	for _, forbidden := range []string{"time.NewTicker", "time.Tick", "time.After", "time.NewTimer"} {
		if main.calls[forbidden] {
			t.Fatalf("infra/sessiond/main.go 里调用了 %s：空闲判据不该长在入口里（触发点只有一处）", forbidden)
		}
	}

	// ④ 触发点唯一：定义一次 + 调用一次。
	triggers := 0
	for _, path := range bootSources(t, repo) {
		for target := range scanSource(t, path).calls {
			if target == "a.startIdleSuspend" || target == "startIdleSuspend" {
				triggers++
			}
		}
	}
	if triggers != 1 {
		t.Fatalf("boot 里 startIdleSuspend(...) 调用 %d 处（want 1）：空闲触发点必须只有一处", triggers)
	}
}
