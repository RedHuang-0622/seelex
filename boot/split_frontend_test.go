//go:build !gui

package boot

// split_frontend_test.go —— W8 第一步的单元判据（split 形态的入口与降级口径）。
//
// 两条：
//  1. 入口只接 split：拿 mono 调 SplitServe 必须当场拒绝（否则 mono 会被悄悄走成 split）；
//  2. 仍接不上的 backend **点名拒绝**（D7：说清缺哪一块，不许静默按 mono 跑）。
//
// （TUI 驱动装配的分级行为判据随 M1 迁入 entry 包：
// boot/frontendapp/entry/split_tui_dependencies_test.go。）

import (
	"context"
	"strings"
	"testing"

	"github.com/RedHuang-0622/seelex/internal/startup"
)

func TestSplitServeRejectsMonoTopology(t *testing.T) {
	err := SplitServe(context.Background(), &startup.Flags{Topology: "mono", FrontendMode: "tui"}, "test", nil)
	if err == nil {
		t.Fatalf("SplitServe 接了 mono 形态：mono 产物已退役（2026-11-21），SplitServe 只接 split")
	}
	if !strings.Contains(err.Error(), "split") {
		t.Fatalf("拒绝文案没说清只接 split：%v", err)
	}
}

func TestSplitServeNamesTheFrontendThatIsNotMigrated(t *testing.T) {
	// backend：驱动迁移还没做，拒绝文案必须"点名 + 说缺什么"。
	for _, frontend := range []string{"backend"} {
		err := SplitServe(context.Background(), &startup.Flags{Topology: "split", FrontendMode: frontend}, "test", nil)
		if err == nil {
			t.Fatalf("split 形态下 %s 还没迁到驱动面，却返回了 nil（静默按 mono 跑是最坏的一种「看起来对」）", frontend)
		}
		message := err.Error()
		if !strings.Contains(message, frontend) {
			t.Fatalf("拒绝文案没点名 %s：%v", frontend, err)
		}
		if !strings.Contains(message, "驱动面") && !strings.Contains(message, "owner") {
			t.Fatalf("拒绝文案没说缺哪一块（驱动迁移 / 进程内 owner）：%v", err)
		}
	}
}

// TestSplitServeGUIInNonGUIProductSaysTheBinaryLacksGUI 是 gui 那一格在**不带 gui 标签**
// 的产物里的说法（wi-m9-gui-split）。
//
// 与本文件上一条用例分开的理由：gui 在 split 形态下已经**迁到驱动面**了
// （`boot/split_frontend_gui.go` 的装配），这里拒绝它的原因换成了"这个二进制里根本
// 没有 GUI 前端"。两条话混成一句，下一个人就会以为 gui 还没迁——那正是本用例要挡的。
func TestSplitServeGUIInNonGUIProductSaysTheBinaryLacksGUI(t *testing.T) {
	err := SplitServe(context.Background(), &startup.Flags{Topology: "split", FrontendMode: "gui"}, "test", nil)
	if err == nil {
		t.Fatalf("不带 gui 标签的产物里 split+gui 返回了 nil：本产物没有 GUI 前端")
	}
	message := err.Error()
	if !strings.Contains(message, "GUI") {
		t.Fatalf("拒绝文案没点名 GUI：%v", err)
	}
	if !strings.Contains(message, "gui") {
		t.Fatalf("拒绝文案没给出能跑的那条命令（-tags gui 的产物）：%v", err)
	}
	if strings.Contains(message, "尚未迁到驱动面") {
		t.Fatalf("gui 已迁到驱动面，拒绝文案不该再说「尚未迁到驱动面」：%v", err)
	}
}
