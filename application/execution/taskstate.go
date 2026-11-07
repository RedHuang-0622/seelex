package execution

import (
	"context"

	"github.com/RedHuang-0622/seelex/contract/dto"
)

// TaskStateStore is the application-owned TaskRecord persistence port.
type TaskStateStore interface {
	Load(ctx context.Context, sessionID string) (dto.TaskStateSnapshot, bool, error)
	Save(ctx context.Context, sessionID string, snapshot dto.TaskStateSnapshot) error
}

// LoadTaskState returns one session's durable TaskRecord aggregate.
func LoadTaskState(ctx context.Context, store TaskStateStore, sessionID string) ([]dto.TaskRecord, bool, error) {
	if store == nil {
		return nil, false, nil
	}
	snapshot, found, err := store.Load(ctx, sessionID)
	if err != nil || !found {
		return nil, found, err
	}
	return append([]dto.TaskRecord(nil), snapshot.Records...), true, nil
}

// PersistTaskState writes one whole aggregate at the supplied watermark.
func PersistTaskState(
	ctx context.Context,
	store TaskStateStore,
	sessionID string,
	records []dto.TaskRecord,
	persistedSeq uint64,
) error {
	if store == nil {
		return nil
	}
	return store.Save(ctx, sessionID, dto.TaskStateSnapshot{
		Version:      dto.TaskStateVersion,
		PersistedSeq: persistedSeq,
		Records:      append([]dto.TaskRecord(nil), records...),
	})
}
