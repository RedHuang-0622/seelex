package test

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"regexp"
	"strings"
	"testing"
)

// supervisor_driver_side_test.go —— **反向判据：级联不向驱动侧分写**。
//
// 正向判据在 `infra/supervisor` 自己的用例里（顺序、回退、幂等，用真进程跑）。
// 这里钉的是另一面：**驱动侧没有能力表达编排**。
//
//  1. `boot/supervisor_ports.go`（驱动侧适配器）每个函数体里的控制流语句数为 0
//     ——它写不出"先 A 后 B、A 失败就退"；
//  2. 编排面声明的每条动作（`infra/supervisor/actions.go`）都必须在传输面有映射
//     ——不许漏一条；传输面的 default 分支不许自己造命令；
//  3. 线上方法名只在一处翻译（`boot/supervisor_transport.go`），`boot/residency.go`
//     不再有第二份收尾实现。
//
// 判据为什么必须成立：驱动侧一旦能表达顺序，级联顺序就有了两份事实，
// 而两份里先被改的那份永远是注释（主文档 §5.2 第 2 条：边界唯一性）。
//
// 注：CWD 是仓库根（`test/main_test.go` 的 TestMain 已经 chdir），所以路径不带 ".."。
func TestSupervisorDriverSideCarriesNoOrchestration(t *testing.T) {
	t.Parallel()

	const (
		driverSide    = "boot/supervisorapp/supervisor_ports.go"
		transportSide = "boot/supervisorapp/supervisor_transport.go"
		residency     = "boot/supervisorapp/residency.go"
		actionsFile   = "infra/supervisor/actions.go"
		shutdownWire  = "contracthub.MethodBoardShutdown"
	)

	// —— 1) 驱动侧函数体里零控制流 ——
	set := token.NewFileSet()
	parsed, err := parser.ParseFile(set, driverSide, nil, 0)
	if err != nil {
		t.Fatalf("解析 %s: %v（本判据的靶子丢了）", driverSide, err)
	}
	checked := 0
	for _, declaration := range parsed.Decls {
		function, ok := declaration.(*ast.FuncDecl)
		if !ok || function.Body == nil {
			continue
		}
		checked++
		branches := 0
		ast.Inspect(function.Body, func(node ast.Node) bool {
			switch node.(type) {
			case *ast.IfStmt, *ast.ForStmt, *ast.RangeStmt, *ast.SwitchStmt,
				*ast.TypeSwitchStmt, *ast.SelectStmt, *ast.GoStmt, *ast.DeferStmt:
				branches++
			}
			return true
		})
		if branches != 0 {
			t.Errorf("驱动侧 %s 里有 %d 处控制流：它就不该能表达顺序/回退，"+
				"那些判断属于 infra/supervisor（级联不向驱动侧分写）", function.Name.Name, branches)
		}
	}
	if checked < 3 {
		t.Fatalf("驱动侧只查到 %d 个函数体（Ready/Send/Presence 三个动词），判据可能空转了", checked)
	}

	// —— 2) 编排面声明的动作，传输面必须逐条映射；default 不许自己造命令 ——
	declaredActions := declaredSupervisorActions(t, actionsFile)
	transport := readRepoTestFile(t, transportSide)
	for _, action := range declaredActions {
		if !strings.Contains(transport, "supervisor."+action) {
			t.Errorf("动作 %s 在传输面没有映射：新动作必须先在编排面声明、再在 %s 翻译，"+
				"漏一条运行期就是「未知动作」", action, transportSide)
		}
	}
	if !strings.Contains(transport, "default:") {
		t.Errorf("%s 的动作翻译缺 default 分支：驱动侧不得自己造命令（未知动作必须明确报错）", transportSide)
	}
	if !strings.Contains(transport, shutdownWire) {
		t.Errorf("%s 里没有 %s：翻译处丢了，本判据会空转", transportSide, shutdownWire)
	}
	// —— 3) 收尾实现不许有第二份 ——
	if strings.Contains(readRepoTestFile(t, residency), shutdownWire) {
		t.Errorf("%s 里出现了 %s：收尾的顺序与实现在 infra/supervisor，路上只有传输面一处翻译。"+
			"第二份就是第二次漂移的起点", residency, shutdownWire)
	}
}

// declaredSupervisorActions 读编排面的动作词表（`ActionXxx Action = "..."` 声明）。
func declaredSupervisorActions(t *testing.T, path string) []string {
	t.Helper()
	source := readRepoTestFile(t, path)
	matches := regexp.MustCompile(`(Action[A-Za-z]+)\s+Action\s*=\s*"`).FindAllStringSubmatch(source, -1)
	if len(matches) == 0 {
		t.Fatalf("%s 里没有声明任何动作：本判据会空转", path)
	}
	actions := make([]string, 0, len(matches))
	for _, match := range matches {
		actions = append(actions, match[1])
	}
	return actions
}

// readRepoTestFile 读一个仓库相对路径的文件（CWD = 仓库根）。
func readRepoTestFile(t *testing.T, rel string) string {
	t.Helper()
	data, err := os.ReadFile(rel)
	if err != nil {
		t.Fatalf("读 %s: %v", rel, err)
	}
	return string(data)
}
