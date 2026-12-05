package sessiondapp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/RedHuang-0622/seelex/boot/shared"
)

// role_invocations.go —— 角色装配表在调用面上的落点（唯一一处）。
//
// 内核把 11 组 handler 照旧全量装出来（装配链不变），再按本角色的装配表裁剪：
// 表里登记的方法原样保留；表里没登记、但协议里存在的方法装一个**显式失败**
// （E5：裁掉的能力必须报错，不许静默降级）。
//
// 表里登记、但本进程没装出来的方法**保持缺席**（宿主按 METHOD_NOT_IMPLEMENTED 报）：
// 在这里编一个 handler 会把"装配不全"伪装成"能力可用"。

// ErrCapabilityNotProvided 是"本宿主角色不提供该能力"的判据错误。
var ErrCapabilityNotProvided = errors.New("本宿主角色不提供该能力")

// applyRoleInvokeTable 按角色装配表裁剪调用面注册表。
func applyRoleInvokeTable(handlers map[string]InvokeHandler, table shared.RoleAssembly) map[string]InvokeHandler {
	if handlers == nil {
		return nil
	}
	provided := make(map[string]struct{}, len(table.Methods))
	for _, method := range table.Methods {
		provided[method] = struct{}{}
	}
	out := make(map[string]InvokeHandler, len(handlers))
	for method, handler := range handlers {
		if _, ok := provided[method]; ok {
			out[method] = handler
			continue
		}
		out[method] = notProvidedHandler(method)
	}
	return out
}

// notProvidedHandler 是被裁方法的显式失败口。
func notProvidedHandler(method string) InvokeHandler {
	return func(context.Context, json.RawMessage) (any, error) {
		return nil, fmt.Errorf("%w: 本宿主角色不提供 %s（角色装配表未登记）",
			ErrCapabilityNotProvided, method)
	}
}
