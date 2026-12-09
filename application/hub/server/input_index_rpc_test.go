package server

import (
	"context"
	"testing"
	"time"

	apphub "github.com/RedHuang-0622/seelex/application/hub"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
	protocol "github.com/RedHuang-0622/seelex/contract/protocol"
)

// fakeInputIndexReads 在页面读 fake 上增加可选的 session.input_index 能力。
type fakeInputIndexReads struct {
	*fakeReads
	index protocol.SessionInputIndex
	err   error
}

func (f *fakeInputIndexReads) InputIndex(_ context.Context, sessionID string) (protocol.SessionInputIndex, error) {
	if f.err != nil {
		return protocol.SessionInputIndex{}, f.err
	}
	index := f.index
	index.SessionID = sessionID
	return index, nil
}

// TestSessionInputIndexForwardsFullIndex 钉住板侧只做路由：application 给的
// loaded/window/reply_summary 原样回给驱动，不被截断或重算。
func TestSessionInputIndexForwardsFullIndex(t *testing.T) {
	index := apphub.NewMemoryIndex()
	reads := &fakeInputIndexReads{
		fakeReads: newFakeReads(5),
		index: protocol.SessionInputIndex{
			Total:      738,
			InputCount: 2,
			Window: protocol.SessionInputWindow{
				Offset: 538, Count: 200, Total: 738, HasMore: true, WindowSize: 200,
			},
			Items: []protocol.SessionInputIndexRow{
				{Round: 1, MessageID: "m-1", Seq: 2, Summary: "first", Chars: 5, ReplySummary: "r1", ReplyChars: 2},
				{Round: 2, MessageID: "m-2", Seq: 300, Summary: "second", Chars: 6, Loaded: true},
			},
		},
	}
	h := newHarnessWithOptions(t, Options{Index: index, Reads: reads, HistoryWindow: 200,
		Now: func() time.Time { return fixedNow }})
	mustPut(t, index, contracthub.SessionEntry{
		SessionID: "sess-index", State: contracthub.SessionStateActive,
		UpdatedAt: fixedNow, LastActiveAt: fixedNow,
	})
	c := h.dialAndHello()

	result := decodeResult[protocol.SessionInputIndex](t, c.mustRequest(
		contracthub.MethodSessionInputIndex,
		contracthub.SessionInputIndexParams{SessionID: "sess-index"}))
	if result.SessionID != "sess-index" || result.Total != 738 || result.InputCount != 2 {
		t.Fatalf("索引头字段 = %+v", result)
	}
	if result.Window != reads.index.Window {
		t.Fatalf("window = %+v，期望 %+v", result.Window, reads.index.Window)
	}
	if len(result.Items) != 2 || result.Items[0] != reads.index.Items[0] || result.Items[1] != reads.index.Items[1] {
		t.Fatalf("items = %+v，期望 %+v", result.Items, reads.index.Items)
	}
}

// TestSessionInputIndexWithoutReaderIsExplicit 钉住旧读面：没有可选端口时
// 回 METHOD_NOT_IMPLEMENTED，不回空索引。
func TestSessionInputIndexWithoutReaderIsExplicit(t *testing.T) {
	index := apphub.NewMemoryIndex()
	h := newHarnessWithOptions(t, Options{Index: index, Reads: newFakeReads(5), HistoryWindow: 200,
		Now: func() time.Time { return fixedNow }})
	mustPut(t, index, contracthub.SessionEntry{
		SessionID: "sess-index", State: contracthub.SessionStateActive,
		UpdatedAt: fixedNow, LastActiveAt: fixedNow,
	})
	c := h.dialAndHello()
	expectCode(t, c.request(contracthub.MethodSessionInputIndex,
		contracthub.SessionInputIndexParams{SessionID: "sess-index"}), LocalCodeMethodNotImplemented)
}

// TestSessionInputIndexUnknownSession 钉住会话不存在：显式 SESSION_NOT_FOUND，
// 不靠空索引蒙混。
func TestSessionInputIndexUnknownSession(t *testing.T) {
	index := apphub.NewMemoryIndex()
	reads := &fakeInputIndexReads{fakeReads: newFakeReads(1)}
	h := newHarnessWithOptions(t, Options{Index: index, Reads: reads, HistoryWindow: 200,
		Now: func() time.Time { return fixedNow }})
	c := h.dialAndHello()
	expectCode(t, c.request(contracthub.MethodSessionInputIndex,
		contracthub.SessionInputIndexParams{SessionID: "no-such-session"}), contracthub.ErrCodeSessionNotFound)
}

// TestSessionInputIndexEmptyDraftReturnsEmptyIndex 钉住未物化空草稿：不拉起
// sessiond，直接回空索引（SessionID 保留，items/window 为空）。
func TestSessionInputIndexEmptyDraftReturnsEmptyIndex(t *testing.T) {
	index := apphub.NewMemoryIndex()
	h := newHarnessWithOptions(t, Options{Index: index, HistoryWindow: 200,
		Now: func() time.Time { return fixedNow }})
	mustPut(t, index, contracthub.SessionEntry{
		SessionID: "sess-draft", State: contracthub.SessionStateDormant,
		UpdatedAt: fixedNow, LastActiveAt: fixedNow,
	})
	c := h.dialAndHello()
	result := decodeResult[protocol.SessionInputIndex](t, c.mustRequest(
		contracthub.MethodSessionInputIndex,
		contracthub.SessionInputIndexParams{SessionID: "sess-draft"}))
	if result.SessionID != "sess-draft" || result.InputCount != 0 || result.Total != 0 || len(result.Items) != 0 {
		t.Fatalf("空草稿索引 = %+v，期望只带 SessionID 的空索引", result)
	}
}
