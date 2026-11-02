package assemble

// runtime_subsession_task_test.go — 阶段 4「把活交给子进程」（wi-m4-delegate）在**执行面**
// 这一格的判据：委派分支必须把**这一轮正文**与**回合号**放进起进程的请求里。
//
// 为什么这条判据不能省：父没把活交出去时，子进程开跑后只能等 `host.deliver`，而父自有
// 回合里没人投——它只会等到 ctx 到期被 kill，委派分支永远拿不到 `done`（那一格实测在
// `test/subsession_result_acceptance_test.go` 的历史里写着）。本用例钉的是**请求形状**：
// 正文与进程内那条路同一个组装函数（`teamwork.RoundInput`），回合号由子会话稳定标识派生。
//
// 本文件只管"填了什么"，不管"子进程怎么跑"：后者是装配层（boot）与真进程用例的事。

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/RedHuang-0622/seelex/backend/multiagent/teamwork"
	storeworkunit "github.com/RedHuang-0622/seelex/store/workunit"
)

// TestRunWorkerDelegatedCarriesTask 钉**正文与回合号**：委派一旦发生，请求上必须带着
// 与进程内那条路逐字相同的正文，以及一个由子会话标识派生的回合号。
func TestRunWorkerDelegatedCarriesTask(t *testing.T) {
	runtime := newTestRuntime(t)
	onDisk := onDiskSubsessionRecord(t, storeworkunit.Record{
		SchemaVersion: storeworkunit.SchemaVersion,
		SessionID:     "arch-wi-m1-port",
		MainSessionID: "ws-main",
		Status:        "done",
		Summary:       "立端口跑完了",
		EndedAt:       time.Date(2026, 5, 1, 10, 0, 0, 0, time.UTC),
		UpdatedAt:     time.Date(2026, 5, 1, 10, 0, 0, 0, time.UTC),
	})
	spawner := &fakeSubsessionSpawner{hasReadback: true, readback: fakeSubsessionReadback{
		SubID: "arch-wi-m1-port", Scene: fakeSceneTerminal.String(), Status: onDisk.Status, Summary: onDisk.Summary, ErrorText: onDisk.Error, EndedAt: onDisk.EndedAt,
	}}
	runtime.WithSubsessionSpawner(spawner)

	request := workerRequestForSpawner()
	if err := runtime.RunWorker(context.Background(), request, &nilSink{}); err != nil {
		t.Fatalf("委派分支应当成功（替身交回的是一条 done 记录）：%v", err)
	}
	calls := spawner.calls()
	if len(calls) != 1 {
		t.Fatalf("Spawn 调用次数 = %d，want 1", len(calls))
	}
	sent := calls[0]

	// 判据 1：正文 == 进程内那条路的同一个组装函数（不重写、不摘要、不补标题）。
	want := teamwork.RoundInput(request)
	if sent.Task != want {
		t.Fatalf("请求上的正文与进程内那条路不一致：\n got=%q\nwant=%q", sent.Task, want)
	}
	if !strings.Contains(sent.Task, strings.TrimSpace(request.Goal)) {
		t.Fatalf("正文里没有派活时写下的 goal（%q）：%q", request.Goal, sent.Task)
	}

	// 判据 2：回合号由子会话标识派生（一进程一活），不是空串也不是另编一个。
	if wantTurn := sent.SubSessionID + "-turn-1"; sent.TaskTurnID != wantTurn {
		t.Fatalf("回合号 = %q，want %q（回合号是审计面的键，父子两端必须同一个）",
			sent.TaskTurnID, wantTurn)
	}

	// 判据 3：正文与身份同源——同一个请求里的 sub id 就是记录键与看板键。
	if sent.SubSessionID != "arch-wi-m1-port" {
		t.Fatalf("sub id = %q（正文交给的是另一个身份，记录就对不上）", sent.SubSessionID)
	}
	t.Logf("委派请求实测：sub=%s turn=%s 正文=%d 字节", sent.SubSessionID, sent.TaskTurnID, len(sent.Task))
}

// TestWorkerSubsessionSpawnRequestTaskWithoutGoal 钉边界：没有 goal 时正文仍然组装出来
// （`teamwork.RoundInput` 自己有一句"没有目标"的兜底），空正文只可能是"根本没组装"。
func TestWorkerSubsessionSpawnRequestTaskWithoutGoal(t *testing.T) {
	request := teamwork.WorkerRequest{Role: "impl", WorkItemID: "wi-empty"}
	sent := workerSubsessionSpawnRequest(request, "ws-main")
	if strings.TrimSpace(sent.Task) == "" {
		t.Fatalf("没有 goal 时正文也是空的：说明这一格根本没填（子进程开跑后无事可做）")
	}
	if got, want := sent.Task, teamwork.RoundInput(request); got != want {
		t.Fatalf("正文 = %q，want %q（与进程内那条路同一个函数）", got, want)
	}
	if got, want := sent.TaskTurnID, "impl-wi-empty-turn-1"; got != want {
		t.Fatalf("回合号 = %q，want %q", got, want)
	}
}
