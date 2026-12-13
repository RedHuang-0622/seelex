package e2e

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// state_enum_cast_gate_test.go — 状态**枚举化之后的静默陷阱**门禁。
//
// 背景（这一条是踩出来的）：枚举化把 `type X string` 换成 `type X uint8` 之后，老的
// `string(dto.SubAgentDone)` 这类转换**照样编译过、vet 也不报**，但它得到的是**控制字符**
// （`string(3)` = "\x03"），不是那个词。于是一处比较静默地永远不成立——"记录说已完成、
// 恢复逻辑说不算完"——正是这一整轮要消灭的那类错误，只是换了个长相。
//
// 判据：仓库里**任何地方**都不许再把状态枚举值直接 `string(...)`；要对外词就用 `.String()`
// （它才是"枚举 ↔ 词"那一处）。这一条不需要白名单：合法写法只有一种。
func TestStateEnumNeverCastToString(t *testing.T) {
	sources := map[string]string{
		"违规样例（枚举直接转字符串）": `package p

import "github.com/RedHuang-0622/seelex/contract/dto"

func mark() string { return string(dto.SubAgentDone) }
`,
		"违规样例（本层别名同样是枚举）": `package p

func mark() bool { return record.Status == string(subagentNodeStatusFailed) }
`,
	}
	for name, source := range sources {
		t.Run(name, func(t *testing.T) {
			if found := stateEnumStringCasts("sample.go", []byte(source)); len(found) == 0 {
				t.Fatal("这条写法必须被判红：枚举值直接 string(...) 得到的是控制字符，不是词")
			}
		})
	}

	// 反向对照：`.String()` 是唯一合法写法，不许误伤。
	clean := `package p

import "github.com/RedHuang-0622/seelex/contract/dto"

func mark() string { return dto.SubAgentDone.String() }

func same(status string) bool { return status == dto.TaskCompleted.String() }
`
	if found := stateEnumStringCasts("clean.go", []byte(clean)); len(found) != 0 {
		t.Fatalf("`.String()` 是合法写法，不该被判红：%v", found)
	}

	// 生产源码：全模块扫一遍（含测试源码——同一类陷阱在用例里也算错误）。
	//
	// 为什么按"模块"而不是列目录名：这里以前写死过一串目录（`application`、`seelebridge`、…），
	// 结果是**双重失真**——新板块（`backend/`、`contract/`、`wiring/`）从来没被扫到，而目录一改名/搬走
	// 就整条报错（2026-10-16 `seelebridge` 解散时，这条门禁在全新 clone 上直接红）。判据本身说的是
	// "仓库里任何地方"，那就按模块扫，别用清单当代理。
	violations, err := scanModuleForStateEnumCasts(repoRoot())
	if err != nil {
		t.Fatalf("扫模块：%v", err)
	}
	for _, violation := range violations {
		t.Errorf("%s\n  枚举化之后不许 `string(枚举值)`：用 `.String()` 取对外词（词只在枚举那一处）", violation)
	}
}

// stateEnumName 判断一个标识符（或 `pkg.Name` 选择式）是不是**已枚举化的状态值**。
// 命中即"它的 string(...) 转换是陷阱"（有 String() 方法，整数值转字符串只会得到控制字符）。
func stateEnumName(name string) bool {
	tail := name
	if index := strings.LastIndex(name, "."); index >= 0 {
		tail = name[index+1:]
	}
	if strings.HasPrefix(tail, "subagentNodeStatus") || strings.HasPrefix(tail, "teamUnitStatus") {
		return true
	}
	for _, prefix := range []string{"AsyncState", "PlanRunStatus", "SubAgent", "ToolEvent", "Task", "JobReceipt"} {
		if strings.HasPrefix(tail, prefix) {
			return true
		}
	}
	return false
}

// stateEnumStringCasts 用 AST 找源码里的 `string(<状态枚举值>)`，返回可读的命中清单。
func stateEnumStringCasts(relative string, source []byte) []string {
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, relative, source, 0)
	if err != nil {
		return []string{relative + ": 解析失败：" + err.Error()}
	}
	found := []string{}
	ast.Inspect(file, func(node ast.Node) bool {
		call, ok := node.(*ast.CallExpr)
		if !ok || len(call.Args) != 1 {
			return true
		}
		if function, ok := call.Fun.(*ast.Ident); !ok || function.Name != "string" {
			return true
		}
		var name string
		switch argument := call.Args[0].(type) {
		case *ast.Ident:
			name = argument.Name
		case *ast.SelectorExpr:
			if qualifier, ok := argument.X.(*ast.Ident); ok {
				name = qualifier.Name + "." + argument.Sel.Name
			}
		default:
			return true
		}
		if !stateEnumName(name) {
			return true
		}
		position := fset.Position(call.Pos())
		found = append(found, relative+":"+strconv.Itoa(position.Line)+"  string("+name+")  "+strings.TrimSpace(lineAt(source, position.Line)))
		return true
	})
	return found
}

// scanModuleForStateEnumCasts 递归扫整个模块（跳过非源码目录），是这条门禁的**唯一扫描口径**：
// 判据说"仓库里任何地方"，所以不维护目录清单，避免"清单漏了新板块 / 老目录一改名就报错"。
func scanModuleForStateEnumCasts(root string) ([]string, error) {
	skip := map[string]bool{
		".git": true, ".gocache": true, ".tmp": true, ".venv": true, "vendor": true,
		"node_modules": true, "dist": true, "build": true, "stage": true,
		"tmp": true, "_tmp": true, "_scratch": true, "_logs": true, "local": true,
	}
	found := []string{}
	err := filepath.WalkDir(root, func(path string, entry os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if entry.IsDir() {
			if path != root && skip[entry.Name()] {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(entry.Name(), ".go") {
			return nil
		}
		source, readErr := os.ReadFile(path)
		if readErr != nil {
			return readErr
		}
		relative, relErr := filepath.Rel(root, path)
		if relErr != nil {
			relative = path
		}
		found = append(found, stateEnumStringCasts(filepath.ToSlash(relative), source)...)
		return nil
	})
	return found, err
}

// lineAt 返回源码第 line 行（1 起）的文本；越界返回空串。
func lineAt(source []byte, line int) string {
	if line <= 0 {
		return ""
	}
	lines := strings.Split(string(source), "\n")
	if line > len(lines) {
		return ""
	}
	return lines[line-1]
}
