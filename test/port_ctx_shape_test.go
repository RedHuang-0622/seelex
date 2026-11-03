package test

// port_ctx_shape_test.go —— D23 的门禁：`driver/port` 里**不许**存在不带 `ctx` 的
// 接口方法。
//
// 为什么需要它（D23 的判据）：`driver/port` 是**跨进程契约**面。W4 之后端口方法逐个
// 搬上 D22 的 `host.invoke` 隧道，届时每一格都要能取消、能超时。补 `ctx` 的成本只在
// "形状"上，漏一格不会被任何人当场发现——mono 形态（适配器丢弃 ctx）与 split 形态
// （真传给板子）都能编译、都能跑，只是那一路永远没有取消源。这种"看起来永远绿"的
// 缺陷必须由机器判据兜住，不能靠下一轮再数一遍。
//
// 判据只钉一件事：`driver/port` 包内每个接口类型的每个方法，**首参必须是
// `ctx context.Context`**。实现侧用不用它是实现侧的事（mono 适配器按 D20 丢弃并写明
// 理由），契约面不留异形。
//
// 变异验证（写进作业正文，见本文件末尾注释）：手工把任一格的首参去掉后，本用例必须变红。

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// TestDriverPortInterfaceMethodsCarryContext 是 D23 的机器判据。
func TestDriverPortInterfaceMethodsCarryContext(t *testing.T) {
	t.Parallel()
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("无法定位测试文件")
	}
	repoRoot := filepath.Dir(filepath.Dir(file))
	paths, globErr := filepath.Glob(filepath.Join(repoRoot, "driver", "port", "*.go"))
	if globErr != nil {
		t.Fatalf("枚举端口文件: %v", globErr)
	}

	fileSet := token.NewFileSet()
	checkedInterfaces, checkedMethods := 0, 0
	for _, path := range paths {
		if strings.HasSuffix(path, "_test.go") {
			continue // 端口包不带测试文件；真带了也不属于契约面
		}
		parsed, err := parser.ParseFile(fileSet, path, nil, 0)
		if err != nil {
			t.Fatalf("解析 %s: %v", path, err)
		}
		for _, declaration := range parsed.Decls {
			generic, isGeneric := declaration.(*ast.GenDecl)
			if !isGeneric || generic.Tok != token.TYPE {
				continue
			}
			for _, spec := range generic.Specs {
				typeSpec, isType := spec.(*ast.TypeSpec)
				if !isType {
					continue
				}
				iface, isInterface := typeSpec.Type.(*ast.InterfaceType)
				if !isInterface || iface.Methods == nil {
					continue
				}
				checkedInterfaces++
				for _, field := range iface.Methods.List {
					if len(field.Names) == 0 {
						// 内嵌接口（无方法名）：判据留给被嵌入的那个接口自己，
						// 它同样在本包里、同样要过这一关。
						continue
					}
					function, isFunc := field.Type.(*ast.FuncType)
					if !isFunc || function.Params == nil {
						continue
					}
					checkedMethods++
					for _, name := range field.Names {
						where := fileSet.Position(name.Pos())
						if !startsWithContext(function.Params) {
							t.Errorf("%s: %s.%s 的第一个形参不是 ctx context.Context（D23：端口是跨进程契约，一律带 ctx 作首参）",
								where, typeSpec.Name.Name, name.Name)
						}
						if !namesFirstParamCtx(function.Params) {
							t.Errorf("%s: %s.%s 的首参名不是 `ctx`（端口面统一用 ctx，便于 readers 与 grep 复核）",
								where, typeSpec.Name.Name, name.Name)
						}
					}
				}
			}
		}
	}

	// 空转保护：路径写错、包被搬走时，上面两个循环会一声不响地全绿。
	if checkedInterfaces == 0 || checkedMethods == 0 {
		t.Fatalf("没有在 driver/port 找到任何接口方法（interfaces=%d methods=%d）：门禁在空转",
			checkedInterfaces, checkedMethods)
	}
}

// startsWithContext 判断参数表首参的类型是不是 `context.Context`
// （无名形参 `func(context.Context, ...)` 也算带 ctx）。
func startsWithContext(params *ast.FieldList) bool {
	if params.List == nil || len(params.List) == 0 {
		return false
	}
	return isContextContext(params.List[0].Type)
}

// namesFirstParamCtx 判断首参名是不是 `ctx`（无名形参视为不合规：读的人要在调用点
// 就知道这个位置是什么，端口不写名字等于让适配器去猜）。
func namesFirstParamCtx(params *ast.FieldList) bool {
	if len(params.List) == 0 {
		return false
	}
	first := params.List[0]
	if len(first.Names) != 1 {
		return false
	}
	return first.Names[0].Name == "ctx"
}

// isContextContext 只认 `context.Context` 这一个写法（别名 import 不在端口包里用）。
func isContextContext(expression ast.Expr) bool {
	selector, isSelector := expression.(*ast.SelectorExpr)
	if !isSelector {
		return false
	}
	pkg, isIdent := selector.X.(*ast.Ident)
	if !isIdent || pkg.Name != "context" {
		return false
	}
	return selector.Sel.Name == "Context"
}
