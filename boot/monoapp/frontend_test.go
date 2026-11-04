package monoapp

// frontend_test.go —— mono 形态的前端分发判据（W8 第二步：mono + tui 点名拒绝）。
//
// 本文件钉的是"删掉 TUI 的 mono 装配表之后，四种前端在 mono 下各自的结局"：
//   - tui：**点名拒绝**并给出能跑的那条命令（不许静默退回进程内装配——那张表已删；
//     更不许悄悄替用户把拓扑改成 split）；
//   - gui / headless / backend：仍然按 mono 装配（它们的装配表右值还是进程内 owner，
//     W8 第二步没动它们；这里只证"分发没被误伤"，不证它们能起）。
//
// 为什么要在 `StartFrontend` 上量一次而不是只量判据函数：拒绝必须发生在
// `assembly.ComponentsFor(app)` **之前**——先把引擎查一遍再说"这条组合没有装配表"
// 是一种无谓的副作用（也因此本用例能传 nil 的 app/runtime）。

import (
	"io"
	"strings"
	"testing"

	"github.com/RedHuang-0622/seelex/internal/startup"
)

func TestMonoRejectsTheTUIWithoutAnAssemblyTable(t *testing.T) {
	t.Parallel()

	err := monoFrontendRejection("tui")
	if err == nil {
		t.Fatal("mono + tui 返回了 nil：TUI 的进程内装配表已随 W8 第二步删除，mono 下它没有装配表")
	}
	message := err.Error()
	for _, must := range []string{"-topology=split", "tui"} {
		if !strings.Contains(message, must) {
			t.Fatalf("拒绝文案没给出能跑的那条命令（缺 %q）：%v", must, err)
		}
	}
}

func TestMonoStillOwnsTheOtherFrontends(t *testing.T) {
	t.Parallel()

	for _, frontend := range []string{"gui", "headless", "backend"} {
		if err := monoFrontendRejection(frontend); err != nil {
			t.Fatalf("mono + %s 被判为不可装配：%v（这三种前端的装配表右值仍是进程内 owner，mono 是它们唯一能跑的形态）", frontend, err)
		}
	}
}

func TestStartFrontendRejectsMonoTUIBeforeTouchingTheEngine(t *testing.T) {
	t.Parallel()

	// app / runtime 故意传 nil：拒绝必须发生在 ComponentsFor(app) 之前，
	// 传 nil 若还 panic 就说明顺序错了（顺序也是本判据的一部分）。
	err := StartFrontend(
		&startup.Flags{Topology: "mono", FrontendMode: "tui"},
		nil, nil, io.Discard, "", "test",
	)
	if err == nil {
		t.Fatal("StartFrontend 在 mono + tui 下返回了 nil：这条组合今天没有装配表")
	}
	if !strings.Contains(err.Error(), "-topology=split") {
		t.Fatalf("拒绝文案没指出 TUI 的形态是 split：%v", err)
	}
}

func TestStartFrontendRejectsSplitTopology(t *testing.T) {
	t.Parallel()

	// 兜底口径（W8 第一步）：split 不走 StartFrontend，本进程一旦装配了引擎就不许再跑 split。
	err := StartFrontend(
		&startup.Flags{Topology: "split", FrontendMode: "tui"},
		nil, nil, io.Discard, "", "test",
	)
	if err == nil {
		t.Fatal("StartFrontend 接了 split 形态：入口应先分辨拓扑再走 boot.SplitServe")
	}
	if !strings.Contains(err.Error(), "SplitServe") {
		t.Fatalf("拒绝文案没指向正确入口（boot.SplitServe）：%v", err)
	}
}
