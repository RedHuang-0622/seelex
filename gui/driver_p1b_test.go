package gui

import (
	"context"
	"testing"

	"github.com/RedHuang-0622/seelex/contract/dto"
	protocol "github.com/RedHuang-0622/seelex/contract/protocol"
)

type p1bActionsFake struct {
	accountSession   string
	workspaceSession string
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
