package round_test

// round_test.go 钉两件事（W6 的验收判据）：
//
//  1. **一轮恰好一条 Record**：成功、执行面报错、取执行面失败三条出口都要有记录，
//     且 `ChatStream` 至多被驱动一次（不存在"跑了两遍只报告一遍"）；
//  2. **分片在两种宿主形态下都能到达订阅者**：父进程内直连实时面，与"过事件流再由宿主
//     投进分发器"——两条路的订阅者读到同一串正文分片。这正是 D9/D10 的形态差异，
//     差异必须落在注入的端口上，而不是落在回合协议上。

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/RedHuang-0622/seelex/backend/multiagent/round"
	live "github.com/RedHuang-0622/seelex/backend/multiagent/subagent"
	"github.com/RedHuang-0622/seelex/backend/workunit"
	"github.com/RedHuang-0622/seelex/contract/dto"
)

// fakeEngine 是一个可控执行面：记录被驱动的次数与收到的正文，把分片逐段投给回调。
type fakeEngine struct {
	output string
	err    error
	deltas []string

	calls     int
	input     string
	prompts   int
	delivered []string
}

func (e *fakeEngine) ChatStream(_ context.Context, input string, onChunk func(string)) (string, error) {
	e.calls++
	e.input = input
	for _, delta := range e.deltas {
		if onChunk != nil {
			onChunk(delta)
			e.delivered = append(e.delivered, delta)
		}
	}
	return e.output, e.err
}

func (e *fakeEngine) SetSystemPrompt(string) { e.prompts++ }

func TestRunRoundProducesExactlyOneRecord(t *testing.T) {
	boom := errors.New("执行面炸了")
	tests := []struct {
		name    string
		ports   round.Ports
		request round.Request
		check   func(t *testing.T, record round.Record)
	}{
		{
			name: "成功回合：原样交出正文，正文不裁剪",
			ports: round.Ports{Open: func(context.Context, round.Request) (round.Engine, error) {
				return &fakeEngine{output: "  产出正文\n", deltas: []string{"先说", "", "再说"}}, nil
			}},
			request: round.Request{
				Scene:  workunit.Scene{Kind: workunit.KindSubagent, NodeID: "node-1"},
				Member: round.Member{Role: "exec"},
				Task:   round.Task{Input: "干活"},
			},
			check: func(t *testing.T, record round.Record) {
				if record.Err != nil {
					t.Fatalf("成功回合不该带错误: %v", record.Err)
				}
				if record.Output != "  产出正文\n" {
					t.Fatalf("正文必须原样交出（trim 是读面的口径），got %q", record.Output)
				}
				if record.Scene.NodeID != "node-1" || record.Role != "exec" {
					t.Fatalf("Record 必须带回本轮的身份读数，got %+v", record)
				}
				if record.StartedAt.IsZero() || record.EndedAt.Before(record.StartedAt) {
					t.Fatalf("Record 必须带本轮的起止时刻，got %v → %v", record.StartedAt, record.EndedAt)
				}
			},
		},
		{
			name: "执行面报错：仍是一条记录，错误原文不吞",
			ports: round.Ports{Open: func(context.Context, round.Request) (round.Engine, error) {
				return &fakeEngine{output: "半截正文", err: boom}, nil
			}},
			request: round.Request{
				Scene:  workunit.Scene{Kind: workunit.KindTeammate, NodeID: "role-1"},
				Member: round.Member{Role: "impl"},
				Task:   round.Task{Input: "干活"},
			},
			check: func(t *testing.T, record round.Record) {
				if !errors.Is(record.Err, boom) {
					t.Fatalf("错误必须原样上抛，got %v", record.Err)
				}
				if record.Output != "半截正文" {
					t.Fatalf("跑挂也要带回已经产出的正文，got %q", record.Output)
				}
			},
		},
		{
			name: "取执行面失败：这一轮没跑，也有且只有一条记录",
			ports: round.Ports{Open: func(context.Context, round.Request) (round.Engine, error) {
				return nil, boom
			}},
			request: round.Request{
				Scene:  workunit.Scene{Kind: workunit.KindSubagent, NodeID: "node-2"},
				Member: round.Member{Role: "exec"},
				Task:   round.Task{Input: "干活"},
			},
			check: func(t *testing.T, record round.Record) {
				if !errors.Is(record.Err, boom) {
					t.Fatalf("取执行面失败必须显式带原因，got %v", record.Err)
				}
				if !strings.Contains(record.Err.Error(), "exec") {
					t.Fatalf("错误文案必须点名这一轮是谁的活，got %v", record.Err)
				}
				if record.Output != "" {
					t.Fatalf("没跑起来就不该有正文，got %q", record.Output)
				}
			},
		},
		{
			name: "要求独立上下文而执行面清不了历史：显式失败，不偷偷跑",
			ports: round.Ports{Open: func(context.Context, round.Request) (round.Engine, error) {
				return &fakeEngine{output: "不该出现"}, nil
			}},
			request: round.Request{
				Scene: workunit.Scene{Kind: workunit.KindTeammate, NodeID: "role-2"},
				Task:  round.Task{Input: "评审", FreshContext: true},
			},
			check: func(t *testing.T, record round.Record) {
				if record.Err == nil || !strings.Contains(record.Err.Error(), "清空历史") {
					t.Fatalf("执行面不支持本轮要求时必须显式失败，got %v", record.Err)
				}
				if record.Output != "" {
					t.Fatalf("失败出口不该跑出正文，got %q", record.Output)
				}
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tt.check(t, round.RunRound(context.Background(), tt.ports, tt.request))
		})
	}
}

// TestRunRoundDrivesEngineOnce 钉"一轮 = 一次驱动"：不存在把一轮跑两遍的实现。
func TestRunRoundDrivesEngineOnce(t *testing.T) {
	engine := &fakeEngine{output: "done"}
	record := round.RunRound(context.Background(), round.Ports{
		Open: func(context.Context, round.Request) (round.Engine, error) { return engine, nil },
	}, round.Request{Scene: workunit.Scene{NodeID: "n"}, Task: round.Task{Input: "x"}})
	if record.Err != nil {
		t.Fatalf("回合不该失败: %v", record.Err)
	}
	if engine.calls != 1 {
		t.Fatalf("一轮只该驱动执行面一次，got %d", engine.calls)
	}
	if engine.input != "x" {
		t.Fatalf("正文必须逐字交给执行面，got %q", engine.input)
	}
}

// TestRunRoundDeltasReachSubscribersInBothHostForms 钉分片扇出的**两种宿主形态**：
//
//	直连（subagent 那种，父进程内）：分片回调当场投进实时面；
//	事件流（teammate 那种，独立进程）：分片先过边界，再由宿主投进实时面。
//
// 两种形态的订阅者读到同一串正文分片——差异只在端口实现，不在回合协议。
func TestRunRoundDeltasReachSubscribersInBothHostForms(t *testing.T) {
	const nodeID = "node-live"
	deltas := []string{"第一段", "", "第二段", "第三段"}
	want := []string{"第一段", "第二段", "第三段"} // 空分片不投

	collect := func(t *testing.T, ch <-chan dto.SubagentLiveEvent) []string {
		t.Helper()
		got := make([]string, 0, len(want))
		deadline := time.After(3 * time.Second)
		for len(got) < len(want) {
			select {
			case event := <-ch:
				if event.Kind != "assistant" || event.Assistant == nil {
					continue
				}
				got = append(got, event.Assistant.Text)
			case <-deadline:
				t.Fatalf("订阅者没等到全部分片：got %v want %v", got, want)
			}
		}
		return got
	}
	run := func(t *testing.T, ports round.Ports) {
		t.Helper()
		record := round.RunRound(context.Background(), ports, round.Request{
			Scene: workunit.Scene{Kind: workunit.KindSubagent, NodeID: nodeID},
			Task:  round.Task{Input: "写"},
		})
		if record.Err != nil {
			t.Fatalf("回合不该失败: %v", record.Err)
		}
	}
	engine := func() *fakeEngine { return &fakeEngine{output: "写完", deltas: deltas} }

	t.Run("直连：分片在跑的当场投进实时面", func(t *testing.T) {
		dispatcher := live.NewLiveDispatcher(0, live.LiveDispatcherDeps{})
		_, ch, cancel, err := dispatcher.Subscribe(nodeID)
		if err != nil {
			t.Fatalf("订阅失败: %v", err)
		}
		defer cancel()

		run(t, round.Ports{
			Open:   func(context.Context, round.Request) (round.Engine, error) { return engine(), nil },
			Deltas: func(delta string) { dispatcher.RecordAssistant(nodeID, delta) },
		})
		if got := collect(t, ch); strings.Join(got, "|") != strings.Join(want, "|") {
			t.Fatalf("直连形态的分片顺序不对：got %v want %v", got, want)
		}
	})

	t.Run("事件流：分片过边界，再由宿主投进实时面", func(t *testing.T) {
		host := live.NewLiveDispatcher(0, live.LiveDispatcherDeps{})
		_, ch, cancel, err := host.Subscribe(nodeID)
		if err != nil {
			t.Fatalf("订阅失败: %v", err)
		}
		defer cancel()

		stream := make(chan string, len(deltas))
		var relayed sync.WaitGroup
		relayed.Add(1)
		go func() { // 宿主的另一头：分片是"别人进程里发生的事"，只传字节
			defer relayed.Done()
			for delta := range stream {
				host.Broadcast(live.AssistantLiveEvent(nodeID, delta))
			}
		}()

		run(t, round.Ports{
			Open:   func(context.Context, round.Request) (round.Engine, error) { return engine(), nil },
			Deltas: func(delta string) { stream <- delta },
		})
		close(stream)
		relayed.Wait()

		if got := collect(t, ch); strings.Join(got, "|") != strings.Join(want, "|") {
			t.Fatalf("事件流形态的分片顺序不对：got %v want %v", got, want)
		}
	})
}

// TestRunRoundDeliversSystemPromptToEnginesThatCanTakeIt 钉"按轮重设提示"这一个动作：
// 给提示 ⇒ 设一次；不给 ⇒ 一次也不设（空串会把装配期的提示顶成一条空系统消息）。
func TestRunRoundDeliversSystemPromptToEnginesThatCanTakeIt(t *testing.T) {
	cases := []struct {
		name      string
		prompt    string
		wantCalls int
	}{
		{name: "本轮装配了提示", prompt: "你是 impl", wantCalls: 1},
		{name: "空提示不改动引擎现有那一份", prompt: "", wantCalls: 0},
	}
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			engine := &fakeEngine{output: "ok"}
			record := round.RunRound(context.Background(), round.Ports{
				Open: func(context.Context, round.Request) (round.Engine, error) { return engine, nil },
			}, round.Request{
				Scene:  workunit.Scene{NodeID: "n"},
				Member: round.Member{Role: "impl", SystemPrompt: tt.prompt},
				Task:   round.Task{Input: "x"},
			})
			if record.Err != nil {
				t.Fatalf("回合不该失败: %v", record.Err)
			}
			if engine.prompts != tt.wantCalls {
				t.Fatalf("SetSystemPrompt 调用次数 got %d want %d", engine.prompts, tt.wantCalls)
			}
		})
	}
}
