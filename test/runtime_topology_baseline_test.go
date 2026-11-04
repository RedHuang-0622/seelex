package test

// runtime_topology_baseline_test.go —— 冻结运行拓扑的当前依赖偏差，只许收缩。
//
// T0 不搬生产实现。这里的台账记录的是**当前真实存在的编译依赖污染**；任何新增
// 禁止依赖都必须先让测试变红。减少依赖时也要同步删台账，防止台账变成过期事实。

import (
	"os/exec"
	"reflect"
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

func goListDeps(t *testing.T, pkg string) []string {
	t.Helper()
	out, err := exec.Command("go", "list", "-deps", pkg).CombinedOutput()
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
