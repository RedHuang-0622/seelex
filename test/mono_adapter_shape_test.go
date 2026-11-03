package test

// mono_adapter_shape_test.go —— D20 的门禁：mono 形状适配器**只许一行转发**。
//
// 形状适配器（`boot/mono_policy_adapter.go`）存在的唯一理由是"契约面带 ctx、进程内 owner
// 不读它"。它一旦长出自己的判据（校验、兜底、错误翻译、状态缓存），就变成第二份契约：
// 两条路（split 走 hubclient、mono 走适配器）会对同一件事给出不同结论，而这种分歧
// 在 mono 形态下**不会有人发现**——它看起来永远是绿的。
//
// 本门禁只钉一件事：适配器的每个方法体必须是**恰好一条** `return <expr>`，且 expr 是
// 一次方法调用（可以带参数与 `ctx`），不许出现 if / switch / 循环 / 赋值 / 局部变量。
// 编译期接口断言（`var _ port.X = ...`）不算方法，跳过。

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"runtime"
	"testing"
)

func TestMonoAdapterIsPureShapeForwarding(t *testing.T) {
	t.Parallel()
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("无法定位测试文件")
	}
	repoRoot := filepath.Dir(filepath.Dir(file))
	path := filepath.Join(repoRoot, "boot", "mono_policy_adapter.go")
	parsed, err := parser.ParseFile(token.NewFileSet(), path, nil, 0)
	if err != nil {
		t.Fatalf("解析 %s: %v", path, err)
	}

	checked := 0
	for _, declaration := range parsed.Decls {
		function, isFunc := declaration.(*ast.FuncDecl)
		if !isFunc || function.Recv == nil || function.Body == nil {
			continue // 只有方法（有接收者）才受约束；构造器/零值断言不在其中。
		}
		checked++
		name := function.Name.Name
		if len(function.Body.List) != 1 {
			t.Fatalf("%s 的方法体有 %d 条语句，want 恰好 1 条 return（形状适配器不许有判据）",
				name, len(function.Body.List))
		}
		returnStatement, isReturn := function.Body.List[0].(*ast.ReturnStmt)
		if !isReturn || len(returnStatement.Results) != 1 {
			t.Fatalf("%s 的方法体不是单条 return，want 一行转发", name)
		}
		call, isCall := returnStatement.Results[0].(*ast.CallExpr)
		if !isCall {
			t.Fatalf("%s 返回的不是一次调用：形状适配器只许转发，不许计算结果", name)
		}
		// 转发目标必须是 owner 上的方法（`adapter.owner.X(...)`），不许调别的东西——
		// 否则"一行"也可能藏一层转换/兜底。
		selector, isSelector := call.Fun.(*ast.SelectorExpr)
		if !isSelector {
			t.Fatalf("%s 的转发目标不是方法选择器", name)
		}
		if inner, ok := selector.X.(*ast.SelectorExpr); !ok || inner.Sel.Name != "owner" {
			t.Fatalf("%s 的转发目标不是 adapter.owner 上的方法（只能是它）", name)
		}
	}
	if checked < 8 {
		t.Fatalf("只检查到 %d 个方法：适配器应覆盖 port.Switches 的全部方法（8 个），少一个说明形状漂了", checked)
	}
}
