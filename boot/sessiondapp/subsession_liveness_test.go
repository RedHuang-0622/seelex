package sessiondapp

import "testing"

// subsession_liveness_test.go —— 活进程登记簿的**存活读面**（M4 / D7 的上游接入口）。
//
// 判据（与父侧收尸面同一份事实，不新建第二张表）：
//  ① 子进程还在登记簿里 = 还活着；
//  ② 收尸之后从表里摘掉 = 已经不在了；
//  ③ 认不得的 sub_id 没有活着的进程 = 不在。
//
// 引擎侧据此把「本进程看不到内容」与「确认已停」分开：端口未装配时读数缺省，
// 活性判据回落 unobserved（读不到 ≠ 已停）。

func TestSubagentAliveReadsTheLiveProcessRegistry(t *testing.T) {
	spawner := &SubsessionSpawner{live: make(map[int]*subsessionProcess)}
	process := &subsessionProcess{pid: 4242, subID: "sub-1"}
	spawner.track(process)

	if !spawner.SubagentAlive("sub-1") {
		t.Fatal("登记簿里的子进程必须报存活")
	}
	if spawner.SubagentAlive("sub-unknown") {
		t.Fatal("认不得的 sub_id 必须报不在（没有活着的进程）")
	}
	if spawner.SubagentAlive("") {
		t.Fatal("空 sub_id 必须报不在")
	}

	// 收尸之后从登记簿摘掉 → 不在。
	spawner.forget(process.pid)
	if spawner.SubagentAlive("sub-1") {
		t.Fatal("收尸之后必须报不在（登记簿里已经没有它）")
	}
}

// TestSubagentAliveOnNilSpawner 钉住未装配那一侧：nil 宿主读数 = 不在，
// 而不是 panic（引擎侧据此回落 unobserved）。
func TestSubagentAliveOnNilSpawner(t *testing.T) {
	var spawner *SubsessionSpawner
	if spawner.SubagentAlive("sub-1") {
		t.Fatal("未装配的宿主没有活着的进程")
	}
}
