package conversation_test

import (
	"errors"
	"strings"
	"sync"
	"testing"

	applicationconversation "github.com/RedHuang-0622/seelex/application/conversation"
	"github.com/RedHuang-0622/seelex/application/prompt"
	sessioncase "github.com/RedHuang-0622/seelex/application/session/state"
	"github.com/RedHuang-0622/seelex/contract/dto"
	model "github.com/RedHuang-0622/seelex/contract/protocol"
)

// newCommitQueue 造一个"就绪队列整批提交"的宿主：目标会话固定 session-a，
// durable 批量落盘按入参顺序记进 mirrored。
func newCommitQueue(t *testing.T, unit *sessioncase.SessionUnit, mirrored *[]dto.QueueCommitItem) *applicationconversation.QueueApplication {
	t.Helper()
	var viewMu sync.RWMutex
	return applicationconversation.NewQueue(applicationconversation.QueueDeps{
		ViewMu:    &viewMu,
		Lifecycle: func() (bool, bool) { return false, false },
		ResolveCommitTarget: func(string) (string, applicationconversation.QueueUnit, error) {
			return "session-a", unit, nil
		},
		IsActive:         func(string) bool { return true },
		MirrorChatState:  func(string, model.ChatState) {},
		BumpRevision:     func() uint64 { return 7 },
		PublishSnapshot:  func(uint64, string) {},
		PublishChatState: func(string) {},
		TurnState:        applicationconversation.NewTurnState(),
		NewRequest: func(input string, _ []prompt.PromptLayer) applicationconversation.Request {
			text := strings.TrimSpace(input)
			return applicationconversation.Request{DisplayInput: text, ModelInput: text}
		},
		DurableEnqueueBatch: func(_ string, items []dto.QueueCommitItem) error {
			*mirrored = append(*mirrored, items...)
			return nil
		},
	})
}

func commitItems(ids ...string) []dto.QueueCommitItem {
	items := make([]dto.QueueCommitItem, 0, len(ids))
	for _, id := range ids {
		items = append(items, dto.QueueCommitItem{ClientMsgID: id, Content: "正文-" + id})
	}
	return items
}

func queuedTexts(unit *sessioncase.SessionUnit) []string {
	pending := unit.PendingRequests()
	out := make([]string, 0, len(pending))
	for _, request := range pending {
		out = append(out, request.DisplayInput)
	}
	return out
}

// TestQueueCommitAppendsBatchInOrder 钉住整批保序：条目按入参顺序追加到队尾，
// 不换序、不合并、不重排。
func TestQueueCommitAppendsBatchInOrder(t *testing.T) {
	unit, err := sessioncase.NewSessionUnit("session-a")
	if err != nil {
		t.Fatal(err)
	}
	var mirrored []dto.QueueCommitItem
	queue := newCommitQueue(t, unit, &mirrored)

	receipt, err := queue.QueueCommit("session-a", commitItems("m1", "m2", "m3"))
	if err != nil {
		t.Fatalf("QueueCommit: %v", err)
	}
	if !receipt.Accepted || receipt.Enqueued != 3 || receipt.Skipped != 0 {
		t.Fatalf("receipt = %+v, want accepted/enqueued=3/skipped=0", receipt)
	}
	if receipt.SessionID != "session-a" {
		t.Fatalf("receipt session = %q", receipt.SessionID)
	}
	got := queuedTexts(unit)
	want := []string{"正文-m1", "正文-m2", "正文-m3"}
	if len(got) != len(want) {
		t.Fatalf("queued = %v, want %v", got, want)
	}
	for index := range want {
		if got[index] != want[index] {
			t.Fatalf("queued = %v, want %v", got, want)
		}
	}
}

// TestQueueCommitSkipsClientMsgIDAlreadyQueued 钉住幂等：同 client_msg_id
// 已在就绪队列里的条目被跳过（不重复入队），其余条目照常追加。
func TestQueueCommitSkipsClientMsgIDAlreadyQueued(t *testing.T) {
	unit, err := sessioncase.NewSessionUnit("session-a")
	if err != nil {
		t.Fatal(err)
	}
	unit.Enqueue(sessioncase.QueuedRequest{DisplayInput: "已有", ClientMsgIDs: []string{"m1"}})
	var mirrored []dto.QueueCommitItem
	queue := newCommitQueue(t, unit, &mirrored)

	receipt, err := queue.QueueCommit("session-a", commitItems("m1", "m2"))
	if err != nil {
		t.Fatalf("QueueCommit: %v", err)
	}
	if receipt.Enqueued != 1 || receipt.Skipped != 1 {
		t.Fatalf("receipt = %+v, want enqueued=1/skipped=1", receipt)
	}
	got := queuedTexts(unit)
	if len(got) != 2 || got[0] != "已有" || got[1] != "正文-m2" {
		t.Fatalf("queued = %v, want [已有 正文-m2]", got)
	}
}

// TestQueueCommitRepeatedSubmitDoesNotDuplicate 钉住"重复提交不重复入队"：
// 同一批提交两次，第二次整批被幂等跳过，队列长度不变。
func TestQueueCommitRepeatedSubmitDoesNotDuplicate(t *testing.T) {
	unit, err := sessioncase.NewSessionUnit("session-a")
	if err != nil {
		t.Fatal(err)
	}
	var mirrored []dto.QueueCommitItem
	queue := newCommitQueue(t, unit, &mirrored)

	if _, err := queue.QueueCommit("session-a", commitItems("m1", "m2")); err != nil {
		t.Fatalf("first QueueCommit: %v", err)
	}
	receipt, err := queue.QueueCommit("session-a", commitItems("m1", "m2"))
	if err != nil {
		t.Fatalf("second QueueCommit: %v", err)
	}
	if receipt.Enqueued != 0 || receipt.Skipped != 2 {
		t.Fatalf("receipt = %+v, want enqueued=0/skipped=2", receipt)
	}
	if len(unit.PendingRequests()) != 2 {
		t.Fatalf("pending = %d, want 2", len(unit.PendingRequests()))
	}
}

// TestQueueCommitRejectsEmptyBatch 钉住空批拒绝：没有条目就没有"一批"，
// 静默成功会让前端以为消息已经进队列。
func TestQueueCommitRejectsEmptyBatch(t *testing.T) {
	unit, err := sessioncase.NewSessionUnit("session-a")
	if err != nil {
		t.Fatal(err)
	}
	var mirrored []dto.QueueCommitItem
	queue := newCommitQueue(t, unit, &mirrored)

	if _, err := queue.QueueCommit("session-a", nil); err == nil {
		t.Fatal("empty batch must be rejected")
	}
	if len(unit.PendingRequests()) != 0 {
		t.Fatalf("pending = %d, want 0", len(unit.PendingRequests()))
	}
}

// TestQueueCommitRejectsDuplicateClientMsgIDInBatch 钉住"同一批内 client_msg_id
// 唯一"：重复的幂等键会让同一条消息入队两次，因此整批失败（不是"跳过后半批"）。
func TestQueueCommitRejectsDuplicateClientMsgIDInBatch(t *testing.T) {
	unit, err := sessioncase.NewSessionUnit("session-a")
	if err != nil {
		t.Fatal(err)
	}
	var mirrored []dto.QueueCommitItem
	queue := newCommitQueue(t, unit, &mirrored)

	if _, err := queue.QueueCommit("session-a", commitItems("m1", "m1")); err == nil {
		t.Fatal("duplicated client_msg_id must be rejected")
	}
	if len(unit.PendingRequests()) != 0 {
		t.Fatalf("pending = %d, want 0 (整批失败)", len(unit.PendingRequests()))
	}
}

// TestQueueCommitRejectsItemWithoutContent 钉住正文非空：空正文条目整批失败，
// 不入队任何一条。
func TestQueueCommitRejectsItemWithoutContent(t *testing.T) {
	unit, err := sessioncase.NewSessionUnit("session-a")
	if err != nil {
		t.Fatal(err)
	}
	var mirrored []dto.QueueCommitItem
	queue := newCommitQueue(t, unit, &mirrored)

	items := commitItems("m1")
	items = append(items, dto.QueueCommitItem{ClientMsgID: "m2", Content: "   "})
	if _, err := queue.QueueCommit("session-a", items); err == nil {
		t.Fatal("blank content must be rejected")
	}
	if len(unit.PendingRequests()) != 0 {
		t.Fatalf("pending = %d, want 0 (整批失败)", len(unit.PendingRequests()))
	}
}

// TestQueueCommitMirrorsDurableBatchInSameOrder 钉住 durable 镜像与就绪队列
// 同一顺序：落盘顺序 = 队列顺序，重启恢复才不会把顺序弹回去。
func TestQueueCommitMirrorsDurableBatchInSameOrder(t *testing.T) {
	unit, err := sessioncase.NewSessionUnit("session-a")
	if err != nil {
		t.Fatal(err)
	}
	var mirrored []dto.QueueCommitItem
	queue := newCommitQueue(t, unit, &mirrored)

	if _, err := queue.QueueCommit("session-a", commitItems("m1", "m2", "m3")); err != nil {
		t.Fatalf("QueueCommit: %v", err)
	}
	if len(mirrored) != 3 {
		t.Fatalf("mirrored = %d, want 3", len(mirrored))
	}
	for index, want := range []string{"m1", "m2", "m3"} {
		if mirrored[index].ClientMsgID != want {
			t.Fatalf("mirrored order = %+v, want [m1 m2 m3]", mirrored)
		}
	}
}

// TestQueueCommitProjectsOnlyReadyQueue 钉住投影口径：commit 之后 ChatState 的
// 输入队列与计数只反映**就绪队列**（append-only 的那一段）。
func TestQueueCommitProjectsOnlyReadyQueue(t *testing.T) {
	unit, err := sessioncase.NewSessionUnit("session-a")
	if err != nil {
		t.Fatal(err)
	}
	var mirrored []dto.QueueCommitItem
	queue := newCommitQueue(t, unit, &mirrored)

	if _, err := queue.QueueCommit("session-a", commitItems("m1", "m2")); err != nil {
		t.Fatalf("QueueCommit: %v", err)
	}
	chat := unit.ChatState()
	if chat.QueuedCount != 2 {
		t.Fatalf("queued count = %d, want 2", chat.QueuedCount)
	}
	if len(chat.InputQueue) != 2 || chat.InputQueue[0] != "正文-m1" || chat.InputQueue[1] != "正文-m2" {
		t.Fatalf("input queue = %v, want [正文-m1 正文-m2]", chat.InputQueue)
	}
}

// TestQueueCommitWakesIdleSession 钉住空闲唤醒：会话空闲时 QueueCommit 入队后必须
// 触发 WakeIdle，避免消息留在就绪队列无人消费；运行中提交则不得触发 WakeIdle。
func TestQueueCommitWakesIdleSession(t *testing.T) {
	unit, err := sessioncase.NewSessionUnit("session-a")
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.RWMutex
	state := applicationconversation.NewTurnState()
	woken := make([]string, 0, 2)
	queue := applicationconversation.NewQueue(applicationconversation.QueueDeps{
		ViewMu:    &mu,
		Lifecycle: func() (bool, bool) { return false, false },
		ResolveCommitTarget: func(sessionID string) (string, applicationconversation.QueueUnit, error) {
			return "session-a", unit, nil
		},
		IsActive:            func(string) bool { return true },
		MirrorChatState:     func(string, model.ChatState) {},
		BumpRevision:        func() uint64 { return 1 },
		PublishSnapshot:     func(uint64, string) {},
		PublishChatState:    func(string) {},
		WakeIdle:            func(sessionID string) { woken = append(woken, sessionID) },
		DurableEnqueueBatch: func(string, []dto.QueueCommitItem) error { return nil },
		NewRequest: func(input string, _ []prompt.PromptLayer) applicationconversation.Request {
			text := strings.TrimSpace(input)
			return applicationconversation.Request{DisplayInput: text, ModelInput: text}
		},
		TurnState: state,
	})

	// 空闲态提交：应触发 WakeIdle
	if _, err := queue.QueueCommit("session-a", commitItems("m1")); err != nil {
		t.Fatalf("QueueCommit(idle): %v", err)
	}
	if len(woken) != 1 || woken[0] != "session-a" {
		t.Fatalf("woken = %v, want [session-a]", woken)
	}

	// 运行态提交：不得触发 WakeIdle（由当前回合收尾 PromoteLocked 统一提升）
	unit.UpdateChat(func(chat *model.ChatState) { chat.Running = true }, nil)
	if _, err := queue.QueueCommit("session-a", commitItems("m2")); err != nil {
		t.Fatalf("QueueCommit(running): %v", err)
	}
	if len(woken) != 1 {
		t.Fatalf("woken after running commit = %v, want still 1", woken)
	}
}

// TestResolveQueueCommitBatchFailsWholeBatchOnAttachmentResolutionError 钉住附件
// 解析的整批纪律：任一条 ref 解析失败（不在本会话媒体分区）→ 整批失败，
// 不返回半批（半批会让用户以为这一批都进去了）。
func TestResolveQueueCommitBatchFailsWholeBatchOnAttachmentResolutionError(t *testing.T) {
	items := []model.QueueCommitItem{
		{ClientMsgID: "m1", Content: "一", ImageRefs: []string{"ref-ok"}},
		{ClientMsgID: "m2", Content: "二", ImageRefs: []string{"ref-bad"}},
	}
	resolver := func(_ string, imageRefs, _ []string) ([]dto.ComposerImage, []dto.ComposerDocument, error) {
		for _, ref := range imageRefs {
			if ref == "ref-bad" {
				return nil, nil, errors.New("图片附件未装配（当前宿主不支持）")
			}
		}
		return []dto.ComposerImage{{Ref: "ref-ok", Name: "ok.png"}}, nil, nil
	}

	resolved, err := applicationconversation.ResolveQueueCommitBatch("session-a", items, resolver)
	if err == nil {
		t.Fatal("attachment resolution failure must fail the whole batch")
	}
	if resolved != nil {
		t.Fatalf("resolved = %+v, want nil (整批失败不返回半批)", resolved)
	}
}

// TestResolveQueueCommitBatchKeepsOrderAndResolvesAttachments 钉住解析成功时
// 条目顺序不变、附件元数据随条目走。
func TestResolveQueueCommitBatchKeepsOrderAndResolvesAttachments(t *testing.T) {
	items := []model.QueueCommitItem{
		{ClientMsgID: "m1", Content: "一", ImageRefs: []string{"ref-1"}},
		{ClientMsgID: "m2", Content: "二", DocumentRefs: []string{"doc-1"}},
	}
	resolver := func(_ string, imageRefs, documentRefs []string) ([]dto.ComposerImage, []dto.ComposerDocument, error) {
		images := make([]dto.ComposerImage, 0, len(imageRefs))
		for _, ref := range imageRefs {
			images = append(images, dto.ComposerImage{Ref: ref, Name: ref + ".png"})
		}
		documents := make([]dto.ComposerDocument, 0, len(documentRefs))
		for _, ref := range documentRefs {
			documents = append(documents, dto.ComposerDocument{Ref: ref, Name: ref + ".txt"})
		}
		return images, documents, nil
	}

	resolved, err := applicationconversation.ResolveQueueCommitBatch("session-a", items, resolver)
	if err != nil {
		t.Fatalf("ResolveQueueCommitBatch: %v", err)
	}
	if len(resolved) != 2 {
		t.Fatalf("resolved = %d, want 2", len(resolved))
	}
	if resolved[0].ClientMsgID != "m1" || resolved[1].ClientMsgID != "m2" {
		t.Fatalf("resolved order = %+v", resolved)
	}
	if len(resolved[0].Images) != 1 || resolved[0].Images[0].Ref != "ref-1" {
		t.Fatalf("resolved[0].Images = %+v", resolved[0].Images)
	}
	if len(resolved[1].Documents) != 1 || resolved[1].Documents[0].Ref != "doc-1" {
		t.Fatalf("resolved[1].Documents = %+v", resolved[1].Documents)
	}
}
