package supervisor

import (
	"context"
	"errors"
	"testing"
	"time"
)

// TestBootScanIsIdempotent：同一个会话目录重复跑不重复拉起、不重复建现场。
func TestBootScanIsIdempotent(t *testing.T) {
	root := t.TempDir()
	writeSession(t, root, "project-a", "s-alpha")
	writeSession(t, root, "project-a", "s-beta")
	instance, driver, launcher, stateDir := newHarness(t, root)
	ctx := context.Background()

	first, err := instance.Boot(ctx)
	if err != nil {
		t.Fatalf("第一次开机: %v", err)
	}
	if len(first.Scanned) != 2 || len(first.Spawned) != 2 {
		t.Fatalf("第一次开机 Scanned=%v Spawned=%v，want 两个会话都建现场", first.Scanned, first.Spawned)
	}
	// 第二次开机：读的是**同一个**会话目录与同一份台账。
	second, err := instance.Boot(ctx)
	if err != nil {
		t.Fatalf("第二次开机: %v", err)
	}
	if len(second.Spawned) != 0 || len(second.Reused) != 2 {
		t.Fatalf("第二次开机 Spawned=%v Reused=%v，want 全部复用（幂等）", second.Spawned, second.Reused)
	}
	if spawned := launcher.snapshotSpawned(); len(spawned) != 2 {
		t.Fatalf("拉起次数 = %v，want 2（重复跑不许再起进程）", spawned)
	}
	if orders := driver.snapshotOrders(); len(orders) != 0 {
		t.Fatalf("开机会话阶段不该发任何动作，实际发了 %v", orders)
	}
	// 进程死掉之后必须能补现场（这是恢复，不是重复）。
	entries := newScene(scenePath(stateDir)).entries()
	if len(entries) != 2 {
		t.Fatalf("台账条目 = %+v，want 两个现场", entries)
	}
	victim := launcher.byPID(entries[0].PID)
	if victim == nil {
		t.Fatalf("台账里的 pid=%d 没有句柄", entries[0].PID)
	}
	if err := victim.Kill(); err != nil {
		t.Fatalf("杀掉一个宿主: %v", err)
	}
	waitDead(t, victim)
	waitPresenceGone(t, launcher.board, entries[0].SessionID)
	third, err := instance.Boot(ctx)
	if err != nil {
		t.Fatalf("第三次开机（有进程死了）: %v", err)
	}
	if len(third.Spawned) != 1 || third.Spawned[0] != entries[0].SessionID {
		t.Fatalf("第三次开机 Spawned=%v，want 只有死掉的那个（%s）被补起来", third.Spawned, entries[0].SessionID)
	}
}

// TestBootSkipsWhenTheBoardAlreadyCarriesTheSession：板上已有承载行 = 不建第二个现场。
func TestBootSkipsWhenTheBoardAlreadyCarriesTheSession(t *testing.T) {
	root := t.TempDir()
	writeSession(t, root, "project-a", "s-carried")
	instance, _, launcher, _ := newHarness(t, root)
	// 上一个编排面（或别的安装）留下的现场：板上有承载行，但**没有**台账。
	if err := writePresence(launcher.board, "s-carried", 4242); err != nil {
		t.Fatalf("造承载行: %v", err)
	}
	report, err := instance.Boot(context.Background())
	if err != nil {
		t.Fatalf("开机: %v", err)
	}
	if len(report.Spawned) != 0 || len(report.Reused) != 1 {
		t.Fatalf("报告 Spawned=%v Reused=%v，want 复用（板上已有承载）", report.Spawned, report.Reused)
	}
	if spawned := launcher.snapshotSpawned(); len(spawned) != 0 {
		t.Fatalf("拉起次数 = %v，want 0（板上已有承载行）", spawned)
	}
}

// TestBootStopsWhenTheBoardIsNotReady：板子不可是**关键**失败（不进入会话扫描）。
func TestBootStopsWhenTheBoardIsNotReady(t *testing.T) {
	root := t.TempDir()
	writeSession(t, root, "project-a", "s-alpha")
	instance, driver, launcher, _ := newHarness(t, root)
	driver.readyErr = errors.New("pipe 探不通")
	report, err := instance.Boot(context.Background())
	if !errors.Is(err, ErrBoardUnavailable) {
		t.Fatalf("错误 = %v，want ErrBoardUnavailable", err)
	}
	if len(report.Scanned) != 0 {
		t.Fatalf("板子不可用时不该进入扫描，实际 Scanned=%v", report.Scanned)
	}
	if spawned := launcher.snapshotSpawned(); len(spawned) != 0 {
		t.Fatalf("板子不可用还起了进程：%v（那会得到连不上板的孤儿）", spawned)
	}
}

// TestBootRollsBackWhenTheHostNeverRegisters：起得来但没注册 → 杀进程 + 台账不留痕。
func TestBootRollsBackWhenTheHostNeverRegisters(t *testing.T) {
	root := t.TempDir()
	writeSession(t, root, "project-a", "s-silent")
	instance, _, launcher, stateDir := newHarness(t, root)
	instance.opts.HostReadyTimeout = 300 * time.Millisecond
	launcher.silentHosts = true // 这一次拉起的宿主不写承载行

	_, err := instance.Boot(context.Background())
	if !errors.Is(err, ErrHostNotRegistered) {
		t.Fatalf("错误 = %v，want ErrHostNotRegistered", err)
	}
	spawned := launcher.snapshotSpawned()
	if len(spawned) != 1 {
		t.Fatalf("拉起次数 = %v，want 1", spawned)
	}
	waitDead(t, launcher.byPID(spawned[0]))
	if entries := newScene(scenePath(stateDir)).entries(); len(entries) != 0 {
		t.Fatalf("回退之后台账还留着现场：%+v（下一次开机会被坏现场挡住）", entries)
	}
	// 回退之后再开一次（这次宿主会注册）：必须能建起来。
	launcher.silentHosts = false
	report, err := instance.Boot(context.Background())
	if err != nil {
		t.Fatalf("回退之后的第二次开机: %v", err)
	}
	if len(report.Spawned) != 1 {
		t.Fatalf("第二次开机 Spawned=%v，want 一个（坏现场已被回退干净）", report.Spawned)
	}
}
