package sessiondapp

// sessiond_rows_test.go — 宿主跑完一个回合，**会话行必须落盘**（wi-m5-session-rows）。
//
// 判据原文（W7 唯一的验收阻塞格）：真实回合跑通了，但数据根里
// `metadata/message.json` 恒 `total_rows:0`、`session.snapshot` 回 `rows:[]`——
// 于是"跑通了"这件事在任何前端上都看不见。
//
// 本用例钉的是**写路径**，不是读的口径：
//  1. 走宿主真装配的那一处构造函数（`hostTurnRunner`）跑一个回合（真数据根、真 store，
//     引擎是只回一句话的替身——本项要证的是行落盘，不是模型能力）；
//  2. 回合结束后从**磁盘上**读 `metadata/message.json` 的 `total_rows`（必须 > 0；
//     旧代码上是 0，且那个文件只由一次空提交产生——这正是 W7 的现场）；
//  3. 再走 `session.snapshot` 用的那条读面（`LoadRangeWorkspace`）确认能读到行，
//     并且读到的是这一轮的用户输入与助手答复。
//
// 不许改判据的做法（本用例刻意不去做）：不把 `session.snapshot` 改成扫事件流、
// 不把空表当合法、不动 W7 的验收口径。

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/RedHuang-0622/Seele/types"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
	"github.com/RedHuang-0622/seelex/internal/host"
	"github.com/RedHuang-0622/seelex/store"
)

const (
	hostRowsSessionID = "sess-w7-rows"
	hostRowsTurnID    = "turn-w7-rows-1"
	hostRowsInput     = "Reply with exactly one line: W7-HOST-OK."
	hostRowsReply     = "W7-HOST-OK"
	// hostRowsWindow 是读窗口长度（存储层里 limit<=0 是“只取总数”语义，读不到正文）。
	hostRowsWindow = 10
)

// stubHostEngine 是"只回一句话"的引擎替身：按字符切片回调 onChunk，
// 与真引擎的流式形状一致，让宿主的 delta 通路真的被走一遍。
type stubHostEngine struct {
	sessionID string
	reply     string
	onChat    func()
}

func (engine *stubHostEngine) ChatStream(_ context.Context, _ string, onChunk func(string)) (string, error) {
	if engine.onChat != nil {
		engine.onChat()
	}
	if onChunk != nil {
		for _, chunk := range strings.Split(engine.reply, "") {
			onChunk(chunk)
		}
	}
	return engine.reply, nil
}

func TestEngineTurnRunnerPreparesDraftBeforeStartingEngine(t *testing.T) {
	order := make([]string, 0, 2)
	engine := &stubHostEngine{sessionID: "sess-draft", reply: "ok"}
	engine.onChat = func() { order = append(order, "engine") }
	port := host.NewEnginePort(nil, func(sessionID string) host.ReactorEngine {
		engine.sessionID = sessionID
		return engine
	}, nil, host.EnginePortDeps{})
	runner := &EngineTurnRunner{
		Engine: port,
		Prepare: func(sessionID, input string) error {
			order = append(order, "prepare:"+sessionID+":"+input)
			return nil
		},
	}
	if err := runner.RunTurn(context.Background(), "sess-draft", "turn-1", "first input", func(contracthub.HostEvent) {}); err != nil {
		t.Fatal(err)
	}
	if len(order) != 2 || order[0] != "prepare:sess-draft:first input" || order[1] != "engine" {
		t.Fatalf("turn order = %v, want prepare before engine", order)
	}
}

func (engine *stubHostEngine) ClearHistory()                 {}
func (engine *stubHostEngine) SessionID() string             { return engine.sessionID }
func (engine *stubHostEngine) SetSystemPrompt(_ string)      {}
func (engine *stubHostEngine) SetMaxLoops(_ int)             {}
func (engine *stubHostEngine) History() []types.Message      { return nil }
func (engine *stubHostEngine) AppendHistory(_ types.Message) {}

// TestHostTurnLandsConversationRows 钉"宿主跑完 → 盘上有行"。
func TestHostTurnLandsConversationRows(t *testing.T) {
	dataRoot := t.TempDir()
	stores, err := store.OpenStores(dataRoot)
	if err != nil {
		t.Fatalf("打开真数据根: %v", err)
	}
	defer func() {
		if closeErr := stores.Close(); closeErr != nil {
			t.Fatalf("关闭数据根: %v", closeErr)
		}
	}()

	engine := &stubHostEngine{sessionID: hostRowsSessionID, reply: hostRowsReply}
	port := host.NewEnginePort(nil, func(sessionID string) host.ReactorEngine {
		engine.sessionID = sessionID
		return engine
	}, nil, host.EnginePortDeps{})
	assembly := &SessionAssembly{Engine: port, Store: &Store{Stores: stores}}

	var kinds []string
	if err := hostTurnRunner(assembly).RunTurn(context.Background(), hostRowsSessionID, hostRowsTurnID,
		hostRowsInput, func(event contracthub.HostEvent) { kinds = append(kinds, event.Kind) }); err != nil {
		t.Fatalf("宿主跑回合: %v", err)
	}
	if len(kinds) == 0 {
		t.Fatalf("回合一条增量事件都没有（用例本身没走到流式通路）")
	}

	// 一、磁盘读数：metadata/message.json 的 total_rows（W7 现场那一格）
	headPath, head := readMessageHeadOnDisk(t, dataRoot)
	if head.Payload.TotalRows == 0 {
		t.Fatalf("回合跑完了，会话行还是空的：%s 的 total_rows=0（last_seq=%d）——写了一次空表，不是没写",
			relativeTo(dataRoot, headPath), head.Payload.LastSeq)
	}
	if head.Payload.LastSeq != head.Payload.TotalRows {
		t.Fatalf("发布点与行数不一致：last_seq=%d total_rows=%d（宿主一行一行追加，两者必须相等）",
			head.Payload.LastSeq, head.Payload.TotalRows)
	}

	// 二、前端读面（session.snapshot 用的那条）：必须读得到这一轮的两行
	messages, total, err := stores.Router.LoadRangeWorkspace("", hostRowsSessionID, 0, hostRowsWindow)
	if err != nil {
		t.Fatalf("读会话行: %v", err)
	}
	if total == 0 || len(messages) == 0 {
		t.Fatalf("session.snapshot 读面回 rows=[]（总行数 %d）：界面上的对话区仍然是空的", total)
	}
	if len(messages) != 2 {
		t.Fatalf("这一轮的行数 = %d，want 2（用户这一句 + 助手这一段）：%+v", len(messages), messages)
	}
	if messages[0].Role != "user" || contentOf(messages[0]) != hostRowsInput {
		t.Fatalf("第一行应是用户输入：role=%q content=%q", messages[0].Role, contentOf(messages[0]))
	}
	if messages[1].Role != "assistant" || contentOf(messages[1]) != hostRowsReply {
		t.Fatalf("第二行应是助手答复：role=%q content=%q", messages[1].Role, contentOf(messages[1]))
	}

	// 三、同一回合重复投递不得重复落行（幂等：turn_id 就是提交凭据）
	if err := hostTurnRunner(assembly).RunTurn(context.Background(), hostRowsSessionID, hostRowsTurnID,
		hostRowsInput, func(contracthub.HostEvent) {}); err != nil {
		t.Fatalf("重投同一回合: %v", err)
	}
	_, totalAgain, err := stores.Router.LoadRangeWorkspace("", hostRowsSessionID, 0, hostRowsWindow)
	if err != nil {
		t.Fatalf("重投后读会话行: %v", err)
	}
	if totalAgain != total {
		t.Fatalf("同一 turn_id 重投后行数从 %d 变成 %d：会话行不幂等", total, totalAgain)
	}
	t.Logf("宿主回合落行：head=%s total_rows=%d last_seq=%d 读面 total=%d",
		relativeTo(dataRoot, headPath), head.Payload.TotalRows, head.Payload.LastSeq, total)
}

// hostMessageHead 是磁盘上 metadata/message.json 里本用例关心的两格。
type hostMessageHead struct {
	SessionID string `json:"session_id"`
	Payload   struct {
		SessionID string `json:"session_id"`
		LastSeq   uint64 `json:"last_seq"`
		TotalRows uint64 `json:"total_rows"`
	} `json:"payload"`
}

// readMessageHeadOnDisk 在数据根里找唯一那份 metadata/message.json 并解码。
// 找不到（旧代码上完全可能）按零值返回——调用方的断言就是"不能是零"。
func readMessageHeadOnDisk(t *testing.T, dataRoot string) (string, hostMessageHead) {
	t.Helper()
	paths := make([]string, 0, 1)
	walkErr := filepath.WalkDir(dataRoot, func(path string, entry os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() || entry.Name() != "message.json" {
			return nil
		}
		if filepath.Base(filepath.Dir(path)) != "metadata" {
			return nil
		}
		paths = append(paths, path)
		return nil
	})
	if walkErr != nil {
		t.Fatalf("遍历数据根 %s: %v", dataRoot, walkErr)
	}
	if len(paths) == 0 {
		return filepath.Join(dataRoot, "（没有 metadata/message.json）"), hostMessageHead{}
	}
	if len(paths) > 1 {
		t.Fatalf("一个回合写出了 %d 份 metadata/message.json：%v", len(paths), paths)
	}
	raw, err := os.ReadFile(paths[0])
	if err != nil {
		t.Fatalf("读 %s: %v", paths[0], err)
	}
	var head hostMessageHead
	if err := json.Unmarshal(raw, &head); err != nil {
		t.Fatalf("解码 %s: %v（原文 %s）", paths[0], err, string(raw))
	}
	return paths[0], head
}

func contentOf(message types.Message) string {
	if message.Content == nil {
		return ""
	}
	return *message.Content
}

func relativeTo(root, path string) string {
	relative, err := filepath.Rel(root, path)
	if err != nil {
		return path
	}
	return filepath.ToSlash(relative)
}
