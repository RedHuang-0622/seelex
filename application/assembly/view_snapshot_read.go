package assembly

import (
	"log"

	view_state "github.com/RedHuang-0622/seelex/application/session/viewstate"
	protocol "github.com/RedHuang-0622/seelex/contract/protocol"
)

// viewSnapshot 是 `viewstate.SnapshotApplication.Snapshot` 在**装配层内部**的读法。
//
// D21 之后 Snapshot 会返回 error（视图没装配时不再悄悄给零值）。装配层这些位置
// 都没有上报口——事件负载（`PublishRuntime` 回调）、`func() []SessionInfo` 形状的
// 目录提供者、投影收集——所以这里做的是**留痕 + 零值**：日志里能看见"这一次读快照
// 失败了"，界面拿到空壳而不是让进程崩。
//
// Wails 暴露给前端的那一条**不走这里**：`gui/bridge.go` 的 `Bridge.Snapshot` 把
// error 原样交给前端（D21 的判据是"边缘失败不许不说"，说不出来的位置才退化成日志）。
func viewSnapshot(application *view_state.SnapshotApplication) protocol.Snapshot {
	snapshot, err := application.Snapshot()
	if err != nil {
		log.Printf("assembly: 读取视图快照失败（零值兜底）：%v", err)
		return protocol.Snapshot{}
	}
	return snapshot
}
