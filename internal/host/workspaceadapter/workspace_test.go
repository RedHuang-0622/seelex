package workspaceadapter

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/RedHuang-0622/seelex/store/workspace"
)

func TestPortRefreshSeesBindingsWrittenByAnotherProcess(t *testing.T) {
	root := t.TempDir()
	readerRepo, err := workspace.NewRepoWithStore(root)
	if err != nil {
		t.Fatal(err)
	}
	writerRepo, err := workspace.NewRepoWithStore(root)
	if err != nil {
		t.Fatal(err)
	}
	item, err := writerRepo.Create("ws-a", t.TempDir(), "")
	if err != nil {
		t.Fatal(err)
	}
	port := Port{Repo: readerRepo}
	refresher, ok := interface{}(port).(interface{ Refresh() error })
	if !ok {
		t.Fatal("workspace adapter hides Repo.Refresh from projection consumers")
	}

	writerRepo.BindSession("fork-child", item.ID)
	if err := refresher.Refresh(); err != nil {
		t.Fatal(err)
	}
	bound, ok := port.SessionWorkspace("fork-child")
	if !ok || bound.ID != item.ID {
		t.Fatalf("binding after refresh = %+v/%v, want %s", bound, ok, item.ID)
	}
}

func TestPortPreservesCustomWorkspaceName(t *testing.T) {
	dataRoot := t.TempDir()
	repo, err := workspace.NewRepoWithStore(dataRoot)
	if err != nil {
		t.Fatal(err)
	}
	port := Port{Repo: repo}
	const customName = "cli__cli-10043"
	rootPath := t.TempDir()

	created, err := port.Create(customName, rootPath, "")
	if err != nil {
		t.Fatal(err)
	}
	if created.Name != customName {
		t.Fatalf("Create name = %q, want %q", created.Name, customName)
	}

	got, err := port.Get(created.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Name != customName {
		t.Fatalf("Get name = %q, want %q", got.Name, customName)
	}

	list := port.List()
	if len(list) != 1 || list[0].ID != created.ID || list[0].Name != customName {
		t.Fatalf("List = %+v, want single item with name %q", list, customName)
	}

	if err := port.BindSession("sess-custom", created.ID); err != nil {
		t.Fatal(err)
	}
	bound, ok := port.SessionWorkspace("sess-custom")
	if !ok || bound.Name != customName {
		t.Fatalf("SessionWorkspace = %+v/%v, want name %q", bound, ok, customName)
	}
}

func TestPortFallsBackToRootBasenameWhenWorkspaceNameEmpty(t *testing.T) {
	dataRoot := t.TempDir()
	rootPath := t.TempDir()
	wantBase := filepath.Base(rootPath)
	snap := map[string]any{
		"workspaces": map[string]workspace.Info{
			"ws-empty": {ID: "ws-empty", Name: "", RootPath: rootPath},
			"ws-blank": {ID: "ws-blank", Name: "   ", RootPath: rootPath},
		},
		"bindings": map[string]string{"sess-empty": "ws-empty"},
	}
	data, err := json.MarshalIndent(snap, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dataRoot, "workspace_index.json"), data, 0644); err != nil {
		t.Fatal(err)
	}
	repo, err := workspace.NewRepoWithStore(dataRoot)
	if err != nil {
		t.Fatal(err)
	}
	port := Port{Repo: repo}

	for _, id := range []string{"ws-empty", "ws-blank"} {
		got, err := port.Get(id)
		if err != nil {
			t.Fatal(err)
		}
		if got.Name != wantBase {
			t.Fatalf("Get(%s).Name = %q, want root basename %q", id, got.Name, wantBase)
		}
	}
	for _, item := range port.List() {
		if item.Name != wantBase {
			t.Fatalf("List item %s name = %q, want root basename %q", item.ID, item.Name, wantBase)
		}
	}
	bound, ok := port.SessionWorkspace("sess-empty")
	if !ok || bound.Name != wantBase {
		t.Fatalf("SessionWorkspace = %+v/%v, want root basename %q", bound, ok, wantBase)
	}
}
