package sessiondapp

// sessiond_topology.go —— 上级进程写自己拓扑表的那一笔（B5 步骤 4）。
//
// 派发成功后，上级进程在自己的拓扑表里追加一行指针（child 会话、owner=自己、active）。
// 单写者：上级侧只由上级进程写；下级侧的溯源只由下级进程写。hub 只读两侧建派生图。
//
// 缺 store（内存装配 / 测试）或项目作用域解析不出来时不写：不假装记过。

import (
	"fmt"
	"strings"

	"github.com/RedHuang-0622/seelex/store/sessiontopology"
)

// warnLine 把一行警告写到 ErrOut（nil = 丢弃：程序化装配不该因为没给 stderr 就 panic）。
func (a *SessiondApp) warnLine(message string) {
	if a == nil || a.opts.ErrOut == nil {
		return
	}
	_, _ = fmt.Fprintln(a.opts.ErrOut, message)
}

// recordChildPointer 把一次成功的派发记进上级的拓扑表。
func (a *SessiondApp) recordChildPointer(childSessionID string) {
	childSessionID = strings.TrimSpace(childSessionID)
	if childSessionID == "" {
		return
	}
	if a.assembly == nil || a.assembly.Store == nil || a.assembly.Store.Stores == nil ||
		a.assembly.Store.Stores.Layout == nil {
		return
	}
	projectID := sessionProjectID(a.assembly)
	if strings.TrimSpace(projectID) == "" {
		a.warnLine("[sessiond] 拓扑表未追加指针：项目作用域解析为空（child=" + childSessionID + "）\n")
		return
	}
	store := sessiontopology.New(a.assembly.Store.Stores.Layout, nil)
	if err := store.AppendPointerIn(projectID, a.opts.SessionID, childSessionID, ""); err != nil {
		a.warnLine("[sessiond] 拓扑表追加指针失败（parent=" + a.opts.SessionID + " child=" + childSessionID + "）：" + err.Error() + "\n")
	}
}
