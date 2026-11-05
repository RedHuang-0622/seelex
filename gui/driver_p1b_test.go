package gui

import (
	"context"
	"testing"

	"github.com/RedHuang-0622/seelex/contract/dto"
	protocol "github.com/RedHuang-0622/seelex/contract/protocol"
	"github.com/RedHuang-0622/seelex/driver/port"
)

type p1bActionsFake struct {
	accountSession   string
	workspaceSession string
	catalog          port.WorkspaceCatalogSnapshot
}

func (f *p1bActionsFake) ListAccountsFor(_ context.Context, sessionID string) ([]protocol.AccountInfo, error) {
	f.accountSession = sessionID
	return []protocol.AccountInfo{{Name: "agent-1"}}, nil
}

func (f *p1bActionsFake) AccountBalanceFor(_ context.Context, sessionID, name string) (dto.AccountBalance, error) {
	f.accountSession = sessionID
	return dto.AccountBalance{Name: name}, nil
}

func (f *p1bActionsFake) SelectAccountFor(_ context.Context, sessionID, name string) error {
	f.accountSession = sessionID
	return nil
}

func (f *p1bActionsFake) WorkspaceEnvironmentsFor(context.Context, string, string) ([]protocol.WorkspaceEnvironmentInfo, string, error) {
	return nil, "", nil
}

func (f *p1bActionsFake) WorkspaceCatalogFor(_ context.Context, sessionID string) (port.WorkspaceCatalogSnapshot, error) {
	f.workspaceSession = sessionID
	return f.catalog, nil
}

func (f *p1bActionsFake) WorkspaceGitReposFor(_ context.Context, sessionID string) (dto.GitReposResult, error) {
	f.workspaceSession = sessionID
	return dto.GitReposResult{}, nil
}

func (f *p1bActionsFake) GitLogFor(context.Context, string, string, int) (dto.GitLogResult, error) {
	return dto.GitLogResult{}, nil
}

func (f *p1bActionsFake) WorkspaceChangesFor(context.Context, string, string, int) (dto.WorkspaceChangesResult, error) {
	return dto.WorkspaceChangesResult{}, nil
}

func (f *p1bActionsFake) WorkspaceDiffFor(context.Context, string, string, dto.WorkspaceDiffQuery) (dto.WorkspaceDiffResult, error) {
	return dto.WorkspaceDiffResult{}, nil
}

func (f *p1bActionsFake) WorkspaceCommitDetailFor(context.Context, string, string, string, int) (dto.GitCommitDetail, error) {
	return dto.GitCommitDetail{}, nil
}

func (f *p1bActionsFake) WorkspaceCommitFileContentFor(context.Context, string, string, string, string, int64) (dto.FileContent, error) {
	return dto.FileContent{}, nil
}

func TestDriverP1BReadsUseCurrentViewSession(t *testing.T) {
	fake := &p1bActionsFake{}
	deps, view := DriverDependencies(DriverPortSet{
		AccountViewActions:   fake,
		WorkspaceReadActions: fake,
	}, DriverOptions{InitialSessionID: "s-view"})

	if _, err := deps.Accounts.AccountBalance(context.Background(), "agent-1"); err != nil {
		t.Fatalf("AccountBalance: %v", err)
	}
	if _, err := deps.WorkspaceCatalog.WorkspaceGitRepos(context.Background()); err != nil {
		t.Fatalf("WorkspaceGitRepos: %v", err)
	}
	if fake.accountSession != "s-view" || fake.workspaceSession != "s-view" {
		t.Fatalf("session routing account=%q workspace=%q, want s-view", fake.accountSession, fake.workspaceSession)
	}

	view.Select("s-next")
	if _, err := deps.Accounts.AccountBalance(context.Background(), "agent-1"); err != nil {
		t.Fatalf("AccountBalance after select: %v", err)
	}
	if _, err := deps.WorkspaceCatalog.WorkspaceGitRepos(context.Background()); err != nil {
		t.Fatalf("WorkspaceGitRepos after select: %v", err)
	}
	if fake.accountSession != "s-next" || fake.workspaceSession != "s-next" {
		t.Fatalf("session routing after select account=%q workspace=%q, want s-next",
			fake.accountSession, fake.workspaceSession)
	}
}

func TestDriverSnapshotCarriesWorkspaceCatalog(t *testing.T) {
	workspace := protocol.WorkspaceInfo{ID: "ws-a", Name: "A", RootPath: `C:\ws-a`}
	fake := &p1bActionsFake{catalog: port.WorkspaceCatalogSnapshot{
		Workspaces:        []protocol.WorkspaceInfo{workspace},
		SessionWorkspaces: map[string]string{"s-view": "ws-a"},
		CurrentWorkspace:  &workspace,
	}}
	reads := &stubReads{}
	catalog := &stubCatalog{summaries: []port.SessionSummary{{SessionID: "s-view", Title: "view"}}}
	deps, _ := DriverDependencies(DriverPortSet{
		Catalog: catalog, Reads: reads, WorkspaceReadActions: fake,
	}, DriverOptions{InitialSessionID: "s-view"})
	snapshot, err := deps.ViewSnapshot.Snapshot(context.Background())
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(snapshot.Workspaces) != 1 || snapshot.Workspaces[0].ID != "ws-a" ||
		snapshot.SessionWorkspaces["s-view"] != "ws-a" ||
		snapshot.CurrentWorkspace == nil || snapshot.CurrentWorkspace.ID != "ws-a" {
		t.Fatalf("workspace projection = %+v", snapshot)
	}
}
