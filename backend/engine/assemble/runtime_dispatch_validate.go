package assemble

// runtime_dispatch_validate.go —— 派发期的插件名校验。
//
// 为什么单独成文件：`runtime_subsession_spawner.go` 已在上限之外（BM-001 冻结预算），
// 新增判据不能再往那个文件里堆；这里只放"名字是否在本进程可见性投影里"这一件事，
// 调用点在 DispatchSubagentUnit（spawn 之前）。

import (
	"fmt"
	"strings"

	"github.com/RedHuang-0622/seelex/backend/engine/plugin/visibility"
)

// validateDispatchPlugins 是"派发期未知插件显式拒绝"的唯一判据。
//
// 语义边界：
//   - manager 未装配（nil）= 没有插件事实源可问，保持既有行为放行；
//   - 空装配集合 = 继承宿主，不是"缺插件"，放行；
//   - missing > 0 = 声明的名字在本进程未定义，必须在 spawn 之前拒绝，不产生子进程。
//
// 只读：DefsFor 不改激活态，也不激活任何插件。
func validateDispatchPlugins(manager *visibility.Manager, role string, names []string) error {
	if manager == nil || len(names) == 0 {
		return nil
	}
	_, missing := manager.DefsFor(names)
	if len(missing) == 0 {
		return nil
	}
	role = strings.TrimSpace(role)
	if role == "" {
		role = "(unnamed)"
	}
	return fmt.Errorf("subagent: 派发拒绝：角色 %q 声明了未知插件 %s（本进程未定义）",
		role, strings.Join(missing, ", "))
}
