package root

import "github.com/RedHuang-0622/seelex/internal/proclive"

// ProcessAlive 判断 pid 是否仍属于某个存活进程。
//
// 实现随 M2（docs/2026-11-10-gui-slimming/plan.md）下沉 internal/proclive：
// 编排面（boot/supervisorapp）需要同一口径的判活，但不得为此链接 store。
// 本别名是兼容面，死亡条件：store/root 内部与调用方直连 proclive 后删除。
func ProcessAlive(pid int) bool { return proclive.Alive(pid) }
