package server

import (
	"context"
	"testing"
	"time"

	apphub "github.com/RedHuang-0622/seelex/application/hub"
	"github.com/RedHuang-0622/seelex/contract/dto"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
	protocol "github.com/RedHuang-0622/seelex/contract/protocol"
	"github.com/RedHuang-0622/seelex/internal/host/workspaceadapter"
	storeworkspace "github.com/RedHuang-0622/seelex/store/workspace"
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
		wantMethods := []string{tc.unitMethod}
		if tc.method == contracthub.MethodAccountSelect {
			wantMethods = append(wantMethods, apphub.UnitMethodSettingsApply)
		}
		seen := make(chan string, len(wantMethods))
		go func(tc struct {
			method     string
			unitMethod string
			params     any
			result     any
		}) {
			for index := 0; index < len(wantMethods); index++ {
				frame, err := host.next(5 * time.Second)
				if err != nil {
					seen <- "read:" + err.Error()
					return
				}
				var invoke contracthub.HostInvokeParams
				_ = frame.DecodeParams(&invoke)
				seen <- invoke.Method
				result := tc.result
				if invoke.Method == apphub.UnitMethodSettingsApply {
					result = dto.SettingsSnapshot{Version: 1}
				}
				resultFrame, resultErr := contracthub.NewResultFrame(frame.ID, result)
				if resultErr == nil {
					_ = host.writer.WriteFrame(resultFrame)
				}
			}
		}(tc)
		reply := driver.request(tc.method, tc.params)
		if reply.Failed() {
			t.Fatalf("%s rejected: %+v", tc.method, reply.Error)
		}
		for _, want := range wantMethods {
			if got := <-seen; got != want {
				t.Fatalf("%s host.invoke method = %q, want %q", tc.method, got, want)
			}
		}
	}
}

func TestP1BWithoutHostIsExplicit(t *testing.T) {
	h := newHarness(t)
	// 会话先入索引：判据是"会话存在但没活宿主"（不存在走 SESSION_NOT_FOUND）。
	mustPut(t, h.index, contracthub.SessionEntry{SessionID: "s-absent", State: contracthub.SessionStateDormant})
	driver := h.dialAndHello()
	for _, request := range []struct {
		method string
		params any
	}{
		{contracthub.MethodAccountList, contracthub.AccountRouteParams{SessionID: "s-absent"}},
		{contracthub.MethodWorkspaceRead, contracthub.WorkspaceReadParams{
			SessionID: "s-absent", Op: contracthub.WorkspaceReadOpRepos,
		}},
	} {
		reply := driver.request(request.method, request.params)
		expectCode(t, reply, contracthub.ErrCodeHostUnreachable)
	}
}

// workspaceCatalogBinder 是 WorkspaceBinder **加上**板侧 catalog 读面的替身。
//
// 两个面挂在同一份**真实**绑定表（store/workspace.Repo）上：判据要拿板自己的
// 权威读数（Repo.List()/AllBindings()）跟线上回执逐项比对，替身自己编数据就什么
// 都证明不了。投影走生产同一份 internal/host/workspaceadapter（boot/hubapp 的
// hubWorkspaceBinder.WorkspaceCatalog 用的就是它），不在这里另写一套转换。
type workspaceCatalogBinder struct {
	repo *storeworkspace.Repo
}

func (b workspaceCatalogBinder) BindSessionWorkspace(_ context.Context, sessionID, workspaceID string) error {
	return b.repo.BindSession(sessionID, workspaceID)
}

func (b workspaceCatalogBinder) SessionWorkspace(_ context.Context, sessionID string) (string, bool) {
	workspace, ok := b.repo.SessionWorkspace(sessionID)
	if !ok {
		return "", false
	}
	return workspace.ID, true
}

func (b workspaceCatalogBinder) WorkspaceCatalog() ([]protocol.WorkspaceInfo, map[string]string, error) {
	if err := b.repo.Refresh(); err != nil {
		return nil, nil, err
	}
	return workspaceadapter.Port{Repo: b.repo}.List(), b.repo.AllBindings(), nil
}

// TestWorkspaceCatalogReadIsAnsweredByBoardWithoutWaking —— `workspace.read(op=catalog)`
// 由板自己答：**不触达 invokeOwner/Wake**（宿主不被唤醒），且回执与工作区绑定表的
// 权威读数（Repo.List()/AllBindings()）一致。
//
// 为什么这条不能走宿主：catalog 读的是板侧持久事实（项目清单 + 会话→工作区绑定表），
// 走 host.invoke 就要过激活闸门（ensureHostForInvoke → Wake），给没驻留的会话凭空
// 拉起一个 sessiond。GUI 冷启动首帧的快照就读这一份——要求唤醒宿主等于承认
// 「首帧必须有分组依据」（否则整屏会话落进「未关联会话」）与「首帧不得拉起空闲
// sessiond」（P0-3，gui/README.md）二选一。
//
// 用例表里两个会话都要过一遍：已绑定的（回执必须带上绑定与 CurrentWorkspace）与
// 根本没入索引的（板侧作答，同样不唤醒、不回 HOST_UNREACHABLE）。
func TestWorkspaceCatalogReadIsAnsweredByBoardWithoutWaking(t *testing.T) {
	repo, err := storeworkspace.NewRepoWithStore(t.TempDir())
	if err != nil {
		t.Fatalf("NewRepoWithStore: %v", err)
	}
	bound, err := repo.Create("项目 A", t.TempDir(), "")
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if _, err := repo.Create("项目 B", t.TempDir(), ""); err != nil {
		t.Fatalf("Create(第二个): %v", err)
	}
	if err := repo.BindSession("s-bound", bound.ID); err != nil {
		t.Fatalf("BindSession: %v", err)
	}
	launcher := &fakeLauncher{}
	index := apphub.NewMemoryIndex()
	h := newHarnessWithOptions(t, Options{
		Index:           index,
		Leases:          apphub.NewMemoryLeases(),
		WorkspaceBinder: workspaceCatalogBinder{repo: repo},
		// 真切到宿主路由时别让判据卡满默认 20s：唤醒闸门会在 WakeTimeout 后以
		// HOST_UNREACHABLE 收场，那正是"不该走到这里"的信号。
		Launcher:    launcher,
		WakeTimeout: 200 * time.Millisecond,
		Now:         func() time.Time { return fixedNow },
	})
	mustPut(t, h.index, contracthub.SessionEntry{SessionID: "s-bound", State: contracthub.SessionStateDormant})
	driver := h.dialAndHello()

	for _, tc := range []struct {
		name       string
		sessionID  string
		wantBound  string
		wantCurrWS string
	}{
		{name: "已绑定工作区的休眠会话", sessionID: "s-bound", wantBound: bound.ID, wantCurrWS: bound.ID},
		{name: "未绑定且未入索引的会话", sessionID: "s-unbound", wantBound: "", wantCurrWS: ""},
	} {
		reply := driver.request(contracthub.MethodWorkspaceRead, contracthub.WorkspaceReadParams{
			SessionID: tc.sessionID, Op: contracthub.WorkspaceReadOpCatalog,
		})
		if reply.Failed() {
			t.Fatalf("%s: workspace.read(catalog) 被拒：%+v", tc.name, reply.Error)
		}
		result := decodeResult[contracthub.WorkspaceReadResult](t, reply)

		all := repo.List()
		if len(result.Workspaces) != len(all) {
			t.Fatalf("%s: 回执工作区数 %d，绑定表权威读数 %d：%+v", tc.name, len(result.Workspaces), len(all), result.Workspaces)
		}
		for position, want := range all {
			got := result.Workspaces[position]
			if got.ID != want.ID || got.RootPath != want.RootPath {
				t.Fatalf("%s: 回执工作区[%d] = %+v，权威读数 %+v", tc.name, position, got, want)
			}
		}
		bindings := repo.AllBindings()
		if len(result.SessionWorkspaces) != len(bindings) {
			t.Fatalf("%s: 回执绑定数 %d，绑定表权威读数 %d：%+v", tc.name, len(result.SessionWorkspaces), len(bindings), result.SessionWorkspaces)
		}
		for sessionID, want := range bindings {
			if got := result.SessionWorkspaces[sessionID]; got != want {
				t.Fatalf("%s: 回执 session_workspaces[%s] = %q，权威读数 %q", tc.name, sessionID, got, want)
			}
		}
		if tc.wantBound != "" {
			if got := result.SessionWorkspaces[tc.sessionID]; got != tc.wantBound {
				t.Fatalf("%s: 本会话绑定 %q，期望 %q", tc.name, got, tc.wantBound)
			}
			if result.CurrentWorkspace == nil || result.CurrentWorkspace.ID != tc.wantCurrWS {
				t.Fatalf("%s: current_workspace = %+v，期望 %q", tc.name, result.CurrentWorkspace, tc.wantCurrWS)
			}
		} else if result.CurrentWorkspace != nil {
			t.Fatalf("%s: 未绑定会话不该有 current_workspace：%+v", tc.name, result.CurrentWorkspace)
		}
		if launches := launcher.launches.Load(); launches != 0 {
			t.Fatalf("%s: 板侧 catalog 读唤醒了宿主（Launcher 被调用 %d 次）——P0-3 破", tc.name, launches)
		}
	}
}
