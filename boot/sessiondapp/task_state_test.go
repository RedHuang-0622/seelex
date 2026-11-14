package sessiondapp

import (
	"context"
	"errors"
	"sync"
	"testing"

	"github.com/RedHuang-0622/seelex/contract/dto"
)

type recordingTaskStatePersistence struct {
	mu       sync.Mutex
	snapshot dto.TaskStateSnapshot
	found    bool
	saves    []dto.TaskStateSnapshot
	saveErr  error
}

func (store *recordingTaskStatePersistence) Save(_ context.Context, _ dto.SessionKey, snapshot dto.TaskStateSnapshot) error {
	store.mu.Lock()
	defer store.mu.Unlock()
	if store.saveErr != nil {
		return store.saveErr
	}
	store.saves = append(store.saves, snapshot)
	store.snapshot = snapshot
	store.found = true
	return nil
}

func (store *recordingTaskStatePersistence) Load(context.Context, dto.SessionKey) (dto.TaskStateSnapshot, bool, error) {
	store.mu.Lock()
	defer store.mu.Unlock()
	return store.snapshot, store.found, nil
}

func newTaskStateAdapterTest(t *testing.T, underlying taskStatePersistence) *sessionTaskStateStore {
	t.Helper()
	return &sessionTaskStateStore{
		states: underlying,
		resolve: func(sessionID string) (dto.SessionKey, bool) {
			return dto.SessionKey{ProjectID: "p", SessionID: sessionID}, true
		},
		revisions:  make(map[string]uint64),
		persisted:  make(map[string]uint64),
		signatures: make(map[string]string),
	}
}

func TestSessionTaskStateAdapterAdvancesOnlyChangedContentAndWatermark(t *testing.T) {
	underlying := &recordingTaskStatePersistence{}
	adapter := newTaskStateAdapterTest(t, underlying)
	first := dto.TaskStateSnapshot{
		PersistedSeq: 4,
		Records:      []dto.TaskRecord{{ID: "todo:1", Kind: "todo", Task: "first"}},
	}
	if err := adapter.Save(context.Background(), "session-a", first); err != nil {
		t.Fatal(err)
	}
	if err := adapter.Save(context.Background(), "session-a", first); err != nil {
		t.Fatal(err)
	}
	if len(underlying.saves) != 1 || underlying.saves[0].Revision != 1 {
		t.Fatalf("duplicate snapshot saves = %+v", underlying.saves)
	}

	second := first
	second.PersistedSeq = 9
	if err := adapter.Save(context.Background(), "session-a", second); err != nil {
		t.Fatal(err)
	}
	if got := underlying.saves[len(underlying.saves)-1]; got.Revision != 1 || got.PersistedSeq != 9 {
		t.Fatalf("watermark-only revision = %+v", got)
	}

	third := second
	third.Records = []dto.TaskRecord{{ID: "todo:1", Kind: "todo", Task: "changed", Status: dto.TaskDoing}}
	if err := adapter.Save(context.Background(), "session-a", third); err != nil {
		t.Fatal(err)
	}
	if got := underlying.saves[len(underlying.saves)-1]; got.Revision != 2 {
		t.Fatalf("content revision = %+v", got)
	}
}

func TestSessionTaskStateAdapterDoesNotAdvanceRevisionOnWriteFailure(t *testing.T) {
	saveErr := errors.New("disk full")
	underlying := &recordingTaskStatePersistence{saveErr: saveErr}
	adapter := newTaskStateAdapterTest(t, underlying)
	snapshot := dto.TaskStateSnapshot{Records: []dto.TaskRecord{{ID: "task:1", Kind: "task", Task: "work"}}}
	if err := adapter.Save(context.Background(), "session-a", snapshot); !errors.Is(err, saveErr) {
		t.Fatalf("Save error = %v, want %v", err, saveErr)
	}
	underlying.saveErr = nil
	if err := adapter.Save(context.Background(), "session-a", snapshot); err != nil {
		t.Fatal(err)
	}
	if len(underlying.saves) != 1 || underlying.saves[0].Revision != 1 {
		t.Fatalf("retry saves = %+v", underlying.saves)
	}
}

func TestSessionTaskStateAdapterResumesRevisionFromDisk(t *testing.T) {
	underlying := &recordingTaskStatePersistence{
		found: true,
		snapshot: dto.TaskStateSnapshot{
			Version: dto.TaskStateVersion, Revision: 7, PersistedSeq: 12,
			Records: []dto.TaskRecord{{ID: "task:1", Kind: "task", Task: "ready"}},
		},
	}
	adapter := newTaskStateAdapterTest(t, underlying)
	if _, found, err := adapter.Load(context.Background(), "session-a"); err != nil || !found {
		t.Fatalf("Load = found:%v err:%v", found, err)
	}
	if err := adapter.Save(context.Background(), "session-a", dto.TaskStateSnapshot{
		PersistedSeq: 12,
		Records: []dto.TaskRecord{{
			ID: "task:1", Kind: "task", Task: "ready", Status: dto.TaskRunning,
		}},
	}); err != nil {
		t.Fatal(err)
	}
	if got := underlying.saves[len(underlying.saves)-1].Revision; got != 8 {
		t.Fatalf("post-restart revision = %d, want 8", got)
	}
}

// TestSessionTaskStateAdapterUnboundSessionIsEphemeral 钉住产品裁决
// （2026-11-14）：未绑定项目的会话没有台账归属，task/todo 只存在内存，不落盘。
//
// 旧行为对非空 records 返回 error，经 PublishTaskChanged → fault-guard repanic
// 直接杀死 sessiond：一次 task_add 就让会话永久失去回执、之后每次请求都 400。
// 未绑定会话本就按临时会话对待，Save 必须是 no-op，而不是错误。
func TestSessionTaskStateAdapterUnboundSessionIsEphemeral(t *testing.T) {
	underlying := &recordingTaskStatePersistence{}
	adapter := &sessionTaskStateStore{
		states: underlying,
		resolve: func(string) (dto.SessionKey, bool) {
			return dto.SessionKey{}, false // 未绑定项目
		},
		revisions:  make(map[string]uint64),
		persisted:  make(map[string]uint64),
		signatures: make(map[string]string),
	}
	snapshot := dto.TaskStateSnapshot{Records: []dto.TaskRecord{
		{ID: "task:1", Kind: "task", Task: "probe: teamwork scope check"},
	}}
	if err := adapter.Save(context.Background(), "s-unbound", snapshot); err != nil {
		t.Fatalf("未绑定会话的台账必须按临时数据处理（no-op），不能报错: %v", err)
	}
	if len(underlying.saves) != 0 {
		t.Fatalf("未绑定会话不得落盘: %+v", underlying.saves)
	}
}
