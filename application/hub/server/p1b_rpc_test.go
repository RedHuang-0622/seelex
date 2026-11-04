package server

import (
	"testing"
	"time"

	apphub "github.com/RedHuang-0622/seelex/application/hub"
	"github.com/RedHuang-0622/seelex/contract/dto"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
	protocol "github.com/RedHuang-0622/seelex/contract/protocol"
)

func TestP1BRoutesReachRegisteredHost(t *testing.T) {
	h := newHarness(t)
	const sessionID = "s-p1b-route"
	mustPut(t, h.index, contracthub.SessionEntry{SessionID: sessionID, State: contracthub.SessionStateDormant})
	driver := h.dialAndHello()
	host := h.dialAndHello()
	mustRegister(t, host, hostRun(sessionID, 0, fixedNow.Add(-time.Minute)))

	cases := []struct {
		method     string
		unitMethod string
		params     any
		result     any
	}{
		{
			method: contracthub.MethodAccountList, unitMethod: apphub.UnitMethodAccountList,
			params: contracthub.AccountRouteParams{SessionID: sessionID},
			result: contracthub.AccountListResult{Accounts: []protocol.AccountInfo{{
				Name: "agent-1", Provider: "test", Model: "model-1", APIKeySet: true,
			}}},
		},
		{
			method: contracthub.MethodAccountSelect, unitMethod: apphub.UnitMethodAccountSelect,
			params: contracthub.AccountRefParams{SessionID: sessionID, Name: "agent-1"},
			result: contracthub.AccountSelectResult{Name: "agent-1"},
		},
		{
			method: contracthub.MethodAccountBalance, unitMethod: apphub.UnitMethodAccountBalance,
			params: contracthub.AccountRefParams{SessionID: sessionID, Name: "agent-1"},
			result: dto.AccountBalance{Name: "agent-1", Available: true},
		},
		{
			method: contracthub.MethodWorkspaceRead, unitMethod: apphub.UnitMethodWorkspaceRead,
			params: contracthub.WorkspaceReadParams{
				SessionID: sessionID, Op: contracthub.WorkspaceReadOpRepos,
			},
			result: contracthub.WorkspaceReadResult{
				Repos: &dto.GitReposResult{Repos: []dto.GitRepoRef{{Rel: "."}}},
			},
		},
		{
			method: contracthub.MethodWorkspaceRead, unitMethod: apphub.UnitMethodWorkspaceRead,
			params: contracthub.WorkspaceReadParams{
				SessionID: sessionID, Op: contracthub.WorkspaceReadOpEnvs, ProjectID: "project-1",
			},
			result: contracthub.WorkspaceReadResult{DefaultEnvironment: "local"},
		},
		{
			method: contracthub.MethodWorkspaceRead, unitMethod: apphub.UnitMethodWorkspaceRead,
			params: contracthub.WorkspaceReadParams{
				SessionID: sessionID, Op: contracthub.WorkspaceReadOpTree, RelPath: "src", Depth: 1,
			},
			result: contracthub.WorkspaceReadResult{Tree: &dto.TreeListing{}},
		},
		{
			method: contracthub.MethodWorkspaceRead, unitMethod: apphub.UnitMethodWorkspaceRead,
			params: contracthub.WorkspaceReadParams{
				SessionID: sessionID, Op: contracthub.WorkspaceReadOpFile, RelPath: "README.md", Limit: 1024,
			},
			result: contracthub.WorkspaceReadResult{File: &dto.FileContent{Path: "README.md"}},
		},
		{
			method: contracthub.MethodWorkspaceRead, unitMethod: apphub.UnitMethodWorkspaceRead,
			params: contracthub.WorkspaceReadParams{
				SessionID: sessionID, Op: contracthub.WorkspaceReadOpDiff, Repo: ".",
				Diff: dto.WorkspaceDiffQuery{Targets: []dto.WorkspaceDiffTarget{{Path: "README.md"}}},
			},
			result: contracthub.WorkspaceReadResult{Diff: &dto.WorkspaceDiffResult{}},
		},
		{
			method: contracthub.MethodWorkspaceRead, unitMethod: apphub.UnitMethodWorkspaceRead,
			params: contracthub.WorkspaceReadParams{
				SessionID: sessionID, Op: contracthub.WorkspaceReadOpGitLog, Repo: ".", Limit: 20,
			},
			result: contracthub.WorkspaceReadResult{GitLog: &dto.GitLogResult{}},
		},
		{
			method: contracthub.MethodWorkspaceRead, unitMethod: apphub.UnitMethodWorkspaceRead,
			params: contracthub.WorkspaceReadParams{
				SessionID: sessionID, Op: contracthub.WorkspaceReadOpChanges, Repo: ".", Limit: 20,
			},
			result: contracthub.WorkspaceReadResult{Changes: &dto.WorkspaceChangesResult{}},
		},
		{
			method: contracthub.MethodWorkspaceRead, unitMethod: apphub.UnitMethodWorkspaceRead,
			params: contracthub.WorkspaceReadParams{
				SessionID: sessionID, Op: contracthub.WorkspaceReadOpCommit, Repo: ".", Hash: "abc", Limit: 20,
			},
			result: contracthub.WorkspaceReadResult{Commit: &dto.GitCommitDetail{}},
		},
	}
	for _, tc := range cases {
		seen := make(chan string, 1)
		go func(tc struct {
			method     string
			unitMethod string
			params     any
			result     any
		}) {
			frame, err := host.next(5 * time.Second)
			if err != nil {
				seen <- "read:" + err.Error()
				return
			}
			var invoke contracthub.HostInvokeParams
			_ = frame.DecodeParams(&invoke)
			seen <- invoke.Method
			resultFrame, resultErr := contracthub.NewResultFrame(frame.ID, tc.result)
			if resultErr == nil {
				_ = host.writer.WriteFrame(resultFrame)
			}
		}(tc)
		reply := driver.request(tc.method, tc.params)
		if reply.Failed() {
			t.Fatalf("%s rejected: %+v", tc.method, reply.Error)
		}
		if got := <-seen; got != tc.unitMethod {
			t.Fatalf("%s host.invoke method = %q, want %q", tc.method, got, tc.unitMethod)
		}
	}
}

func TestP1BWithoutHostIsExplicit(t *testing.T) {
	h := newHarness(t)
	driver := h.dialAndHello()
	for _, request := range []struct {
		method string
		params any
	}{
		{contracthub.MethodAccountList, contracthub.AccountRouteParams{SessionID: "s-absent"}},
		{contracthub.MethodWorkspaceRead, contracthub.WorkspaceReadParams{
			SessionID: "s-absent", Op: contracthub.WorkspaceReadOpEnvs,
		}},
	} {
		reply := driver.request(request.method, request.params)
		expectCode(t, reply, contracthub.ErrCodeHostUnreachable)
	}
}
