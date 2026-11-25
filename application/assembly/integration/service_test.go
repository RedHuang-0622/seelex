package integration

import (
	"context"
	"fmt"
	assembly "github.com/RedHuang-0622/seelex/application/assembly"
	"github.com/RedHuang-0622/seelex/contract"
	"github.com/RedHuang-0622/seelex/contract/dto"
	"github.com/RedHuang-0622/seelex/contract/protocol"
	"github.com/RedHuang-0622/seelex/kernel/session"
	"github.com/RedHuang-0622/seelex/kernel/worktable"
	"strings"
	"testing"
	"time"
)

func TestNewTestServiceCleansUpCatalogWorker(t *testing.T) {
	var service *legacyTestService
	t.Run("fixture", func(t *testing.T) {
		service = newLegacyTestService(t, &fakeEngine{})
	})
	select {
	case <-service.components.sessions.CatalogRefreshDone():
	case <-time.After(time.Second):
		t.Fatal("test fixture did not stop the session catalog worker")
	}
}

func TestSessionCatalogAllowsDuplicateNamesWithDistinctIDs(t *testing.T) {
	updatedAt := time.Unix(2, 0)
	sessions := &scopedSessions{
		// 展示名来自枚举行（存储层 = 会话头的目录枚举面）。目录刷新只读枚举
		// 行，不再为标题打开会话正文（见 session_runtime 的正文读计数探针）。
		catalog: map[string][]model.SessionInfo{
			"project-1": {
				{ID: "session-a", Name: "same question", UpdatedAt: updatedAt},
				{ID: "session-b", Name: "same question", UpdatedAt: updatedAt},
			},
		},
	}
	workspaces := newFakeWorkspace()
	workspaces.items["project-1"] = model.WorkspaceInfo{ID: "project-1", Name: "project", RootPath: t.TempDir()}
	service := mustNewLegacy(t, contract.Dependencies{
		Engine: &fakeEngine{}, Runtime: &fakeRuntime{}, Plugins: &fakePlugins{current: model.PluginInfo{Name: "default"}},
		Skills: fakeSkills{}, Sessions: sessions, Workspace: workspaces,
	})
	defer service.components.lifecycleApplication.Shutdown()

	catalog := waitForSnapshot(t, service, func(snapshot model.Snapshot) bool { return len(snapshot.Sessions) == 2 }).Sessions
	if len(catalog) != 2 {
		t.Fatalf("session count = %d, want 2", len(catalog))
	}
	if catalog[0].Name != "same question" || catalog[1].Name != "same question" {
		t.Fatalf("duplicate display names were not preserved: %#v", catalog)
	}
	if catalog[0].ID == catalog[1].ID {
		t.Fatalf("session IDs must remain distinct: %#v", catalog)
	}
}

func TestSessionTitleUsesFirstUserQuestion(t *testing.T) {
	history := []contract.EngineMessage{
		{Role: "system", Content: "system"},
		{Role: "assistant", Content: "assistant"},
		{Role: "user", Content: assembly.WrapModelInput("\n  first   question  \nsecond line", "model context")},
	}
	if got := session_runtime.SessionTitleFromHistory(history, assembly.DisplayUserInput); got != "first question" {
		t.Fatalf("session title = %q, want %q", got, "first question")
	}
	long := strings.Repeat("界", 60)
	got := session_runtime.SessionTitle(long)
	if len([]rune(got)) != 48 || !strings.HasSuffix(got, "…") {
		t.Fatalf("long title was not rune-truncated: %q (%d runes)", got, len([]rune(got)))
	}
}

func TestCurrentSessionNameUsesFirstQuestion(t *testing.T) {
	service := newLegacyTestService(t, &fakeEngine{})
	if err := service.components.submission.Submit(context.Background(), "  first live question  "); err != nil {
		t.Fatal(err)
	}
	if got := viewSnapshot(t, service.components.frontendSnapshot).Session.Name; got != "first live question" {
		t.Fatalf("current session name = %q", got)
	}
	if err := service.components.lifecycleApplication.WaitForIdle(context.Background()); err != nil {
		t.Fatal(err)
	}
}

func TestWorkingHistorySurvivesTurnCompletion(t *testing.T) {
	tests := []struct {
		name         string
		sessions     contract.SessionPort
		wantReleases int
	}{
		{name: "success", sessions: fakeSessions{}, wantReleases: 0},
		{name: "failure", sessions: persistenceFailingSessions{}, wantReleases: 0},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			engine := &fakeEngine{}
			service := mustNewLegacy(t, contract.Dependencies{
				Engine: engine, Runtime: &fakeRuntime{}, Plugins: &fakePlugins{current: model.PluginInfo{Name: "default"}},
				Skills: fakeSkills{}, Sessions: test.sessions,
			})
			defer service.components.lifecycleApplication.Shutdown()
			if err := service.components.submission.Submit(context.Background(), "persist before release"); err != nil {
				t.Fatal(err)
			}
			if err := service.components.lifecycleApplication.WaitForIdle(context.Background()); err != nil {
				t.Fatal(err)
			}
			engine.mu.Lock()
			releases := engine.releaseCalls
			engine.mu.Unlock()
			if releases != test.wantReleases {
				t.Fatalf("L1 模式下回合收尾清工作历史次数 = %d，want %d", releases, test.wantReleases)
			}
		})
	}
}

func TestBeginNewSessionIsLazyAndFirstQuestionMaterializesIt(t *testing.T) {
	engine := &fakeEngine{history: []contract.EngineMessage{{Role: "user", Content: "old question"}}}
	sessions := &trackingSessions{}
	service := mustNewLegacy(t, contract.Dependencies{
		Engine: engine, Runtime: &fakeRuntime{}, Plugins: &fakePlugins{current: model.PluginInfo{Name: "default"}},
		Skills: fakeSkills{}, Sessions: sessions,
	})
	defer service.components.lifecycleApplication.Shutdown()

	if err := service.components.sessionDrafts.entry.Begin(); err != nil {
		t.Fatal(err)
	}
	if err := service.components.sessionDrafts.entry.Begin(); err != nil {
		t.Fatal(err)
	}
	engine.mu.Lock()
	startsBeforeSubmit := engine.starts
	clearedForDraft := engine.cleared
	engine.mu.Unlock()
	if startsBeforeSubmit != 0 || !clearedForDraft {
		t.Fatalf("draft engine state: starts=%d cleared=%v", startsBeforeSubmit, clearedForDraft)
	}
	snapshot := viewSnapshot(t, service.components.frontendSnapshot)
	if !snapshot.Session.Draft || snapshot.Session.ID == "" || snapshot.Session.Name != "新会话" {
		t.Fatalf("draft session = %+v", snapshot.Session)
	}
	draftID := snapshot.Session.ID
	if len(snapshot.Conversation) != 0 || snapshot.Runtime.Plan != nil {
		t.Fatalf("draft must clear conversation and plan: %+v", snapshot)
	}
	sessions.mu.Lock()
	if len(sessions.savedIDs) != 1 || sessions.savedIDs[0] != "session-1" {
		t.Fatalf("saved sessions after repeated draft clicks = %v", sessions.savedIDs)
	}
	sessions.mu.Unlock()

	if err := service.components.submission.Submit(context.Background(), "first lazy question"); err != nil {
		t.Fatal(err)
	}
	snapshot = viewSnapshot(t, service.components.frontendSnapshot)
	if snapshot.Session.Draft || snapshot.Session.ID != draftID || snapshot.Session.Name != "first lazy question" {
		t.Fatalf("materialized session = %+v", snapshot.Session)
	}
	engine.mu.Lock()
	loaded := engine.loadedSessions[draftID]
	sessionID := engine.sessionID
	engine.mu.Unlock()
	if !loaded || sessionID != draftID {
		t.Fatalf("materialize must activate the pre-assigned draft ID: loaded=%v sessionID=%q draftID=%q", loaded, sessionID, draftID)
	}
	if err := service.components.lifecycleApplication.WaitForIdle(context.Background()); err != nil {
		t.Fatal(err)
	}
}

// TestLazySessionBindsProjectWhenPicked 钉住草稿的项目归属时机（2026-11-25 裁决
// 「绑定即绑定」）：惰性草稿在**选中/创建项目那一刻**就写会话绑定表，不再等首次
// 提交。提交物化后仍是同一个项目、同一条绑定（幂等），且空 ID 永不落表。
func TestLazySessionBindsProjectWhenPicked(t *testing.T) {
	engine := &fakeEngine{}
	runtime := &fakeRuntime{}
	sessions := &scopedSessions{}
	workspaces := newFakeWorkspace()
	service := mustNewLegacy(t, contract.Dependencies{
		Engine: engine, Runtime: runtime, Plugins: &fakePlugins{current: model.PluginInfo{Name: "default"}},
		Skills: fakeSkills{}, Sessions: sessions, Workspace: workspaces,
	})
	defer service.components.lifecycleApplication.Shutdown()

	if err := service.components.sessionDrafts.entry.Begin(); err != nil {
		t.Fatal(err)
	}
	draftID := viewSnapshot(t, service.components.frontendSnapshot).Session.ID
	if draftID == "" {
		t.Fatal("draft session must hold a pre-assigned session ID")
	}
	root := t.TempDir()
	if err := service.components.workspace.CreateWorkspace("project", root, ""); err != nil {
		t.Fatal(err)
	}
	if _, exists := workspaces.bindings[""]; exists {
		t.Fatalf("draft session created an empty-ID binding: %v", workspaces.bindings)
	}
	if got := workspaces.bindings[draftID]; got != "project-1" {
		t.Fatalf("draft binding at pick time = %q, want project-1; bindings=%v", got, workspaces.bindings)
	}
	if err := service.components.submission.Submit(context.Background(), "project question"); err != nil {
		t.Fatal(err)
	}
	if got := workspaces.bindings[draftID]; got != "project-1" {
		t.Fatalf("materialized session workspace = %q, want project-1; bindings=%v", got, workspaces.bindings)
	}
	if sessions.Workspace() != "project-1" || runtime.ProjectRoot() != root {
		t.Fatalf("materialized project scope: workspace=%q root=%q", sessions.Workspace(), runtime.ProjectRoot())
	}
	if err := service.components.lifecycleApplication.WaitForIdle(context.Background()); err != nil {
		t.Fatal(err)
	}
}

func TestExplicitDraftSubmitPersistsBoundWorkspace(t *testing.T) {
	engine := &fakeEngine{}
	runtime := &fakeRuntime{}
	sessions := &scopedSessions{}
	workspaces := newFakeWorkspace()
	service := mustNewLegacy(t, contract.Dependencies{
		Engine: engine, Runtime: runtime, Plugins: &fakePlugins{current: model.PluginInfo{Name: "default"}},
		Skills: fakeSkills{}, Sessions: sessions, Workspace: workspaces,
	})
	defer service.components.lifecycleApplication.Shutdown()

	if err := service.components.sessionDrafts.entry.Begin(); err != nil {
		t.Fatal(err)
	}
	draftID := viewSnapshot(t, service.components.frontendSnapshot).Session.ID
	root := t.TempDir()
	if err := service.components.workspace.CreateWorkspace("project", root, ""); err != nil {
		t.Fatal(err)
	}
	if err := service.components.submitApplication.SubmitToSession(context.Background(), draftID, "first explicit question"); err != nil {
		t.Fatalf("SubmitToSession: %v", err)
	}
	if got := workspaces.bindings[draftID]; got != "project-1" {
		t.Fatalf("explicit draft submit binding = %q, want project-1; bindings=%v", got, workspaces.bindings)
	}
}

func TestCreateWorkspacesPublishesCatalogWithoutBindingCurrentSession(t *testing.T) {
	runtime := &fakeRuntime{}
	workspaces := newFakeWorkspace()
	service := mustNewLegacy(t, contract.Dependencies{
		Engine: &fakeEngine{}, Runtime: runtime, Plugins: &fakePlugins{current: model.PluginInfo{Name: "default"}},
		Skills: fakeSkills{}, Sessions: &scopedSessions{}, Workspace: workspaces,
	})
	defer service.components.lifecycleApplication.Shutdown()

	result, err := service.components.workspaceApplication.CreateWorkspaces([]dto.WorkspaceCreateRequest{
		{Name: "alpha", RootPath: t.TempDir()},
	})
	if err != nil {
		t.Fatalf("CreateWorkspaces: %v", err)
	}
	if len(result.Workspaces) != 1 {
		t.Fatalf("created workspaces = %d, want 1", len(result.Workspaces))
	}
	snapshot := viewSnapshot(t, service.components.frontendSnapshot)
	if len(snapshot.Workspaces) != 1 || snapshot.Workspaces[0].Name != "alpha" {
		t.Fatalf("snapshot workspace catalog was not refreshed: %+v", snapshot.Workspaces)
	}
	if snapshot.CurrentWorkspace != nil || runtime.ProjectRoot() != "" {
		t.Fatalf("batch creation must not bind a project: current=%+v root=%q", snapshot.CurrentWorkspace, runtime.ProjectRoot())
	}
	if len(workspaces.bindings) != 0 {
		t.Fatalf("batch creation wrote session bindings: %+v", workspaces.bindings)
	}
}

func TestInitialLazySessionIsDraftAndFirstSubmitMaterializes(t *testing.T) {
	engine := &fakeEngine{lazyStart: true}
	sessions := &trackingSessions{}
	service := mustNewLegacy(t, contract.Dependencies{
		Engine: engine, Runtime: &fakeRuntime{}, Plugins: &fakePlugins{current: model.PluginInfo{Name: "default"}},
		Skills: fakeSkills{}, Sessions: sessions,
	})
	defer service.components.lifecycleApplication.Shutdown()

	// Startup with a lazy engine must present an unmaterialized draft so the
	// first submission creates a real session under the pre-assigned draft ID.
	initial := viewSnapshot(t, service.components.frontendSnapshot)
	if !initial.Session.Draft || initial.Session.ID == "" {
		t.Fatalf("initial lazy session = %+v, want Draft=true with pre-assigned ID", initial.Session)
	}
	draftID := initial.Session.ID

	if err := service.components.submission.Submit(context.Background(), "first question"); err != nil {
		t.Fatal(err)
	}
	snapshot := viewSnapshot(t, service.components.frontendSnapshot)
	if snapshot.Session.Draft || snapshot.Session.ID != draftID {
		t.Fatalf("materialized session = %+v", snapshot.Session)
	}
	engine.mu.Lock()
	loaded := engine.loadedSessions[draftID]
	sessionID := engine.sessionID
	engine.mu.Unlock()
	if !loaded || sessionID != draftID {
		t.Fatalf("materialize must activate the pre-assigned draft ID: loaded=%v sessionID=%q", loaded, sessionID)
	}
}

func TestResumeSessionLeavesLazyDraft(t *testing.T) {
	engine := &fakeEngine{}
	sessions := &scopedSessions{
		catalog: map[string][]model.SessionInfo{"": {{ID: "saved", UpdatedAt: time.Now()}}},
		histories: map[string]map[string][]contract.EngineMessage{
			"": {"saved": {{Role: "user", Content: "saved question"}, {Role: "assistant", Content: "saved answer"}}},
		},
	}
	service := mustNewLegacy(t, contract.Dependencies{
		Engine: engine, Runtime: &fakeRuntime{}, Plugins: &fakePlugins{current: model.PluginInfo{Name: "default"}},
		Skills: fakeSkills{}, Sessions: sessions,
	})
	defer service.components.lifecycleApplication.Shutdown()

	if err := service.components.sessionDrafts.entry.Begin(); err != nil {
		t.Fatal(err)
	}
	if err := service.components.submission.Submit(context.Background(), "/resume saved"); err != nil {
		t.Fatal(err)
	}
	snapshot := waitForSnapshot(t, service, func(snapshot model.Snapshot) bool {
		for _, item := range snapshot.Sessions {
			if item.ID == "saved" {
				return true
			}
		}
		return false
	})
	if snapshot.Session.Draft || snapshot.Session.ID != "saved" || snapshot.Session.Name != "saved question" {
		t.Fatalf("resumed session = %+v", snapshot.Session)
	}
	engine.mu.Lock()
	starts := engine.starts
	engine.mu.Unlock()
	if starts != 0 {
		t.Fatalf("resume from draft called StartSession %d times", starts)
	}
}

// TestNewTaskSessionIsTrulyUnbound 未关联工作区的会话必须真正未关联：
// 新建「任务会话」（/new → BeginNewSession）不得继承上一个会话的项目绑定，
// 否则上一个对话的项目信息（项目地址、资源管理器文件树/提交记录、工作台
// 投影）会污染新会话。
func TestNewTaskSessionIsTrulyUnbound(t *testing.T) {
	engine := &fakeEngine{}
	runtime := &fakeRuntime{}
	sessions := &scopedSessions{}
	workspaces := newFakeWorkspace()
	service := mustNewLegacy(t, contract.Dependencies{
		Engine: engine, Runtime: runtime, Plugins: &fakePlugins{current: model.PluginInfo{Name: "default"}},
		Skills: fakeSkills{}, Sessions: sessions, Workspace: workspaces,
	})
	defer service.components.lifecycleApplication.Shutdown()

	root := t.TempDir()
	if err := service.components.workspace.CreateWorkspace("project", root, ""); err != nil {
		t.Fatal(err)
	}
	if runtime.ProjectRoot() != root || sessions.Workspace() != "project-1" || workspaces.bindings["session-1"] != "project-1" {
		t.Fatalf("create project did not bind all scope state: root=%q sessionStore=%q bindings=%v", runtime.ProjectRoot(), sessions.Workspace(), workspaces.bindings)
	}
	if err := service.components.submission.Submit(context.Background(), "/new"); err != nil {
		t.Fatal(err)
	}
	snapshot := viewSnapshot(t, service.components.frontendSnapshot)
	if snapshot.CurrentWorkspace != nil {
		t.Fatalf("/new must clear project binding: %+v", snapshot.CurrentWorkspace)
	}
	if !snapshot.Session.Draft || snapshot.Session.ID == "" {
		t.Fatalf("/new must remain an unmaterialized draft with pre-assigned ID: %+v", snapshot.Session)
	}
	draftID := snapshot.Session.ID
	if workspaces.bindings["session-1"] != "project-1" {
		t.Fatalf("previous session binding must be kept: %v", workspaces.bindings)
	}
	if _, exists := workspaces.bindings[draftID]; exists {
		t.Fatalf("draft session bound before first request: %v", workspaces.bindings)
	}
	if runtime.ProjectRoot() != "" || sessions.Workspace() != "" {
		t.Fatalf("draft must unbind project scope: root=%q sessionStore=%q", runtime.ProjectRoot(), sessions.Workspace())
	}
	if err := service.components.submission.Submit(context.Background(), "first unbound question"); err != nil {
		t.Fatal(err)
	}
	snapshot = viewSnapshot(t, service.components.frontendSnapshot)
	if got := workspaces.bindings[draftID]; got != "" {
		t.Fatalf("materialized task session must stay unbound: %v", workspaces.bindings)
	}
	if sessions.Workspace() != "" || runtime.ProjectRoot() != "" {
		t.Fatalf("materialized task session scope: sessionStore=%q root=%q", sessions.Workspace(), runtime.ProjectRoot())
	}
	if snapshot.CurrentWorkspace != nil || snapshot.SessionWorkspaces[draftID] != "" {
		t.Fatalf("materialized snapshot = %+v", snapshot)
	}
	if snapshot.Session.Name != "first unbound question" {
		t.Fatalf("materialized session name = %q", snapshot.Session.Name)
	}
	if err := service.components.lifecycleApplication.WaitForIdle(context.Background()); err != nil {
		t.Fatal(err)
	}
}

// TestWorkspaceSessionBindsDraftOnPick 覆盖 GUI「工作区会话」的边界顺序：
// 先 BeginNewSession 进入未关联草稿，再在草稿上 BindWorkspace。
//
// 2026-11-25 裁决「绑定即绑定」：绑工作区当下就写会话绑定表（持久归属的唯一
// 事实），不推迟到首次提交。推迟会让读面按绑定表解析出的项目与盘上目录不一致
// ——草稿的第一条执行事实已落在绑定项目目录，首次 session.snapshot 直接报
// "session is not under the resolved project directory"。
// 物化时仍按同一键再写一次（幂等），覆盖"从未显式绑定的草稿在物化时按视图绑定"。
func TestWorkspaceSessionBindsDraftOnPick(t *testing.T) {
	engine := &fakeEngine{}
	runtime := &fakeRuntime{}
	sessions := &scopedSessions{}
	workspaces := newFakeWorkspace()
	service := mustNewLegacy(t, contract.Dependencies{
		Engine: engine, Runtime: runtime, Plugins: &fakePlugins{current: model.PluginInfo{Name: "default"}},
		Skills: fakeSkills{}, Sessions: sessions, Workspace: workspaces,
	})
	defer service.components.lifecycleApplication.Shutdown()

	if err := service.components.sessionDrafts.entry.Begin(); err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	if err := service.components.workspace.CreateWorkspace("project", root, ""); err != nil {
		t.Fatal(err)
	}
	if err := service.components.workspace.BindWorkspace("project-1"); err != nil {
		t.Fatal(err)
	}
	snapshot := viewSnapshot(t, service.components.frontendSnapshot)
	if !snapshot.Session.Draft || snapshot.Session.ID == "" {
		t.Fatalf("workspace session must stay a draft with pre-assigned ID: %+v", snapshot.Session)
	}
	draftID := snapshot.Session.ID
	if snapshot.CurrentWorkspace == nil || snapshot.CurrentWorkspace.ID != "project-1" {
		t.Fatalf("draft must be bound to the picked workspace: %+v", snapshot.CurrentWorkspace)
	}
	if got := workspaces.bindings[draftID]; got != "project-1" {
		t.Fatalf("draft binding at pick time = %q, want project-1; bindings=%v", got, workspaces.bindings)
	}
	if err := service.components.submission.Submit(context.Background(), "first project question"); err != nil {
		t.Fatal(err)
	}
	snapshot = viewSnapshot(t, service.components.frontendSnapshot)
	if workspaces.bindings[draftID] != "project-1" || sessions.Workspace() != "project-1" {
		t.Fatalf("materialized workspace session did not bind: bindings=%v sessionStore=%q", workspaces.bindings, sessions.Workspace())
	}
	if snapshot.CurrentWorkspace == nil || snapshot.CurrentWorkspace.ID != "project-1" || snapshot.SessionWorkspaces[draftID] != "project-1" {
		t.Fatalf("materialized snapshot = %+v", snapshot)
	}
	if err := service.components.lifecycleApplication.WaitForIdle(context.Background()); err != nil {
		t.Fatal(err)
	}
}

func TestResumeRestoresProjectScope(t *testing.T) {
	engine := &fakeEngine{}
	runtime := &fakeRuntime{}
	sessions := &scopedSessions{}
	workspaces := newFakeWorkspace()
	root := t.TempDir()
	workspaces.items["project-1"] = model.WorkspaceInfo{ID: "project-1", Name: "project", RootPath: root}
	workspaces.BindSession("saved", "project-1")
	service := mustNewLegacy(t, contract.Dependencies{
		Engine: engine, Runtime: runtime, Plugins: &fakePlugins{current: model.PluginInfo{Name: "default"}},
		Skills: fakeSkills{}, Sessions: sessions, Workspace: workspaces,
	})
	defer service.components.lifecycleApplication.Shutdown()
	if err := service.components.submission.Submit(context.Background(), "/resume saved"); err != nil {
		t.Fatal(err)
	}
	if runtime.ProjectRoot() != root || sessions.Workspace() != "project-1" {
		t.Fatalf("resume did not restore project scope: root=%q store=%q", runtime.ProjectRoot(), sessions.Workspace())
	}
}

func TestNewHydratesPersistedWorkspaceSessions(t *testing.T) {
	engine := &fakeEngine{}
	runtime := &fakeRuntime{}
	sessions := &scopedSessions{catalog: map[string][]model.SessionInfo{
		"project-1": {{ID: "saved-1", UpdatedAt: time.Unix(2, 0), TokenCount: 10}},
		"project-2": {{ID: "saved-2", UpdatedAt: time.Unix(3, 0), TokenCount: 20}},
	}}
	workspaces := newFakeWorkspace()
	workspaces.items["project-1"] = model.WorkspaceInfo{ID: "project-1", Name: "one", RootPath: t.TempDir()}
	workspaces.items["project-2"] = model.WorkspaceInfo{ID: "project-2", Name: "two", RootPath: t.TempDir()}
	workspaces.BindSession("saved-1", "project-1")
	workspaces.BindSession("saved-2", "project-2")

	service := mustNewLegacy(t, contract.Dependencies{
		Engine: engine, Runtime: runtime, Plugins: &fakePlugins{current: model.PluginInfo{Name: "default"}},
		Skills: fakeSkills{}, Sessions: sessions, Workspace: workspaces,
	})
	defer service.components.lifecycleApplication.Shutdown()

	snapshot := waitForSnapshot(t, service, func(snapshot model.Snapshot) bool { return len(snapshot.Sessions) == 2 })
	if len(snapshot.Workspaces) != 2 || len(snapshot.Sessions) != 2 {
		t.Fatalf("hydrated snapshot workspaces=%v sessions=%v", snapshot.Workspaces, snapshot.Sessions)
	}
	if snapshot.Sessions[0].ID != "saved-2" || snapshot.SessionWorkspaces["saved-1"] != "project-1" {
		t.Fatalf("hydrated session catalog=%v bindings=%v", snapshot.Sessions, snapshot.SessionWorkspaces)
	}
}

func TestResumeReadsSessionFromItsPersistedWorkspace(t *testing.T) {
	engine := &fakeEngine{}
	runtime := &fakeRuntime{}
	sessions := &scopedSessions{
		workspace: "project-2",
		catalog:   map[string][]model.SessionInfo{"project-1": {{ID: "saved", UpdatedAt: time.Unix(2, 0)}}},
		histories: map[string]map[string][]contract.EngineMessage{
			"project-1": {"saved": {{Role: "assistant", Content: "project one history"}}},
		},
	}
	workspaces := newFakeWorkspace()
	root := t.TempDir()
	workspaces.items["project-1"] = model.WorkspaceInfo{ID: "project-1", Name: "one", RootPath: root}
	workspaces.items["project-2"] = model.WorkspaceInfo{ID: "project-2", Name: "two", RootPath: t.TempDir()}
	workspaces.BindSession("saved", "project-1")

	service := mustNewLegacy(t, contract.Dependencies{
		Engine: engine, Runtime: runtime, Plugins: &fakePlugins{current: model.PluginInfo{Name: "default"}},
		Skills: fakeSkills{}, Sessions: sessions, Workspace: workspaces,
	})
	defer service.components.lifecycleApplication.Shutdown()

	if err := service.components.submission.Submit(context.Background(), "/resume saved"); err != nil {
		t.Fatal(err)
	}
	if sessions.LoadedWorkspace() != "project-1" || sessions.Workspace() != "project-1" {
		t.Fatalf("resume read workspace=%q active=%q", sessions.LoadedWorkspace(), sessions.Workspace())
	}
	if runtime.ProjectRoot() != root || engine.History()[0].Content != "project one history" {
		t.Fatalf("resume root=%q history=%v", runtime.ProjectRoot(), engine.History())
	}
}

func TestResumeRepairsBindingWhenHistoryLivesInAnotherWorkspace(t *testing.T) {
	sessions := &scopedSessions{
		catalog: map[string][]model.SessionInfo{"project-1": {{ID: "saved", UpdatedAt: time.Unix(2, 0)}}},
		histories: map[string]map[string][]contract.EngineMessage{
			"project-1": {"saved": {{Role: "assistant", Content: "recover me"}}},
		},
	}
	workspaces := newFakeWorkspace()
	workspaces.items["project-1"] = model.WorkspaceInfo{ID: "project-1", Name: "one", RootPath: t.TempDir()}
	workspaces.items["project-2"] = model.WorkspaceInfo{ID: "project-2", Name: "two", RootPath: t.TempDir()}
	workspaces.BindSession("saved", "project-2")
	service := mustNewLegacy(t, contract.Dependencies{
		Engine: &fakeEngine{}, Runtime: &fakeRuntime{}, Plugins: &fakePlugins{current: model.PluginInfo{Name: "default"}},
		Skills: fakeSkills{}, Sessions: sessions, Workspace: workspaces,
	})
	defer service.components.lifecycleApplication.Shutdown()

	if err := service.components.submission.Submit(context.Background(), "/resume saved"); err != nil {
		t.Fatal(err)
	}
	if workspaces.bindings["saved"] != "project-1" {
		t.Fatalf("stale binding was not repaired: %v", workspaces.bindings)
	}
}

func TestLoadMoreHistoryUsesResumedSessionWorkspace(t *testing.T) {
	history := make([]contract.EngineMessage, 250)
	for index := range history {
		history[index] = contract.EngineMessage{Role: "assistant", Content: fmt.Sprintf("message-%d", index)}
	}
	sessions := &scopedSessions{
		catalog: map[string][]model.SessionInfo{"project-1": {{ID: "saved", UpdatedAt: time.Unix(2, 0)}}},
		histories: map[string]map[string][]contract.EngineMessage{
			"project-1": {"saved": history},
		},
	}
	workspaces := newFakeWorkspace()
	workspaces.items["project-1"] = model.WorkspaceInfo{ID: "project-1", Name: "one", RootPath: t.TempDir()}
	workspaces.items["project-2"] = model.WorkspaceInfo{ID: "project-2", Name: "two", RootPath: t.TempDir()}
	workspaces.BindSession("saved", "project-1")
	service := mustNewLegacy(t, contract.Dependencies{
		Engine: &fakeEngine{}, Runtime: &fakeRuntime{}, Plugins: &fakePlugins{current: model.PluginInfo{Name: "default"}},
		Skills: fakeSkills{}, Sessions: sessions, Workspace: workspaces,
	})
	defer service.components.lifecycleApplication.Shutdown()

	if err := service.components.submission.Submit(context.Background(), "/resume saved"); err != nil {
		t.Fatal(err)
	}
	sessions.SetWorkspace("project-2") // simulate unrelated active-scope drift
	if err := service.components.conversationHistoryQuery.LoadMoreHistory(50); err != nil {
		t.Fatal(err)
	}
	if sessions.LoadedWorkspace() != "project-1" || viewSnapshot(t, service.components.frontendSnapshot).HistoryOffset != 0 {
		t.Fatalf("history range workspace=%q offset=%d", sessions.LoadedWorkspace(), viewSnapshot(t, service.components.frontendSnapshot).HistoryOffset)
	}
}

func TestSwitchProjectStartsIndependentSessionWhenHistoryExists(t *testing.T) {
	engine := &fakeEngine{history: []contract.EngineMessage{{Role: "user", Content: "old project"}}}
	runtime := &fakeRuntime{}
	sessions := &scopedSessions{workspace: "project-1"}
	workspaces := newFakeWorkspace()
	workspaces.items["project-1"] = model.WorkspaceInfo{ID: "project-1", Name: "one", RootPath: t.TempDir()}
	workspaces.items["project-2"] = model.WorkspaceInfo{ID: "project-2", Name: "two", RootPath: t.TempDir()}
	workspaces.BindSession("session-1", "project-1")
	service := mustNewLegacy(t, contract.Dependencies{
		Engine: engine, Runtime: runtime, Plugins: &fakePlugins{current: model.PluginInfo{Name: "default"}},
		Skills: fakeSkills{}, Sessions: sessions, Workspace: workspaces,
	})
	defer service.components.lifecycleApplication.Shutdown()

	if err := service.components.workspace.BindWorkspace("project-2"); err != nil {
		t.Fatal(err)
	}
	snapshot := viewSnapshot(t, service.components.frontendSnapshot)
	if snapshot.Session.ID != "session-new" || snapshot.CurrentWorkspace == nil || snapshot.CurrentWorkspace.ID != "project-2" {
		t.Fatalf("switched snapshot=%+v workspace=%+v", snapshot.Session, snapshot.CurrentWorkspace)
	}
	if workspaces.bindings["session-1"] != "project-1" || workspaces.bindings["session-new"] != "project-2" {
		t.Fatalf("project bindings=%v", workspaces.bindings)
	}
	if savedIDs := sessions.SavedIDs(); len(savedIDs) != 1 || savedIDs[0] != "session-1" {
		t.Fatalf("saved sessions=%v", savedIDs)
	}
}

func TestSnapshotIncludesPersistedSessions(t *testing.T) {
	t.Parallel()
	service := newLegacyTestService(t, &fakeEngine{})
	defer service.components.lifecycleApplication.Shutdown()

	snapshot := waitForSnapshot(t, service, func(snapshot model.Snapshot) bool { return len(snapshot.Sessions) == 1 })
	if len(snapshot.Sessions) != 1 {
		t.Fatalf("sessions = %d, want 1", len(snapshot.Sessions))
	}
	if snapshot.Sessions[0].ID != "saved" || snapshot.Sessions[0].TokenCount != 4 {
		t.Fatalf("unexpected session metadata: %+v", snapshot.Sessions[0])
	}
}

func TestSnapshotDoesNotReadBlockedSessionCatalog(t *testing.T) {
	sessions := &blockingCatalogSessions{entered: make(chan struct{}), release: make(chan struct{})}
	service := mustNewLegacy(t, contract.Dependencies{
		Engine: &fakeEngine{}, Runtime: &fakeRuntime{}, Plugins: &fakePlugins{current: model.PluginInfo{Name: "default"}},
		Skills: fakeSkills{}, Sessions: sessions,
	})
	defer service.components.lifecycleApplication.Shutdown()
	defer close(sessions.release)

	select {
	case <-sessions.entered:
	case <-time.After(time.Second):
		t.Fatal("catalog worker did not start")
	}
	for index := 0; index < 10; index++ {
		_ = viewSnapshot(t, service.components.frontendSnapshot)
	}
	if calls := sessions.calls.Load(); calls != 1 {
		t.Fatalf("Snapshot invoked SessionPort.List %d times while catalog was blocked", calls)
	}
}

func TestShutdownDoesNotWaitForBlockedSessionCatalog(t *testing.T) {
	sessions := &blockingCatalogSessions{entered: make(chan struct{}), release: make(chan struct{})}
	service := mustNewLegacy(t, contract.Dependencies{
		Engine: &fakeEngine{}, Runtime: &fakeRuntime{}, Plugins: &fakePlugins{current: model.PluginInfo{Name: "default"}},
		Skills: fakeSkills{}, Sessions: sessions,
	})
	defer close(sessions.release)
	select {
	case <-sessions.entered:
	case <-time.After(time.Second):
		t.Fatal("catalog worker did not start")
	}
	started := time.Now()
	service.components.lifecycleApplication.Shutdown()
	if elapsed := time.Since(started); elapsed > 250*time.Millisecond {
		t.Fatalf("shutdown waited for blocked catalog I/O: %s", elapsed)
	}
}

// TestBeginNewSessionKeepsGlobalWorkTable 工作表格是项目/全局台账：/new
// 进入新会话不把表切碎成会话粒度——先前会话的条目仍留在全局表里（视图
// 投影与全局读面一致）。
//
// 需求变更（工作表格粒度）：旧行为是"新建会话清空 task 注册表与工作表格"
// （会话级工作台隔离）；按"工作表格内容 = 项目/全局粒度"的要求，/new 只
// 切换当前会话指针，不清空跨会话台账。
func TestBeginNewSessionKeepsGlobalWorkTable(t *testing.T) {
	runtime := &fakeRuntime{}
	runtime.currentTaskSession = "session-old"
	runtime.tasks = map[string]dto.TaskRecord{
		"task:a": {ID: "task:a", Phase: dto.TaskPhaseTask, Task: "a", Status: dto.TaskRunning},
	}
	service := newLegacyTestService(t, &fakeEngine{}, withTestRuntime(runtime))
	service.ViewMu.Lock()
	service.Core.Snapshot.Runtime.WorkTable = worktable.BuildWorkTable(nil, runtime.TaskSnapshot(), nil, nil, workTableBounds())
	service.ViewMu.Unlock()

	if err := service.components.sessionDrafts.entry.Begin(); err != nil {
		t.Fatal(err)
	}
	if got := runtime.TaskSnapshot(); len(got) != 1 {
		t.Fatalf("global work table must keep prior rows on new session: %+v", got)
	}
	if got := viewSnapshot(t, service.components.frontendSnapshot).Runtime.WorkTable; len(got) != 1 {
		t.Fatalf("snapshot worktable must show the global ledger on new session: %+v", got)
	}
}

func TestResumedChatPersistsToSelectedSession(t *testing.T) {
	engine := &fakeEngine{}
	sessions := &trackingSessions{}
	service := mustNewLegacy(t, contract.Dependencies{
		Engine: engine, Runtime: &fakeRuntime{},
		Plugins: &fakePlugins{current: model.PluginInfo{Name: "default"}},
		Skills:  fakeSkills{}, Sessions: sessions,
	})
	defer service.components.lifecycleApplication.Shutdown()

	if err := service.components.submission.Submit(context.Background(), "/resume saved"); err != nil {
		t.Fatal(err)
	}
	if err := service.components.submission.Submit(context.Background(), "continue"); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(2 * time.Second)
	for viewSnapshot(t, service.components.frontendSnapshot).Chat.Running && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	sessions.mu.Lock()
	defer sessions.mu.Unlock()
	if len(sessions.savedIDs) != 1 || sessions.savedIDs[0] != "saved" {
		t.Fatalf("saved session IDs = %v, want [saved]", sessions.savedIDs)
	}
}

func TestLoadMoreHistoryAssignsStableMessageIDs(t *testing.T) {
	service := newLegacyTestService(t, &fakeEngine{})
	defer service.components.lifecycleApplication.Shutdown()
	service.ViewMu.Lock()
	service.Core.Snapshot.HistoryOffset = 1
	service.ViewMu.Unlock()

	if err := service.components.conversationHistoryQuery.LoadMoreHistory(1); err != nil {
		t.Fatal(err)
	}
	conversation := viewSnapshot(t, service.components.frontendSnapshot).Conversation
	if len(conversation) == 0 || conversation[0].ID == "" {
		t.Fatalf("loaded history message has no stable ID: %#v", conversation)
	}
}

func TestResumeCommandOpensSessionInteraction(t *testing.T) {
	service := newLegacyTestService(t, &fakeEngine{})
	defer service.components.lifecycleApplication.Shutdown()
	waitForSnapshot(t, service, func(snapshot model.Snapshot) bool { return len(snapshot.Sessions) == 1 })

	if err := service.components.submission.Submit(context.Background(), "/resume"); err != nil {
		t.Fatal(err)
	}
	snapshot := viewSnapshot(t, service.components.frontendSnapshot)
	if snapshot.Interaction == nil || snapshot.Interaction.Kind != "session" {
		t.Fatalf("resume should open a session interaction: %#v", snapshot.Interaction)
	}
}
