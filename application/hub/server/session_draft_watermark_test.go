package server

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	apphub "github.com/RedHuang-0622/seelex/application/hub"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
)

// 本文件覆盖「索引行 LastSeq 停零 ⇒ 有内容的会话被当空草稿隐藏/回收」这一条
// 回归链（GUI 重开后侧栏丢会话）：
//
//   - session.create 只落索引行（LastSeq=0, Title=""）；
//   - 本进程生命周期内没有任何代码回写索引行的 LastSeq（唯一写入点是冷启动
//     reindex，application/hub/reindex.go）；
//   - session.list 走 VisibleCatalogEntries、session.create 走 pruneEmptyDrafts，
//     两者把 LastSeq==0 的行当空草稿——前者隐藏多余草稿，后者在超龄/超上限时
//     删行并解绑工作区（盘上数据还在，却再也回不到侧栏）。
//
// 判据打在线上协议（真管道）上：session.create / session.list 的回执必须让
// 真有内容的会话继续可见，且索引行被修补成非零水位。

// publishDurableRows 模拟 sessiond 在真回合里做过的事：先落盘、再走 live lane
// 发布（boot/sessiondapp emitFact 的顺序）。SourceSeq 指向持久行，是这条事件
// "有盘上对应物"的证据。
func publishDurableRows(t *testing.T, push *apphub.Fanout, sessionID string, rows int) {
	t.Helper()
	if push == nil {
		t.Fatalf("测试装配缺少 Fanout（判据需要 live lane 水位）")
	}
	for row := 1; row <= rows; row++ {
		if _, err := push.Publish(context.Background(), apphub.Event{
			SessionID: sessionID,
			SourceSeq: uint64(row),
			Kind:      contracthub.MethodEvent,
			At:        fixedNow,
			Payload:   json.RawMessage(`{"kind":"message"}`),
		}); err != nil {
			t.Fatalf("发布第 %d 条 live 事件（session=%s）: %v", row, sessionID, err)
		}
	}
}

func newDraftWatermarkHarness(t *testing.T, push *apphub.Fanout, binder apphub.SessionWorkspaceBinder) *harness {
	t.Helper()
	now := fixedNow
	leases := apphub.NewMemoryLeases()
	leases.Now = func() time.Time { return now }
	return newHarnessWithOptions(t, Options{
		Index:           apphub.NewMemoryIndex(),
		Leases:          leases,
		Push:            push,
		WorkspaceBinder: binder,
		Now:             func() time.Time { return now },
	})
}

// TestSessionListKeepsSessionWithDurableRowsEvenIfIndexLastSeqZero 复现 GUI 新建
// 会话的丢失链：索引行 LastSeq=0，但该会话真的聊过（盘上有行、live lane 有水位）。
// 之后又新建一个空草稿时，session.list 仍必须把这条有内容的会话列出来，而不是
// 把它当"多余空草稿"隐藏，并把修补后的水位写回索引。
func TestSessionListKeepsSessionWithDurableRowsEvenIfIndexLastSeqZero(t *testing.T) {
	h := newDraftWatermarkHarness(t, apphub.NewFanout(apphub.FanoutOptions{}), nil)
	client := h.dialAndHello()

	client.mustRequest(contracthub.MethodSessionCreate, map[string]any{"session_id": "s-chatted"})
	publishDurableRows(t, h.push, "s-chatted", 3)

	// 索引行确实是 session.create 写的零水位（缺陷成立的前提）。
	entry, err := h.index.Get(context.Background(), "s-chatted")
	if err != nil {
		t.Fatalf("索引里应有 s-chatted: %v", err)
	}
	if entry.LastSeq != 0 || entry.Title != "" {
		t.Fatalf("前置条件不成立：session.create 行应为 LastSeq=0/Title=\"\"，实得 %+v", entry)
	}

	// 再新建一个空草稿：这是真实使用里 session.list 裁剪多余草稿的触发面。
	client.mustRequest(contracthub.MethodSessionCreate, map[string]any{"session_id": "s-new-draft"})

	result := decodeResult[sessionListResult](t, client.mustRequest(contracthub.MethodSessionList, map[string]any{}))
	visible := make(map[string]contracthub.SessionEntry, len(result.Sessions))
	for _, row := range result.Sessions {
		visible[row.SessionID] = row
	}
	kept, ok := visible["s-chatted"]
	if !ok {
		t.Fatalf("有盘上内容的会话被侧栏隐藏了：session.list=%+v", result.Sessions)
	}
	if kept.LastSeq == 0 {
		t.Fatalf("session.list 回执里 s-chatted 的 LastSeq 仍为 0（水位没修补）：%+v", kept)
	}

	// 修补结果必须写回内存索引：下一次裁剪/淘汰判定看到的是同一份事实。
	repaired, err := h.index.Get(context.Background(), "s-chatted")
	if err != nil {
		t.Fatalf("修补后索引行不应消失: %v", err)
	}
	if repaired.LastSeq == 0 {
		t.Fatalf("索引行没有被修补（LastSeq=0）：%+v", repaired)
	}
}

// recordingWorkspaceBinder 记录会话/工作区的解绑动作（判据要证明"没有被解绑"）。
type recordingWorkspaceBinder struct {
	bindings map[string]string
	unbinds  []string
}

func (b *recordingWorkspaceBinder) BindSessionWorkspace(_ context.Context, sessionID, workspaceID string) error {
	if b.bindings == nil {
		b.bindings = make(map[string]string)
	}
	if workspaceID == "" {
		delete(b.bindings, sessionID)
		b.unbinds = append(b.unbinds, sessionID)
		return nil
	}
	b.bindings[sessionID] = workspaceID
	return nil
}

func (b *recordingWorkspaceBinder) SessionWorkspace(_ context.Context, sessionID string) (string, bool) {
	workspaceID, ok := b.bindings[sessionID]
	return workspaceID, ok
}

// TestPruneEmptyDraftsDoesNotRemoveSessionWithDurableHead 覆盖后台回收这一面：
// 冷启动 reindex 已经把盘上 head/last_seq 灌进 live lane，但索引行仍是零水位
// （SessionIndex.Put 失败/装配期旧行等）。这类会话超龄时不得被 pruneEmptyDrafts
// 删行解绑——否则盘上数据还在，侧栏再也看不到它。
func TestPruneEmptyDraftsDoesNotRemoveSessionWithDurableHead(t *testing.T) {
	push := apphub.NewFanout(apphub.FanoutOptions{})
	// 冷启动：reindex 从会话头读到 last_seq=5 并灌进 lane（application/hub/reindex.go）。
	push.SeedSeq("s-durable-head", 5)
	binder := &recordingWorkspaceBinder{bindings: map[string]string{"s-durable-head": "ws-1"}}
	h := newDraftWatermarkHarness(t, push, binder)

	expired := fixedNow.Add(-emptyDraftMaxAge - time.Hour)
	mustPut(t, h.index, contracthub.SessionEntry{
		SessionID:    "s-durable-head",
		State:        contracthub.SessionStateDormant,
		UpdatedAt:    expired,
		LastActiveAt: expired,
	})

	h.server.pruneEmptyDrafts(context.Background(), fixedNow)

	if _, err := h.index.Get(context.Background(), "s-durable-head"); err != nil {
		t.Fatalf("有盘上水位的会话被回收删行了（盘上数据还在）：%v", err)
	}
	if _, bound := binder.SessionWorkspace(context.Background(), "s-durable-head"); !bound {
		t.Fatalf("有盘上水位的会话被解绑了工作区（unbinds=%v）", binder.unbinds)
	}
}

// TestSessionListSurvivesGuiReopenWithNewDraft 是端到端形态：两个 session.create，
// 第二个更新（并触发过裁剪），第一个有盘上内容。模拟 GUI 关闭后重新连接并拉
// session.list——第一个会话必须仍在侧栏，空草稿仍只保留一条。
func TestSessionListSurvivesGuiReopenWithNewDraft(t *testing.T) {
	h := newDraftWatermarkHarness(t, apphub.NewFanout(apphub.FanoutOptions{}), nil)

	first := h.dialAndHello()
	first.mustRequest(contracthub.MethodSessionCreate, map[string]any{"session_id": "s-kept"})
	publishDurableRows(t, h.push, "s-kept", 2)
	first.mustRequest(contracthub.MethodSessionCreate, map[string]any{"session_id": "s-draft-new"})

	// GUI 重开 = 新连接 + 重新拉会话列表（hub 进程仍在，索引行还是旧的那一份）。
	reopened := h.dialAndHello()
	result := decodeResult[sessionListResult](t, reopened.mustRequest(contracthub.MethodSessionList, map[string]any{}))

	visible := make(map[string]bool, len(result.Sessions))
	for _, row := range result.Sessions {
		visible[row.SessionID] = true
	}
	if !visible["s-kept"] {
		t.Fatalf("重开 GUI 后有盘上内容的会话从侧栏消失：session.list=%+v", result.Sessions)
	}
	if !visible["s-draft-new"] {
		t.Fatalf("当前空草稿必须可见：session.list=%+v", result.Sessions)
	}
	if len(result.Sessions) != 2 {
		t.Fatalf("session.list 应恰为 [s-kept s-draft-new]，实得 %+v", result.Sessions)
	}
}
