package assemble

// runtime_teamwork_board_events_test.go 钉住「看板该重算了」这条唤醒信号的**语义**：
//
//	① 失效点（invalidateTeamworkBoard）发一次 —— 它是团队写路径的唯一公共落点
//	   （team_* 全族经 afterTeamworkMutation、team_items / team_close 直调、
//	   teammate 收尾 settle 经 defer），在这里发才不会漏；
//	② 缓冲 1 合并 —— 重算的是"最新那一份"，排队第二、三条不带新信息；
//	③ 写路径永不阻塞 —— 没人订阅时投递必须立刻返回（否则一个面板的缺席会卡住
//	   leader 的 team_accept）。
//
// 为什么不测"settle 之后通道里有信号"：settle 需要完整装配（store + jobs + git），
// 而它与 team_* 走的是**同一个**失效点（runtime_teamwork_items.go 的 defer）。
// 上面①一旦成立，sertle 那条路随之成立；重复测一遍只是把装配成本翻倍。

import (
	"testing"
	"time"
)

// drainBoardEvents 取走当前已投递的唤醒（不等待）。
func drainBoardEvents(events <-chan struct{}) int {
	count := 0
	for {
		select {
		case <-events:
			count++
		default:
			return count
		}
	}
}

func TestInvalidateTeamworkBoardSignalsWakeup(t *testing.T) {
	runtime := &Runtime{}
	events := runtime.TeamworkBoardEvents()
	if events == nil {
		t.Fatal("TeamworkBoardEvents 返回 nil：消费方的 select 会把它当成这条链不存在")
	}
	if got := drainBoardEvents(events); got != 0 {
		t.Fatalf("新装配的 Runtime 不该有待消费的唤醒，got %d", got)
	}

	runtime.invalidateTeamworkBoard()

	select {
	case <-events:
	case <-time.After(time.Second):
		t.Fatal("invalidateTeamworkBoard 之后没有唤醒信号：看板会停在旧帧")
	}
}

func TestTeamworkBoardWakeupCoalesces(t *testing.T) {
	runtime := &Runtime{}
	events := runtime.TeamworkBoardEvents()

	// 连续三次失效 = 一次重算就够（渲染是快照的纯函数，latest-wins）。
	for i := 0; i < 3; i++ {
		runtime.invalidateTeamworkBoard()
	}
	if got := drainBoardEvents(events); got != 1 {
		t.Fatalf("唤醒条数 = %d，want 1（缓冲 1 合并）", got)
	}
}

func TestTeamworkBoardWakeupNeverBlocksWriters(t *testing.T) {
	runtime := &Runtime{}
	_ = runtime.TeamworkBoardEvents() // 订阅者存在但不读

	done := make(chan struct{})
	go func() {
		for i := 0; i < 1000; i++ {
			runtime.invalidateTeamworkBoard()
		}
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("看板唤醒阻塞了写路径：无人消费时投递必须是丢弃而不是等待")
	}
}
