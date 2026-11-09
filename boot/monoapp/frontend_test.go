package monoapp

// frontend_test.go —— mono 形态的前端分发判据（2026-11-08 退役：mono 只剩 backend）。
//
// 本文件钉的是"gui/headless/tui 的 mono 装配表删除之后，四种前端在 mono 下各自的结局"：
//   - gui / headless / tui：**点名拒绝**并给出能跑的那条命令（不许静默退回进程内装配——
//     那些表已删；更不许悄悄替用户把拓扑改成 split）；
//   - backend：仍然按 mono 装配（诊断台的装配表右值还是进程内 owner；这里只证
//     "分发没被误伤"，不证它能起）。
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

func TestMonoRejectsFrontendsWithoutAnAssemblyTable(t *testing.T) {
	t.Parallel()

	for _, frontend := range []string{"tui", "gui", "headless"} {
		err := monoFrontendRejection(frontend)
		if err == nil {
			t.Fatalf("mono + %s 返回了 nil：它的进程内装配表已随 mono 前端退役删除，mono 下没有装配表", frontend)
		}
		message := err.Error()
		for _, must := range []string{"-topology=split", frontend} {
			if !strings.Contains(message, must) {
				t.Fatalf("%s 的拒绝文案没给出能跑的那条命令（缺 %q）：%v", frontend, must, err)
			}
		}
	}
}

func TestMonoStillOwnsBackend(t *testing.T) {
	t.Parallel()

	if err := monoFrontendRejection("backend"); err != nil {
		t.Fatalf("mono + backend 被判为不可装配：%v（诊断台的装配表右值仍是进程内 owner，mono 是它唯一能跑的形态）", err)
	}
}

func TestStartFrontendRejectsRetiredFrontendsBeforeTouchingTheEngine(t *testing.T) {
	t.Parallel()

	// app / runtime 故意传 nil：拒绝必须发生在 ComponentsFor(app) 之前，
	// 传 nil 若还 panic 就说明顺序错了（顺序也是本判据的一部分）。
	for _, frontend := range []string{"tui", "gui", "headless"} {
		err := StartFrontend(
			&startup.Flags{Topology: "mono", FrontendMode: frontend},
			nil, nil, io.Discard, "", "test",
		)
		if err == nil {
			t.Fatalf("StartFrontend 在 mono + %s 下返回了 nil：这条组合今天没有装配表", frontend)
		}
		if !strings.Contains(err.Error(), "-topology=split") {
			t.Fatalf("%s 的拒绝文案没指出 split 入口：%v", frontend, err)
		}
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
