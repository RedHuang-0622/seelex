package supervisor

import (
	"context"
	"testing"
	"time"
)

// TestCascadeTakesHostsDownBeforeTheBoard：级联顺序 = 宿主先、板子后（按 pid 查序观测）。
func TestCascadeTakesHostsDownBeforeTheBoard(t *testing.T) {
	root := t.TempDir()
	writeSession(t, root, "project-a", "s-alpha")
	writeSession(t, root, "project-a", "s-beta")
	instance, driver, launcher, stateDir := newHarness(t, root)
	ctx := context.Background()
	if _, err := instance.Boot(ctx); err != nil {
		t.Fatalf("开机: %v", err)
	}
	hubProcess := launcher.Spawn("hub", "")
	instance.opts.HubPID = hubProcess.PID()

	report, err := instance.Cascade(ctx, ModeDrain, 2*time.Second)
	if err != nil {
		t.Fatalf("级联收尾: %v", err)
	}
	orders := driver.snapshotOrders()
	if len(orders) != 1 || orders[0].Action != ActionBoardShutdown {
		t.Fatalf("级联发出的动作 = %v，want 只有一条 board.shutdown（宿主由板收，不由编排面逐个发）", orders)
	}
	if orders[0].Mode != ModeDrain || orders[0].TimeoutMS <= 0 {
		t.Fatalf("board.shutdown 参数 = %#v，want mode=drain 且带兜底超时", orders[0])
	}
	// 查序就是级联顺序：两个宿主先、板子最后。
	lookups := launcher.snapshotLookups()
	if len(lookups) != 3 {
		t.Fatalf("pid 查序 = %v，want 三个（两个宿主 + 板子）", lookups)
	}
	if lookups[2] != hubProcess.PID() {
		t.Fatalf("pid 查序 = %v，want 板子最后（lookups[2]=%d hub=%d）", lookups, lookups[2], hubProcess.PID())
	}
	if kills := launcher.snapshotKills(); len(kills) != 0 {
		t.Fatalf("收尾走了强杀：%v（正常退出不该用兜底）", kills)
	}
	if len(report.Killed) != 0 {
		t.Fatalf("报告 Killed=%v，want 空（没有走兜底）", report.Killed)
	}
	for _, pid := range lookups {
		waitDead(t, launcher.byPID(pid))
	}
	if entries := newScene(scenePath(stateDir)).entries(); len(entries) != 0 {
		t.Fatalf("级联之后台账没清干净：%+v", entries)
	}
}

// TestCascadeKillsInOrderWhenNobodyLeaves：都不退才强杀，且**先宿主后板子**。
func TestCascadeKillsInOrderWhenNobodyLeaves(t *testing.T) {
	root := t.TempDir()
	writeSession(t, root, "project-a", "s-alpha")
	instance, driver, launcher, _ := newHarness(t, root)
	ctx := context.Background()
	launcher.stubborn = true
	if _, err := instance.Boot(ctx); err != nil {
		t.Fatalf("开机: %v", err)
	}
	hubProcess := launcher.Spawn("hub", "")
	instance.opts.HubPID = hubProcess.PID()

	report, err := instance.Cascade(ctx, ModeForce, 150*time.Millisecond)
	if err != nil {
		t.Fatalf("级联收尾（force）: %v", err)
	}
	kills := launcher.snapshotKills()
	if len(kills) != 2 {
		t.Fatalf("强杀次数 = %v，want 两个（宿主 + 板子）", kills)
	}
	if kills[1] != hubProcess.PID() {
		t.Fatalf("强杀顺序 = %v，want 板子最后被强杀（不许先收板子再管宿主）", kills)
	}
	if len(report.Killed) != 2 {
		t.Fatalf("报告 Killed=%v，want 两个都记为兜底", report.Killed)
	}
	if orders := driver.snapshotOrders(); len(orders) != 1 {
		t.Fatalf("强杀路径也必须先发 board.shutdown，实际动作 = %v", orders)
	}
}

// TestCascadeRejectsAnUnknownMode：口径不在词表内 = 显式失败（不猜一个默认值）。
func TestCascadeRejectsAnUnknownMode(t *testing.T) {
	instance, _, _, _ := newHarness(t, t.TempDir())
	if _, err := instance.Cascade(context.Background(), "whenever", time.Second); err == nil {
		t.Fatalf("未知口径应当报错")
	}
}
