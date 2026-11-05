package workspaceadapter

import (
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
