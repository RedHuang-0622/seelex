package sessiondapp

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"time"

	"github.com/RedHuang-0622/seelex/contract/dto"
	storetask "github.com/RedHuang-0622/seelex/store/task"
	"github.com/RedHuang-0622/seelex/store/workspace"
)

// sessionTaskStateStore adapts the project/session-scoped store/task owner to
// Application's opaque session-id port. It also owns the monotonic aggregate
// revision; the runtime may report the same durable watermark more than once.
type sessionTaskStateStore struct {
	states  taskStatePersistence
	resolve func(sessionID string) (dto.SessionKey, bool)

	mu         sync.Mutex
	revisions  map[string]uint64
	persisted  map[string]uint64
	signatures map[string]string
}

type taskStatePersistence interface {
	Save(context.Context, dto.SessionKey, dto.TaskStateSnapshot) error
	Load(context.Context, dto.SessionKey) (dto.TaskStateSnapshot, bool, error)
}

var _ taskStatePersistence = (*storetask.Store)(nil)

// NewSessionTaskStateStore assembles the Application task-state port for a
// sessiond/mono composition root.
func NewSessionTaskStateStore(states *storetask.Store, workspaces *workspace.Repo) *sessionTaskStateStore {
	if states == nil {
		return nil
	}
	return &sessionTaskStateStore{
		states: states,
		resolve: func(sessionID string) (dto.SessionKey, bool) {
			key, ok := sessionKeyFor(workspaces, sessionID)
			return dto.SessionKey(key), ok
		},
		revisions:  make(map[string]uint64),
		persisted:  make(map[string]uint64),
		signatures: make(map[string]string),
	}
}

func (store *sessionTaskStateStore) Load(ctx context.Context, sessionID string) (dto.TaskStateSnapshot, bool, error) {
	if store == nil || store.states == nil {
		return dto.TaskStateSnapshot{}, false, nil
	}
	key, ok := store.key(sessionID)
	if !ok {
		return dto.TaskStateSnapshot{}, false, nil
	}
	snapshot, found, err := store.states.Load(ctx, key)
	if err != nil {
		return dto.TaskStateSnapshot{}, false, err
	}
	if !found {
		return dto.TaskStateSnapshot{}, false, nil
	}
	signature, err := taskRecordsSignature(snapshot.Records)
	if err != nil {
		return dto.TaskStateSnapshot{}, false, err
	}
	store.mu.Lock()
	if snapshot.Revision > store.revisions[sessionID] {
		store.revisions[sessionID] = snapshot.Revision
	}
	if snapshot.PersistedSeq > store.persisted[sessionID] {
		store.persisted[sessionID] = snapshot.PersistedSeq
	}
	store.signatures[sessionID] = signature
	store.mu.Unlock()
	return snapshot, true, nil
}

func (store *sessionTaskStateStore) Save(ctx context.Context, sessionID string, snapshot dto.TaskStateSnapshot) error {
	if store == nil || store.states == nil {
		return errors.New("task state store is not assembled")
	}
	key, ok := store.key(sessionID)
	if !ok {
		// 未绑定项目的会话没有任务台账归属。task/todo 是**会话级临时状态**：
		// 内存台账照常工作（工作台可看、工具可读写），但不落盘——重启后从空
		// 开始。这不是错误：把它返回给调用方曾让一次 task_add 经 fault-guard
		// 直接杀死会话（2026-11-14 现场）。产品裁决见
		// docs/devlog 与本次修复记录；Load 对同一会话同样返回“未找到”。
		return nil
	}
	signature, err := taskRecordsSignature(snapshot.Records)
	if err != nil {
		return err
	}

	store.mu.Lock()
	defer store.mu.Unlock()
	previousRevision := store.revisions[sessionID]
	previousSeq := store.persisted[sessionID]
	previousSignature, known := store.signatures[sessionID]
	changedContent := !known || previousSignature != signature
	if !changedContent && snapshot.PersistedSeq <= previousSeq {
		return nil
	}
	revision := snapshot.Revision
	if revision < previousRevision {
		revision = previousRevision
	}
	if changedContent && revision <= previousRevision {
		revision = previousRevision + 1
	}
	if revision == 0 {
		revision = 1
	}
	snapshot.Version = dto.TaskStateVersion
	snapshot.Revision = revision
	snapshot.Records = append([]dto.TaskRecord(nil), snapshot.Records...)
	if snapshot.UpdatedAt.IsZero() {
		snapshot.UpdatedAt = time.Now().UTC()
	}
	if err := store.states.Save(ctx, key, snapshot); err != nil {
		return err
	}
	store.revisions[sessionID] = revision
	if snapshot.PersistedSeq > previousSeq {
		store.persisted[sessionID] = snapshot.PersistedSeq
	}
	store.signatures[sessionID] = signature
	return nil
}

func (store *sessionTaskStateStore) key(sessionID string) (dto.SessionKey, bool) {
	if store == nil || store.resolve == nil || strings.TrimSpace(sessionID) == "" {
		return dto.SessionKey{}, false
	}
	return store.resolve(sessionID)
}

func taskRecordsSignature(records []dto.TaskRecord) (string, error) {
	raw, err := json.Marshal(records)
	if err != nil {
		return "", err
	}
	return string(raw), nil
}
