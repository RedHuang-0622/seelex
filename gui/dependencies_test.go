package gui

// dependencies_test.go — GUI 装配面的测试替身（M3，宽门面退场）。
//
// 一个端口一个 fake：每个替身只声明该端口自己的 owner 方法名，并把观察值记到共享的
// 记录器（`fakeApplication`）上。这样端口形状一旦漂移（方法名/签名与 owner 不一致），
// 替身就不再满足端口，测试包直接编译失败——与生产装配表的"字段赋值即编译期结构断言"
// 是同一道门禁。
//
// 为什么不是"一个全能 fake 塞进 App"：那会让端口退化成一个可以随便塞东西的抽屉，
// 迁移完成的组又能悄悄回到宽门面上；逐端口填字段时，缺哪个替身是本文件一眼可见的。

import (
	"context"
	adminapp "github.com/RedHuang-0622/seelex/application/admin"
	schedulerapp "github.com/RedHuang-0622/seelex/application/admin/scheduler"
	"github.com/RedHuang-0622/seelex/application/conversation"
	execution "github.com/RedHuang-0622/seelex/application/execution"
	toolrecord "github.com/RedHuang-0622/seelex/application/execution/toolrecord"
	historyapp "github.com/RedHuang-0622/seelex/application/history"
	inputapp "github.com/RedHuang-0622/seelex/application/input"
	"github.com/RedHuang-0622/seelex/application/lifecycle"
	observability "github.com/RedHuang-0622/seelex/application/observability"
	"github.com/RedHuang-0622/seelex/application/policy"
	promptapp "github.com/RedHuang-0622/seelex/application/prompt"
	"github.com/RedHuang-0622/seelex/application/session"
	"github.com/RedHuang-0622/seelex/application/session/query"
	view_state "github.com/RedHuang-0622/seelex/application/session/viewstate"
	workspaceapp "github.com/RedHuang-0622/seelex/application/workspace"
	workspaceswitch "github.com/RedHuang-0622/seelex/application/workspace/switch"
	"github.com/RedHuang-0622/seelex/contract"
	model "github.com/RedHuang-0622/seelex/contract/protocol"
	"strings"

	"github.com/RedHuang-0622/seelex/application"
	assembly "github.com/RedHuang-0622/seelex/application/assembly"
	"github.com/RedHuang-0622/seelex/contract/dto"
)

// frontendDependencies 把一条真实流水线的 owner 绑成 GUI 依赖表，供打穿真实实现
// 的用例使用。
//
// 为什么不复用 wiring/bootstrap 的那张表：生产装配表所在的包 import 了 gui，
// 内部测试包（package gui）再反向 import 它就成环。这里逐字段绑定的是同一份真实
// owner（不是替身、不是适配器），端口形状漂移时同样编译失败。
func frontendDependencies(service *assembly.Service) Dependencies {
	components := assembly.ComponentsFor(service)
	return Dependencies{
		Accounts: testMonoAccounts{owner: components.Admin.Account},
		// 生产装配在 boot 里有形状适配器（owner 不读 ctx、契约面带 ctx，见 boot/mono_policy_adapter.go）。
		// 测试包不能 import boot（会成环），所以这里放一份**同构的测试内适配器**——它存在本身
		// 就说明"owner 与契约面形状不同"，这是 D20 的代价，不是可以藏起来的细节。
		Switches:         testMonoSwitches{owner: components.Policy.Switch},
		RoleSettings:     testMonoRoleSettings{owner: components.Policy.Role},
		Completion:       testMonoCompletion{owner: components.Conversation.Completion},
		History:          testMonoHistory{owner: components.Conversation.History},
		ViewSnapshot:     testMonoViewSnapshot{owner: components.Session.Snapshot},
		Observations:     newCoordinatorObservations(components.Session.View),
		SessionCatalog:   testMonoCatalog{owner: components.Session.Query},
		Draft:            testMonoDraft{owner: components.Session.DraftEntry},
		Resume:           testMonoResume{owner: components.Session.Resume},
		Fork:             testMonoFork{owner: components.Session.Fork},
		Delete:           testMonoDelete{owner: components.Session.Delete},
		Archive:          testMonoArchive{owner: components.Session.Archive},
		Meta:             testMonoMeta{owner: components.Session.Meta},
		SessionSubmit:    components.Session.Submit,
		Submission:       components.Conversation.Submission,
		Turn:             testMonoTurnControl{owner: components.Runtime.Lifecycle},
		Interaction:      components.Session.Interaction,
		Prompts:          testMonoPrompts{owner: components.Conversation.PromptStack},
		Perf:             testMonoPerfReader{owner: components.Admin.Perf},
		MessageEdit:      components.Conversation.EditFork,
		Queue:            testMonoQueue{owner: components.Conversation.Queue},
		Conversation:     components.Conversation.Unified,
		HistorySearch:    components.Conversation.HistorySearch,
		References:       components.Conversation.Reference,
		WorkspaceCatalog: testMonoWorkspaceCatalog{owner: components.Workspace.Projects},
		WorkspaceActions: testMonoWorkspaceActions{owner: components.Workspace.Switch},
		// Composer：图片附件面在引擎里（媒体域），测试流水线没有引擎实例，
		// 这里绑一个只记录调用的替身（真实链路见 media / bridge 的用例）。
		Composer:     &fakeComposerMedia{},
		Schedules:    testMonoScheduledTasks{owner: components.Runtime.Scheduler},
		WorkItems:    testMonoWorkItems{owner: components.Execution.WorkItem},
		Subagents:    testMonoSubagentInspector{owner: components.Execution.Subagent},
		RoleSessions: testMonoRoleSessionReader{owner: components.Policy.RoleSessions},
		ToolRecords:  testMonoToolRecords{owner: components.Execution.ToolRecords},
		SessionSSH:   components.Session.SSH,
	}
}

// deps 装配本记录器提供的全部端口。某个用例要驱动变体替身时，在自己的类型上
// 重新声明 deps() 覆盖对应字段（凭 Shadowing 生效，不是加一个"全能"字段）。
func (fake *fakeApplication) deps() Dependencies {
	return Dependencies{
		Accounts:         fake,
		Switches:         fake,
		Goals:            fake,
		RoleSettings:     &fakeRoleSettings{},
		Completion:       fake,
		History:          fake,
		ViewSnapshot:     fake,
		Observations:     newHubObservations(fake.hub),
		SessionCatalog:   fake,
		Draft:            fake,
		Resume:           fake,
		Fork:             fake,
		Delete:           fake,
		Archive:          fake,
		Meta:             fake,
		SessionSubmit:    fake,
		Submission:       fake,
		Turn:             fake,
		Interaction:      fake,
		Prompts:          fake,
		Perf:             fake,
		Queue:            fake,
		Conversation:     fake,
		HistorySearch:    fake,
		References:       fakeReferences{recorder: fake},
		WorkspaceCatalog: fake,
		WorkspaceActions: fake,
		Composer:         &fakeComposerMedia{recorder: fake},
		Schedules:        fake,
		WorkItems:        fake,
		Subagents:        fake,
		RoleSessions:     fake,
		ToolRecords:      fake,
		SessionSSH:       fake,
	}
}

// ── S1：账号与权限档位 ──────────────────────────────────────────────────

// fakeAccounts 是 Accounts 端口的替身（owner：admin.AccountApplication）。
type fakeAccounts struct{ recorder *fakeApplication }

func (fake fakeAccounts) AddAccount(ctx context.Context, draft application.AccountDraft) (application.AccountAddResult, error) {
	return fake.recorder.AddAccount(ctx, draft)
}

func (fake fakeAccounts) AccountDetails(ctx context.Context, name string) (application.AccountDetails, error) {
	return fake.recorder.AccountDetails(ctx, name)
}

func (fake fakeAccounts) UpdateAccount(ctx context.Context, update application.AccountUpdate) (application.AccountDetails, error) {
	return fake.recorder.UpdateAccount(ctx, update)
}

func (fake fakeAccounts) DeleteAccount(ctx context.Context, name string) (application.AccountDetails, error) {
	return fake.recorder.DeleteAccount(ctx, name)
}

func (fake fakeAccounts) AccountBalance(ctx context.Context, name string) (application.AccountBalance, error) {
	return fake.recorder.AccountBalance(ctx, name)
}

func (fake fakeAccounts) SelectAccount(ctx context.Context, name string) error {
	return fake.recorder.SelectAccount(ctx, name)
}

func (fake fakeAccounts) SetAccountWindow(ctx context.Context, name string, window int) (int, error) {
	return fake.recorder.SetAccountWindow(ctx, name, window)
}

// fakeSwitches 是 Switches 端口的替身（owner：policy.SwitchApplication）。
type fakeSwitches struct{ recorder *fakeApplication }

func (fake fakeSwitches) SetFullAccess(ctx context.Context, on bool) (bool, error) {
	return fake.recorder.SetFullAccess(ctx, on)
}

func (fake fakeSwitches) SetPermissionTier(ctx context.Context, tier string) (string, error) {
	return fake.recorder.SetPermissionTier(ctx, tier)
}

func (fake fakeSwitches) SwitchEffort(ctx context.Context, level string) error {
	return fake.recorder.SwitchEffort(ctx, level)
}

func (fake fakeSwitches) SetReasoningEffort(ctx context.Context, effort string) error {
	return fake.recorder.SetReasoningEffort(ctx, effort)
}

func (fake fakeSwitches) SetLoopLimit(ctx context.Context, limit int) error {
	return fake.recorder.SetLoopLimit(ctx, limit)
}

func (fake fakeSwitches) SetSessionReleaseWindow(ctx context.Context, window int) (int, error) {
	return fake.recorder.SetSessionReleaseWindow(ctx, window)
}

func (fake fakeSwitches) SessionReleaseWindow(ctx context.Context) int {
	return fake.recorder.SessionReleaseWindow(ctx)
}

func (fake fakeSwitches) SwitchPlugin(ctx context.Context, name string) error {
	return fake.recorder.SwitchPlugin(ctx, name)
}

// fakeRoleSettings 是 RoleSettings 端口的替身（owner：policy.RoleApplication）。
//
// 它自带状态而不转发到记录器：权限面板的用例问的是"写进去之后读回来的是什么"，
// 那份状态属于角色设置面本身，与宽门面上记录的调用轨迹是两回事。
type fakeRoleSettings struct {
	account      string
	inherit      bool
	userSpace    []string
	defaultSpace []string
}

func (fake *fakeRoleSettings) RolePermissionVector(_ context.Context, _, _ string) ([]string, error) {
	return []string{}, nil
}

func (fake *fakeRoleSettings) SetRolePermissionVector(_ context.Context, _, _ string, _ []string) error {
	return nil
}

func (fake *fakeRoleSettings) RoleDefaultVector(_ context.Context, _, _ string) ([]string, bool, error) {
	return []string{}, false, nil
}

func (fake *fakeRoleSettings) SetRoleDefaultVector(_ context.Context, _, _ string, _ []string) error {
	return nil
}

func (fake *fakeRoleSettings) RoleAccount(_ context.Context, _, _ string) (string, bool, error) {
	return fake.account, fake.account != "", nil
}

func (fake *fakeRoleSettings) SetRoleAccount(_ context.Context, _, _, account string) error {
	fake.account = account
	return nil
}

func (fake *fakeRoleSettings) RoleInheritMainAgent(_ context.Context, _, _ string) (bool, error) {
	return fake.inherit, nil
}

func (fake *fakeRoleSettings) SetRoleInheritMainAgent(_ context.Context, _, _ string, inherit bool) error {
	fake.inherit = inherit
	return nil
}

func (fake *fakeRoleSettings) RoleSSHUserSpaces(_ context.Context, _, _ string) ([]string, error) {
	return append([]string{}, fake.userSpace...), nil
}

func (fake *fakeRoleSettings) RoleDefaultSSHUserSpaces(_ context.Context, _, _ string) ([]string, error) {
	return append([]string{}, fake.defaultSpace...), nil
}

func (fake *fakeRoleSettings) SetRoleSSHUserSpaces(_ context.Context, _, _ string, paths []string) error {
	fake.defaultSpace = append([]string{}, paths...)
	fake.userSpace = append([]string{}, paths...)
	return nil
}

func (fake *fakeRoleSettings) SetRoleSessionSSHUserSpaces(_ context.Context, _, _ string, paths []string) error {
	fake.userSpace = append([]string{}, paths...)
	return nil
}

// fakeCompletion 是 Completion 端口的替身（owner：input.Application）。
type fakeCompletion struct{ recorder *fakeApplication }

func (fake fakeCompletion) Suggestions(ctx context.Context, value string) ([]application.Suggestion, error) {
	return fake.recorder.Suggestions(ctx, value)
}

// fakeHistory 是 History 端口的替身（owner：history.Application）。
type fakeHistory struct{ recorder *fakeApplication }

func (fake fakeHistory) LoadMoreHistory(ctx context.Context, limit int) error {
	return fake.recorder.LoadMoreHistory(ctx, limit)
}

func (fake fakeHistory) LoadLatestHistory(ctx context.Context) error {
	return fake.recorder.LoadLatestHistory(ctx)
}

// fakeReferences 把工具结果读面的无 ctx owner 形状接到共享记录器。
type fakeReferences struct{ recorder *fakeApplication }

func (fake fakeReferences) ToolResultContent(_ context.Context, resultRef string, offset, limit int) (application.ToolResultPage, error) {
	return fake.recorder.ToolResultContent(context.Background(), resultRef, offset, limit)
}

// ── S3：视图快照与事件订阅 ──────────────────────────────────────────────

// fakeViewSnapshot 是 ViewSnapshot 端口的替身（owner：viewstate 的 SnapshotApplication）。
type fakeViewSnapshot struct{ recorder *fakeApplication }

func (fake fakeViewSnapshot) Snapshot(ctx context.Context) (application.Snapshot, error) {
	return fake.recorder.Snapshot(ctx)
}

// ── 输入框图片附件（owner：backend/tool/io/media 的 SessionMedia）──────────────

// fakeComposerMedia 是 ComposerMedia 端口的替身：只记录"桥面把什么交给了媒体面"。
// 落盘/入队/归属的判据属于媒体域自己的用例（backend/tool/io/media/user_image_test.go），
// 这里钉的是桥面这一段：参数不改写、base64 解码正确、错误原样冒出来。
type fakeComposerMedia struct {
	recorder  *fakeApplication
	attached  []dto.ComposerImageRequest
	openCalls []string
	// resolveCalls / readCalls 记录"提交解析"与"缩略图读回"两条只读调用
	// （入参是 `会话|...` 形态，断言归属没有被串成别的会话）。
	resolveCalls []string
	readCalls    []string
	attachErr    error
	openErr      error
	openPath     string
	resolveErr   error
	readErr      error
}

func (fake *fakeComposerMedia) AttachUserImage(_ context.Context, request dto.ComposerImageRequest) (dto.ComposerImage, error) {
	fake.attached = append(fake.attached, request)
	if fake.attachErr != nil {
		return dto.ComposerImage{}, fake.attachErr
	}
	return dto.ComposerImage{
		Ref: "media:stub", Name: request.Name, MimeType: request.MimeType,
		Bytes: len(request.Data), Width: request.Width, Height: request.Height,
	}, nil
}

func (fake *fakeComposerMedia) MediaFilePath(_ context.Context, sessionID, ref string) (string, error) {
	fake.openCalls = append(fake.openCalls, sessionID+"|"+ref)
	if fake.openErr != nil {
		return "", fake.openErr
	}
	return fake.openPath, nil
}

// ResolveUserImages 把 ref 桩成固定的展示元数据；resolveErr 用来钉"解析失败
// 不提交"这条判据。
func (fake *fakeComposerMedia) ResolveUserImages(_ context.Context, sessionID string, refs []string) ([]dto.ComposerImage, error) {
	fake.resolveCalls = append(fake.resolveCalls, sessionID+"|"+strings.Join(refs, ","))
	if fake.resolveErr != nil {
		return nil, fake.resolveErr
	}
	images := make([]dto.ComposerImage, 0, len(refs))
	for _, ref := range refs {
		images = append(images, dto.ComposerImage{Ref: ref, Name: ref + ".png", MimeType: "image/png", Bytes: 7})
	}
	return images, nil
}

// ReadUserImage 桩回缩略图字节（真实实现按会话媒体分区读盘）。
func (fake *fakeComposerMedia) ReadUserImage(_ context.Context, sessionID, ref string) (dto.ComposerImageData, error) {
	fake.readCalls = append(fake.readCalls, sessionID+"|"+ref)
	if fake.readErr != nil {
		return dto.ComposerImageData{}, fake.readErr
	}
	return dto.ComposerImageData{Ref: ref, MimeType: "image/png", Bytes: 7, DataBase64: "cG5nLWJ5dGVz"}, nil
}

// testMonoSwitches 是 `boot/monoPolicySwitches` 的测试内同构体（形状对齐、零判据）。
type testMonoSwitches struct{ owner *policy.SwitchApplication }

func (adapter testMonoSwitches) SetFullAccess(_ context.Context, on bool) (bool, error) {
	return adapter.owner.SetFullAccess(on)
}
func (adapter testMonoSwitches) SetPermissionTier(_ context.Context, tier string) (string, error) {
	return adapter.owner.SetPermissionTier(tier)
}
func (adapter testMonoSwitches) SwitchEffort(_ context.Context, level string) error {
	return adapter.owner.SwitchEffort(level)
}
func (adapter testMonoSwitches) SetReasoningEffort(_ context.Context, effort string) error {
	return adapter.owner.SetReasoningEffort(effort)
}
func (adapter testMonoSwitches) SetLoopLimit(_ context.Context, limit int) error {
	return adapter.owner.SetLoopLimit(limit)
}
func (adapter testMonoSwitches) SetSessionReleaseWindow(_ context.Context, window int) (int, error) {
	return adapter.owner.SetSessionReleaseWindow(window)
}
func (adapter testMonoSwitches) SessionReleaseWindow(_ context.Context) int {
	return adapter.owner.SessionReleaseWindow()
}
func (adapter testMonoSwitches) SwitchPlugin(ctx context.Context, name string) error {
	return adapter.owner.SwitchPlugin(ctx, name)
}

// ── sessionunit 的测试内形状适配器（与 boot/mono_session_adapter.go 同构）──────────
type testMonoCatalog struct{ owner *query.Application }

func (adapter testMonoCatalog) ListSessions(_ context.Context) []application.SessionInfo {
	return adapter.owner.ListSessions()
}
func (adapter testMonoCatalog) SnapshotOf(_ context.Context, sessionID string) (application.SessionSnapshot, error) {
	return adapter.owner.SnapshotOf(sessionID)
}
func (adapter testMonoCatalog) GetSessionTranscript(_ context.Context, sessionID string, fromSeq, toSeq uint64) ([]application.TranscriptEvent, error) {
	return adapter.owner.GetSessionTranscript(sessionID, fromSeq, toSeq)
}
func (adapter testMonoCatalog) SessionInputIndex(_ context.Context, sessionID string) (model.SessionInputIndex, error) {
	return adapter.owner.SessionInputIndex(sessionID)
}
func (adapter testMonoCatalog) WaitCatalogRefresh(ctx context.Context) error {
	return adapter.owner.WaitCatalogRefresh(ctx)
}

type testMonoDraft struct {
	owner *session.DraftEntryApplication
}

func (adapter testMonoDraft) Begin(_ context.Context) error { return adapter.owner.Begin() }

type testMonoResume struct{ owner *session.ResumeApplication }

func (adapter testMonoResume) Resume(_ context.Context, sessionID string) error {
	return adapter.owner.Resume(sessionID)
}

type testMonoFork struct{ owner *session.ForkApplication }

func (adapter testMonoFork) ForkLatest(_ context.Context, parentID string) (string, error) {
	return adapter.owner.ForkLatest(parentID)
}

type testMonoDelete struct{ owner *session.DeleteApplication }

func (adapter testMonoDelete) Delete(_ context.Context, sessionID string) error {
	return adapter.owner.Delete(sessionID)
}

type testMonoArchive struct{ owner *session.ArchiveApplication }

func (adapter testMonoArchive) Archive(_ context.Context, sessionID string) error {
	return adapter.owner.Archive(sessionID)
}

type testMonoMeta struct{ owner *session.MetaApplication }

func (adapter testMonoMeta) SetSessionMeta(_ context.Context, sessionID string, meta application.SessionMeta) error {
	return adapter.owner.SetSessionMeta(sessionID, meta)
}

// ── conversationunit 的测试内形状适配器（与 boot/mono_conversation_adapter.go 同构）──
type testMonoHistory struct{ owner *historyapp.Application }

func (adapter testMonoHistory) LoadMoreHistory(_ context.Context, limit int) error {
	return adapter.owner.LoadMoreHistory(limit)
}
func (adapter testMonoHistory) LoadLatestHistory(_ context.Context) error {
	return adapter.owner.LoadLatestHistory()
}

type testMonoQueue struct {
	owner *conversation.QueueApplication
}

func (adapter testMonoQueue) ReorderQueuedInput(_ context.Context, sessionID string, from, to int) error {
	return adapter.owner.ReorderQueuedInput(sessionID, from, to)
}
func (adapter testMonoQueue) RecallQueuedInput(_ context.Context, sessionID string, index int) (string, error) {
	return adapter.owner.RecallQueuedInput(sessionID, index)
}

// ── workspaceunit 的测试内形状适配器（与 boot/mono_workspace_adapter.go 同构）─────
type testMonoWorkspaceCatalog struct{ owner *workspaceapp.Application }

func (adapter testMonoWorkspaceCatalog) WorkspaceEnvironments(_ context.Context, projectID string) ([]model.WorkspaceEnvironmentInfo, string, error) {
	return adapter.owner.WorkspaceEnvironments(projectID)
}
func (adapter testMonoWorkspaceCatalog) SetWorkspaceEnvironment(_ context.Context, projectID, name string, change model.WorkspaceEnvironmentChange) (model.WorkspaceEnvironmentInfo, error) {
	return adapter.owner.SetWorkspaceEnvironment(projectID, name, change)
}
func (adapter testMonoWorkspaceCatalog) DeleteWorkspaceEnvironment(_ context.Context, projectID, name string) error {
	return adapter.owner.DeleteWorkspaceEnvironment(projectID, name)
}
func (adapter testMonoWorkspaceCatalog) SetDefaultWorkspaceEnvironment(_ context.Context, projectID, name string) error {
	return adapter.owner.SetDefaultWorkspaceEnvironment(projectID, name)
}
func (adapter testMonoWorkspaceCatalog) WorkspaceGitRepos(_ context.Context) (dto.GitReposResult, error) {
	return adapter.owner.WorkspaceGitRepos()
}
func (adapter testMonoWorkspaceCatalog) GitLog(_ context.Context, repo string, limit int) (dto.GitLogResult, error) {
	return adapter.owner.GitLog(repo, limit)
}
func (adapter testMonoWorkspaceCatalog) Changes(_ context.Context, repo string, limit int) (dto.WorkspaceChangesResult, error) {
	return adapter.owner.Changes(repo, limit)
}
func (adapter testMonoWorkspaceCatalog) Diff(_ context.Context, repo string, query dto.WorkspaceDiffQuery) (dto.WorkspaceDiffResult, error) {
	return adapter.owner.Diff(repo, query)
}
func (adapter testMonoWorkspaceCatalog) CommitDetail(_ context.Context, repo, hash string, limit int) (dto.GitCommitDetail, error) {
	return adapter.owner.CommitDetail(repo, hash, limit)
}
func (adapter testMonoWorkspaceCatalog) CommitFileContent(_ context.Context, repo, hash, relPath string, limit int64) (dto.FileContent, error) {
	return adapter.owner.CommitFileContent(repo, hash, relPath, limit)
}
func (adapter testMonoWorkspaceCatalog) CreateWorkspaces(_ context.Context, requests []dto.WorkspaceCreateRequest) (dto.WorkspaceCreateBatchResult, error) {
	return adapter.owner.CreateWorkspaces(requests)
}

type testMonoWorkspaceActions struct{ owner *workspaceswitch.UseCase }

func (adapter testMonoWorkspaceActions) CreateWorkspace(_ context.Context, name, rootPath, gitRemote string) error {
	return adapter.owner.CreateWorkspace(name, rootPath, gitRemote)
}
func (adapter testMonoWorkspaceActions) BindWorkspace(_ context.Context, workspaceID string) error {
	return adapter.owner.BindWorkspace(workspaceID)
}
func (adapter testMonoWorkspaceActions) UnbindWorkspace(_ context.Context) error {
	return adapter.owner.UnbindWorkspace()
}
func (adapter testMonoWorkspaceActions) Tree(_ context.Context, relPath string, depth int) (dto.TreeListing, error) {
	return adapter.owner.Tree(relPath, depth)
}
func (adapter testMonoWorkspaceActions) FileCount(_ context.Context) (dto.TreeCount, error) {
	return adapter.owner.FileCount()
}
func (adapter testMonoWorkspaceActions) FileContent(_ context.Context, relPath string, limit int64) (dto.FileContent, error) {
	return adapter.owner.FileContent(relPath, limit)
}
func (adapter testMonoWorkspaceActions) WriteFile(_ context.Context, relPath, content string) (dto.FileWriteResult, error) {
	return adapter.owner.WriteFile(relPath, content)
}

// ── role/workitem/subagent/toolrecord/roleunit 的测试内形状适配器 ──────────────
type testMonoRoleSettings struct{ owner *policy.RoleApplication }

func (adapter testMonoRoleSettings) RolePermissionVector(_ context.Context, sessionID, role string) ([]string, error) {
	return adapter.owner.RolePermissionVector(sessionID, role)
}
func (adapter testMonoRoleSettings) SetRolePermissionVector(_ context.Context, sessionID, role string, vector []string) error {
	return adapter.owner.SetRolePermissionVector(sessionID, role, vector)
}
func (adapter testMonoRoleSettings) RoleDefaultVector(_ context.Context, sessionID, role string) ([]string, bool, error) {
	return adapter.owner.RoleDefaultVector(sessionID, role)
}
func (adapter testMonoRoleSettings) SetRoleDefaultVector(_ context.Context, sessionID, role string, vector []string) error {
	return adapter.owner.SetRoleDefaultVector(sessionID, role, vector)
}
func (adapter testMonoRoleSettings) RoleAccount(_ context.Context, sessionID, role string) (string, bool, error) {
	return adapter.owner.RoleAccount(sessionID, role)
}
func (adapter testMonoRoleSettings) SetRoleAccount(_ context.Context, sessionID, role, account string) error {
	return adapter.owner.SetRoleAccount(sessionID, role, account)
}
func (adapter testMonoRoleSettings) RoleInheritMainAgent(_ context.Context, sessionID, role string) (bool, error) {
	return adapter.owner.RoleInheritMainAgent(sessionID, role)
}
func (adapter testMonoRoleSettings) SetRoleInheritMainAgent(_ context.Context, sessionID, role string, inherit bool) error {
	return adapter.owner.SetRoleInheritMainAgent(sessionID, role, inherit)
}
func (adapter testMonoRoleSettings) RoleSSHUserSpaces(_ context.Context, sessionID, role string) ([]string, error) {
	return adapter.owner.RoleSSHUserSpaces(sessionID, role)
}
func (adapter testMonoRoleSettings) RoleDefaultSSHUserSpaces(_ context.Context, sessionID, role string) ([]string, error) {
	return adapter.owner.RoleDefaultSSHUserSpaces(sessionID, role)
}
func (adapter testMonoRoleSettings) SetRoleSSHUserSpaces(_ context.Context, sessionID, role string, paths []string) error {
	return adapter.owner.SetRoleSSHUserSpaces(sessionID, role, paths)
}
func (adapter testMonoRoleSettings) SetRoleSessionSSHUserSpaces(_ context.Context, sessionID, role string, paths []string) error {
	return adapter.owner.SetRoleSessionSSHUserSpaces(sessionID, role, paths)
}

type testMonoWorkItems struct {
	owner *execution.WorkItemApplication
}

func (adapter testMonoWorkItems) WorkItemExecution(ctx context.Context, mainSessionID, itemID string, page dto.ConversationViewRequest) (dto.WorkItemExecutionView, error) {
	return adapter.owner.WorkItemExecution(ctx, mainSessionID, itemID, page)
}
func (adapter testMonoWorkItems) TeammateInspection(ctx context.Context, mainSessionID, role string) (dto.TeammateInspectionView, error) {
	return adapter.owner.TeammateInspection(ctx, mainSessionID, role)
}
func (adapter testMonoWorkItems) SessionLive(_ context.Context, sessionID string) dto.TeammateSessionLiveView {
	return adapter.owner.SessionLive(sessionID)
}
func (adapter testMonoWorkItems) SessionPage(_ context.Context, sessionID string, offset, limit int) dto.TeammateSessionLiveView {
	return adapter.owner.SessionPage(sessionID, offset, limit)
}
func (adapter testMonoWorkItems) UpdateWorkItemStatus(_ context.Context, id, status string) error {
	return adapter.owner.UpdateWorkItemStatus(id, status)
}

type testMonoSubagentInspector struct {
	owner *execution.SubagentApplication
}

func (adapter testMonoSubagentInspector) Detail(_ context.Context, nodeID string) (*model.SubagentDetail, error) {
	return adapter.owner.Detail(nodeID)
}
func (adapter testMonoSubagentInspector) ClearTree(_ context.Context) error {
	return adapter.owner.ClearTree()
}

type testMonoRoleSessionReader struct{ owner contract.RoleSessionsPort }

func (adapter testMonoRoleSessionReader) RoleSnapshot(_ context.Context, mainSessionID, roleName, roleSessionID string) (dto.RoleSnapshot, error) {
	return adapter.owner.RoleSnapshot(mainSessionID, roleName, roleSessionID)
}

type testMonoToolRecords struct{ owner *toolrecord.Application }

func (adapter testMonoToolRecords) Board(_ context.Context) model.ToolRecordBoard {
	return adapter.owner.Board()
}
func (adapter testMonoToolRecords) Enabled(_ context.Context) bool { return adapter.owner.Enabled() }
func (adapter testMonoToolRecords) SetEnabled(_ context.Context, enabled bool) (bool, error) {
	return adapter.owner.SetEnabled(enabled)
}

// testMonoAccounts 是 `boot/monoAccounts` 的测试内同构体（形状对齐、零判据）。
// owner 同时实现 `contract.AccountAdminPort`（不带 ctx），这层只服务驱动面。
type testMonoAccounts struct{ owner *adminapp.AccountApplication }

func (adapter testMonoAccounts) AddAccount(ctx context.Context, draft dto.AccountDraft) (dto.AccountAddResult, error) {
	return adapter.owner.AddAccount(ctx, draft)
}
func (adapter testMonoAccounts) AccountDetails(_ context.Context, name string) (dto.AccountDetails, error) {
	return adapter.owner.AccountDetails(name)
}
func (adapter testMonoAccounts) UpdateAccount(_ context.Context, update dto.AccountUpdate) (dto.AccountDetails, error) {
	return adapter.owner.UpdateAccount(update)
}
func (adapter testMonoAccounts) DeleteAccount(_ context.Context, name string) (dto.AccountDetails, error) {
	return adapter.owner.DeleteAccount(name)
}
func (adapter testMonoAccounts) AccountBalance(ctx context.Context, name string) (dto.AccountBalance, error) {
	return adapter.owner.AccountBalance(ctx, name)
}
func (adapter testMonoAccounts) SelectAccount(ctx context.Context, name string) error {
	return adapter.owner.SelectAccount(ctx, name)
}
func (adapter testMonoAccounts) SetAccountWindow(ctx context.Context, name string, window int) (int, error) {
	return adapter.owner.SetAccountWindow(ctx, name, window)
}

// ── W4 前奏（D23）：剩下 17 格补 `ctx` 之后新增的测试内同构适配器 ──────────────
//
// 与 `boot/mono_local_adapter.go` / `boot/mono_turn_adapter.go` /
// `boot/mono_schedule_adapter.go` 逐条同构：owner 不读 `ctx`，这里一行丢弃。
// 测试包不能 import `boot`（会成环），所以这份是**必要的**第二份——它存在本身就在说
// "owner 与契约面形状不同"，那是 D20/D23 的代价，不是可以藏起来的细节。

type testMonoCompletion struct{ owner *inputapp.Application }

func (adapter testMonoCompletion) Suggestions(_ context.Context, value string) ([]application.Suggestion, error) {
	return adapter.owner.Suggestions(value)
}

type testMonoViewSnapshot struct {
	owner *view_state.SnapshotApplication
}

func (adapter testMonoViewSnapshot) Snapshot(_ context.Context) (application.Snapshot, error) {
	return adapter.owner.Snapshot()
}

type testMonoTurnControl struct{ owner *lifecycle.Application }

func (adapter testMonoTurnControl) BeginGracefulShutdown(_ context.Context) {
	adapter.owner.BeginGracefulShutdown()
}

func (adapter testMonoTurnControl) AnyChatRunning(_ context.Context) bool {
	return adapter.owner.AnyChatRunning()
}

func (adapter testMonoTurnControl) CancelAllChats(_ context.Context) {
	adapter.owner.CancelAllChats()
}

func (adapter testMonoTurnControl) CancelChat(_ context.Context, requestID string) (bool, error) {
	return adapter.owner.CancelChat(requestID)
}

func (adapter testMonoTurnControl) WaitForIdle(ctx context.Context) error {
	return adapter.owner.WaitForIdle(ctx)
}

type testMonoPrompts struct{ owner *promptapp.PromptStack }

func (adapter testMonoPrompts) Layers(_ context.Context) []application.PromptLayer {
	return adapter.owner.Layers()
}

type testMonoPerfReader struct {
	owner *observability.PerfApplication
}

func (adapter testMonoPerfReader) PerfStats(_ context.Context) (application.PerfStats, error) {
	return adapter.owner.PerfStats()
}

type testMonoScheduledTasks struct {
	owner *schedulerapp.SchedulerApplication
}

func (adapter testMonoScheduledTasks) ScheduleTask(ctx context.Context, spec dto.ScheduledTaskSpec) (*dto.ScheduledTaskStatus, error) {
	return adapter.owner.ScheduleTask(ctx, spec)
}

func (adapter testMonoScheduledTasks) UpdateScheduledTask(ctx context.Context, id string, spec dto.ScheduledTaskSpec) (*dto.ScheduledTaskStatus, error) {
	return adapter.owner.UpdateScheduledTask(ctx, id, spec)
}

func (adapter testMonoScheduledTasks) CancelScheduledTask(_ context.Context, id string) error {
	return adapter.owner.CancelScheduledTask(id)
}
