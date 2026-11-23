package memory

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	storememory "github.com/RedHuang-0622/seelex/store/memory"
)

// memory_test.go — 工具面的形状验收：注册（四把、顺序、名字）、参数校验先于落点、
// 回执字段、以及"读出来的东西和写进去的一致"。落点用真实 store/memory + t.TempDir()，
// 这样测的是真链路而不是假 port 的自说自话。

type registrarProbe struct {
	names    []string
	schemas  map[string]map[string]interface{}
	handlers map[string]func(context.Context, string) (string, error)
}

func (probe *registrarProbe) RegisterTool(
	name, description string,
	schema map[string]interface{},
	handler func(context.Context, string) (string, error),
) {
	if strings.TrimSpace(description) == "" {
		panic("tool " + name + " 没有描述")
	}
	probe.names = append(probe.names, name)
	if probe.schemas == nil {
		probe.schemas = map[string]map[string]interface{}{}
		probe.handlers = map[string]func(context.Context, string) (string, error){}
	}
	probe.schemas[name] = schema
	probe.handlers[name] = handler
}

// tempPort 把 scope 映射到两个临时 `.seelex` 目录，再走真实 store/memory。
type tempPort struct {
	projectBase string
	globalBase  string
}

func newTempPort(t *testing.T) *tempPort {
	t.Helper()
	root := t.TempDir()
	return &tempPort{
		projectBase: filepath.Join(root, "proj", ".seelex"),
		globalBase:  filepath.Join(root, "agent", ".seelex"),
	}
}

func (port *tempPort) baseFor(scope string) string {
	if scope == storememory.ScopeGlobal {
		return port.globalBase
	}
	return port.projectBase
}

func (port *tempPort) Apply(_ context.Context, change storememory.Change) (storememory.Receipt, error) {
	return storememory.Apply(port.baseFor(change.Scope), change)
}

func (port *tempPort) Load(_ context.Context, scope string) (storememory.State, error) {
	normalized, err := storememory.NormalizeScope(scope)
	if err != nil {
		return storememory.State{}, err
	}
	return storememory.Load(port.baseFor(normalized), normalized)
}

func newToolSet(t *testing.T) (*registrarProbe, *tempPort) {
	t.Helper()
	registrar := &registrarProbe{}
	port := newTempPort(t)
	RegisterMemoryTools(registrar, port)
	return registrar, port
}

func TestRegisterMemoryToolsRegistersFourInOrder(t *testing.T) {
	registrar, _ := newToolSet(t)
	want := []string{ToolWrite, ToolRead, ToolSearch, ToolDelete}
	if len(registrar.names) != len(want) {
		t.Fatalf("注册了 %d 把工具，want %d: %v", len(registrar.names), len(want), registrar.names)
	}
	for index := range want {
		if registrar.names[index] != want[index] {
			t.Fatalf("第 %d 把 = %q, want %q（顺序是对外行为）", index, registrar.names[index], want[index])
		}
		if registrar.schemas[want[index]] == nil || registrar.handlers[want[index]] == nil {
			t.Fatalf("%s 缺 schema 或 handler", want[index])
		}
	}
}

func TestEveryScopeSchemaListsBothScopes(t *testing.T) {
	registrar, _ := newToolSet(t)
	for name, schema := range registrar.schemas {
		properties, ok := schema["properties"].(map[string]interface{})
		if !ok {
			t.Fatalf("%s 没有 properties", name)
		}
		scope, ok := properties["scope"].(map[string]interface{})
		if !ok {
			t.Fatalf("%s 没有 scope 参数", name)
		}
		values, ok := scope["enum"].([]string)
		if !ok || len(values) != 3 ||
			values[0] != storememory.ScopeProject || values[1] != storememory.ScopeGlobal || values[2] != storememory.ScopeDot {
			t.Fatalf("%s 的 scope enum = %v, want [project global dot]", name, scope["enum"])
		}
	}
}

func TestWriteThenReadRoundTrip(t *testing.T) {
	registrar, _ := newToolSet(t)
	write := registrar.handlers[ToolWrite]
	read := registrar.handlers[ToolRead]

	result, err := write(context.Background(), `{"scope":"project","id":"build.cmd","title":"构建","body":"用 make release。","tags":["go"]}`)
	if err != nil {
		t.Fatalf("write 报错: %v", err)
	}
	var receipt map[string]interface{}
	if err := json.Unmarshal([]byte(result), &receipt); err != nil {
		t.Fatalf("回执不是 JSON: %v", err)
	}
	if receipt["action"] != storememory.ActionAdd || receipt["id"] != "build.cmd" {
		t.Fatalf("回执字段不对: %+v", receipt)
	}
	if receipt["seq"] != float64(1) || receipt["entries"] != float64(1) {
		t.Fatalf("回执计数不对: %+v", receipt)
	}

	// 不带 id：有界索引。
	index, err := read(context.Background(), `{"scope":"project"}`)
	if err != nil {
		t.Fatalf("read 索引报错: %v", err)
	}
	var listing map[string]interface{}
	if err := json.Unmarshal([]byte(index), &listing); err != nil {
		t.Fatalf("索引不是 JSON: %v", err)
	}
	if listing["count"] != float64(1) || listing["truncated"] != false {
		t.Fatalf("索引字段不对: %+v", listing)
	}

	// 带 id：全文。
	single, err := read(context.Background(), `{"scope":"project","id":"build.cmd"}`)
	if err != nil {
		t.Fatalf("read 单条报错: %v", err)
	}
	var entry map[string]interface{}
	if err := json.Unmarshal([]byte(single), &entry); err != nil {
		t.Fatalf("单条不是 JSON: %v", err)
	}
	if entry["body"] != "用 make release。" || entry["title"] != "构建" {
		t.Fatalf("单条正文不对: %+v", entry)
	}
}

func TestWriteRefusesDuplicateWithoutExplicitUpdate(t *testing.T) {
	registrar, _ := newToolSet(t)
	write := registrar.handlers[ToolWrite]
	if _, err := write(context.Background(), `{"scope":"global","id":"x","title":"t","body":"b"}`); err != nil {
		t.Fatalf("首次写报错: %v", err)
	}
	_, err := write(context.Background(), `{"scope":"global","id":"x","title":"t2","body":"b2"}`)
	if err == nil {
		t.Fatal("重复 add 必须报错（要求显式 action=update）")
	}
	if !strings.Contains(err.Error(), "update") {
		t.Fatalf("报错文案应指向 update: %v", err)
	}
	if _, err := write(context.Background(), `{"scope":"global","id":"x","title":"t2","body":"b2","action":"update"}`); err != nil {
		t.Fatalf("显式 update 应成功: %v", err)
	}
}

func TestReadMissingEntrySaysNotFound(t *testing.T) {
	registrar, _ := newToolSet(t)
	_, err := registrar.handlers[ToolRead](context.Background(), `{"scope":"project","id":"ghost"}`)
	if err == nil {
		t.Fatal("读不存在的条目必须报错")
	}
	if !strings.Contains(err.Error(), "不存在") {
		t.Fatalf("报错文案 = %q", err.Error())
	}
}

func TestSearchReturnsSnippetAndHits(t *testing.T) {
	registrar, _ := newToolSet(t)
	write := registrar.handlers[ToolWrite]
	for _, args := range []string{
		`{"scope":"project","id":"layout","title":"目录结构","body":"kernel/ 是内核，boot/ 是装配根。"}`,
		`{"scope":"project","id":"resume","title":"会话切换","body":"ResumeSession 是最新入口。"}`,
	} {
		if _, err := write(context.Background(), args); err != nil {
			t.Fatalf("write 报错: %v", err)
		}
	}
	result, err := registrar.handlers[ToolSearch](context.Background(), `{"scope":"project","query":"装配根"}`)
	if err != nil {
		t.Fatalf("search 报错: %v", err)
	}
	var payload struct {
		Count int `json:"count"`
		Hits  []struct {
			ID      string  `json:"id"`
			Snippet string  `json:"snippet"`
			Score   float64 `json:"score"`
		} `json:"hits"`
	}
	if err := json.Unmarshal([]byte(result), &payload); err != nil {
		t.Fatalf("检索结果不是 JSON: %v", err)
	}
	if payload.Count != 1 || payload.Hits[0].ID != "layout" {
		t.Fatalf("命中不对: %+v", payload)
	}
	if payload.Hits[0].Snippet == "" || payload.Hits[0].Score <= 0 {
		t.Fatalf("命中缺摘要或分数: %+v", payload.Hits[0])
	}
}

func TestDeleteRetiresWithoutLosingLedger(t *testing.T) {
	registrar, port := newToolSet(t)
	if _, err := registrar.handlers[ToolWrite](context.Background(),
		`{"scope":"project","id":"old","title":"旧","body":"过时了"}`); err != nil {
		t.Fatalf("write 报错: %v", err)
	}
	result, err := registrar.handlers[ToolDelete](context.Background(),
		`{"scope":"project","id":"old","source":"已被新方案取代"}`)
	if err != nil {
		t.Fatalf("delete 报错: %v", err)
	}
	if !strings.Contains(result, `"action":"remove"`) {
		t.Fatalf("删除回执应当说明是 remove: %s", result)
	}
	state, err := port.Load(context.Background(), storememory.ScopeProject)
	if err != nil {
		t.Fatalf("Load 报错: %v", err)
	}
	if len(state.Entries) != 0 {
		t.Fatalf("remove 后仍有条目: %+v", state.Entries)
	}
	if state.Rows != 2 {
		t.Fatalf("账本行数 = %d, want 2（历史必须留着）", state.Rows)
	}
}

func TestArgsValidationHappensBeforePort(t *testing.T) {
	registrar, _ := newToolSet(t)
	cases := []struct {
		tool string
		args string
	}{
		{ToolWrite, ``},
		{ToolWrite, `not json`},
		{ToolRead, ``},
		{ToolSearch, ``},
		{ToolDelete, ``},
	}
	for _, testCase := range cases {
		if _, err := registrar.handlers[testCase.tool](context.Background(), testCase.args); err == nil {
			t.Fatalf("%s 收到 %q 应当报错", testCase.tool, testCase.args)
		}
	}
	// 未知 scope 也必须在碰磁盘之前被拒。
	if _, err := registrar.handlers[ToolWrite](context.Background(),
		`{"scope":"user","id":"x","title":"t","body":"b"}`); err == nil {
		t.Fatal("未知 scope 必须报错")
	}
}

func TestReadIndexRespectsLimitAndFlagsTruncation(t *testing.T) {
	registrar, _ := newToolSet(t)
	for index := 0; index < 3; index++ {
		args := fmt.Sprintf(`{"scope":"global","id":"e%d","title":"标题%d","body":"正文"}`, index, index)
		if _, err := registrar.handlers[ToolWrite](context.Background(), args); err != nil {
			t.Fatalf("write 报错: %v", err)
		}
	}
	result, err := registrar.handlers[ToolRead](context.Background(), `{"scope":"global","limit":2}`)
	if err != nil {
		t.Fatalf("read 报错: %v", err)
	}
	var listing struct {
		Count     int  `json:"count"`
		Returned  int  `json:"returned"`
		Truncated bool `json:"truncated"`
	}
	if err := json.Unmarshal([]byte(result), &listing); err != nil {
		t.Fatalf("索引不是 JSON: %v", err)
	}
	if listing.Count != 3 || listing.Returned != 2 || !listing.Truncated {
		t.Fatalf("索引截断口径不对: %+v", listing)
	}
}
