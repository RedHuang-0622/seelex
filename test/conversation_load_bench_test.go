package test

// 会话加载链路的可复现基准：800 行事件的真实 JSONL 写/读 + 会话投影 + 全量
// 用户输入索引。用于 pprof 观察（docs/test/conversation-load-pprof）。
//
//	go test ./test -run '^$' -bench BenchmarkConversationLoad -benchtime=10x \
//	  -cpuprofile=cpu.pprof -blockprofile=block.pprof -trace=trace.out
//
// 为什么在 `test/` 而不是 `store/`（2026-12-10）：这条基准刻意跑完整链路——store
// 落盘/读回之后还要过 `kernel/session` 的投影与 `middle/residency` 的输入索引，
// 被 profile 的成本正在后半段。但 store 的 I6 门禁
// （TestStoreTestFilesImportNothingUpward）规定**测试文件也不许向上 import**。
// 删掉链路后半段会让基准失去意义，因此按该门禁给出的出路"移到上层包"整条搬进
// 仓库级集成用例包 `test/`（AGENTS.md §1）：基准步骤一字未改，只是消费方变成
// 允许向上依赖的集成层。
//
// 数据集刻意包含 1/23 的用户行与较长正文：用户输入索引的摘要成本（strings.Fields
// + rune 截断）与分片读写都会出现在 profile 里。

import (
	"fmt"
	"strings"
	"testing"

	model "github.com/RedHuang-0622/seelex/contract/protocol"
	sessionruntime "github.com/RedHuang-0622/seelex/kernel/session"
	"github.com/RedHuang-0622/seelex/middle/residency"
	"github.com/RedHuang-0622/seelex/store"
)

func BenchmarkConversationLoad(b *testing.B) {
	root := b.TempDir()
	router, err := store.NewRouter(root)
	if err != nil {
		b.Fatalf("router: %v", err)
	}
	b.Cleanup(func() { _ = router.Close() })
	const projectID = "project-profile"
	const sessionID = "s-profile"
	router.SetWorkspace(projectID)

	seq := uint64(0)
	for batch := 0; batch < 8; batch++ {
		events := make([]model.TranscriptEvent, 0, 100)
		for i := 0; i < 100; i++ {
			seq++
			role, content := "assistant", strings.Repeat("answer-body-", 60)
			if seq%23 == 1 {
				role, content = "user", fmt.Sprintf("question %d %s", seq, strings.Repeat("q", 120))
			}
			events = append(events, model.TranscriptEvent{
				Seq: seq, Role: role, Content: content,
				MessageID: fmt.Sprintf("message-%d", seq),
				Kind:      "llm",
			})
		}
		if err := router.SaveCommitWorkspace(projectID, sessionID, store.Commit{Events: events}); err != nil {
			b.Fatalf("save batch %d: %v", batch, err)
		}
	}

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		events, err := router.LoadEventRangeWorkspace(projectID, sessionID, 1, 0)
		if err != nil {
			b.Fatalf("load range: %v", err)
		}
		messages := sessionruntime.ProjectConversationEvents(events, sessionruntime.ConversationProjectionPolicy{})
		residency.BuildInputIndex(messages, nil, 60, func(message model.Message) string {
			if message.Role != "user" {
				return ""
			}
			return message.Content
		})
	}
}
