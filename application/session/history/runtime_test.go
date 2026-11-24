package sessionhistory

import (
	"fmt"
	"strings"
	"testing"

	context_runtime "github.com/RedHuang-0622/seelex/application/conversation/context"
	applicationhistory "github.com/RedHuang-0622/seelex/application/history"
	sessionruntime "github.com/RedHuang-0622/seelex/application/session/runtime"
	sessionstate "github.com/RedHuang-0622/seelex/application/session/state"
	viewstate "github.com/RedHuang-0622/seelex/application/session/viewstate"
	"github.com/RedHuang-0622/seelex/contract"
	"github.com/RedHuang-0622/seelex/contract/dto"
	model "github.com/RedHuang-0622/seelex/contract/protocol"
	kernelcontext "github.com/RedHuang-0622/seelex/kernel/context"
	kernelstate "github.com/RedHuang-0622/seelex/kernel/state"
)

func TestRuntimeHistoryVisibilityAndMessageProjection(t *testing.T) {
	runtime := &Runtime{displayInput: strings.TrimSpace}
	user := contract.EngineMessage{Role: "user", Content: "  hello  "}
	if !runtime.IsVisibleHistoryMessage(user) {
		t.Fatal("user row should be visible")
	}
	message := runtime.AdaptEngineMessage(user)
	if message.Content != "hello" {
		t.Fatalf("content = %q", message.Content)
	}
	if runtime.IsVisibleHistoryMessage(contract.EngineMessage{Role: "system", Content: "prompt"}) {
		t.Fatal("system row must remain hidden")
	}
}

// hidingDisplay 是「用户输入归一化后为空」的显示面：它只负责把内部信封折叠成
// 空串，除此之外原样返回（测试里不复制真实 skill/recovery 信封的解析规则）。
func hidingDisplay(value string) string {
	if value == "internal-envelope" {
		return ""
	}
	return value
}

// TestAdaptEngineMessageAppliesDisplayOnlyToUserRows 钉住 adaptEngineMessage 的
// 角色归一化方向：**只有** user 行经过 display 归一化，assistant/tool 只走
// thought block 剥离，system 两者都不走。
func TestAdaptEngineMessageAppliesDisplayOnlyToUserRows(t *testing.T) {
	stripThoughtBlocks := func(value string) string {
		return strings.ReplaceAll(value, "<thought>plan</thought>", "")
	}
	display := func(value string) string { return strings.TrimSpace(hidingDisplay(value)) }

	cases := []struct {
		name    string
		message contract.EngineMessage
		want    string
	}{
		{
			name:    "user 行经过 display 归一化",
			message: contract.EngineMessage{Role: "user", Content: "  typed  "},
			want:    "typed",
		},
		{
			name:    "user 行归一化后为空即空正文",
			message: contract.EngineMessage{Role: "user", Content: "internal-envelope"},
			want:    "",
		},
		{
			name:    "user 行不剥离 thought block",
			message: contract.EngineMessage{Role: "user", Content: "keep<thought>plan</thought>"},
			want:    "keep<thought>plan</thought>",
		},
		{
			name:    "assistant 行剥离 thought block",
			message: contract.EngineMessage{Role: "assistant", Content: "answer<thought>plan</thought>"},
			want:    "answer",
		},
		{
			name:    "tool 行剥离 thought block",
			message: contract.EngineMessage{Role: "tool", Content: "result<thought>plan</thought>"},
			want:    "result",
		},
		{
			name:    "system 行两条归一化都不走",
			message: contract.EngineMessage{Role: "system", Content: "internal-envelope<thought>plan</thought>"},
			want:    "internal-envelope<thought>plan</thought>",
		},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			got := adaptEngineMessage(testCase.message, stripThoughtBlocks, display)
			if got.Content != testCase.want {
				t.Fatalf("content = %q, want %q", got.Content, testCase.want)
			}
			if got.Role != testCase.message.Role {
				t.Fatalf("role = %q, want %q", got.Role, testCase.message.Role)
			}
			if got.ReasoningContent != testCase.message.ReasoningContent {
				t.Fatalf("reasoning = %q, want %q", got.ReasoningContent, testCase.message.ReasoningContent)
			}
		})
	}
}

// TestAdaptEngineMessageToleratesNilStripThoughtBlocks 钉住 stripThoughtBlocks 的
// 空值语义：nil 等价于「不剥离」，不得回退成 panic 或被当作空正文。
func TestAdaptEngineMessageToleratesNilStripThoughtBlocks(t *testing.T) {
	for _, role := range []string{"assistant", "tool"} {
		message := adaptEngineMessage(contract.EngineMessage{Role: role, Content: "text<thought>plan</thought>"}, nil, hidingDisplay)
		if message.Content != "text<thought>plan</thought>" {
			t.Fatalf("%s row content = %q, want 原样（nil strip 表示不剥离）", role, message.Content)
		}
	}
}

// TestAdaptEngineMessageClearsProviderOnlyContent 钉住 provider-only 修复文本不得
// 作为正文渲染：归一化（display 或 strip）之后再判一次，命中即清空。
func TestAdaptEngineMessageClearsProviderOnlyContent(t *testing.T) {
	providerOnly := []string{
		kernelcontext.MissingHistoryContent,
		kernelcontext.ToolCallHistoryContent,
	}
	for _, content := range providerOnly {
		if !context_runtime.IsProviderOnlyHistoryContent(content) {
			t.Fatalf("%q 已不再是 provider-only 文本，本用例的输入需要同步更新", content)
		}
		for _, role := range []string{"assistant", "user"} {
			message := adaptEngineMessage(contract.EngineMessage{Role: role, Content: content}, nil, hidingDisplay)
			if message.Content != "" {
				t.Fatalf("%s 行的 provider-only 正文未清空：%q", role, message.Content)
			}
		}
	}
	// 对照：真实正文（不是 provider-only）不得被误清。
	if message := adaptEngineMessage(contract.EngineMessage{Role: "assistant", Content: "真实回复"}, nil, hidingDisplay); message.Content != "真实回复" {
		t.Fatalf("真实正文被清空：%q", message.Content)
	}
}

// TestAdaptEngineMessageMapsToolCalls 钉住 tool_calls 的投影：引擎历史的每次
// 工具调用都要转成一条成功态的 model.ToolCall，否则恢复后工具卡片凭空消失。
func TestAdaptEngineMessageMapsToolCalls(t *testing.T) {
	message := adaptEngineMessage(contract.EngineMessage{
		Role:    "assistant",
		Content: "调用工具",
		ToolCalls: []contract.EngineToolCall{
			{ID: "call-1", Name: "read_file", Arguments: `{"path":"a.go"}`},
		},
	}, nil, hidingDisplay)
	if message.Tool == nil {
		t.Fatal("tool_calls 未投影成 model.ToolCall")
	}
	if message.Tool.ID != "call-1" || message.Tool.Name != "read_file" || message.Tool.Arguments != `{"path":"a.go"}` {
		t.Fatalf("tool call = %#v", message.Tool)
	}
	if message.Tool.Status != dto.ToolEventSuccess {
		t.Fatalf("tool status = %q, want %q", message.Tool.Status, dto.ToolEventSuccess)
	}
	if plain := adaptEngineMessage(contract.EngineMessage{Role: "assistant", Content: "无工具"}, nil, hidingDisplay); plain.Tool != nil {
		t.Fatalf("无 tool_calls 的行不该带工具卡片：%#v", plain.Tool)
	}
}

func TestAdaptEngineMessagesExpandsEveryToolCallInOneAssistantEvent(t *testing.T) {
	messages := adaptEngineMessages(contract.EngineMessage{
		Role: "assistant", Content: "并行调用",
		ToolCalls: []contract.EngineToolCall{
			{ID: "call-1", Name: "bash", Arguments: `{"command":"pwd"}`},
			{ID: "call-2", Name: "bash", Arguments: `{"command":"git status"}`},
		},
	}, nil, hidingDisplay)
	if len(messages) != 3 || messages[0].Role != "assistant" ||
		messages[1].Tool == nil || messages[1].Tool.ID != "call-1" ||
		messages[2].Tool == nil || messages[2].Tool.ID != "call-2" {
		t.Fatalf("expanded messages = %+v，want assistant + call-1 + call-2", messages)
	}
}

func TestAdaptEngineMessageMapsToolOutputIdentity(t *testing.T) {
	const output = `{"items":[{"text":"inspect","done":false}],"total":1}`
	message := adaptEngineMessage(contract.EngineMessage{
		Role: "tool", ToolCallID: "call-1", Name: "todo_status",
		Content: output, ContentSet: true,
	}, nil, hidingDisplay)
	if message.Tool == nil {
		t.Fatal("tool output row lost its tool identity; the GUI will render it as raw JSON")
	}
	if message.Tool.ID != "call-1" || message.Tool.Name != "todo_status" ||
		message.Tool.Result != output || message.Tool.Status != dto.ToolEventSuccess {
		t.Fatalf("tool output = %#v, want call-1/todo_status/result/success", message.Tool)
	}
}

// TestIsVisibleHistoryMessageJudgesDisplayedUserContent 钉住可见性判据：system 恒
// 不可见；user 以**归一化后**的正文判空；assistant/tool 恒可见（正文由投影清空，
// 行本身仍占位，否则工具卡片与其结果会丢）。
func TestIsVisibleHistoryMessageJudgesDisplayedUserContent(t *testing.T) {
	cases := []struct {
		name    string
		message contract.EngineMessage
		want    bool
	}{
		{"system 恒不可见", contract.EngineMessage{Role: "system", Content: "prompt"}, false},
		{"user 归一化后非空可见", contract.EngineMessage{Role: "user", Content: "question"}, true},
		{"user 归一化后为空不可见", contract.EngineMessage{Role: "user", Content: "internal-envelope"}, false},
		{"user 空白归一化后为空不可见", contract.EngineMessage{Role: "user", Content: "   "}, false},
		{"assistant 空正文仍可见", contract.EngineMessage{Role: "assistant", Content: ""}, true},
		{"tool 行可见", contract.EngineMessage{Role: "tool", Content: ""}, true},
	}
	display := func(value string) string { return strings.TrimSpace(hidingDisplay(value)) }
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			if got := isVisibleHistoryMessage(testCase.message, display); got != testCase.want {
				t.Fatalf("isVisibleHistoryMessage(%#v) = %v, want %v", testCase.message, got, testCase.want)
			}
		})
	}
}

// TestRuntimeHistorySemanticsReachExportedEntry 是装配面的一致性：Runtime 的导出
// 入口必须与包内判据同语义（displayInput 由装配注入、strip 由 conversationStreams
// 提供，未装配时等价于不剥离）。
func TestRuntimeHistorySemanticsReachExportedEntry(t *testing.T) {
	runtime := NewRuntime(RuntimeDeps{DisplayInput: hidingDisplay})
	hidden := contract.EngineMessage{Role: "user", Content: "internal-envelope"}
	if runtime.IsVisibleHistoryMessage(hidden) {
		t.Fatal("归一化后为空的 user 行经导出入口仍被判可见")
	}
	if content := runtime.AdaptEngineMessage(hidden).Content; content != "" {
		t.Fatalf("导出入口未清空归一化后的空正文：%q", content)
	}
	visible := contract.EngineMessage{Role: "assistant", Content: "answer"}
	if !runtime.IsVisibleHistoryMessage(visible) {
		t.Fatal("assistant 行经导出入口被判不可见")
	}
	if content := runtime.AdaptEngineMessage(visible).Content; content != "answer" {
		t.Fatalf("未装配 conversationStreams 时正文被改写：%q", content)
	}
}

type stubPagedStore struct {
	messages []model.Message
}

func (s *stubPagedStore) LoadConversationRangeWorkspace(_, _ string, offset, limit int) ([]model.Message, int, error) {
	total := len(s.messages)
	if offset < 0 {
		offset = 0
	}
	if offset >= total || limit <= 0 {
		return nil, total, nil
	}
	end := offset + limit
	if end > total {
		end = total
	}
	out := make([]model.Message, end-offset)
	copy(out, s.messages[offset:end])
	return out, total, nil
}

type stubPagedAssembler struct{}

func (stubPagedAssembler) ReplaceTail(pageRows, _ []model.Message, _, _, _ int) ([]model.Message, int) {
	return pageRows, 0
}
func (stubPagedAssembler) Prepend(pageRows, _ []model.Message, start, _ int) ([]model.Message, int) {
	return pageRows, start
}
func (stubPagedAssembler) DurableRows(messages []model.Message) []model.Message { return messages }
func (stubPagedAssembler) IndexOfSameRow(rows []model.Message, want model.Message) int {
	for i, row := range rows {
		if row.ID == want.ID {
			return i
		}
	}
	return -1
}
func (stubPagedAssembler) ContainsSameRow(rows []model.Message, want model.Message) bool {
	return (stubPagedAssembler{}).IndexOfSameRow(rows, want) >= 0
}
func (stubPagedAssembler) HasRowIdentity(m model.Message) bool { return m.ID != "" }

type stubSessionRangePort struct {
	contract.SessionPort
	*stubPagedStore
}

func TestLoadEarlierVisiblePageSearchesLeftAndStopsOnEmptyDisk(t *testing.T) {
	// Case 1: visible offset (10) > raw DiskTotal (4) because earlier raw messages
	// expanded 1-to-N; seam is at raw index 2 (< start=5). Must search left and find seam.
	raw := []model.Message{
		{ID: "m0", Role: "user", Content: "u0"},
		{ID: "m1", Role: "assistant", Content: "a1"},
		{ID: "m2", Role: "user", Content: "seam"},
		{ID: "m3", Role: "assistant", Content: "a3"},
	}
	store := &stubPagedStore{messages: raw}
	sessions := sessionruntime.NewCoordinator(sessionruntime.Deps{
		IsInternalContent: func(string) bool { return false },
	})
	rt := NewRuntime(RuntimeDeps{
		Deps: contract.Dependencies{
			Sessions: stubSessionRangePort{stubPagedStore: store},
		},
		Sessions: sessions,
	})
	page, err := rt.loadEarlierVisiblePage("", "s1", 10, 5, 5, model.Message{ID: "m2"}, stubPagedAssembler{})
	if err != nil {
		t.Fatalf("loadEarlierVisiblePage error: %v", err)
	}
	if !(stubPagedAssembler{}).ContainsSameRow(page.Rows, model.Message{ID: "m2"}) {
		t.Fatalf("expected page to contain seam m2 after searching left, got %+v", page.Rows)
	}

	// Case 2: empty disk (DiskTotal == 0) must return immediately without looping.
	emptyStore := &stubPagedStore{}
	rtEmpty := NewRuntime(RuntimeDeps{
		Deps: contract.Dependencies{
			Sessions: stubSessionRangePort{stubPagedStore: emptyStore},
		},
		Sessions: sessions,
	})
	emptyPage, err := rtEmpty.loadEarlierVisiblePage("", "s1", 5, 5, 5, model.Message{ID: "m2"}, stubPagedAssembler{})
	if err != nil {
		t.Fatalf("empty disk loadEarlierVisiblePage error: %v", err)
	}
	if emptyPage.DiskTotal != 0 || len(emptyPage.Rows) != 0 {
		t.Fatalf("expected empty page, got %+v", emptyPage)
	}
}

func TestHistoryWindowAccountingPreservesDialogueTurnsAcross155ToolCalls(t *testing.T) {
	// Build a persisted session with:
	//   u0, a0 (older dialogue turn)
	//   u1, a1, 155 tool + 155 tool_result (310 tool rows), a2 (latest turns)
	raw := []model.Message{
		{ID: "u0", Role: "user", Content: "earlier question"},
		{ID: "a0", Role: "assistant", Content: "earlier answer"},
		{ID: "u1", Role: "user", Content: "run many tools"},
		{ID: "a1", Role: "assistant", Content: "starting tools"},
	}
	for i := 0; i < 155; i++ {
		raw = append(raw,
			model.Message{
				ID:   fmt.Sprintf("tc-%d", i),
				Role: "tool",
				Tool: &model.ToolCall{ID: fmt.Sprintf("call-%d", i), Name: "bash"},
			},
			model.Message{
				ID:      fmt.Sprintf("tr-%d", i),
				Role:    "tool_result",
				Content: "ok",
				Tool:    &model.ToolCall{ID: fmt.Sprintf("call-%d", i), Name: "bash"},
			},
		)
	}
	raw = append(raw, model.Message{ID: "a2", Role: "assistant", Content: "all done"})

	store := &stubPagedStore{messages: raw}
	sessions := sessionruntime.NewCoordinator(sessionruntime.Deps{
		IsInternalContent: func(string) bool { return false },
	})
	core := kernelstate.New(contract.Dependencies{})
	domain := sessionstate.NewDomain()
	defer domain.Close()
	unit, err := sessionstate.NewSessionUnit("s1")
	if err != nil {
		t.Fatal(err)
	}
	domain.Register(unit)
	view := viewstate.NewCoordinator(viewstate.Deps{
		Core:   core,
		Units:  domain,
		Limits: func() dto.ViewLimits { return dto.ViewLimits{HistoryWindow: 4} },
	})
	rt := NewRuntime(RuntimeDeps{
		Core: core,
		Deps: contract.Dependencies{
			Sessions: stubSessionRangePort{stubPagedStore: store},
		},
		Sessions: sessions,
		View:     view,
	})

	// 1. loadConversationTailPage with window=4 must expand past all 310 tool rows
	//    to gather at least 4 dialogue turns (a0, u1, a1, a2) + all 310 tool rows.
	tailPage, err := rt.loadConversationTailPage("", "s1", 4)
	if err != nil {
		t.Fatalf("loadConversationTailPage error: %v", err)
	}
	if got := viewstate.DurableConversationCount(tailPage.Rows); got < 4 {
		t.Fatalf("tailPage dialogue count = %d, want >= 4 (raw rows=%d)", got, len(tailPage.Rows))
	}

	// 2. installVisibleHistory(InstallReplace) with window=4 must keep 4 dialogue turns
	//    and all 310 tool rows, with TotalMessages=5 (u0,a0,u1,a1,a2) or >=4, HistoryOffset=1, HasMore=true.
	core.ViewMu.Lock()
	core.Snapshot.Session.ID = "s1"
	view.SessionViewMutateLocked("s1", func(v *sessionstate.View) {
		v.TotalMessages = 5
		v.HistoryOffset = 1
	})
	core.ViewMu.Unlock()

	if err := rt.installVisibleHistory("s1", tailPage, 4, applicationhistory.InstallReplace, stubPagedAssembler{}); err != nil {
		t.Fatalf("installVisibleHistory(Replace) error: %v", err)
	}
	var (
		replaceOffset  int
		replaceHasMore bool
		replaceTotal   int
		replaceConv    []model.Message
	)
	core.ViewMu.RLock()
	view.SessionViewReadLocked("s1", func(v *sessionstate.View) {
		replaceOffset = v.HistoryOffset
		replaceHasMore = v.HasMoreHistory
		replaceTotal = v.TotalMessages
		replaceConv = append([]model.Message(nil), v.Conversation...)
	})
	core.ViewMu.RUnlock()

	if replaceOffset != 1 || !replaceHasMore || replaceTotal != 5 {
		t.Fatalf("after Replace: offset=%d hasMore=%v total=%d, want 1/true/5",
			replaceOffset, replaceHasMore, replaceTotal)
	}
	if len(replaceConv) != 4+310 {
		t.Fatalf("after Replace conversation len = %d, want %d (4 dialogue + 310 tool)", len(replaceConv), 4+310)
	}

	// 3. loadEarlierVisiblePage with seam=u1 and limit=2 must expand left to include u0 and a0.
	earlierPage, err := rt.loadEarlierVisiblePage("", "s1", 2, 2, 4, model.Message{ID: "u1"}, stubPagedAssembler{})
	if err != nil {
		t.Fatalf("loadEarlierVisiblePage error: %v", err)
	}
	if idx := (stubPagedAssembler{}).IndexOfSameRow(earlierPage.Rows, model.Message{ID: "u1"}); idx != 2 {
		t.Fatalf("seam u1 index in earlierPage = %d, want 2 (u0, a0 before u1)", idx)
	}

	// 4. installVisibleHistory(InstallPrepend) from memory starting at u1 (offset=2) with window=4
	//    must prepend u0, a0 and keep u1, a1 + all 310 tool rows (4 dialogue turns: u0, a0, u1, a1),
	//    setting HistoryOffset=0 and HasMoreHistory=false.
	core.ViewMu.Lock()
	view.SessionViewMutateLocked("s1", func(v *sessionstate.View) {
		v.Conversation = raw[2:] // u1, a1, 310 tools, a2
		v.HistoryOffset = 2
		v.TotalMessages = 5
		v.HasMoreHistory = true
	})
	core.ViewMu.Unlock()

	if err := rt.installVisibleHistory("s1", earlierPage, 4, applicationhistory.InstallPrepend, stubPagedAssembler{}); err != nil {
		t.Fatalf("installVisibleHistory(Prepend) error: %v", err)
	}
	var (
		prependOffset  int
		prependHasMore bool
		prependConv    []model.Message
	)
	core.ViewMu.RLock()
	view.SessionViewReadLocked("s1", func(v *sessionstate.View) {
		prependOffset = v.HistoryOffset
		prependHasMore = v.HasMoreHistory
		prependConv = append([]model.Message(nil), v.Conversation...)
	})
	core.ViewMu.RUnlock()

	if prependOffset != 0 || prependHasMore {
		t.Fatalf("after Prepend: offset=%d hasMore=%v, want 0/false",
			prependOffset, prependHasMore)
	}
	if got := viewstate.DurableConversationCount(prependConv); got != 4 {
		t.Fatalf("after Prepend dialogue count = %d, want 4", got)
	}
	if len(prependConv) != 4+310 {
		t.Fatalf("after Prepend conversation len = %d, want %d", len(prependConv), 4+310)
	}
}
