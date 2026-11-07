package task

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/RedHuang-0622/seelex/contract/dto"
	storelayout "github.com/RedHuang-0622/seelex/store/internal/layout"
)

func TestTaskStateLastSnapshotWinsAcrossMissingAndCorruptTail(t *testing.T) {
	store := New(storelayout.New(t.TempDir()))
	key := dto.SessionKey{ProjectID: "project-a", SessionID: "session-a"}
	if _, found, err := store.Load(context.Background(), key); err != nil || found {
		t.Fatalf("empty load = found:%v err:%v", found, err)
	}
	first := dto.TaskStateSnapshot{
		Version: dto.TaskStateVersion, Revision: 3, PersistedSeq: 7,
		Records: []dto.TaskRecord{{ID: "todo:1", Key: "a", Kind: "todo", Task: "first"}},
	}
	if err := store.Save(context.Background(), key, first); err != nil {
		t.Fatal(err)
	}
	second := dto.TaskStateSnapshot{
		Version: dto.TaskStateVersion, Revision: 5, PersistedSeq: 9,
		Records: []dto.TaskRecord{
			{ID: "todo:1", Key: "a", Kind: "todo", Task: "first", Status: dto.TaskDoing},
			{ID: "task:2", Key: "b", Kind: "task", Task: "second"},
		},
	}
	if err := store.Save(context.Background(), key, second); err != nil {
		t.Fatal(err)
	}
	file, err := os.OpenFile(store.path(key), os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = file.WriteString(`{"version":1,"revision":`)
	_ = file.Close()

	got, found, err := store.Load(context.Background(), key)
	if err != nil || !found {
		t.Fatalf("load = found:%v err:%v", found, err)
	}
	if got.Revision != 5 || got.PersistedSeq != 9 || len(got.Records) != 2 ||
		got.Records[0].Status != dto.TaskDoing {
		t.Fatalf("latest snapshot = %+v", got)
	}
}

func TestTaskStateScopesByProjectAndSession(t *testing.T) {
	root := t.TempDir()
	store := New(storelayout.New(root))
	a := dto.SessionKey{ProjectID: "p-a", SessionID: "same"}
	b := dto.SessionKey{ProjectID: "p-b", SessionID: "same"}
	if err := store.Save(context.Background(), a, dto.TaskStateSnapshot{
		Version: dto.TaskStateVersion, Revision: 1,
		Records: []dto.TaskRecord{{ID: "todo:a", Kind: "todo", Task: "A"}},
	}); err != nil {
		t.Fatal(err)
	}
	if err := store.Save(context.Background(), b, dto.TaskStateSnapshot{
		Version: dto.TaskStateVersion, Revision: 2,
		Records: []dto.TaskRecord{{ID: "todo:b", Kind: "todo", Task: "B"}},
	}); err != nil {
		t.Fatal(err)
	}
	loadedA, _, err := store.Load(context.Background(), a)
	if err != nil || loadedA.Records[0].Task != "A" {
		t.Fatalf("A = %+v, %v", loadedA, err)
	}
	loadedB, _, err := store.Load(context.Background(), b)
	if err != nil || loadedB.Records[0].Task != "B" {
		t.Fatalf("B = %+v, %v", loadedB, err)
	}
	if filepath.Dir(store.path(a)) == filepath.Dir(store.path(b)) {
		t.Fatal("different projects must not share one session task directory")
	}
}
