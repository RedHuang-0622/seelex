package frontendapp

// split_driver_ports.go 是 split 前端共用的端口装配判据。
//
// 关键端口缺失必须拒绝启动；边缘端口缺失必须上报但不拒绝。GUI 与 headless
// 共用这一份实现，避免两个装配器各写一遍后逐渐漂开。

import (
	"fmt"
	"strings"
)

func splitPortReadiness(frontend string, ports DriverPorts, report func(string)) error {
	if missing := ports.Critical(); len(missing) > 0 {
		return fmt.Errorf(
			"split 形态的 %s 缺关键端口，拒绝启动（D7：关键缺失不许静默降级）：%s；"+
				"下一步：确认板子与前端是同一次构建（产物-协议兼容矩阵见 boot/residency.go），"+
				"或用 -topology=mono 回到进程内装配",
			frontend, strings.Join(missing, "；"))
	}
	if report != nil {
		for _, one := range ports.Optional() {
			report("边缘端口缺失（对应面板退场，其余照常）：" + one)
		}
	}
	return nil
}

// SplitPortReadiness is the exported entry-package facade for the same rule.
func SplitPortReadiness(frontend string, ports DriverPorts, report func(string)) error {
	return splitPortReadiness(frontend, ports, report)
}
