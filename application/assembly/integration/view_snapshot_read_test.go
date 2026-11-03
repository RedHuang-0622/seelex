package integration

import (
	"testing"

	view_state "github.com/RedHuang-0622/seelex/application/session/viewstate"
	protocol "github.com/RedHuang-0622/seelex/contract/protocol"
)

// viewSnapshot 是**本包所有用例**读视图快照的唯一入口。
//
// 为什么需要它（D21）：`SnapshotApplication.Snapshot` 现在返回 `(protocol.Snapshot, error)`
// ——"视图没装配"不再悄悄给零值。用例关心的只是快照内容本身，读不到就说明装配错了，
// 直接 `Fatalf` 比让两百多个取数点各写一遍两值处理更清楚，也不会漏掉错误。
func viewSnapshot(t *testing.T, application *view_state.SnapshotApplication) protocol.Snapshot {
	t.Helper()
	snapshot, err := application.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot() error = %v", err)
	}
	return snapshot
}

// viewSnapshotQuiet 是**harness 方法**（签名里没有 *testing.T）里的读法：这些方法只被
// 用例调用，视图必然已装配；真读不到就给零值，随后断言会失败在更有意义的地方
// （而不是在这里 Fatalf 却连 t 都没有）。用例方法一律用 viewSnapshot(t, …)。
func viewSnapshotQuiet(application *view_state.SnapshotApplication) protocol.Snapshot {
	snapshot, _ := application.Snapshot()
	return snapshot
}
