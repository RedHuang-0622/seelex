package test

// runtime_topology_baseline_test.go —— 冻结运行拓扑的当前依赖偏差，只许收缩。
//
// T0 不搬生产实现。这里的台账记录的是**当前真实存在的编译依赖污染**；任何新增
// 禁止依赖都必须先让测试变红。减少依赖时也要同步删台账，防止台账变成过期事实。

import (
	"fmt"
	"os/exec"
	"reflect"
	"slices"
	"sort"
	"strings"
	"testing"
)

const seelexModulePath = "github.com/RedHuang-0622/seelex"

// runtimeTopologyBaseline 是当前已知的禁止依赖。键必须是可被对应用纯函数识别的
// 完整包路径；集合只允许收缩，不允许悄悄扩大。
var runtimeTopologyBaseline = map[string][]string{
	"infra/hub":      {},
	"infra/sessiond": {},
}

func TestRuntimeTopologyBaseline(t *testing.T) {
	for target, want := range runtimeTopologyBaseline {
		target, want := target, want
		t.Run(target, func(t *testing.T) {
			deps := goListDeps(t, seelexModulePath+"/"+target)
			var got []string
			switch target {
			case "infra/hub":
				got = hubForbiddenDeps(deps)
			case "infra/sessiond":
				got = sessiondForbiddenDeps(deps)
			default:
				t.Fatalf("缺少 %s 的禁止依赖谓词", target)
			}
			got = sortedCopy(got)
			want = sortedCopy(want)
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("运行拓扑台账与真实依赖不一致。\n\n新增依赖（必须修复）：%v\n已消失依赖（请同步收缩台账）：%v\n\n当前实际禁止依赖：\n%s",
					missingPackages(got, want),
					missingPackages(want, got),
					strings.Join(got, "\n"))
			}
		})
	}
}

func TestRuntimeTopologyPredicate(t *testing.T) {
	const (
		contract    = seelexModulePath + "/contract/hub"
		hubRoot     = seelexModulePath + "/application/hub"
		server      = seelexModulePath + "/application/hub/server"
		gui         = seelexModulePath + "/gui"
		guiChild    = seelexModulePath + "/gui/window"
		guidance    = seelexModulePath + "/guidance"
		tui         = seelexModulePath + "/tui"
		tuiSplash   = seelexModulePath + "/tui/splash"
		headless    = seelexModulePath + "/headless"
		hubclient   = seelexModulePath + "/driver/hubclient"
		boardview   = seelexModulePath + "/driver/boardview"
		assemble    = seelexModulePath + "/backend/engine/assemble"
		application = seelexModulePath + "/application/assembly"
		backend     = seelexModulePath + "/backend/tool"
		store       = seelexModulePath + "/store/session"
		kernel      = seelexModulePath + "/kernel/event"
		driverPort  = seelexModulePath + "/driver/port"
	)

	tests := []struct {
		name   string
		filter func([]string) []string
		in     []string
		want   []string
	}{
		{
			name:   "hub",
			filter: hubForbiddenDeps,
			in:     []string{contract, hubRoot, server, gui, guiChild, guidance, tui, headless, hubclient, boardview, assemble, driverPort},
			want:   []string{gui, guiChild, tui, headless, hubclient, boardview, assemble},
		},
		{
			name:   "sessiond",
			filter: sessiondForbiddenDeps,
			in:     []string{contract, hubRoot, server, gui, guiChild, guidance, tui, headless, hubclient, boardview, assemble, driverPort},
			want:   []string{server, gui, guiChild, tui, headless, hubclient, boardview},
		},
		{
			name:   "frontend",
			filter: frontendForbiddenDeps,
			in:     []string{contract, driverPort, gui, guiChild, application, backend, store, kernel},
			want:   []string{application, backend, store, kernel},
		},
		{
			name:   "tuiProduct",
			filter: tuiProductForbiddenDeps,
			in:     []string{contract, driverPort, tui, tuiSplash, gui, headless},
			want:   []string{gui, headless},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.filter(tt.in); !reflect.DeepEqual(got, tt.want) {
				t.Fatalf("%s: got %v, want %v", tt.name, got, tt.want)
			}
		})
	}
}

// TestSessiondHasNoHubServerDependency 是 T1 的退出判据：会话宿主是板 server
// 的消费者对端，不得为了连接命名管道把控制板实现编进自己的闭包。
//
// 这条断言不复用 runtimeTopologyBaseline：baseline 在 T1 之前如实记录了这项
// 已知污染；修复后必须从台账收缩，而不是继续把它当成“允许项”。
func TestSessiondHasNoHubServerDependency(t *testing.T) {
	const forbidden = seelexModulePath + "/application/hub/server"
	deps := goListDeps(t, seelexModulePath+"/infra/sessiond")
	for _, dep := range deps {
		if dep == forbidden || strings.HasPrefix(dep, forbidden+"/") {
			t.Fatalf("infra/sessiond 闭包仍包含控制板 server 实现：%s\n"+
				"连接能力应来自 internal/hubwire；sessiond 组合根不得 import 整个共享 boot 包后再穿透到 hub server",
				dep)
		}
	}
}

// TestHubHasNoFrontendOrEngineDependencies 是 T3.2 的退出判据：hub 只允许
// store、application/hub 与 contract；执行引擎和前端实现不得进入闭包。
func TestHubHasNoFrontendOrEngineDependencies(t *testing.T) {
	deps := goListDeps(t, seelexModulePath+"/infra/hub")
	for _, forbidden := range []string{
		seelexModulePath + "/backend/engine/assemble",
		seelexModulePath + "/gui",
		seelexModulePath + "/tui",
		seelexModulePath + "/headless",
		seelexModulePath + "/driver/hubclient",
		seelexModulePath + "/driver/boardview",
	} {
		for _, dep := range deps {
			if dep == forbidden || strings.HasPrefix(dep, forbidden+"/") {
				t.Fatalf("infra/hub 闭包仍包含禁止依赖：%s", dep)
			}
		}
	}
}

// TestFrontendHasNoOwnerOrEngineDependencies 是 T3.4 的目标判据。
func TestFrontendHasNoOwnerOrEngineDependencies(t *testing.T) {
	const target = seelexModulePath + "/boot/frontendapp"
	deps := goListDeps(t, target)
	for _, forbidden := range []string{
		seelexModulePath + "/application",
		seelexModulePath + "/backend",
		seelexModulePath + "/store",
		seelexModulePath + "/kernel",
	} {
		for _, dep := range deps {
			if dep == forbidden || strings.HasPrefix(dep, forbidden+"/") {
				t.Fatalf("%s 闭包包含 owner/engine 依赖：%s", target, dep)
			}
		}
	}
}

// TestSupervisorappHasNoImplementationClosure 是 M2 的退出判据
// （docs/2026-11-10-gui-slimming/plan.md）：编排面只编排进程，不链接被编排进程的实现。
//
// 两套口径（口径即事实边界，不是放松）：
//  1. 不带标签（通用产物）：不得含兄弟组合根 hubapp/sessiondapp——编排面
//     拉起它们却不链接它们（boot/monoapp 已随 mono 产物退役 2026-11-21 删除，
//     从禁区表移除）。application/backend/store/kernel 在 no-tags 下经
//     frontendapp/entry → tui/headless 合法进入（那些是 TUI/headless 前端自己的
//     类型依赖，属 TUI 产物瘦身范围，不在本方案 M1-M5 内）；
//  2. gui 标签（GUI 产物口径）：在 1 的基础上还不得含 tui/headless（M1 后 gui
//     标签的 entry 闭包已无 TUI/headless）。application 系在 gui 标签下经 ./gui
//     进入，由 TestGUIClosureIsContractOnly（M4）收口。
//  3. tui 标签（TUI 产物口径，docs/2026-11-11-tui-slimming/plan.md M1）：在 1 的
//     基础上还不得含 gui/headless。当前红：entry 的 `!gui` 文件（split_headless.go）
//     使 headless 进入 tui 标签闭包，M1 标签矩阵落地后转绿。
func TestSupervisorappHasNoImplementationClosure(t *testing.T) {
	const target = seelexModulePath + "/boot/supervisorapp"
	alwaysForbidden := []string{
		seelexModulePath + "/boot/hubapp",
		seelexModulePath + "/boot/sessiondapp",
	}
	// productForbidden 由各前端产物加自己的兄弟形态：gui 口径加 tui/headless，
	// tui 口径加 gui/headless（决议 1：每个前端产物只含自己）。
	guiForbidden := append(append([]string{}, alwaysForbidden...),
		seelexModulePath+"/tui", seelexModulePath+"/headless")
	tuiForbidden := append(append([]string{}, alwaysForbidden...),
		seelexModulePath+"/gui", seelexModulePath+"/headless")

	deps := goListDeps(t, target)
	assertNoForbiddenDeps(t, target, deps, alwaysForbidden)

	guiDeps := goListDeps(t, target, "gui", "desktop", "production")
	assertNoForbiddenDeps(t, target+"（gui 标签）", guiDeps, guiForbidden)

	tuiDeps := goListDeps(t, target, "tui")
	assertNoForbiddenDeps(t, target+"（tui 标签）", tuiDeps, tuiForbidden)
}

func assertNoForbiddenDeps(t *testing.T, target string, deps, forbiddenRoots []string) {
	t.Helper()
	offenders := collectForbiddenDeps(deps, forbiddenRoots)
	if len(offenders) > 0 {
		t.Fatalf("%s 闭包携带被编排进程的实现（待清除，方案 docs/2026-11-10-gui-slimming/plan.md 与 docs/2026-11-11-tui-slimming/plan.md）：\n%s",
			target, strings.Join(offenders, "\n"))
	}
}

// ---- GUI 瘦身目标门禁（docs/2026-11-10-gui-slimming/plan.md，M0 红测）----
//
// 与上方台账模式不同：台账记录“当前允许的既有污染”，下面几条是**目标门禁**——
// M0 时刻如实红着（./gui 94 个内部包里 86 个在允许集之外），随 M1-M4 收敛，
// 全绿即 GUI 瘦身的结构验收。全绿之后任何回流都会让对应条目再次变红。

// guiClosureAllowlist 是 ./gui 生产闭包的目标允许集（plan.md M4 验收清单）。
// 扩表必须先修订方案并说明理由，不许为了让门禁变绿而悄悄加包。
var guiClosureAllowlist = []string{
	seelexModulePath + "/contract",
	seelexModulePath + "/contract/dto",
	seelexModulePath + "/contract/hub",
	seelexModulePath + "/contract/protocol",
	seelexModulePath + "/driver/boardview",
	seelexModulePath + "/driver/port",
	seelexModulePath + "/gui",
	// internal/brandicons：运行期品牌图标包（2026-12-05 图标资源外置）。零依赖叶子
	// （只 import 标准库），gui 与 hub 两处托盘共用同一份解析。
	// 不能放在 gui/icons：infra/hub 禁依赖任何 gui/*（hubForbiddenDeps）。
	// 扩表依据与删除条件见 docs/2026-12-05-icon-resource-externalization/plan.md §5.1。
	seelexModulePath + "/internal/brandicons",
	seelexModulePath + "/gui/terminal",
}

// guiProductEntryTarget 是 GUI 产物组合根：M3（docs/2026-11-10-gui-slimming/plan.md）
// 落地 infra/gui 并切换构建脚本（build-dev.sh / ci.yml，回滚变量
// SEELEX_GUI_BUILD_PACKAGE=.）后，seelex_gui.exe 只从 infra/gui 构建；
// 根 `.` 回归通用入口，不再承担瘦 GUI 产物。
const guiProductEntryTarget = seelexModulePath + "/infra/gui"

// guiProductForbiddenRoots 是 GUI 产物闭包不得携带的兄弟产物与进程实现根
// （boot/monoapp 已随 mono 产物退役 2026-11-21 删除，不再列入）。
var guiProductForbiddenRoots = []string{
	seelexModulePath + "/tui",
	seelexModulePath + "/headless",
	seelexModulePath + "/boot/sessiondapp",
	seelexModulePath + "/boot/hubapp",
	seelexModulePath + "/application/hub/server",
}

// TestGUIClosureIsContractOnly 是 M4 的退出判据：./gui 在生产标签
// （gui,desktop,production）下的仓库内部闭包只含 contract / driver 窄面 /
// gui 自身。M0 时刻红：application(47)、kernel(19)、backend(8)、store(7)、
// internal(4)、middle/protocol/model(1) 经 application 别名层进入闭包。
func TestGUIClosureIsContractOnly(t *testing.T) {
	deps := goListDeps(t, seelexModulePath+"/gui", "gui", "desktop", "production")
	assertClosureWithinAllowlist(t, "gui", moduleInternalDeps(deps), guiClosureAllowlist,
		"docs/2026-11-10-gui-slimming/plan.md（M4 验收清单）")
}

// TestGUIProductEntryHasNoSiblingFrontends 是 M3/M5 的退出判据：GUI 产物组合根
// 不携带 TUI/headless，也不静态链接 sessiond/mono/hub 组合根。M0 时刻红：
// 根包按 build-jobs.sh 承担 GUI 产物，闭包含全部五类。
func TestGUIProductEntryHasNoSiblingFrontends(t *testing.T) {
	deps := goListDeps(t, guiProductEntryTarget, "gui", "desktop", "production")
	offenders := collectForbiddenDeps(deps, guiProductForbiddenRoots)
	if len(offenders) > 0 {
		t.Fatalf("GUI 产物组合根 %s 闭包携带兄弟产物/进程实现（M3/M5 待清除，方案 docs/2026-11-10-gui-slimming/plan.md）：\n%s",
			guiProductEntryTarget, strings.Join(offenders, "\n"))
	}
}

// ---- TUI 瘦身目标门禁（docs/2026-11-11-tui-slimming/plan.md，M0 红测）----
//
// 与 GUI 门禁同构（口径完全镜像，不与 GUI 判据共享实现：两个产物的禁区与运行
// 标签各自独立）。M0 时刻如实红着，随 M1-M4 收敛，全绿即 TUI 瘦身的结构验收。
// 运行方式：本节测试均无标签跑（`go test ./test/ ...`）；`tui` 产物口径的
// supervisorapp 断言归入 TestSupervisorappHasNoImplementationClosure，两条车道
// （无标签 / `-tags tui`）都应可执行。

// tuiClosureAllowlist 是 ./tui 生产闭包的目标允许集（plan.md M0 任务 1 / M4 验收）：
// contract 三包 + driver 窄面 + tui 自身。**不含 kernel/event**——当前真实闭包含它
// （活对象 Subscription，M4 处理），所以对应门禁现在红、M4 转绿。
// 扩表必须先修订方案并说明理由，不许为了让门禁变绿而悄悄加包。
var tuiClosureAllowlist = []string{
	seelexModulePath + "/contract/dto",
	seelexModulePath + "/contract/hub",
	seelexModulePath + "/contract/protocol",
	seelexModulePath + "/driver/boardview",
	seelexModulePath + "/driver/port",
	seelexModulePath + "/tui",
	seelexModulePath + "/tui/splash",
}

// tuiProductEntryTarget 是 TUI 产物组合根：M3（docs/2026-11-11-tui-slimming/plan.md）
// 落地 infra/tui 并切换产物构建目标后，seelex_tui.exe 只从 infra/tui 构建。
// 当前 infra/tui 尚不存在 → go list 失败即红，M3 转绿。
const tuiProductEntryTarget = seelexModulePath + "/infra/tui"

// tuiProductForbiddenRoots 是 TUI 产物闭包不得携带的兄弟产物与进程实现根
// （hubapp/sessiondapp/headless/gui 四亲属；boot/monoapp 已随 mono 产物退役
// 2026-11-21 删除，不再列入）。M3a 上报①口径对齐后
// （计划文件 docs/2026-11-11-tui-slimming/workpackages/build-switch-root-retire.md），
// application/backend/store **不在此禁区**——internal/startup 静态携带
// backend/engine/plugin、backend/engine/skill、backend/limit/overlay、store/root
// 是入选口依赖（GUI 产物同构，非本批回归），已登记 baseline.md 已知偏差，
// 依赖倒置重构留后续批，不许像本批这样以扩门禁掩盖。
var tuiProductForbiddenRoots = []string{
	seelexModulePath + "/boot/hubapp",
	seelexModulePath + "/boot/sessiondapp",
	seelexModulePath + "/gui",
	seelexModulePath + "/headless",
}

// tuiProductForbiddenDeps 是 TUI 产物组合根闭包约束的谓词（命名对齐
// hubForbiddenDeps/sessiondForbiddenDeps 风格）。
func tuiProductForbiddenDeps(deps []string) []string {
	return collectForbiddenDeps(deps, tuiProductForbiddenRoots)
}

// TestTUIClosureIsContractOnly 是 M4 的退出判据：./tui 的 no-tags 仓库内部闭包
// 只含 contract 三包 + driver 窄面 + tui 自身。M0 时刻红：kernel/event 尚在
// 闭包内（tui/driver_events.go 的 Subscription 适配消费它）。
func TestTUIClosureIsContractOnly(t *testing.T) {
	deps := goListDeps(t, seelexModulePath+"/tui")
	assertClosureWithinAllowlist(t, "tui", moduleInternalDeps(deps), tuiClosureAllowlist,
		"docs/2026-11-11-tui-slimming/plan.md（M4 验收清单）")
}

// TestTUIProductEntryHasNoSiblingFrontends 是 M3 的退出判据：TUI 产物组合根
// 不携带 hub/sessiond 组合根与兄弟前端（gui/headless；mono 组合根已随产物退役
// 2026-11-21 删除）。求解与 GUI 版
// TestGUIProductEntryHasNoSiblingFrontends 同构（GUI 版带 gui,desktop,production
// 生产标签）：这里同样按自己产物的运行标签 `-tags tui` 求解——标签矩阵 M1 后
// tui entry 文件族只在 tui 标签下编译，无标签求解看到的不是产物真实闭包。
// application/backend/store 不在禁区（internal/startup 入选口依赖，已知偏差登记
// baseline.md，见 tuiProductForbiddenRoots 注释）。
func TestTUIProductEntryHasNoSiblingFrontends(t *testing.T) {
	deps := goListDeps(t, tuiProductEntryTarget, "tui")
	offenders := tuiProductForbiddenDeps(deps)
	if len(offenders) > 0 {
		t.Fatalf("TUI 产物组合根 %s 闭包携带兄弟产物/进程实现（M3 待清除，方案 docs/2026-11-11-tui-slimming/plan.md）：\n%s",
			tuiProductEntryTarget, strings.Join(offenders, "\n"))
	}
}

// TestClosureGateIsNotVacuous 是 GUI/TUI 两套门禁的变异自证：谓词、允许表、闭包
// 锚点任何一个被掏空（空表、改名、谓词被绕过），都必须在这里先红。
func TestClosureGateIsNotVacuous(t *testing.T) {
	t.Parallel()

	if len(guiClosureAllowlist) == 0 {
		t.Fatalf("guiClosureAllowlist 为空：空允许集会让门禁静默通过，先恢复允许集")
	}
	if offenders := packagesOutsideAllowlist(guiClosureAllowlist, guiClosureAllowlist); len(offenders) != 0 {
		t.Fatalf("packagesOutsideAllowlist 把允许集自身判为违禁：%v", offenders)
	}
	polluted := append(guiClosureAllowlist[:len(guiClosureAllowlist):len(guiClosureAllowlist)],
		seelexModulePath+"/application/assembly")
	if offenders := packagesOutsideAllowlist(polluted, guiClosureAllowlist); len(offenders) != 1 ||
		offenders[0] != seelexModulePath+"/application/assembly" {
		t.Fatalf("packagesOutsideAllowlist 未抓到合成违禁项：%v", offenders)
	}
	rootPolluted := []string{seelexModulePath + "/contract", seelexModulePath + "/boot/sessiondapp"}
	if offenders := collectForbiddenDeps(rootPolluted, guiProductForbiddenRoots); len(offenders) != 1 ||
		offenders[0] != seelexModulePath+"/boot/sessiondapp" {
		t.Fatalf("collectForbiddenDeps 未抓到合成 sessiondapp 违禁：%v", offenders)
	}

	// TUI 侧的非空证明：允许集为空 = 门禁静默通过；谓词对允许集自身必须放行、
	// 对合成违禁项必须抓到；产出端谓词与 GUI 版共用 collectForbiddenDeps，但
	// 禁区表是 TUI 自己的（四亲属，不含 application/backend/store——见
	// tuiProductForbiddenRoots 的已知偏差注释），单独证明。
	if len(tuiClosureAllowlist) == 0 {
		t.Fatalf("tuiClosureAllowlist 为空：空允许集会让门禁静默通过，先恢复允许集")
	}
	if offenders := packagesOutsideAllowlist(tuiClosureAllowlist, tuiClosureAllowlist); len(offenders) != 0 {
		t.Fatalf("packagesOutsideAllowlist 把 TUI 允许集自身判为违禁：%v", offenders)
	}
	tuiPolluted := append(tuiClosureAllowlist[:len(tuiClosureAllowlist):len(tuiClosureAllowlist)],
		seelexModulePath+"/kernel/event")
	if offenders := packagesOutsideAllowlist(tuiPolluted, tuiClosureAllowlist); len(offenders) != 1 ||
		offenders[0] != seelexModulePath+"/kernel/event" {
		t.Fatalf("packagesOutsideAllowlist 未抓到合成 kernel/event 违禁：%v", offenders)
	}
	tuiRootPolluted := []string{
		seelexModulePath + "/contract/dto",
		seelexModulePath + "/headless",
		seelexModulePath + "/boot/sessiondapp",
	}
	if offenders := tuiProductForbiddenDeps(tuiRootPolluted); len(offenders) != 2 ||
		offenders[0] != seelexModulePath+"/headless" ||
		offenders[1] != seelexModulePath+"/boot/sessiondapp" {
		t.Fatalf("tuiProductForbiddenDeps 未按禁区表抓到合成违禁：%v", offenders)
	}
}

// packagesOutsideAllowlist 返回 deps 中不在 allow 允许集内的包（保持输入顺序）。
// 与 collectForbiddenDeps 互补：一个按允许集判，一个按禁区根判，不互为副本。
func packagesOutsideAllowlist(deps, allow []string) []string {
	allowed := make(map[string]struct{}, len(allow))
	for _, pkg := range allow {
		allowed[pkg] = struct{}{}
	}
	var out []string
	for _, dep := range deps {
		if _, ok := allowed[dep]; !ok {
			out = append(out, dep)
		}
	}
	return out
}

// moduleInternalDeps 过滤出仓库模块内部的包（排除标准库与第三方依赖）。
func moduleInternalDeps(deps []string) []string {
	var out []string
	for _, dep := range deps {
		if dep == seelexModulePath || strings.HasPrefix(dep, seelexModulePath+"/") {
			out = append(out, dep)
		}
	}
	return out
}

// assertClosureWithinAllowlist 断言内部闭包落在允许集内；失败时按顶层目录分组
// 给出计数与完整清单，让每个违禁包都能被单独指认。
func assertClosureWithinAllowlist(t *testing.T, name string, deps, allow []string, planRef string) {
	t.Helper()
	if len(deps) == 0 {
		t.Fatalf("%s 闭包为空：go list 结果异常，门禁不得静默通过", name)
	}
	self := seelexModulePath + "/" + name
	if !slices.Contains(deps, self) {
		t.Fatalf("%s 闭包不含自身 %s：目标包可能被改名或移动，门禁失去锚点", name, self)
	}
	offenders := packagesOutsideAllowlist(deps, allow)
	if len(offenders) == 0 {
		return
	}
	byGroup := map[string]int{}
	for _, dep := range offenders {
		group := strings.TrimPrefix(dep, seelexModulePath+"/")
		if idx := strings.Index(group, "/"); idx >= 0 {
			group = group[:idx]
		}
		byGroup[group]++
	}
	groups := make([]string, 0, len(byGroup))
	for group, count := range byGroup {
		groups = append(groups, fmt.Sprintf("%s ×%d", group, count))
	}
	sort.Strings(groups)
	t.Fatalf("%s 生产闭包含 %d 个允许集之外的仓库内部包（分组：%s）。\n违禁清单：\n%s\n\n"+
		"目标允许集见 %s；扩表必须先修订方案并说明理由。",
		name, len(offenders), strings.Join(groups, ", "), strings.Join(offenders, "\n"), planRef)
}

// hubForbiddenDeps 是 hub 目标闭包约束：控制板不得把执行引擎、前端实现或驱动实现
// 编译进自己的二进制。application/hub 与 application/hub/server 是板自身，不在禁区。
func hubForbiddenDeps(deps []string) []string {
	return collectForbiddenDeps(deps, []string{
		seelexModulePath + "/backend/engine/assemble",
		seelexModulePath + "/gui",
		seelexModulePath + "/tui",
		seelexModulePath + "/headless",
		seelexModulePath + "/driver/hubclient",
		seelexModulePath + "/driver/boardview",
	})
}

// sessiondForbiddenDeps 是会话宿主目标闭包约束：宿主不能依赖控制板的 server 实现
// 或任一前端/驱动实现；执行、存储与 kernel 是宿主的真实 owner，故不在禁区。
func sessiondForbiddenDeps(deps []string) []string {
	return collectForbiddenDeps(deps, []string{
		seelexModulePath + "/application/hub/server",
		seelexModulePath + "/gui",
		seelexModulePath + "/tui",
		seelexModulePath + "/headless",
		seelexModulePath + "/driver/hubclient",
		seelexModulePath + "/driver/boardview",
	})
}

// frontendForbiddenDeps 是目标 frontendapp 闭包约束：前端只消费契约与驱动端口，
// 不携带任何 application owner、backend、store 或 kernel 实现。
func frontendForbiddenDeps(deps []string) []string {
	return collectForbiddenDeps(deps, []string{
		seelexModulePath + "/application",
		seelexModulePath + "/backend",
		seelexModulePath + "/store",
		seelexModulePath + "/kernel",
	})
}

func collectForbiddenDeps(deps, forbiddenRoots []string) []string {
	var got []string
	for _, dep := range deps {
		for _, root := range forbiddenRoots {
			if dep == root || strings.HasPrefix(dep, root+"/") {
				got = append(got, dep)
				break
			}
		}
	}
	return got
}

// goListDeps 列出 pkg 的编译闭包；tags 非空时按给定构建标签求解（生产标签
// 与 `go build -tags ...` 同口径）。
func goListDeps(t *testing.T, pkg string, tags ...string) []string {
	t.Helper()
	args := []string{"list", "-deps"}
	if len(tags) > 0 {
		args = append(args, "-tags", strings.Join(tags, ","))
	}
	args = append(args, pkg)
	out, err := exec.Command("go", args...).CombinedOutput()
	if err != nil {
		t.Fatalf("go list -deps %s: %v\n%s", pkg, err, out)
	}
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	if len(lines) == 1 && lines[0] == "" {
		t.Fatalf("go list -deps %s 返回空闭包", pkg)
	}
	return lines
}

func sortedCopy(in []string) []string {
	out := append([]string(nil), in...)
	sort.Strings(out)
	return out
}

func missingPackages(want, have []string) []string {
	haveSet := make(map[string]struct{}, len(have))
	for _, pkg := range have {
		haveSet[pkg] = struct{}{}
	}
	var missing []string
	for _, pkg := range want {
		if _, ok := haveSet[pkg]; !ok {
			missing = append(missing, pkg)
		}
	}
	return missing
}
