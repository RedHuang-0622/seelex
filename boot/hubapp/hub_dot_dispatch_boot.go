package hubapp

import "time"

// hub_dot_dispatch_boot.go —— T-RESUME 自愈的启动参数（v30 M3，S21/裁决 12）。
//
// dispatchRecoveryGrace 是 hub 冷启动后的存活宽限窗：窗口内不把"仍标 running"
// 的 Worker 判死，给随 hub 重启而重连的宿主一个再登记窗口。窗口过后仍 running
// 且无活宿主的 Worker 才被置 interrupted + unread（通知绝不丢）。判据与账本写序
// 都在 store/dot.RecoverInflightDispatches；这里只定窗口。
const dispatchRecoveryGrace = 30 * time.Second
