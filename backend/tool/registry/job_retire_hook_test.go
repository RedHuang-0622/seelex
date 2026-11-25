package registry

// job_retire_hook_test.go —— P2「销项即回收」的契约判据。
//
// 分工必须钉死：`CompleteJob`（执行体收口）**不**回收，`bg_manage(op=done)`（人确认
// 收到这一行）**才**回收。两者混了，主 agent 会在还想读正文的时候丢掉索引；两者都不
// 触发，记录就永远堆着。

import (
	"testing"

	"github.com/RedHuang-0622/seelex/contract/dto"
)

func TestJobRetireHookFiresOnDoneOnly(t *testing.T) {
	router := asyncTestRouter(t, true)
	ctx := asyncTestCtx(t.TempDir(), "sess-retire")

	var events []JobEvent
	router.SetJobRetireHook(func(event JobEvent) {
		events = append(events, event)
	})

	handle, err := router.AddSubagentJob(JobSpec{
		SessionID: "sess-retire", Command: "audit module A", Title: "子代理 s1: audit module A",
	}, func() {})
	if err != nil || handle == "" {
		t.Fatalf("AddSubagentJob: handle=%q err=%v", handle, err)
	}

	// ① 收口（执行体判定终态）不回收：这时正文与记录都必须还在。
	if !router.CompleteJob(handle, dto.AsyncStateDone) {
		t.Fatal("CompleteJob 没能合成终态")
	}
	if len(events) != 0 {
		t.Fatalf("收口就触发了回收（记录会在主 agent 还想读的时候被删）：%+v", events)
	}

	// ② 销项才回收：一次、且带着这条作业的身份。
	manager := &jobManager{router: router}
	if _, err := manager.Done(ctx, JobHandle{Handle: handle}); err != nil {
		t.Fatalf("销项: %v", err)
	}
	if len(events) != 1 {
		t.Fatalf("销项应当触发一次回收，实际 %d 次：%+v", len(events), events)
	}
	if events[0].Handle != handle || events[0].Kind != string(JobKindSubagent) {
		t.Fatalf("回收事件身份不对：%+v", events[0])
	}
	if events[0].Running {
		t.Fatalf("销项事件不该报 Running=true：%+v", events[0])
	}

	// ③ 重复 done 是幂等的（回执不报错），但不该再触发第二次回收。
	if _, err := manager.Done(ctx, JobHandle{Handle: handle}); err != nil {
		t.Fatalf("重复销项不该报错: %v", err)
	}
	if len(events) != 1 {
		t.Fatalf("重复销项又触发了一次回收：%+v", events)
	}
}
