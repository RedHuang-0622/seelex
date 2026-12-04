package server

import (
	"context"
	"errors"
	"testing"
	"time"

	apphub "github.com/RedHuang-0622/seelex/application/hub"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
)

// 判据（B-删除改设计）：session.delete 是管理操作，**不为它唤醒 sessiond**。
// 休眠会话：hub 直接删存储（SessionDataDeleter）+ 移除索引行；无 launcher
// 也必须成功。运行中会话：先宿主清理后淘汰（busy 显式拒绝）。
type fakeDataDeleter struct {
	calls []string
	err   error
}

func (f *fakeDataDeleter) DeleteSessionData(_ context.Context, sessionID string) error {
	f.calls = append(f.calls, sessionID)
	if f.err != nil {
		return f.err
	}
	return nil
}

func dormantIndex(t *testing.T, sessionID string) *apphub.MemoryIndex {
	t.Helper()
	index := apphub.NewMemoryIndex()
	mustPut(t, index, contracthub.SessionEntry{
		SessionID: sessionID, State: contracthub.SessionStateDormant,
		UpdatedAt: fixedNow, LastActiveAt: fixedNow,
	})
	return index
}

// 休眠会话删除：无 launcher（不可唤醒）也必须成功——存储走 deleter，索引行移除。
func TestSessionDeleteDormantDeletesHubSideWithoutWake(t *testing.T) {
	deleter := &fakeDataDeleter{}
	h := newHarnessWithOptions(t, Options{Index: dormantIndex(t, "sess-dormant"),
		SessionDataDeleter: deleter, Now: func() time.Time { return fixedNow }})
	c := h.dialAndHello()

	result := decodeResult[map[string]any](t, c.mustRequest(
		contracthub.MethodSessionDelete, contracthub.SessionDeleteParams{SessionID: "sess-dormant"}))
	if result["deleted"] != true {
		t.Fatalf("deleted = %v，期望 true", result["deleted"])
	}
	if len(deleter.calls) != 1 || deleter.calls[0] != "sess-dormant" {
		t.Fatalf("deleter 调用 = %v，期望恰好一次 sess-dormant", deleter.calls)
	}
	expectCode(t, c.request(contracthub.MethodSessionSnapshot,
		contracthub.SessionSnapshotParams{SessionID: "sess-dormant"}), contracthub.ErrCodeSessionNotFound)
}

// index-only 是合法状态：session.create 只落索引行，尚未物化会话目录。
// 数据门禁必须把"无持久数据"视为通过，而不是把整次删除判成不存在。
func TestSessionDeleteIndexOnlyDormantRemovesIndex(t *testing.T) {
	deleter := &fakeDataDeleter{err: apphub.ErrSessionDataNotFound}
	index := dormantIndex(t, "sess-index-only")
	h := newHarnessWithOptions(t, Options{Index: index,
		SessionDataDeleter: deleter, Now: func() time.Time { return fixedNow }})
	c := h.dialAndHello()

	result := decodeResult[map[string]any](t, c.mustRequest(
		contracthub.MethodSessionDelete, contracthub.SessionDeleteParams{SessionID: "sess-index-only"}))
	if result["deleted"] != true {
		t.Fatalf("deleted = %v，期望 true", result["deleted"])
	}
	if len(deleter.calls) != 1 {
		t.Fatalf("数据门禁调用 = %v，期望恰好一次", deleter.calls)
	}
	if _, err := index.Get(context.Background(), "sess-index-only"); !errors.Is(err, apphub.ErrSessionNotFound) {
		t.Fatalf("index-only 删除后索引仍在：%v", err)
	}
}

// 索引根本没有这一行时，删除语义是 SESSION_NOT_FOUND，且不该去碰 store。
func TestSessionDeleteUnknownSessionDoesNotProbeStore(t *testing.T) {
	deleter := &fakeDataDeleter{err: apphub.ErrSessionDataNotFound}
	h := newHarnessWithOptions(t, Options{Index: apphub.NewMemoryIndex(),
		SessionDataDeleter: deleter, Now: func() time.Time { return fixedNow }})
	c := h.dialAndHello()

	expectCode(t, c.request(contracthub.MethodSessionDelete,
		contracthub.SessionDeleteParams{SessionID: "sess-missing"}), contracthub.ErrCodeSessionNotFound)
	if len(deleter.calls) != 0 {
		t.Fatalf("索引不存在的删除不该探测 store：%v", deleter.calls)
	}
}

// 运行中会话（宿主连接在册）：先 invokeOwner（宿主清进程内状态与存储目录）
// 再 evict（drain/kill 那个再无用的 sessiond）——该路径复用既有机制，需要
// 活宿主夹具，由 boot/sessiondapp 集成用例覆盖；本文件只钉休眠与失败语义。

// deleter 失败：显式回错，索引行保留（存储还在，索引删了会"复活"）。
func TestSessionDeleteDeleterFailureKeepsIndex(t *testing.T) {
	deleter := &fakeDataDeleter{err: context.DeadlineExceeded}
	index := dormantIndex(t, "sess-fail")
	h := newHarnessWithOptions(t, Options{Index: index, SessionDataDeleter: deleter,
		Now: func() time.Time { return fixedNow }})
	c := h.dialAndHello()

	expectCode(t, c.request(contracthub.MethodSessionDelete,
		contracthub.SessionDeleteParams{SessionID: "sess-fail"}), LocalCodeReadFailed)
	if _, err := index.Get(context.Background(), "sess-fail"); err != nil {
		t.Fatalf("deleter 失败后索引行被删：err = %v", err)
	}
}

// 未装配删除端（无 store 的板）：休眠会话显式回错，不假装删掉。
func TestSessionDeleteWithoutDeleterIsExplicit(t *testing.T) {
	h := newHarnessWithOptions(t, Options{Index: dormantIndex(t, "sess-nodel"),
		Now: func() time.Time { return fixedNow }})
	c := h.dialAndHello()
	expectCode(t, c.request(contracthub.MethodSessionDelete,
		contracthub.SessionDeleteParams{SessionID: "sess-nodel"}), contracthub.ErrCodeHostUnreachable)
}
