//go:build !gui

package boot

// split_frontend_test.go —— W8 第一步的单元判据（split 形态的入口与降级口径）。
//
// 三条：
//  1. 入口只接 split：拿 mono 调 SplitServe 必须当场拒绝（否则 mono 会被悄悄走成 split）；
//  2. 仍接不上的 backend **点名拒绝**（D7：说清缺哪一块，不许静默按 mono 跑）；
//  3. 驱动表里"确实没有"的四格按 D7 处置：补全/档位调用即报错并给原因，
//     队列/工具记录交 nil（TUI 有显式 nil 判据，面板自述"未装配"后退场）。
//
// 第 3 条为什么重要：`splitTUIDependencies` 曾经（合表之前）把四格填成
// `monoXxx{owner: nil}` —— 零值 components 下那两个适配器会在第一次按键时解引用
// nil owner 直接 panic。"看起来装配好了"比"明说没有"危险得多。

import (
	"context"
	"io"
	"strings"
	"testing"

	"github.com/RedHuang-0622/seelex/internal/startup"
)

func TestSplitServeRejectsMonoTopology(t *testing.T) {
	err := SplitServe(context.Background(), &startup.Flags{Topology: "mono", FrontendMode: "tui"}, "test", nil)
	if err == nil {
		t.Fatalf("SplitServe 接了 mono 形态：mono 必须走 boot.Run（否则引擎装配的位置会被悄悄换掉）")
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

func TestSplitTUIDependenciesDegradeWithReasonsInsteadOfNilOwners(t *testing.T) {
	deps, client, err := splitTUIDependencies(DriverPorts{
		Catalog:      splitHeadlessCatalog{},
		Reads:        splitHeadlessReads{},
		Turns:        splitHeadlessTurns{},
		Answers:      splitHeadlessAnswers{},
		Observations: splitHeadlessObservations{},
	}, SplitOptions{Out: io.Discard})
	if err != nil {
		t.Fatalf("关键端口齐全却装配失败：%v", err)
	}
	if client == nil {
		t.Fatal("TUI 驱动客户端没有创建")
	}

	// 两格 TUI 没有 nil 判据的端口：必须交得出一个**会报错**的实现。
	if deps.Completion == nil {
		t.Fatalf("Completion 交了 nil：tui/types.go 的 currentSuggestions 直接调用它，按 Tab 会 panic")
	}
	if _, err := deps.Completion.Suggestions(context.Background(), ""); err == nil {
		t.Fatalf("TUI split Completion.Suggestions 返回了 nil error：TUI 当前没有快照目录承载面，必须说清原因")
	} else if !strings.Contains(err.Error(), "split") {
		t.Fatalf("补全的降级原因没说清是 split 形态的限制：%v", err)
	}
	if deps.Effort == nil {
		t.Fatalf("Effort 交了 nil：tui/tui.go 的档位键直接调用它，按 Ctrl+E 会 panic")
	}
	if err := deps.Effort.SwitchEffort(context.Background(), "cycle"); err == nil {
		t.Fatalf("SwitchEffort 返回了 nil error：split 形态下档位没有线上方法，必须说清原因")
	}

	// 两格 TUI 有显式 nil 判据的端口：nil 就是本形态的正确值（面板自述"未装配"后退场）。
	if deps.Queue != nil {
		t.Fatalf("Queue 不是 nil：split 形态下它没有来源，填任何实现都是装饰")
	}
	if deps.ToolRecord != nil {
		t.Fatalf("ToolRecord 不是 nil：同上")
	}
}
