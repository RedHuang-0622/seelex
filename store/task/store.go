// Package task owns the session-scoped TaskRecord aggregate snapshot.
package task

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"

	"github.com/RedHuang-0622/seelex/contract/dto"
	storelayout "github.com/RedHuang-0622/seelex/store/internal/layout"
	storeroot "github.com/RedHuang-0622/seelex/store/root"
)

// File is the append-only snapshot channel. Each complete line is one whole
// aggregate snapshot; readers use the last valid line.
const File = "task-state.jsonl"

// Store persists TaskStateSnapshot values under a project/session scope.
type Store struct {
	layout *storelayout.Layout
}

// New constructs the task-state store.
func New(layout *storelayout.Layout) *Store {
	return &Store{layout: layout}
}

// Save appends one complete task aggregate snapshot.
func (store *Store) Save(_ context.Context, key dto.SessionKey, snapshot dto.TaskStateSnapshot) error {
	if store == nil || store.layout == nil {
		return errors.New("task state store is not assembled")
	}
	if err := key.Validate(); err != nil {
		return err
	}
	if snapshot.Version == 0 {
		snapshot.Version = dto.TaskStateVersion
	}
	line, err := json.Marshal(snapshot)
	if err != nil {
		return err
	}
	path := store.path(key)
	lock := store.layout.Lock(scopeOf(key), "task_state")
	lock.Lock()
	defer lock.Unlock()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	file, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer file.Close()
	if _, err := file.Write(append(line, '\n')); err != nil {
		return err
	}
	return file.Sync()
}

// Load returns the latest complete snapshot. A missing channel is a normal
// empty state; corrupt/crash-tail lines are skipped.
func (store *Store) Load(_ context.Context, key dto.SessionKey) (dto.TaskStateSnapshot, bool, error) {
	if store == nil || store.layout == nil {
		return dto.TaskStateSnapshot{}, false, nil
	}
	if err := key.Validate(); err != nil {
		return dto.TaskStateSnapshot{}, false, err
	}
	raw, err := storeroot.ReadSharedFile(store.path(key))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return dto.TaskStateSnapshot{}, false, nil
		}
		return dto.TaskStateSnapshot{}, false, err
	}
	var latest dto.TaskStateSnapshot
	found := false
	for _, line := range strings.Split(string(raw), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || !json.Valid([]byte(line)) {
			continue
		}
		var candidate dto.TaskStateSnapshot
		if err := json.Unmarshal([]byte(line), &candidate); err != nil {
			continue
		}
		if candidate.Version != 0 && candidate.Version != dto.TaskStateVersion {
			continue
		}
		latest = candidate
		found = true
	}
	return latest, found, nil
}

func (store *Store) path(key dto.SessionKey) string {
	return filepath.Join(store.layout.SessionRoot(scopeOf(key)), File)
}

func scopeOf(key dto.SessionKey) storelayout.Scope {
	return storelayout.Scope{ProjectID: key.ProjectID, SessionID: key.SessionID}
}
