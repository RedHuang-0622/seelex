package store

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// 启动恢复（pending 标记）—— 覆盖「会话分片已写、head 未 publish 时重启」：
//   - 完整提交：启动扫描把草稿段推进为已发布（last_seq 前进、pending 标记清除）；
//   - 半截提交：启动扫描显式丢弃未完成行并清标记（可自校验，不是隐式提升）；
//   - 旧 head（无 pending_seq）：走既有兼容路径，扫描不发布也不删除；
//   - 正常关闭：Router.Close 先 flush 完整草稿段，再交还数据根。
//
// 夹具全部落在 t.TempDir()；"崩溃"用 repository.Close 模拟（它只释放数据根锁，
// 不做 flush），"正常关闭"走 Router.Close。

type startupTailFixture struct {
	dataRoot string
	project  string
	session  string
	stores   *Stores
	repo     *jsonRepository
}

func newStartupTailFixture(t *testing.T) *startupTailFixture {
	t.Helper()
	fixture := &startupTailFixture{
		dataRoot: t.TempDir(),
		project:  "project-startup",
		session:  "session-startup",
	}
	stores, err := OpenStores(fixture.dataRoot)
	if err != nil {
		t.Fatalf("OpenStores: %v", err)
	}
	repository, ok := stores.Router.repository.(*jsonRepository)
	if !ok {
		_ = stores.Close()
		t.Fatalf("unexpected repository type %T", stores.Router.repository)
	}
	fixture.stores = stores
	fixture.repo = repository
	return fixture
}

func (fixture *startupTailFixture) key() Key {
	return Key{ProjectID: fixture.project, SessionID: fixture.session}
}

func (fixture *startupTailFixture) commit(t *testing.T, rows []Event) {
	t.Helper()
	if err := fixture.stores.Router.SaveCommitWorkspace(fixture.project, fixture.session, Commit{Events: rows}); err != nil {
		t.Fatalf("SaveCommitWorkspace: %v", err)
	}
}

func (fixture *startupTailFixture) appendDraft(t *testing.T, rows []Event) {
	t.Helper()
	if _, handled, err := fixture.stores.Router.AppendMessageDraftWorkspace(fixture.project, fixture.session, rows); err != nil || !handled {
		t.Fatalf("AppendMessageDraftWorkspace handled=%v err=%v", handled, err)
	}
}

// crash 模拟进程崩溃：释放数据根锁但不 flush 草稿段。
func (fixture *startupTailFixture) crash(t *testing.T) {
	t.Helper()
	if err := fixture.repo.Close(); err != nil {
		t.Fatalf("模拟崩溃关闭: %v", err)
	}
}

func (fixture *startupTailFixture) reopen(t *testing.T) *jsonRepository {
	t.Helper()
	stores, err := OpenStores(fixture.dataRoot)
	if err != nil {
		t.Fatalf("重开数据根: %v", err)
	}
	repository, ok := stores.Router.repository.(*jsonRepository)
	if !ok {
		_ = stores.Close()
		t.Fatalf("unexpected repository type %T", stores.Router.repository)
	}
	t.Cleanup(func() { _ = stores.Close() })
	return repository
}

func rawMessageHead(t *testing.T, engine *storeEngine, key Key) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(engine.sessionRoot(key), "metadata", "message.json"))
	if err != nil {
		t.Fatalf("读 message head: %v", err)
	}
	return string(data)
}

// TestStartupPublishesCompletePendingTail：完整提交（整段草稿已落盘）在启动扫描
// 时被发布，重启后直接可见；pending 标记随之清除。
func TestStartupPublishesCompletePendingTail(t *testing.T) {
	fixture := newStartupTailFixture(t)
	key := fixture.key()
	fixture.commit(t, []Event{messageRow(1, "u1", "user", EventKindUserInput, "第一问")})
	fixture.appendDraft(t, []Event{
		messageRow(2, "a1", "assistant", EventKindLLM, "草稿答"),
		messageRow(3, "t1", "tool", EventKindToolOutput, "草稿工具"),
	})
	fixture.crash(t)

	engine := fixture.reopen(t).layout
	rows, err := engine.readAllRows(key)
	if err != nil || len(rows) != 3 {
		t.Fatalf("重启后可见行 = %d (%v)，want 3（完整草稿段应被启动扫描发布）", len(rows), err)
	}
	head, err := engine.readMessageHead(key)
	if err != nil {
		t.Fatalf("读 head: %v", err)
	}
	if head.LastSeq != 3 || head.TotalRows != 3 || head.LastMessageID != "t1" {
		t.Fatalf("head = %+v，want last_seq=3 total=3 last_msg=t1", head)
	}
	if raw := rawMessageHead(t, engine, key); strings.Contains(raw, "pending_seq") || strings.Contains(raw, "pending_sha256") {
		t.Fatalf("发布后 head 仍带 pending 标记: %s", raw)
	}
	if err := engine.verifyMessage(key); err != nil {
		t.Fatalf("启动恢复后通道自校验失败: %v", err)
	}
}

// TestStartupDiscardsHalfPendingTail：标记声明的草稿段只落了一半（行数/校验和
// 对不上）时，启动扫描显式丢弃多余行并清标记，head 与分片重新一致。
func TestStartupDiscardsHalfPendingTail(t *testing.T) {
	fixture := newStartupTailFixture(t)
	key := fixture.key()
	fixture.commit(t, []Event{messageRow(1, "u1", "user", EventKindUserInput, "第一问")})

	engine := fixture.repo.layout
	// 半截提交的现场：只落了 seq=2，head 标记却声明草稿段到 seq=3。
	appendRawPendingTail(t, engine, key, lastShardName(t, engine, key), []Event{
		messageRow(2, "a1", "assistant", EventKindLLM, "只落了一半"),
	})
	headFile, err := engine.readModuleHeadFile(key, moduleMessage)
	if err != nil {
		t.Fatalf("读 head 信封: %v", err)
	}
	var payload map[string]any
	if err := json.Unmarshal(headFile.Payload, &payload); err != nil {
		t.Fatalf("解 head payload: %v", err)
	}
	payload["pending_seq"] = 3
	payload["pending_sha256"] = "deadbeef"
	rawPayload, err := json.Marshal(payload)
	if err != nil {
		t.Fatalf("编码 head payload: %v", err)
	}
	if _, err := engine.layout.Publish(layoutScope(key), moduleMessage, headFile.CommitID, json.RawMessage(rawPayload), time.Now().UTC()); err != nil {
		t.Fatalf("写半截 pending 标记: %v", err)
	}
	fixture.crash(t)

	engine = fixture.reopen(t).layout
	rows, err := engine.readAllRows(key)
	if err != nil || len(rows) != 1 {
		t.Fatalf("重启后可见行 = %d (%v)，want 1（半截草稿行应被显式丢弃）", len(rows), err)
	}
	head, err := engine.readMessageHead(key)
	if err != nil {
		t.Fatalf("读 head: %v", err)
	}
	if head.LastSeq != 1 || head.TotalRows != 1 {
		t.Fatalf("head = %+v，want last_seq=1 total=1（发布点不前进）", head)
	}
	if raw := rawMessageHead(t, engine, key); strings.Contains(raw, "pending_seq") || strings.Contains(raw, "pending_sha256") {
		t.Fatalf("丢弃后 head 仍带 pending 标记: %s", raw)
	}
	if err := engine.verifyMessage(key); err != nil {
		t.Fatalf("丢弃半截提交后 head 与分片不一致: %v", err)
	}
}

// TestStartupLeavesLegacyHeadPendingRowsUntouched：旧 head 没有 pending 标记时
// 启动扫描走兼容路径（不发布、不删除），既有应用层冷加载恢复语义不变。
func TestStartupLeavesLegacyHeadPendingRowsUntouched(t *testing.T) {
	fixture := newStartupTailFixture(t)
	key := fixture.key()
	fixture.commit(t, []Event{messageRow(1, "u1", "user", EventKindUserInput, "第一问")})
	engine := fixture.repo.layout
	appendRawPendingTail(t, engine, key, lastShardName(t, engine, key), []Event{
		messageRow(2, "a1", "assistant", EventKindLLM, "旧格式草稿"),
	})
	fixture.crash(t)

	reopened := fixture.reopen(t).layout
	head, err := reopened.readMessageHead(key)
	if err != nil {
		t.Fatalf("读 head: %v", err)
	}
	if head.LastSeq != 1 {
		t.Fatalf("旧 head 被启动扫描推进: last_seq=%d want 1", head.LastSeq)
	}
	report, err := reopened.pendingTailReport(key)
	if err != nil {
		t.Fatalf("探测草稿尾: %v", err)
	}
	if report.Status != PendingTailRecoverable || report.RowCount() != 1 {
		t.Fatalf("旧 head 兼容路径被破坏: %+v", report)
	}
}

// TestNormalShutdownFlushesCompletePendingTail：正常关闭先 flush 完整草稿段，
// 下一次启动不需要再走恢复扫描。
func TestNormalShutdownFlushesCompletePendingTail(t *testing.T) {
	fixture := newStartupTailFixture(t)
	key := fixture.key()
	fixture.commit(t, []Event{messageRow(1, "u1", "user", EventKindUserInput, "第一问")})
	fixture.appendDraft(t, []Event{
		messageRow(2, "a1", "assistant", EventKindLLM, "关闭前草稿"),
	})
	if err := fixture.stores.Router.Close(); err != nil {
		t.Fatalf("正常关闭: %v", err)
	}

	engine := fixture.reopen(t).layout
	rows, err := engine.readAllRows(key)
	if err != nil || len(rows) != 2 {
		t.Fatalf("正常关闭后重开可见行 = %d (%v)，want 2（完整草稿段应在关闭时发布）", len(rows), err)
	}
	if err := engine.verifyMessage(key); err != nil {
		t.Fatalf("关闭 flush 后通道自校验失败: %v", err)
	}
}
