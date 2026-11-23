package gui

import (
	"reflect"
	"strings"
	"testing"
)

// bridge_wails_arity_test.go —— Wails 桥面的**返回值个数预算**（2026-11-21 真机演示
// 实锤的缺陷类）：Wails v2 的 BoundMethod.Call 只序列化 **≤2 个返回值**（值 + error）
// ——三返回值方法在 JS 侧解析成 null，前端一解构就是
// "(intermediate value) is not iterable"（DotList 曾中招，
// 后者已潜伏：SSH 环境表永远显示"读不到"）。
//
// 钉法：反射枚举 *Bridge 的全部导出方法，返回值 >2 直接红。新增桥方法要带回多份
// 读数时，收进一个回执 struct（先找既有形状：DotList 复用 contracthub.DotListResult），
// 不许再开三返回值。
func TestBridgeMethodsHaveWailsSafeArity(t *testing.T) {
	t.Parallel()
	bridgeType := reflect.TypeOf(&Bridge{})
	for index := 0; index < bridgeType.NumMethod(); index++ {
		method := bridgeType.Method(index)
		if !strings.HasPrefix(method.Name, "Exported") && method.Type.NumOut() > 2 {
			t.Errorf("Bridge.%s 返回 %d 个值：Wails v2 只序列化 ≤2 个（值+error），三返回值在 JS 侧解析成 null；收进一个回执 struct（参考 contracthub.DotListResult）",
				method.Name, method.Type.NumOut())
		}
	}
}
