package store

// turn_rows_test.go — 宿主回合会话行的写路径判据（wi-m5-session-rows）。
//
// 判据只有三条，都是"写路径"的事实，不碰读的口径：
//  1. 一个回合落两行（用户 + 助手），seq 从发布点续号（1、2），head 前进；
//  2. 同一 turn_id 重复投递 = 幂等空操作（行不重复、head 不双跳）；
//  3. 失败/中断的回合只落用户那一行，且完整性检查（verifyMessage）照样通过。

import (
	"testing"
	"time"

	storesession "github.com/RedHuang-0622/seelex/store/session"
)

func TestAppendTurnConversationWritesOneTurn(t *testing.T) {
	router := turnRowsTestRouter(t)
	sessionID := "sess-turn-rows"

	written, err := AppendTurnConversation(router, "", storesession.TurnConversation{
		SessionID: sessionID, TurnID: "turn-1", Input: "用户这一句", Reply: "助手这一段", ReplyKnown: true,
		StartedAt: time.Now().UTC(), FinishedAt: time.Now().UTC(),
	})
	if err != nil {
		t.Fatalf("AppendTurnConversation: %v", err)
	}
	if written != 2 {
		t.Fatalf("落了 %d 行，want 2（用户 + 助手）", written)
	}
	head := turnRowsHead(t, router, sessionID)
	if head.TotalRows != 2 || head.LastSeq != 2 {
		t.Fatalf("head = total_rows=%d last_seq=%d，want 2/2", head.TotalRows, head.LastSeq)
	}
	rows := turnRowsAll(t, router, sessionID)
	if len(rows) != 2 {
		t.Fatalf("读到 %d 行，want 2", len(rows))
	}
	if rows[0].Seq != 1 || rows[0].Role != "user" || rows[0].Content != "用户这一句" {
		t.Fatalf("第一行 = %+v，want seq=1 role=user", rows[0])
	}
	if rows[1].Seq != 2 || rows[1].Role != "assistant" || rows[1].Content != "助手这一段" {
		t.Fatalf("第二行 = %+v，want seq=2 role=assistant", rows[1])
	}
	if rows[0].Kind != EventKindUserInput || rows[1].Kind != EventKindLLM {
		t.Fatalf("行的类别 = %q/%q，want user_input/llm（类别是轨迹与读面的唯一判据，不许留空）",
			rows[0].Kind, rows[1].Kind)
	}
	if rows[0].TokenCount == 0 || rows[1].TokenCount == 0 {
		t.Fatalf("行的 token 记账是 0：尾窗选择会把整段历史当成免费（行 %+v / %+v）", rows[0], rows[1])
	}

	// 幂等：同一回合重投
	again, err := AppendTurnConversation(router, "", storesession.TurnConversation{
		SessionID: sessionID, TurnID: "turn-1", Input: "用户这一句", Reply: "助手这一段", ReplyKnown: true,
	})
	if err != nil {
		t.Fatalf("重投同一回合: %v", err)
	}
	if again != 0 {
		t.Fatalf("同一 turn_id 重投落了 %d 行，want 0", again)
	}
	if head = turnRowsHead(t, router, sessionID); head.TotalRows != 2 || head.LastSeq != 2 {
		t.Fatalf("重投后 head = total_rows=%d last_seq=%d，want 2/2（head 不许双跳）", head.TotalRows, head.LastSeq)
	}

	// 第二个回合：接着发布点续号
	if _, err := AppendTurnConversation(router, "", storesession.TurnConversation{
		SessionID: sessionID, TurnID: "turn-2", Input: "第二问", Reply: "第二个答复", ReplyKnown: true,
	}); err != nil {
		t.Fatalf("第二回合: %v", err)
	}
	rows = turnRowsAll(t, router, sessionID)
	if len(rows) != 4 {
		t.Fatalf("两个回合共 %d 行，want 4", len(rows))
	}
	for index, row := range rows {
		if row.Seq != uint64(index+1) {
			t.Fatalf("第 %d 行的 seq = %d：行必须从发布点连续续号", index, row.Seq)
		}
	}
}

func TestAppendTurnConversationKeepsFailedTurnInput(t *testing.T) {
	router := turnRowsTestRouter(t)
	sessionID := "sess-turn-failed"

	written, err := AppendTurnConversation(router, "", storesession.TurnConversation{
		SessionID: sessionID, TurnID: "turn-bad", Input: "这一句失败了", ReplyKnown: false,
	})
	if err != nil {
		t.Fatalf("AppendTurnConversation: %v", err)
	}
	if written != 1 {
		t.Fatalf("失败回合落了 %d 行，want 1（只有用户那一行）", written)
	}
	rows := turnRowsAll(t, router, sessionID)
	if len(rows) != 1 || rows[0].Role != "user" || rows[0].Content != "这一句失败了" {
		t.Fatalf("失败回合的行 = %+v，want 只有用户输入那一条", rows)
	}

	// 完整性检查：head 引用的分片存在、行数与索引吻合
	repository, ok := router.repository.(*jsonRepository)
	if !ok {
		t.Fatalf("测试数据根不是 JSON 仓库（%T）", router.repository)
	}
	if err := repository.layout.verifyMessage(Key{SessionID: sessionID}); err != nil {
		t.Fatalf("verifyMessage: %v", err)
	}
}

// 没有内容可落时显式失败，不写一张"看起来像提交"的空表。
func TestAppendTurnConversationRejectsAnEmptyTurn(t *testing.T) {
	router := turnRowsTestRouter(t)
	if _, err := AppendTurnConversation(router, "", storesession.TurnConversation{SessionID: "sess-empty", TurnID: "turn-0"}); err == nil {
		t.Fatalf("空回回合被当成合法：这正是 W7 那张空表的形状")
	}
}

func turnRowsTestRouter(t *testing.T) *Router {
	t.Helper()
	router, err := NewRouter(t.TempDir())
	if err != nil {
		t.Fatalf("打开数据根: %v", err)
	}
	t.Cleanup(func() {
		if closeErr := router.Close(); closeErr != nil {
			t.Fatalf("关闭数据根: %v", closeErr)
		}
	})
	return router
}

func turnRowsHead(t *testing.T, router *Router, sessionID string) messageHead {
	t.Helper()
	repository, ok := router.repository.(*jsonRepository)
	if !ok {
		t.Fatalf("测试数据根不是 JSON 仓库（%T）", router.repository)
	}
	head, err := repository.layout.readMessageHead(Key{SessionID: sessionID})
	if err != nil {
		t.Fatalf("读 message head: %v", err)
	}
	return head
}

func turnRowsAll(t *testing.T, router *Router, sessionID string) []Event {
	t.Helper()
	rows, err := router.LoadEventRangeWorkspace("", sessionID, 1, 1<<20)
	if err != nil {
		t.Fatalf("读会话行: %v", err)
	}
	return rows
}
