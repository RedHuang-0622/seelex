package sessiondapp

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	apphub "github.com/RedHuang-0622/seelex/application/hub"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
	protocol "github.com/RedHuang-0622/seelex/contract/protocol"
	"github.com/RedHuang-0622/seelex/store"
)

// 本文件钉住 W4 遗留修法（根 store import ratchet 只许收缩）之后的**行为不变**：
// `session.snapshot` / `session.history` 两格的注册、参数校验、回执形状与错误语义，
// 以及「注入的读者为 nil 时缺省行为不变」（= METHOD_NOT_IMPLEMENTED，不是空页、不 panic）。
//
// 为什么用假读者而不是真数据根：执行体只依赖 `SessionPageReader` 这一个窄口，
// 读盘对不对是 store 自己的用例（`store/session_reads_test.go`）该管的事；这里要钉的是
// 「窄口之后的壳」——一旦有人把某个校验或某个字段的搬运写漏，这两条会红。

// fakeSessionPageReader 是 `SessionPageReader` 的测试实现：记下调用参数、回固定回执。
type fakeSessionPageReader struct {
	content      apphub.SessionContent
	err          error
	snapshotCall [3]any // sessionID, limit, unused
	historyCall  [3]any // sessionID, beforeSeq, limit
	snapshotHits int
	historyHits  int
}

func (reader *fakeSessionPageReader) Snapshot(_ context.Context, sessionID string, limit int) (apphub.SessionContent, error) {
	reader.snapshotHits++
	reader.snapshotCall = [3]any{sessionID, limit, nil}
	return reader.content, reader.err
}

func (reader *fakeSessionPageReader) History(_ context.Context, sessionID string, beforeSeq uint64, limit int) (apphub.SessionContent, error) {
	reader.historyHits++
	reader.historyCall = [3]any{sessionID, beforeSeq, limit}
	return reader.content, reader.err
}

func (reader *fakeSessionPageReader) Events(_ context.Context, sessionID string, afterSeq uint64, limit int, kinds []string) (contracthub.SessionEventsResult, error) {
	return contracthub.SessionEventsResult{SessionID: sessionID, NextAfterSeq: afterSeq}, reader.err
}

var _ SessionPageReader = (*fakeSessionPageReader)(nil)

type fakeFrontendSnapshotProvider struct {
	snapshot protocol.Snapshot
	err      error
}

func (provider fakeFrontendSnapshotProvider) FrontendSnapshot() (protocol.Snapshot, error) {
	return provider.snapshot, provider.err
}

var _ FrontendSnapshotProvider = fakeFrontendSnapshotProvider{}

// TestSessionReadInvocationsWithoutReaderIsNotImplemented 钉住「没有读面」的诚实回答。
//
// 三种缺席都必须得到 nil 注册表（板子调过来 → METHOD_NOT_IMPLEMENTED）：读者 nil、
// 装配产物 nil、装配产物里没有 store 句柄。绝不允许返回一张会读出空页的方法表——
// 空页在驱动侧会被渲染成「这个会话没有历史」，那是假事实。
func TestSessionReadInvocationsWithoutReaderIsNotImplemented(t *testing.T) {
	cases := []struct {
		name      string
		invoke    map[string]InvokeHandler
		absentWhy string
	}{
		{
			name:      "reader 为 nil",
			invoke:    sessionReadInvocations(nil),
			absentWhy: "没有可用的读面实现",
		},
		{
			name:      "装配产物为 nil",
			invoke:    sessionReadInvocationsOf(nil, "data/sessions"),
			absentWhy: "本进程不是会话宿主",
		},
		{
			name:      "装配产物里没有 store",
			invoke:    sessionReadInvocationsOf(&SessionAssembly{}, "data/sessions"),
			absentWhy: "未装配存储",
		},
		{
			name:      "store 句柄里没有 Router",
			invoke:    SessionReadInvocations(&store.Stores{}, "data/sessions"),
			absentWhy: "存储未完成打开",
		},
		{
			name:      "裸 nil 句柄",
			invoke:    SessionReadInvocations(nil, "data/sessions"),
			absentWhy: "未装配存储",
		},
	}
	for _, testCase := range cases {
		if testCase.invoke != nil {
			t.Fatalf("%s：注册表应当缺席（nil），得到 %d 个方法", testCase.name, len(testCase.invoke))
		}
	}
}

// TestSessionReadInvocationsKeepTheThreeUnitMethods 钉住三格方法面：注册名、参数校验口径
// （缺 session_id / 非正 limit / 参数无法解析）、透传给读法的参数、回执原样交回。
func TestSessionReadInvocationsKeepTheThreeUnitMethods(t *testing.T) {
	want := apphub.SessionContent{
		SessionID: "s-1",
		Title:     "标题",
		Limit:     2,
		Rows: []contracthub.ConversationRow{
			{RowSeq: 1, RowID: "m-1", Role: "user", Content: "你好", At: time.Unix(1700000000, 0).UTC()},
			{RowSeq: 2, RowID: "m-2", Role: "assistant", Content: "在", At: time.Unix(1700000001, 0).UTC()},
		},
		HasMore:   true,
		SeamFound: true,
	}
	reader := &fakeSessionPageReader{content: want}
	invoke := sessionReadInvocations(reader)

	for _, method := range []string{
		apphub.UnitMethodSessionSnapshot,
		apphub.UnitMethodSessionHistory,
		apphub.UnitMethodSessionEvents,
	} {
		if _, ok := invoke[method]; !ok {
			t.Fatalf("方法表缺少 %s", method)
		}
	}
	if len(invoke) != 3 {
		t.Fatalf("方法表应当有三格（快照 / 历史 / 事件），得到 %d 格", len(invoke))
	}

	ctx := context.Background()
	// 1) 快照：before_seq 不参与读法（快照就是最新一页）。
	snapshot, err := invoke[apphub.UnitMethodSessionSnapshot](ctx, json.RawMessage(`{"session_id":"s-1","limit":2,"before_seq":9}`))
	if err != nil {
		t.Fatalf("session.snapshot 失败: %v", err)
	}
	if reader.snapshotHits != 1 || reader.snapshotCall[0] != "s-1" || reader.snapshotCall[1] != 2 {
		t.Fatalf("session.snapshot 透传参数不对: %+v", reader.snapshotCall)
	}
	got, ok := snapshot.(apphub.SessionContent)
	if !ok {
		t.Fatalf("session.snapshot 回执类型变了: %T", snapshot)
	}
	if got.SessionID != want.SessionID || got.Title != want.Title || got.Limit != want.Limit ||
		got.HasMore != want.HasMore || got.SeamFound != want.SeamFound || len(got.Rows) != len(want.Rows) {
		t.Fatalf("session.snapshot 回执形状变了: %+v", got)
	}
	if !reflect.DeepEqual(got.Rows[0], want.Rows[0]) || !reflect.DeepEqual(got.Rows[1], want.Rows[1]) {
		t.Fatalf("session.snapshot 行投影变了: %+v", got.Rows)
	}

	// 2) 历史：before_seq 必须原样交给读法。
	if _, err := invoke[apphub.UnitMethodSessionHistory](ctx, json.RawMessage(`{"session_id":"s-1","limit":3,"before_seq":7}`)); err != nil {
		t.Fatalf("session.history 失败: %v", err)
	}
	if reader.historyHits != 1 || reader.historyCall[0] != "s-1" || reader.historyCall[1] != uint64(7) || reader.historyCall[2] != 3 {
		t.Fatalf("session.history 透传参数不对: %+v", reader.historyCall)
	}

	// 3) 参数校验口径：三句话，一个字都不能漂（驱动按这些判据决定重试还是报错）。
	validation := []struct {
		name   string
		method string
		raw    string
		want   string
	}{
		{name: "缺 session_id", method: apphub.UnitMethodSessionSnapshot, raw: `{"limit":2}`, want: "缺少 session_id"},
		{name: "空 session_id", method: apphub.UnitMethodSessionHistory, raw: `{"session_id":"   ","limit":2}`, want: "缺少 session_id"},
		{name: "缺 limit", method: apphub.UnitMethodSessionSnapshot, raw: `{"session_id":"s-1"}`, want: "需要正的 limit"},
		{name: "负 limit", method: apphub.UnitMethodSessionHistory, raw: `{"session_id":"s-1","limit":-1}`, want: "需要正的 limit"},
		{name: "参数无法解析", method: apphub.UnitMethodSessionSnapshot, raw: `not-json`, want: "参数无法解析"},
	}
	for _, testCase := range validation {
		_, err := invoke[testCase.method](ctx, json.RawMessage(testCase.raw))
		if err == nil {
			t.Fatalf("%s：应当报错", testCase.name)
		}
		if !strings.Contains(err.Error(), testCase.want) {
			t.Fatalf("%s：错误语义变了，期望含 %q，得到 %v", testCase.name, testCase.want, err)
		}
	}

	// 4) 读法自己报的错必须原样上抛（不翻译成「会话不存在」）。
	sentinel := errors.New("读取失败")
	failing := &fakeSessionPageReader{err: sentinel}
	if _, err := sessionReadInvocations(failing)[apphub.UnitMethodSessionSnapshot](ctx, json.RawMessage(`{"session_id":"s-1","limit":1}`)); !errors.Is(err, sentinel) {
		t.Fatalf("存储侧错误应当原样上抛，得到 %v", err)
	}

	// 5) ctx 已取消：先于读法就绪，不白读一次盘。
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := invoke[apphub.UnitMethodSessionSnapshot](cancelled, json.RawMessage(`{"session_id":"s-1","limit":1}`)); !errors.Is(err, context.Canceled) {
		t.Fatalf("已取消的 ctx 应当交回 context.Canceled，得到 %v", err)
	}
}

func TestSessionSnapshotCarriesTheSessiondFrontendView(t *testing.T) {
	reader := &fakeSessionPageReader{content: apphub.SessionContent{
		SessionID: "s-1",
		Limit:     1,
		Rows:      []contracthub.ConversationRow{{RowSeq: 1, RowID: "m-1", Role: "user", Content: "查一下"}},
	}}
	invoke := sessionReadInvocations(reader, fakeFrontendSnapshotProvider{
		snapshot: protocol.Snapshot{
			ProtocolVersion: protocol.ProtocolVersion,
			Session:         protocol.SessionState{ID: "s-1"},
			Runtime:         protocol.RuntimeState{Model: "sessiond-model"},
			Chat:            protocol.ChatState{Running: true, RequestID: "turn-1"},
			Capabilities:    protocol.Capabilities{SessionResume: true, SessionSnapshot: true},
		},
	})
	raw, err := invoke[apphub.UnitMethodSessionSnapshot](
		context.Background(),
		json.RawMessage(`{"session_id":"s-1","limit":1}`),
	)
	if err != nil {
		t.Fatalf("session.snapshot: %v", err)
	}
	content, ok := raw.(apphub.SessionContent)
	if !ok {
		t.Fatalf("session.snapshot 回执类型 = %T", raw)
	}
	if len(content.View) == 0 {
		t.Fatal("sessiond 没有把会话应用视图放进 session.snapshot；GUI 刷新会丢失 runtime/chat/tracing")
	}
	var view protocol.Snapshot
	if err := json.Unmarshal(content.View, &view); err != nil {
		t.Fatalf("view JSON: %v", err)
	}
	if view.Runtime.Model != "sessiond-model" || !view.Chat.Running ||
		!view.Capabilities.SessionResume || !view.Capabilities.SessionSnapshot {
		t.Fatalf("sessiond 会话视图字段不完整：%+v", view)
	}
}

// TestSessionContentOfProjectsTheStorePageOntoTheWireShape 钉住 page→回执的唯一投影：
// 字段逐个搬、WindowSize 恒 0（窗口口径只在板侧一处）、Limit 是**本页实际行数**。
func TestSessionContentOfProjectsTheStorePageOntoTheWireShape(t *testing.T) {
	at := time.Unix(1700000000, 0).UTC()
	page := store.SessionPage{
		SessionID: "s-1",
		Title:     "标题",
		Rows: []store.Event{
			{Seq: 4, MessageID: "m-4", Kind: protocol.TranscriptEventKindUserInput, Role: "user", Content: "第二行", CreatedAt: at},
			{
				Seq: 5, Kind: protocol.TranscriptEventKindToolCall, Role: "assistant", Content: "第三行",
				ReasoningContent: "先读文档",
				ToolCalls:        []store.EventToolCall{{ID: "call-1", Name: "read_file", Arguments: `{"path":"a.md"}`}},
				CreatedAt:        at.Add(time.Second),
			},
			{
				Seq: 6, MessageID: "m-6", Kind: protocol.TranscriptEventKindToolOutput, Role: "tool",
				ToolCallID: "call-1", Name: "read_file", Content: "doc-body", CreatedAt: at.Add(2 * time.Second),
			},
		},
		Total:     6,
		HasMore:   true,
		SeamFound: true,
		ProjectID: "p-1",
	}
	content := sessionContentOf(page)
	if content.SessionID != "s-1" || content.Title != "标题" {
		t.Fatalf("会话身份字段没搬对: %+v", content)
	}
	if content.WindowSize != 0 {
		t.Fatalf("WindowSize 必须留 0（窗口口径只在板侧一处），得到 %d", content.WindowSize)
	}
	if content.Limit != len(page.Rows) {
		t.Fatalf("Limit 必须是本页实际行数 %d，得到 %d", len(page.Rows), content.Limit)
	}
	if !content.HasMore || !content.SeamFound {
		t.Fatalf("翻页判据没搬对: has_more=%v seam_found=%v", content.HasMore, content.SeamFound)
	}
	want := []contracthub.ConversationRow{
		{RowSeq: 4, RowID: "m-4", Kind: protocol.TranscriptEventKindUserInput, Role: "user", Content: "第二行", At: at},
		// 没有 message_id 的行交回空 RowID：驱动据此退化成按 row_seq 对齐，但仍保留 tool_calls 与思考。
		{
			RowSeq: 5, RowID: "", Kind: protocol.TranscriptEventKindToolCall, Role: "assistant", Content: "第三行",
			ReasoningContent: "先读文档",
			ToolCalls:        []contracthub.ConversationToolCall{{ID: "call-1", Name: "read_file", Arguments: `{"path":"a.md"}`}},
			At:               at.Add(time.Second),
		},
		{
			RowSeq: 6, RowID: "m-6", Kind: protocol.TranscriptEventKindToolOutput, Role: "tool",
			ToolCallID: "call-1", ToolName: "read_file", Content: "doc-body", At: at.Add(2 * time.Second),
		},
	}
	if len(content.Rows) != len(want) {
		t.Fatalf("行数变了: %d != %d", len(content.Rows), len(want))
	}
	for index := range want {
		if !reflect.DeepEqual(content.Rows[index], want[index]) {
			t.Fatalf("第 %d 行投影变了: %+v != %+v", index, content.Rows[index], want[index])
		}
	}
}
