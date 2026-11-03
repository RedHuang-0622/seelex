package port

// goal.go —— 目标面板写面（owner：`application/goal` 的 Application；板侧 unit：goalunit）。
//
// 两个动作都走 **pull 通道**（写位 → 下一次轮边界读位）：按 ⏸ 不打断用户自己正在跑的
// 回合，按 ⟳ 也不立即起一轮（真正的续跑由下一次轮边界决定，退避/上限照旧生效）。
// push 通道的 PauseAndInterrupt / Resume 语义不同（见 docs/arch/goal-auto-continue.md §2.8）。
//
// 只返回 error（没有视图回执）：按钮的可点性由快照里每一帧的 `continuation`
// 判据决定（`can_pause` / `can_continue`），状态刷新走既有 Snapshot 事件。
//
// 形状来源：`gui/dependencies.go` 的同名接口（D2）。

import (
	"context"
)

// Goals 是目标面板 ⏸/⟳ 的写面。
type Goals interface {
	GoalPause(ctx context.Context) error
	GoalContinue(ctx context.Context) error
}

// —— 线上现状（wi-m4-rest-faces 记账，台账 = `driver/hubclient/rest_faces.go` 的 `Goals` 一格）——
//
// 三处对照：端口在此（2 方法）；板侧 `methodHandlers` 里没有 `goal.*`、契约里也没有
// → **mono 专有、待 W4**（`test/driver_ports_grade_test.go` 记 `portNextBatch`）。
// plan §3 给这一面留的线上形状是 `goal.{pause,continue}`——2 格 → 2 条，
// 是这批里唯一不需要按 op 合并写面的面（两个动作本来就是两种写位）。
// 判据见 `test/driver_rest_faces_test.go`（同一套五件事）。
