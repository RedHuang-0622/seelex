package layout

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/RedHuang-0622/seelex/contract/dto"
)

func TestPathsGuideHeadAndLocks(t *testing.T) {
	layout := New(t.TempDir())
	scope := Scope{ProjectID: "project", SessionID: "session"}
	if !strings.HasSuffix(layout.SessionRoot(scope), filepath.Join("project-"+hash16("project"), "session-"+hash16("session"))) {
		t.Fatalf("unexpected session root: %s", layout.SessionRoot(scope))
	}
	if _, err := layout.EnsureGuide(scope); err != nil {
		t.Fatal(err)
	}
	guideData, err := os.ReadFile(layout.GuidePath(scope))
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"layout_version", "schema_version", "session_id", "created_at", "updated_at"} {
		if !strings.Contains(string(guideData), `"`+key+`"`) {
			t.Fatalf("guide missing %s: %s", key, guideData)
		}
	}
	if _, err := layout.Publish(scope, "message", "commit-1", map[string]any{"last_seq": 7}, time.Unix(1, 0).UTC()); err != nil {
		t.Fatal(err)
	}
	head, err := layout.ReadHead(scope, "message")
	if err != nil {
		t.Fatal(err)
	}
	if head.CommitID != "commit-1" || !strings.Contains(string(head.Payload), `"last_seq": 7`) {
		t.Fatalf("head=%+v", head)
	}
	if layout.Lock(scope, "message") != layout.Lock(scope, "message") {
		t.Fatal("same module lock identity changed")
	}
	if layout.Lock(scope, "message") == layout.Lock(scope, "event") {
		t.Fatal("different module IDs aliased")
	}
}

func TestReadWithHealRunsDomainRepairAfterBoundedRetry(t *testing.T) {
	layout := New(t.TempDir())
	scope := Scope{ProjectID: "project", SessionID: "session"}
	if _, err := layout.Publish(scope, "message", "c1", map[string]int{"last_seq": 1}, time.Unix(1, 0)); err != nil {
		t.Fatal(err)
	}
	path := layout.ModulePath(scope, "message")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(strings.Replace(string(data), `"checksum": "`, `"checksum": "bad`, 1)), 0o600); err != nil {
		t.Fatal(err)
	}
	repaired := 0
	head, err := layout.ReadWithHeal(scope, "message", true, func() *sync.Mutex { return layout.Lock(scope, "message") }, nil, func(cause error) error {
		if cause == nil {
			t.Fatal("repair received nil cause")
		}
		repaired++
		_, publishErr := layout.Publish(scope, "message", "c1", map[string]int{"last_seq": 1}, time.Unix(2, 0))
		return publishErr
	})
	if err != nil {
		t.Fatal(err)
	}
	if repaired != 1 || head.CommitID != "c1" {
		t.Fatalf("repaired=%d head=%+v", repaired, head)
	}
}

func TestReadHeadStatCacheDetectsExternalMutationAndDeletion(t *testing.T) {
	root := t.TempDir()
	reader := New(root)
	externalWriter := New(root)
	scope := Scope{ProjectID: "project", SessionID: "session"}

	if _, err := reader.Publish(scope, "message", "c1", map[string]int{"last_seq": 1}, time.Unix(1, 0).UTC()); err != nil {
		t.Fatal(err)
	}
	path := reader.ModulePath(scope, "message")
	past := time.Now().Add(-time.Second)
	if err := os.Chtimes(path, past, past); err != nil {
		t.Fatal(err)
	}

	head, err := reader.ReadHead(scope, "message")
	if err != nil || head.CommitID != "c1" {
		t.Fatalf("initial ReadHead: head=%+v err=%v", head, err)
	}
	key := headCacheKey{projectID: scope.ProjectID, sessionID: scope.SessionID, module: "message"}
	reader.headCacheMu.RLock()
	_, cached := reader.headCache[key]
	reader.headCacheMu.RUnlock()
	if !cached {
		t.Fatal("expected head to be cached after reading outside racy window")
	}

	// Second read hits cache.
	head2, err := reader.ReadHead(scope, "message")
	if err != nil || head2.CommitID != "c1" {
		t.Fatalf("cached ReadHead: head=%+v err=%v", head2, err)
	}

	// External process writes a new head; reader must see it immediately.
	if _, err := externalWriter.Publish(scope, "message", "c2", map[string]int{"last_seq": 22}, time.Unix(2, 0).UTC()); err != nil {
		t.Fatal(err)
	}
	head3, err := reader.ReadHead(scope, "message")
	if err != nil || head3.CommitID != "c2" {
		t.Fatalf("after external publish: head=%+v err=%v", head3, err)
	}

	// Deletion must be observed immediately and evict cache.
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if _, err := reader.ReadHead(scope, "message"); !IsNotExist(err) {
		t.Fatalf("after remove: err=%v want ErrNotExist", err)
	}
}

func hash16(value string) string {
	sum := sha256.Sum256([]byte(value))
	return hex.EncodeToString(sum[:8])
}

// TestGuideCarriesOptionalLineageBlocks 钉住 guide 的可选块（docs/2026-12-12-child-session-management/plan.md §4.4 B2-2）：
// 溯源与启动信息缺省不产生任何键（旧档案读入不受影响），UpdateGuide 是它们唯一的写缝。
func TestGuideCarriesOptionalLineageBlocks(t *testing.T) {
	layout := New(t.TempDir())
	scope := Scope{ProjectID: "proj-1", SessionID: "sess-1"}

	if _, err := layout.EnsureGuide(scope); err != nil {
		t.Fatalf("EnsureGuide: %v", err)
	}
	raw, err := os.ReadFile(layout.GuidePath(scope))
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"parents", "launch"} {
		if strings.Contains(string(raw), "\""+key+"\":") {
			t.Fatalf("旧档案形状不得出现可选键 %s：%s", key, raw)
		}
	}

	launch := &dto.SessionLaunch{Kind: "subagent", Workspace: "ws-1"}
	_, err = layout.UpdateGuide(scope, func(guide *Guide) (bool, error) {
		guide.Parents = []string{"parent-1"}
		guide.Launch = launch
		return true, nil
	})
	if err != nil {
		t.Fatalf("UpdateGuide: %v", err)
	}
	read, err := layout.ReadGuide(scope)
	if err != nil {
		t.Fatalf("ReadGuide: %v", err)
	}
	if len(read.Parents) != 1 || read.Parents[0] != "parent-1" || read.Launch == nil || read.Launch.Workspace != "ws-1" {
		t.Fatalf("读回的可选块不一致：%+v", read)
	}
	// 不报告变更的 apply 不重写；apply 报错时不写。
	before, err := os.Stat(layout.GuidePath(scope))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := layout.UpdateGuide(scope, func(*Guide) (bool, error) { return false, nil }); err != nil {
		t.Fatalf("UpdateGuide(no change): %v", err)
	}
	boom := errors.New("boom")
	if _, err := layout.UpdateGuide(scope, func(guide *Guide) (bool, error) {
		guide.Parents = []string{"rewritten"}
		return true, boom
	}); !errors.Is(err, boom) {
		t.Fatalf("apply 报错应原样返回：%v", err)
	}
	after, err := os.Stat(layout.GuidePath(scope))
	if err != nil {
		t.Fatal(err)
	}
	if !after.ModTime().Equal(before.ModTime()) {
		t.Fatal("未变更的 UpdateGuide 不应重写 guide")
	}
	if read, err = layout.ReadGuide(scope); err != nil || read.Parents[0] != "parent-1" {
		t.Fatalf("apply 报错时不应落盘：%+v %v", read, err)
	}
	if _, err := layout.ReadGuide(Scope{ProjectID: "proj-1", SessionID: "missing"}); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("缺失的 guide 应报 os.ErrNotExist：%v", err)
	}
	if ModulePathAt("root", ModuleSessionTopology) != filepath.Join("root", "metadata", "session_topology.json") {
		t.Fatalf("拓扑表路径 = %s", ModulePathAt("root", ModuleSessionTopology))
	}
}

func TestReadHeadSelfWriteCacheHitsWithinRacyWindowAndDetectsExternalMutation(t *testing.T) {
	root := t.TempDir()
	reader := New(root)
	externalWriter := New(root)
	scope := Scope{ProjectID: "project", SessionID: "self-write-session"}

	if _, err := reader.Publish(scope, "message", "c1", map[string]int{"last_seq": 1}, time.Unix(1, 0).UTC()); err != nil {
		t.Fatal(err)
	}
	key := headCacheKey{projectID: scope.ProjectID, sessionID: scope.SessionID, module: "message"}
	reader.headCacheMu.RLock()
	entry, cached := reader.headCache[key]
	reader.headCacheMu.RUnlock()
	if !cached || !entry.selfWrite {
		t.Fatalf("expected write-through selfWrite cache entry immediately after Publish: cached=%v entry=%+v", cached, entry)
	}

	// Immediate read within headCacheRacyWindow must hit the selfWrite cache
	// and preserve the selfWrite flag.
	head1, err := reader.ReadHead(scope, "message")
	if err != nil || head1.CommitID != "c1" {
		t.Fatalf("immediate ReadHead: head=%+v err=%v", head1, err)
	}
	reader.headCacheMu.RLock()
	entryAfter, stillCached := reader.headCache[key]
	reader.headCacheMu.RUnlock()
	if !stillCached || !entryAfter.selfWrite {
		t.Fatalf("expected selfWrite cache hit to remain cached: cached=%v entry=%+v", stillCached, entryAfter)
	}

	// External process mutation must still be observed immediately via stat.
	if _, err := externalWriter.Publish(scope, "message", "c2", map[string]int{"last_seq": 222}, time.Unix(2, 0).UTC()); err != nil {
		t.Fatal(err)
	}
	head2, err := reader.ReadHead(scope, "message")
	if err != nil || head2.CommitID != "c2" {
		t.Fatalf("after external publish: head=%+v err=%v", head2, err)
	}

	// PublishAt on the same Layout must invalidate cached entry for that path.
	if _, err := reader.Publish(scope, "message", "c3", map[string]int{"last_seq": 3}, time.Unix(3, 0).UTC()); err != nil {
		t.Fatal(err)
	}
	if _, err := reader.PublishAt(reader.SessionRoot(scope), scope.SessionID, "message", "c4", map[string]int{"last_seq": 444}, time.Unix(4, 0).UTC()); err != nil {
		t.Fatal(err)
	}
	head4, err := reader.ReadHead(scope, "message")
	if err != nil || head4.CommitID != "c4" {
		t.Fatalf("after PublishAt: head=%+v err=%v", head4, err)
	}

	// External deletion must be observed immediately and evict cache.
	if err := os.Remove(reader.ModulePath(scope, "message")); err != nil {
		t.Fatal(err)
	}
	if _, err := reader.ReadHead(scope, "message"); !IsNotExist(err) {
		t.Fatalf("after remove: err=%v want ErrNotExist", err)
	}
}

func TestIsSessionDirPositiveCacheAndInvalidation(t *testing.T) {
	l := New(t.TempDir())
	scope := Scope{ProjectID: "proj-dir-cache", SessionID: "sess-1"}
	sessionRoot := l.SessionRoot(scope)
	t.Cleanup(func() { InvalidateSessionDir(sessionRoot) })

	// Negative results must never be cached.
	if IsSessionDir(sessionRoot) {
		t.Fatal("expected non-existent session dir to return false")
	}
	if _, err := l.EnsureGuide(scope); err != nil {
		t.Fatal(err)
	}
	if !IsSessionDir(sessionRoot) {
		t.Fatal("expected newly created session dir to return true immediately")
	}

	// Positive hit must be cached.
	cleaned := filepath.Clean(sessionRoot)
	sessionDirCacheMu.RLock()
	_, cached := sessionDirCache[cleaned]
	sessionDirCacheMu.RUnlock()
	if !cached {
		t.Fatal("expected positive IsSessionDir result to be cached")
	}

	// Removing directory + invalidating must immediately report false.
	if err := os.RemoveAll(sessionRoot); err != nil {
		t.Fatal(err)
	}
	InvalidateSessionDir(sessionRoot)
	if IsSessionDir(sessionRoot) {
		t.Fatal("expected IsSessionDir to return false after removal and invalidation")
	}
}
