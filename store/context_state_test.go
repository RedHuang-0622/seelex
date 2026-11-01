package store

import (
	"context"
	"fmt"
	storeroot "github.com/RedHuang-0622/seelex/store/root"
	storesession "github.com/RedHuang-0622/seelex/store/session"
	"path/filepath"
	"testing"
	"time"
)

// sessionRecordStateV3 是生产 persistCurrentSession 写入 state 通道的
// SessionRecord（version=3，与 SessionContextRecord 的 schema 完全不同）。
const sessionRecordStateV3 = `{"version":3,"id":"session","title":{"value":"t"},"conversation":{"messages":[{"id":"message-1","role":"user","content":"hello","created_at":"2026-08-06T00:00:00Z"}]}}`

// TestContextStateIsolatedFromSessionState 契约测试：context 模块独立通道
// 与 SessionRecord state blob 物理隔离，互不覆盖（阶段 3 关键场景：此前
// SessionContextStore 与 SessionRecord 共用 state.json 会互相破坏）。
func TestContextStateIsolatedFromSessionState(t *testing.T) {
	for _, config := range []storesession.Config{
		{Path: filepath.Join(t.TempDir(), "json")},
	} {
		t.Run(string(storageLayoutName), func(t *testing.T) {
			repository, err := Open(context.Background(), config)
			if err != nil {
				t.Fatal(err)
			}
			defer repository.Close()
			key := Key{ProjectID: "project", SessionID: "session"}

			// 生产写入路径：Commit 落 SessionRecord 到 state 通道。
			events := make([]Event, 0, 21)
			for index := 1; index <= 21; index++ {
				events = append(events, messageRow(uint64(index), fmt.Sprintf("m-%d", index),
					"user", EventKindUserInput, "x"))
			}
			if err := repository.WriteCommit(context.Background(), key, Commit{
				ProviderHistory: messages(1, "provider"),
				Events:          events,
				State:           []byte(sessionRecordStateV3),
			}); err != nil {
				t.Fatal(err)
			}
			// context 模块经独立通道写入：与 SessionRecord 物理隔离。
			if err := repository.WriteContextState(context.Background(), key, []byte(`{"schema_version":1,"system_prompt":"p","compact_stack":[]}`)); err != nil {
				t.Fatal(err)
			}
			// 两个通道互不覆盖：state 仍是 SessionRecord，context 仍是 SessionContextRecord。
			// S20：JSON v8 的 state 通道停写停读。
			if _, err := repository.ReadState(context.Background(), key); !IsSessionNotFound(err) {
				t.Fatalf("json state err=%v, want not-found", err)
			}
			contextState, err := repository.ReadContextState(context.Background(), key)
			if err != nil || string(contextState) != `{"schema_version":1,"system_prompt":"p","compact_stack":[]}` {
				t.Fatalf("context channel corrupted: %s err=%v", contextState, err)
			}
			// context 通道删除/隔离：删除会话后两者都不可读。
			if err := repository.Delete(context.Background(), key); err != nil {
				t.Fatal(err)
			}
			if _, err := repository.ReadContextState(context.Background(), key); !IsSessionNotFound(err) {
				t.Fatalf("context after delete err = %v, want not-found", err)
			}
		})
	}
}

// TestSessionContextStorePersistsToIsolatedChannel 验证 SessionContextStore
// 经独立通道持久化：Commit 写 SessionRecord 后，PushCompact + Persist 不
// 破坏 state 通道；新实例 Load 读回 compact 帧。
func TestSessionContextStorePersistsToIsolatedChannel(t *testing.T) {
	for _, config := range []storesession.Config{
		{Path: filepath.Join(t.TempDir(), "json")},
	} {
		t.Run(string(storageLayoutName), func(t *testing.T) {
			repository, err := Open(context.Background(), config)
			if err != nil {
				t.Fatal(err)
			}
			defer repository.Close()
			testRouter := &Router{repository: repository}
			testRouter.SetWorkspace("project")
			key := Key{ProjectID: "project", SessionID: "session"}

			events := make([]Event, 0, 21)
			for index := 1; index <= 21; index++ {
				events = append(events, messageRow(uint64(index), fmt.Sprintf("m-%d", index),
					"user", EventKindUserInput, "x"))
			}
			if err := repository.WriteCommit(context.Background(), key, Commit{
				ProviderHistory: messages(1, "provider"),
				Events:          events,
				State:           []byte(sessionRecordStateV3),
			}); err != nil {
				t.Fatal(err)
			}

			// 三栈权威 = §2.4 栈通道，每个后端都必须实现；context/state 两通道
			// 物理隔离与后端无关。
			//
			// 会话级键必须显式绑定（R3 键漂移）：store 不再回退 Router 的活跃写
			// 作用域，装配点按会话归属注入解析器（生产见
			// wiring/adapters.SessionPort.AttachSessionContext）。
			store := NewSessionContextStore(testRouter, "session")
			store.SetWorkspaceResolver(func() string { return "project" })
			if err := store.Load(context.Background()); err != nil {
				t.Fatalf("load over SessionRecord state must not fail: %v", err)
			}
			if err := store.PushCompact(CompactFrame{
				SegmentID: "compact-session-1", From: 0, To: 3, Summary: "s",
				RoundFrom: 1, RoundTo: 4, EventFrom: 1, EventTo: 21, CompressedAt: time.Now(),
			}); err != nil {
				t.Fatal(err)
			}
			// Persist 后 state 通道仍是 SessionRecord。
			if err := store.Persist(context.Background()); err != nil {
				t.Fatal(err)
			}
			if _, err := repository.ReadState(context.Background(), key); !IsSessionNotFound(err) {
				t.Fatalf("json state err=%v, want not-found", err)
			}
			// 新实例 Load 读回 compact 帧（跨实例持久）。
			channelFrames, handledChannel, channelErr := testRouter.CompactFramesWorkspace("project", "session")
			if channelErr != nil || !handledChannel || len(channelFrames) != 1 {
				t.Fatalf("compact 通道帧 = %d handled=%v err=%v", len(channelFrames), handledChannel, channelErr)
			}
			reloaded := NewSessionContextStore(testRouter, "session")
			reloaded.SetWorkspaceResolver(func() string { return "project" })
			if err := reloaded.Load(context.Background()); err != nil {
				t.Fatal(err)
			}
			record := reloaded.Snapshot()
			if len(record.CompactStack) != 1 || record.CompactStack[0].SegmentID != "compact-session-1" {
				t.Fatalf("reloaded compact stack = %+v", record.CompactStack)
			}
		})
	}
}

// TestContextStateMissingReturnsNotFound 验证缺失 context 返回 not-found
// （SessionContextStore.Load 据此静默初始化为空记录）。
func TestContextStateMissingReturnsNotFound(t *testing.T) {
	repository, err := newJSONRepository(t.TempDir(), storeroot.Settings{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := repository.ReadContextState(context.Background(), Key{ProjectID: "project", SessionID: "missing"}); !IsSessionNotFound(err) {
		t.Fatalf("missing context err = %v, want not-found", err)
	}
}
