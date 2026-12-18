package gui

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/RedHuang-0622/seelex/application"
	"github.com/RedHuang-0622/seelex/application/event"
	assemble "github.com/RedHuang-0622/seelex/backend/engine/assemble"
	seelexctxsearch "github.com/RedHuang-0622/seelex/backend/engine/context/seelectx/search"
	"github.com/RedHuang-0622/seelex/contract/dto"
	protocol "github.com/RedHuang-0622/seelex/contract/protocol"
	"github.com/RedHuang-0622/seelex/middle/protocol/model"
)

type emittedEvent struct {
	name    string
	payload any
}

type fakeApplication struct {
	hub      *application.EventHub
	snapshot application.Snapshot
	// snapshotMu 保护 snapshot：Bridge 中继 goroutine 持续 Snapshot()，
	// 测试主 goroutine 的切换方法会改写它（-race 下必须互斥）。
	snapshotMu sync.RWMutex
	// snapshotCalls 记录视图快照读面（deps.ViewSnapshot.Snapshot，生产实现是
	// session.attach + account.list + session.list + workspace.read 四条串行 RPC）
	// 被调用的总次数（snapshotMu 保护）。"一次会话切换只读一遍快照"的读次数
	// 断言用它对账（见 bridge_snapshot_once_test.go）。
	snapshotCalls int
	// invalidateCalls 记录观测到的附加读面缓存失效次数（Bridge 换代订阅后
	// 必须作废旧目录缓存，见 bridge_snapshot_once_test.go）。
	invalidateCalls int
	submitted       string
	// submittedImages 是最近一次带图提交随行的图片元数据（桥面解析后交给 owner
	// 的那一份）；纯文本提交留空。
	submittedImages []dto.ComposerImage
	cancelled       string
	resolvedID      string
	resolvedOption  string
	selectedAccount string
	selectedEffort  string
	// 两条独立拉条的落点（composer 底部「推理强度」/「循环次数」）。
	selectedReasoningEffort string
	selectedLoopLimit       int
	// 目标面板 ⏸/⟳（pull 通道）的落点：只记"按过"与注入的错误。
	goalPaused    bool
	goalContinued bool
	goalErr       error
	// 会话驻留窗口（设置弹窗 → 会话驻留）：写路径记请求值，读路径给一份权威读数。
	selectedReleaseWindow int
	releaseWindowReading  int
	releaseWindowErr      error
	accountWindows        map[string]int
	accountWindowErr      error
	// 账户的两条链路（设置 → 账户）：添加走草稿 + 回执，余额走账号名 + 读数。
	accountDraft       application.AccountDraft
	accountAddResult   application.AccountAddResult
	accountAddErr      error
	accountDetails     application.AccountDetails
	accountDetailsErr  error
	accountUpdate      application.AccountUpdate
	accountDeleteName  string
	accountBalanceName string
	accountBalanceRead application.AccountBalance
	accountBalanceErr  error
	selectedPlugin     string
	selectedProfile    string
	selectedDesktop    bool
	selectedNet        bool
	loadedHistory      int
	loadedLatest       bool
	suggestionsInput   string
	beganNewSession    bool
	composerText       string
	resumedSession     string
	forkedSession      string
	scheduledSpec      assemble.ScheduledTaskSpec
	updatedTaskID      string
	cancelledTaskID    string
	searchQuery        string
	searchLimit        int
	searchResult       seelexctxsearch.Result
	workItemID         string
	workItemStatus     string
	workItemErr        error
	treeListing        dto.TreeListing
	treeCount          dto.TreeCount
	treeRel            string
	treeDepth          int
	treeErr            error
	gitLog             dto.GitLogResult
	gitLimit           int
	gitRepo            string
	gitRepos           dto.GitReposResult
	gitCommit          dto.GitCommitDetail
	gitCommitHash      string
	commitContent      dto.FileContent
	commitRel          string
	commitLimit        int64
	changes            dto.WorkspaceChangesResult
	changesLimit       int
	diff               dto.WorkspaceDiffResult
	diffQuery          dto.WorkspaceDiffQuery
	fileContent        dto.FileContent
	fileRel            string
	fileLimit          int64
	fileErr            error
	writeRel           string
	writeContent       string
	writeResult        dto.FileWriteResult
	writeErr           error
	metaSessionID      string
	sessionMeta        application.SessionMeta
	archivedSession    string
	listSessionsCalls  int
	transcriptSession  string
	transcriptFrom     uint64
	transcriptTo       uint64
	catalogSettles     int
	catalogGate        chan struct{}
}

// recordingCancelApplication 记录 Bridge 转发的 request_id 序列。
type recordingCancelApplication struct {
	*fakeApplication
	calls []string
}

func (fake *recordingCancelApplication) CancelChat(_ context.Context, requestID string) (bool, error) {
	fake.calls = append(fake.calls, requestID)
	return true, nil
}

func newFakeApplication() *fakeApplication {
	return &fakeApplication{
		hub: event.NewEventHub(),
		snapshot: application.Snapshot{
			ProtocolVersion: application.ProtocolVersion,
			Revision:        1,
			Runtime:         application.RuntimeState{Model: "test-model"},
		},
	}
}

func (fake *fakeApplication) Snapshot(_ context.Context) (application.Snapshot, error) {
	fake.snapshotMu.Lock()
	fake.snapshotCalls++
	snapshot := fake.snapshot
	fake.snapshotMu.Unlock()
	return snapshot, nil
}

func (fake *fakeApplication) InvalidateReadCaches() {
	fake.snapshotMu.Lock()
	fake.invalidateCalls++
	fake.snapshotMu.Unlock()
}
func (*fakeApplication) BeginGracefulShutdown(_ context.Context) {}
func (*fakeApplication) WaitForIdle(context.Context) error       { return nil }
func (fake *fakeApplication) Subscribe(buffer int) application.Subscription {
	return fake.hub.Subscribe(buffer)
}
func (fake *fakeApplication) Submit(_ context.Context, text string) error {
	fake.submitted = text
	return nil
}
func (fake *fakeApplication) BeginNewSession() error {
	fake.beganNewSession = true
	return nil
}
func (fake *fakeApplication) ResumeSession(sessionID string) error {
	fake.resumedSession = sessionID
	return nil
}

func (fake *fakeApplication) ForkSessionLatest(sessionID string) (string, error) {
	fake.forkedSession = sessionID
	return "child-" + sessionID, nil
}
func (fake *fakeApplication) CancelChat(_ context.Context, requestID string) (bool, error) {
	fake.cancelled = requestID
	return true, nil
}
func (fake *fakeApplication) ResolveInteraction(_ context.Context, id, optionID string) error {
	fake.resolvedID, fake.resolvedOption = id, optionID
	return nil
}
func (fake *fakeApplication) Resolve(ctx context.Context, id, optionID string) error {
	return fake.ResolveInteraction(ctx, id, optionID)
}
func (fake *fakeApplication) SelectAccount(_ context.Context, name string) error {
	fake.selectedAccount = name
	return nil
}
func (fake *fakeApplication) SwitchEffort(_ context.Context, level string) error {
	fake.selectedEffort = level
	return nil
}
func (fake *fakeApplication) SetReasoningEffort(_ context.Context, effort string) error {
	fake.selectedReasoningEffort = effort
	return nil
}
func (fake *fakeApplication) SetLoopLimit(_ context.Context, limit int) error {
	fake.selectedLoopLimit = limit
	return nil
}

// GoalPause / GoalContinue 是目标面板 ⏸/⟳（pull 通道）的替身：只记"按过"与注入的
// 错误，判据不在桥面（判据在 application/goal）。
func (fake *fakeApplication) GoalPause(context.Context) error {
	fake.goalPaused = true
	return fake.goalErr
}

func (fake *fakeApplication) GoalContinue(context.Context) error {
	fake.goalContinued = true
	return fake.goalErr
}
func (fake *fakeApplication) SetSessionReleaseWindow(_ context.Context, window int) (int, error) {
	fake.selectedReleaseWindow = window
	if fake.releaseWindowErr != nil {
		return 0, fake.releaseWindowErr
	}
	return window, nil
}
func (fake *fakeApplication) SessionReleaseWindow(_ context.Context) int {
	if fake.releaseWindowReading > 0 {
		return fake.releaseWindowReading
	}
	return 1 // 出厂窗口（limit.DefaultLimits().SessionReleaseWindow）
}

// SetAccountWindow 模仿后端语义：0 = 清掉该账号的覆盖，返回**生效值**。
func (fake *fakeApplication) SetAccountWindow(_ context.Context, name string, window int) (int, error) {
	if fake.accountWindowErr != nil {
		return 0, fake.accountWindowErr
	}
	if fake.accountWindows == nil {
		fake.accountWindows = map[string]int{}
	}
	if window > 0 {
		fake.accountWindows[name] = window
		return window, nil
	}
	delete(fake.accountWindows, name)
	return 0, nil
}

// AddAccount 记录被转发的草稿，回执由测试摆。
func (fake *fakeApplication) AddAccount(_ context.Context, draft application.AccountDraft) (application.AccountAddResult, error) {
	fake.accountDraft = draft
	if fake.accountAddErr != nil {
		return application.AccountAddResult{}, fake.accountAddErr
	}
	return fake.accountAddResult, nil
}

func (fake *fakeApplication) AccountDetails(_ context.Context, name string) (application.AccountDetails, error) {
	details := fake.accountDetails
	if details.Name == "" {
		details.Name = name
	}
	return details, fake.accountDetailsErr
}

func (fake *fakeApplication) UpdateAccount(_ context.Context, update application.AccountUpdate) (application.AccountDetails, error) {
	fake.accountUpdate = update
	return application.AccountDetails{Name: update.Name, Model: update.Model}, fake.accountDetailsErr
}

func (fake *fakeApplication) DeleteAccount(_ context.Context, name string) (application.AccountDetails, error) {
	fake.accountDeleteName = name
	return application.AccountDetails{Name: name}, fake.accountDetailsErr
}

// AccountBalance 记录被查询的账号名，读数由测试摆。
func (fake *fakeApplication) AccountBalance(_ context.Context, name string) (application.AccountBalance, error) {
	fake.accountBalanceName = name
	if fake.accountBalanceErr != nil {
		return application.AccountBalance{}, fake.accountBalanceErr
	}
	return fake.accountBalanceRead, nil
}
func (fake *fakeApplication) SwitchPlugin(_ context.Context, name string) error {
	fake.selectedPlugin = name
	return nil
}
func (fake *fakeApplication) ReloadPlugins(_ context.Context) error { return nil }
func (fake *fakeApplication) ReadPluginDocument(_ context.Context, pluginName, kind, skillName string) (dto.PluginDocument, error) {
	return dto.PluginDocument{Plugin: pluginName, Kind: kind, Skill: skillName, Exists: true, Content: "# " + pluginName}, nil
}
func (fake *fakeApplication) LoadMoreHistory(_ context.Context, limit int) error {
	fake.loadedHistory = limit
	return nil
}
func (fake *fakeApplication) LoadLatestHistory(_ context.Context) error {
	fake.loadedLatest = true
	return nil
}
func (fake *fakeApplication) Suggestions(_ context.Context, input string) ([]application.Suggestion, error) {
	fake.suggestionsInput = input
	return []application.Suggestion{{Text: "help", Kind: "command"}}, nil
}
func (fake *fakeApplication) DeleteSession(sessionID string) error {
	return nil
}
func (fake *fakeApplication) ArchiveSession(sessionID string) error {
	fake.archivedSession = sessionID
	return nil
}
func (fake *fakeApplication) ListSessions(_ context.Context) []application.SessionInfo {
	fake.listSessionsCalls++
	fake.snapshotMu.RLock()
	defer fake.snapshotMu.RUnlock()
	return append([]application.SessionInfo(nil), fake.snapshot.Sessions...)
}
func (fake *fakeApplication) GetSessionTranscript(_ context.Context, sessionID string, fromSeq, toSeq uint64) ([]application.TranscriptEvent, error) {
	fake.transcriptSession = sessionID
	fake.transcriptFrom = fromSeq
	fake.transcriptTo = toSeq
	return nil, nil
}
func (fake *fakeApplication) SetSessionMeta(_ context.Context, sessionID string, meta application.SessionMeta) error {
	fake.metaSessionID = sessionID
	fake.sessionMeta = meta
	return nil
}

// WaitCatalogRefresh 记录 Bridge 的目录收敛等待；catalogGate 非空时阻塞到该
// channel 关闭，用于断言命令未等到收敛就不会返回。
func (fake *fakeApplication) WaitCatalogRefresh(ctx context.Context) error {
	fake.catalogSettles++
	if fake.catalogGate == nil {
		return nil
	}
	select {
	case <-fake.catalogGate:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}
func (fake *fakeApplication) CreateWorkspace(_ context.Context, name, rootPath, gitRemote string) error {
	return nil
}
func (fake *fakeApplication) CreateWorkspaces(_ context.Context, requests []dto.WorkspaceCreateRequest) (dto.WorkspaceCreateBatchResult, error) {
	result := dto.WorkspaceCreateBatchResult{Workspaces: make([]dto.WorkspaceCreateResult, 0, len(requests))}
	for _, request := range requests {
		result.Workspaces = append(result.Workspaces, dto.WorkspaceCreateResult{
			ID: "ws-" + request.Name, Name: request.Name, RootPath: request.RootPath, GitRemote: request.GitRemote,
		})
	}
	return result, nil
}
func (fake *fakeApplication) BindWorkspace(_ context.Context, workspaceID string) error {
	return nil
}
func (fake *fakeApplication) UnbindWorkspace(_ context.Context) error                { return nil }
func (fake *fakeApplication) SetFullAccess(_ context.Context, on bool) (bool, error) { return on, nil }
func (fake *fakeApplication) SetPermissionProfile(_ context.Context, profile string) (string, error) {
	fake.selectedProfile = profile
	return profile, nil
}
func (fake *fakeApplication) SetAllowDesktop(_ context.Context, on bool) (bool, error) {
	fake.selectedDesktop = on
	return on, nil
}

func (fake *fakeApplication) SetAllowNet(_ context.Context, on bool) (bool, error) {
	fake.selectedNet = on
	return on, nil
}
func (fake *fakeApplication) SubagentSessionDetail(string) (*application.SubagentDetail, error) {
	return nil, nil
}
func (fake *fakeApplication) ScheduleTask(_ context.Context, spec assemble.ScheduledTaskSpec) (*assemble.ScheduledTaskStatus, error) {
	fake.scheduledSpec = spec
	return &assemble.ScheduledTaskStatus{ID: "sched_1", Name: spec.Name, Kind: string(spec.Kind), Enabled: spec.Enabled}, nil
}
func (fake *fakeApplication) UpdateScheduledTask(_ context.Context, id string, spec assemble.ScheduledTaskSpec) (*assemble.ScheduledTaskStatus, error) {
	fake.scheduledSpec = spec
	fake.updatedTaskID = id
	return &assemble.ScheduledTaskStatus{ID: id, Name: spec.Name, Kind: string(spec.Kind), Enabled: spec.Enabled}, nil
}
func (fake *fakeApplication) CancelScheduledTask(_ context.Context, id string) error {
	fake.cancelledTaskID = id
	return nil
}
func (fake *fakeApplication) ClearSubagentTree() error { return nil }
func (fake *fakeApplication) UpdateWorkItemStatus(_ context.Context, id, status string) error {
	fake.workItemID, fake.workItemStatus = id, status
	return fake.workItemErr
}

func (fake *fakeApplication) SearchHistory(_ context.Context, query string, limit int) (seelexctxsearch.Result, error) {
	fake.searchQuery = query
	fake.searchLimit = limit
	return fake.searchResult, nil
}

func (fake *fakeApplication) WorkspaceTree(relPath string, depth int) (dto.TreeListing, error) {
	fake.treeRel = relPath
	fake.treeDepth = depth
	return fake.treeListing, fake.treeErr
}

func (fake *fakeApplication) WorkspaceFileCount() (dto.TreeCount, error) {
	return fake.treeCount, fake.treeErr
}

func (fake *fakeApplication) WorkspaceGitRepos(context.Context) (dto.GitReposResult, error) {
	return fake.gitRepos, nil
}

func (fake *fakeApplication) WorkspaceGitLog(repo string, limit int) (dto.GitLogResult, error) {
	fake.gitRepo = repo
	fake.gitLimit = limit
	return fake.gitLog, nil
}

func (fake *fakeApplication) WorkspaceChanges(repo string, limit int) (dto.WorkspaceChangesResult, error) {
	fake.gitRepo = repo
	fake.changesLimit = limit
	return fake.changes, nil
}

func (fake *fakeApplication) WorkspaceGitCommitDetail(repo, hash string, limit int) (dto.GitCommitDetail, error) {
	fake.gitRepo = repo
	fake.gitCommitHash = hash
	fake.gitLimit = limit
	return fake.gitCommit, nil
}

func (fake *fakeApplication) WorkspaceGitCommitFileContent(repo, hash, relPath string, limit int64) (dto.FileContent, error) {
	fake.gitRepo = repo
	fake.gitCommitHash = hash
	fake.commitRel = relPath
	fake.commitLimit = limit
	return fake.commitContent, fake.fileErr
}

func (fake *fakeApplication) WorkspaceFileContent(relPath string, limit int64) (dto.FileContent, error) {
	fake.fileRel = relPath
	fake.fileLimit = limit
	return fake.fileContent, fake.fileErr
}

func (fake *fakeApplication) WorkspaceWriteFile(relPath, content string) (dto.FileWriteResult, error) {
	fake.writeRel = relPath
	fake.writeContent = content
	return fake.writeResult, fake.writeErr
}

func (fake *fakeApplication) ToolResultContent(_ context.Context, resultRef string, offset, limit int) (application.ToolResultPage, error) {
	return application.ToolResultPage{ResultRef: resultRef, Offset: offset, NextOffset: offset + limit, Content: "page"}, nil
}

func (fake *fakeApplication) PerfStats(_ context.Context) (application.PerfStats, error) {
	return application.PerfStats{SnapshotBytes: 1024, ConversationMessages: 3}, nil
}

func (fake *fakeApplication) PromptLayers() []application.PromptLayer {
	return nil
}
func (fake *fakeApplication) Layers(_ context.Context) []application.PromptLayer {
	return fake.PromptLayers()
}

func (fake *fakeApplication) Begin(_ context.Context) error { return fake.BeginNewSession() }

func (fake *fakeApplication) Resume(_ context.Context, sessionID string) error {
	return fake.ResumeSession(sessionID)
}

func (fake *fakeApplication) ForkLatest(_ context.Context, sessionID string) (string, error) {
	return fake.ForkSessionLatest(sessionID)
}

func (fake *fakeApplication) Delete(_ context.Context, sessionID string) error {
	return fake.DeleteSession(sessionID)
}

func (fake *fakeApplication) Archive(_ context.Context, sessionID string) error {
	return fake.ArchiveSession(sessionID)
}

func (fake *fakeApplication) SubmitToSession(_ context.Context, sessionID, text string) error {
	fake.submitted = sessionID + ":" + text
	return errors.New("session submit: not supported")
}

// SubmitToSessionWithImages 与 SubmitToSession 同一桩口径（带图入口）。
func (fake *fakeApplication) SubmitToSessionWithImages(_ context.Context, sessionID, text string, images []dto.ComposerImage) error {
	fake.submitted = sessionID + ":" + text
	fake.submittedImages = images
	return errors.New("session submit: not supported")
}

func (fake *fakeApplication) AnyChatRunning(_ context.Context) bool {
	fake.snapshotMu.RLock()
	defer fake.snapshotMu.RUnlock()
	return fake.snapshot.Chat.Running
}

func (*fakeApplication) CancelAllChats(_ context.Context) {}

func (fake *fakeApplication) SnapshotOf(_ context.Context, sessionID string) (application.SessionSnapshot, error) {
	return application.SessionSnapshot{
		ProtocolVersion: application.ProtocolVersion,
		Session:         application.SessionState{ID: sessionID},
	}, nil
}

func (*fakeApplication) SessionInputIndex(context.Context, string) (model.SessionInputIndex, error) {
	return model.SessionInputIndex{}, errors.New("session input index: not supported")
}

func (*fakeApplication) ReorderQueuedInput(context.Context, string, int, int) error { return nil }

func (*fakeApplication) RecallQueuedInput(context.Context, string, int) (string, error) {
	return "", nil
}

func (*fakeApplication) QueueCommit(
	context.Context,
	string,
	[]protocol.QueueCommitItem,
) (protocol.QueueCommitReceipt, error) {
	return protocol.QueueCommitReceipt{Accepted: true}, nil
}

func (*fakeApplication) View(context.Context, dto.ConversationSessionRef, dto.ConversationViewRequest) (dto.SessionRecordPage, error) {
	return dto.SessionRecordPage{}, nil
}

func (*fakeApplication) Chat(context.Context, dto.ConversationSessionRef, dto.ConversationChatRequest) (dto.ChatReceipt, error) {
	return dto.ChatReceipt{}, nil
}

func (*fakeApplication) Recover(context.Context, dto.ConversationSessionRef) (dto.SessionRecovery, error) {
	return dto.SessionRecovery{}, nil
}

func (*fakeApplication) RoleSnapshot(context.Context, string, string, string) (dto.RoleSnapshot, error) {
	return dto.RoleSnapshot{}, nil
}

func (fake *fakeApplication) Tree(_ context.Context, relPath string, depth int) (dto.TreeListing, error) {
	fake.treeRel, fake.treeDepth = relPath, depth
	return fake.treeListing, fake.treeErr
}

func (fake *fakeApplication) FileCount(context.Context) (dto.TreeCount, error) {
	return fake.treeCount, fake.treeErr
}

func (fake *fakeApplication) FileContent(_ context.Context, relPath string, limit int64) (dto.FileContent, error) {
	fake.fileRel, fake.fileLimit = relPath, limit
	return fake.fileContent, fake.fileErr
}

func (fake *fakeApplication) WriteFile(_ context.Context, relPath, content string) (dto.FileWriteResult, error) {
	fake.writeRel, fake.writeContent = relPath, content
	return fake.writeResult, fake.writeErr
}

func (fake *fakeApplication) GitLog(_ context.Context, repo string, limit int) (dto.GitLogResult, error) {
	fake.gitRepo, fake.gitLimit = repo, limit
	return fake.gitLog, nil
}

func (fake *fakeApplication) Changes(_ context.Context, repo string, limit int) (dto.WorkspaceChangesResult, error) {
	fake.gitRepo, fake.changesLimit = repo, limit
	return fake.changes, nil
}

// Diff 是只读 diff 通道的转发面（H1）：记录 repo 与请求形状，返回预置结果。
func (fake *fakeApplication) Diff(_ context.Context, repo string, query dto.WorkspaceDiffQuery) (dto.WorkspaceDiffResult, error) {
	fake.gitRepo, fake.diffQuery = repo, query
	return fake.diff, nil
}

func (fake *fakeApplication) CommitDetail(_ context.Context, repo, hash string, limit int) (dto.GitCommitDetail, error) {
	fake.gitRepo, fake.gitCommitHash, fake.gitLimit = repo, hash, limit
	return fake.gitCommit, nil
}

func (fake *fakeApplication) CommitFileContent(_ context.Context, repo, hash, relPath string, limit int64) (dto.FileContent, error) {
	fake.gitRepo, fake.gitCommitHash, fake.commitRel, fake.commitLimit = repo, hash, relPath, limit
	return fake.commitContent, fake.fileErr
}

func (fake *fakeApplication) WorkItemExecution(context.Context, string, string, dto.ConversationViewRequest) (dto.WorkItemExecutionView, error) {
	return dto.WorkItemExecutionView{}, nil
}

func (*fakeApplication) TeammateInspection(context.Context, string, string) (dto.TeammateInspectionView, error) {
	return dto.TeammateInspectionView{}, nil
}

func (*fakeApplication) SessionLive(_ context.Context, sessionID string) dto.TeammateSessionLiveView {
	return dto.TeammateSessionLiveView{SessionID: sessionID}
}

func (*fakeApplication) SessionPage(_ context.Context, sessionID string, offset, limit int) dto.TeammateSessionLiveView {
	return dto.TeammateSessionLiveView{SessionID: sessionID, Offset: offset, Limit: limit}
}

func (fake *fakeApplication) Detail(_ context.Context, nodeID string) (*application.SubagentDetail, error) {
	return fake.SubagentSessionDetail(nodeID)
}

func (*fakeApplication) ClearTree(context.Context) error { return nil }

func (*fakeApplication) Board(_ context.Context) application.ToolRecordBoard {
	return application.ToolRecordBoard{}
}

func (*fakeApplication) Enabled(_ context.Context) bool { return false }

func (*fakeApplication) SetEnabled(context.Context, bool) (bool, error) { return false, nil }

func TestNewBridgeRequiresApplication(t *testing.T) {
	t.Parallel()
	if _, err := NewBridge(Dependencies{}, Options{}); err == nil {
		t.Fatal("NewBridge accepted a nil application")
	}
}

func TestBridgeDiscoversProjectSources(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "README.md"), []byte("project"), 0o600); err != nil {
		t.Fatal(err)
	}
	bridge, err := NewBridge(newFakeApplication().deps(), Options{ProjectRoot: root})
	if err != nil {
		t.Fatal(err)
	}
	info := bridge.Info()
	if info.Project.Root != root || len(info.Project.Sources) != 1 || info.Project.Sources[0].Path != "README.md" {
		t.Fatalf("unexpected project info: %+v", info.Project)
	}
}

// TestBridgeStartReturnsWhileHoldingItsOwnLock 钉住一条曾经挂死整包 gui 的判据：
// `Start` 在**持有 bridge.mu** 的情况下走 subscribeViewLocked → viewSnapshot →
// requestContext，而 requestContext 当时又 Lock 同一把 sync.Mutex（不可重入）——
// 启动路径自锁，GUI 永远起不来（D20/D23 补 ctx 时引入，表现为
// `go test ./gui/` 卡到 10 分钟超时）。
//
// 判据形状取"Start 必须在预算内返回"：自锁只有"挂住"一种表现，任何状态断言都
// 不如"它敢不敢回来"直接。5s 对这条纯内存路径是宽裕上限（正常 < 10ms）。
func TestBridgeStartReturnsWhileHoldingItsOwnLock(t *testing.T) {
	t.Parallel()
	bridge, err := NewBridge(newFakeApplication().deps(), Options{})
	if err != nil {
		t.Fatalf("NewBridge: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	done := make(chan struct{})
	go func() {
		defer close(done)
		bridge.Start(ctx, func(context.Context, string, any) {})
	}()
	select {
	case <-done:
		// 只有真的回来了才敢收尾：自锁时 Stop 会卡在同一把 mu 上，让失败现场
		// 变成第二次挂死。
		t.Cleanup(bridge.Stop)
	case <-time.After(5 * time.Second):
		t.Fatal("Bridge.Start 5s 未返回：持有 bridge.mu 时又抢了同一把锁（ctx 由 ctxMu 单独保护，见 Bridge.ctxMu 的注释）")
	}
}

func TestBridgeDoesNotTreatLaunchDirectoryAsProject(t *testing.T) {
	t.Parallel()
	bridge, err := NewBridge(newFakeApplication().deps(), Options{})
	if err != nil {
		t.Fatal(err)
	}
	if project := bridge.Info().Project; project.Name != "" || project.Root != "" || len(project.Sources) != 0 {
		t.Fatalf("empty project root discovered launch directory: %+v", project)
	}
}

func TestBridgeSubmitForwardsFrontendRequestToApplication(t *testing.T) {
	t.Parallel()
	fake := newFakeApplication()
	bridge, err := NewBridge(fake.deps(), Options{Title: "Seelex Test", Version: "test"})
	if err != nil {
		t.Fatal(err)
	}

	if err := bridge.Submit("hello"); err != nil {
		t.Fatal(err)
	}
	if fake.submitted != "hello" {
		t.Fatalf("frontend Submit text = %q, want hello", fake.submitted)
	}
}

func TestBridgeForwardsOtherCommands(t *testing.T) {
	t.Parallel()
	fake := newFakeApplication()
	bridge, err := NewBridge(fake.deps(), Options{Title: "Seelex Test", Version: "test"})
	if err != nil {
		t.Fatal(err)
	}

	if err := bridge.BeginNewSession(); err != nil {
		t.Fatal(err)
	}
	if err := bridge.ResumeSession("session-2"); err != nil {
		t.Fatal(err)
	}
	if cancelled, cancelErr := bridge.CancelChat("request-1"); cancelErr != nil || !cancelled {
		t.Fatal("CancelChat returned false")
	}
	if err := bridge.ResolveInteraction("approval-1", "allow"); err != nil {
		t.Fatal(err)
	}
	if err := bridge.SelectAccount("main"); err != nil {
		t.Fatal(err)
	}
	if err := bridge.SwitchEffort("high"); err != nil {
		t.Fatal(err)
	}
	// composer 底部的两条独立拉条：Bridge 只做透传，值与类型都不改写
	// （尤其是 SetLoopLimit 的整数参数——Wails 侧会按 Go 签名解码）。
	if err := bridge.SetReasoningEffort("max"); err != nil {
		t.Fatal(err)
	}
	if err := bridge.SetLoopLimit(600); err != nil {
		t.Fatal(err)
	}
	// 会话驻留窗口（设置弹窗 → 会话驻留）：Bridge 只做透传，**返回后端真正生效的值**
	// （Wails 侧把 (int, error) 映射成"成功 resolve 出值 / 失败 reject"）。
	fake.releaseWindowReading = 2
	applied, err := bridge.SetSessionReleaseWindow(5)
	if err != nil {
		t.Fatal(err)
	}
	if applied != 5 || fake.selectedReleaseWindow != 5 {
		t.Fatalf("窗口写路径没透传：applied=%d selected=%d", applied, fake.selectedReleaseWindow)
	}
	if reading := bridge.SessionReleaseWindow(); reading != 2 {
		t.Fatalf("窗口读路径 = %d, want 2", reading)
	}
	fake.releaseWindowErr = errors.New("disk full")
	if _, err := bridge.SetSessionReleaseWindow(6); err == nil {
		t.Fatal("后端报错必须原样冒出来（前端据此回滚控件）")
	}
	fake.releaseWindowErr = nil
	// 每账号上下文窗口（设置 → 账号）：Bridge 同样只做透传，返回后端真正生效的值；
	// 0 = 清掉该账号的覆盖（不是"设成 0"）。
	if applied, err := bridge.SetAccountWindow("agent-1", 600000); err != nil || applied != 600000 {
		t.Fatalf("账号窗口写路径没透传：applied=%d err=%v", applied, err)
	}
	if got := fake.accountWindows["agent-1"]; got != 600000 {
		t.Fatalf("账号窗口没落到后端：%d, want 600000", got)
	}
	if applied, err := bridge.SetAccountWindow("agent-1", 0); err != nil || applied != 0 {
		t.Fatalf("清除账号窗口应当成功且生效值为 0：applied=%d err=%v", applied, err)
	}
	if _, ok := fake.accountWindows["agent-1"]; ok {
		t.Fatal("清除后该账号的覆盖不该还在")
	}
	fake.accountWindowErr = errors.New("disk full")
	if _, err := bridge.SetAccountWindow("agent-1", 200000); err == nil {
		t.Fatal("后端报错必须原样冒出来（前端据此回滚控件）")
	}
	fake.accountWindowErr = nil
	// 挡位表由后端下发（源头 seelexctx/window.go），前端不自己写死一份。
	if presets := bridge.AccountWindowPresets(); len(presets) != 4 || presets[0] != 200000 || presets[3] != 1000000 {
		t.Fatalf("挡位表 = %v, want [200000 400000 600000 1000000]", presets)
	}
	// 角色词表同样由后端下发（源头 contract/dto 的 AccountRole 常量）：界面添加账号
	// 的下拉从宿主读，不写死一份。
	if roles := bridge.AccountRoles(); len(roles) != 5 || roles[0] != "agent" || roles[4] != "dot" {
		t.Fatalf("角色词表 = %v, want [agent subagent goalplan teammate dot]", roles)
	}
	// 手动添加账号（设置 → 账户 → 添加）：Bridge 只转发草稿并返回生效回执（含账号名）。
	fake.accountAddResult = application.AccountAddResult{Name: "agent-2", Role: "agent", Provider: "openai", Model: "deepseek-flash"}
	draft := application.AccountDraft{Role: "agent", Model: "deepseek-flash", APIKey: "sk-draft"}
	result, err := bridge.AddAccount(draft)
	if err != nil {
		t.Fatal(err)
	}
	if result.Name != "agent-2" {
		t.Fatalf("添加回执的名字 = %q, want agent-2", result.Name)
	}
	if fake.accountDraft != draft {
		t.Fatalf("草稿没原样透传: %#v", fake.accountDraft)
	}
	fake.accountAddErr = errors.New("account admin: 账号档已写入 \"agent-2\"，但热注册失败（重启后生效）")
	if _, err := bridge.AddAccount(draft); err == nil {
		t.Fatal("后端报错必须原样冒出来（界面据此区分「什么都没变」与「已落盘、重启生效」）")
	}
	fake.accountAddErr = nil
	// 逐账号查余额（设置 → 账户 → 查看余额）：按**账号名**查，读数原样返回。
	fake.accountBalanceRead = application.AccountBalance{
		Name: "agent-1", Available: true,
		Infos: []application.AccountBalanceInfo{{Currency: "CNY", Total: "110.00"}},
	}
	balance, err := bridge.AccountBalance("agent-1")
	if err != nil {
		t.Fatal(err)
	}
	if fake.accountBalanceName != "agent-1" {
		t.Fatalf("余额查询的账号名 = %q, want agent-1", fake.accountBalanceName)
	}
	if !balance.Available || len(balance.Infos) != 1 || balance.Infos[0].Total != "110.00" {
		t.Fatalf("余额读数没原样返回: %#v", balance)
	}
	fake.accountBalanceErr = errors.New("seelex: 该供应商没有可查询的余额接口")
	if _, err := bridge.AccountBalance("agent-1"); err == nil {
		t.Fatal("探测失败必须原样冒出来（界面显示原因，不显示成 0）")
	}
	fake.accountBalanceErr = nil
	if err := bridge.SwitchPlugin("default"); err != nil {
		t.Fatal(err)
	}
	if err := bridge.LoadMoreHistory(50); err != nil {
		t.Fatal(err)
	}
	if err := bridge.LoadLatestHistory(); err != nil {
		t.Fatal(err)
	}
	suggestions, suggestionsErr := bridge.Suggestions("/he")
	if suggestionsErr != nil {
		t.Fatalf("Suggestions error = %v", suggestionsErr)
	}

	if !fake.beganNewSession || fake.resumedSession != "session-2" || fake.cancelled != "request-1" {
		t.Fatalf("chat commands were not forwarded: %#v", fake)
	}
	if fake.loadedHistory != 50 || !fake.loadedLatest {
		t.Fatalf("history paging was not forwarded: loadedHistory=%d loadedLatest=%v", fake.loadedHistory, fake.loadedLatest)
	}
	if fake.resolvedID != "approval-1" || fake.resolvedOption != "allow" {
		t.Fatalf("interaction was not forwarded: %#v", fake)
	}
	// composer 底部的两条独立拉条：Bridge 只透传，值与类型都不改写（尤其
	// SetLoopLimit 的整数参数——Wails 侧按 Go 签名解码）。
	if fake.selectedReasoningEffort != "max" || fake.selectedLoopLimit != 600 {
		t.Fatalf("两条独立拉条没有被透传：reasoning=%q loop=%d",
			fake.selectedReasoningEffort, fake.selectedLoopLimit)
	}
	if fake.selectedAccount != "main" || fake.selectedEffort != "high" || fake.selectedPlugin != "default" {
		t.Fatalf("runtime commands were not forwarded: %#v", fake)
	}
	if fake.loadedHistory != 50 || fake.suggestionsInput != "/he" || len(suggestions) != 1 {
		t.Fatalf("history or suggestions were not forwarded: %#v", fake)
	}
	bridgeSnapshot, bridgeSnapshotErr := bridge.Snapshot()
	if bridgeSnapshotErr != nil {
		t.Fatalf("Snapshot() error = %v", bridgeSnapshotErr)
	}
	if bridge.Info().Title != "Seelex Test" || bridgeSnapshot.Runtime.Model != "test-model" {
		t.Fatal("bridge metadata or snapshot mismatch")
	}
}

func TestBridgeWorkspaceTreeForwardsArguments(t *testing.T) {
	t.Parallel()
	fake := newFakeApplication()
	fake.treeListing = dto.TreeListing{Entries: []dto.TreeEntry{
		{Name: "src", Path: "src", Type: "dir", Count: 2},
		{Name: "README.md", Path: "README.md", Type: "file", Size: 10},
	}}
	bridge, err := NewBridge(fake.deps(), Options{Title: "Seelex Test", Version: "test"})
	if err != nil {
		t.Fatal(err)
	}

	listing, err := bridge.WorkspaceTree("src", 1)
	if err != nil {
		t.Fatal(err)
	}
	if fake.treeRel != "src" || fake.treeDepth != 1 {
		t.Fatalf("forwarded rel=%q depth=%d", fake.treeRel, fake.treeDepth)
	}
	if len(listing.Entries) != 2 || listing.Entries[0].Name != "src" {
		t.Fatalf("unexpected listing: %+v", listing.Entries)
	}
}

func TestBridgeCreateWorkspacesForwardsBatch(t *testing.T) {
	t.Parallel()
	bridge, err := NewBridge(newFakeApplication().deps(), Options{})
	if err != nil {
		t.Fatal(err)
	}
	result, err := bridge.CreateWorkspaces([]dto.WorkspaceCreateRequest{
		{Name: "alpha", RootPath: "G:/alpha"},
		{Name: "beta", RootPath: "G:/beta"},
	})
	if err != nil {
		t.Fatalf("CreateWorkspaces: %v", err)
	}
	if len(result.Workspaces) != 2 || result.Workspaces[0].Name != "alpha" || result.Workspaces[1].RootPath != "G:/beta" {
		t.Fatalf("unexpected batch result: %+v", result)
	}
}

func TestBridgeWorkspaceFileCountForwards(t *testing.T) {
	t.Parallel()
	fake := newFakeApplication()
	fake.treeCount = dto.TreeCount{Files: 42, Dirs: 7}
	bridge, err := NewBridge(fake.deps(), Options{Title: "Seelex Test", Version: "test"})
	if err != nil {
		t.Fatal(err)
	}

	count, err := bridge.WorkspaceFileCount()
	if err != nil {
		t.Fatal(err)
	}
	if count.Files != 42 || count.Dirs != 7 {
		t.Fatalf("unexpected count: %+v", count)
	}
}

func TestBridgeWorkspaceGitReposForwards(t *testing.T) {
	t.Parallel()
	fake := newFakeApplication()
	fake.gitRepos = dto.GitReposResult{
		Root: "G:/tmp/project",
		Repos: []dto.GitRepoRef{
			{Rel: ".", Name: "project", Primary: true, Branch: "main"},
			{Rel: "vendor/lib", Name: "lib", Branch: "dev"},
		},
		Scanned: 12,
	}
	bridge, err := NewBridge(fake.deps(), Options{Title: "Seelex Test", Version: "test"})
	if err != nil {
		t.Fatal(err)
	}

	result, err := bridge.WorkspaceGitRepos()
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Repos) != 2 || !result.Repos[0].Primary || result.Repos[1].Rel != "vendor/lib" {
		t.Fatalf("unexpected repos: %+v", result.Repos)
	}
	if result.Scanned != 12 || result.Truncated {
		t.Fatalf("unexpected scan facts: scanned=%d truncated=%v", result.Scanned, result.Truncated)
	}
}

func TestBridgeWorkspaceGitLogForwardsRepoAndLimit(t *testing.T) {
	t.Parallel()
	fake := newFakeApplication()
	fake.gitLog = dto.GitLogResult{Commits: []dto.GitCommitNode{
		{Hash: "aaaa", ShortHash: "a1b2", Author: "Alice", Date: "08-29", Parents: []string{"bbbb"}, Subject: "fix: git log"},
	}}
	bridge, err := NewBridge(fake.deps(), Options{Title: "Seelex Test", Version: "test"})
	if err != nil {
		t.Fatal(err)
	}

	result, err := bridge.WorkspaceGitLog("vendor/lib", 20)
	if err != nil {
		t.Fatal(err)
	}
	if fake.gitRepo != "vendor/lib" || fake.gitLimit != 20 {
		t.Fatalf("forwarded repo=%q limit=%d", fake.gitRepo, fake.gitLimit)
	}
	if len(result.Commits) != 1 || result.Commits[0].Subject != "fix: git log" || len(result.Commits[0].Parents) != 1 {
		t.Fatalf("unexpected git log result: %+v", result.Commits)
	}
}

func TestBridgeWorkspaceChangesForwardsLimit(t *testing.T) {
	t.Parallel()

	fake := newFakeApplication()
	fake.changes = dto.WorkspaceChangesResult{
		Branch: "main",
		Total:  2,
		Entries: []dto.WorkspaceChangeEntry{
			{Path: "src/main.go", Kind: dto.ChangeModified, Status: " M", Index: " ", Worktree: "M"},
			{Path: "notes.md", Kind: dto.ChangeUntracked, Status: "??", Index: "?", Worktree: "?"},
		},
		Unstaged:  1,
		Untracked: 1,
	}
	bridge, err := NewBridge(fake.deps(), Options{Title: "Seelex Test", Version: "test"})
	if err != nil {
		t.Fatal(err)
	}

	result, err := bridge.WorkspaceChanges("vendor/lib", 50)
	if err != nil {
		t.Fatal(err)
	}
	if fake.gitRepo != "vendor/lib" || fake.changesLimit != 50 {
		t.Fatalf("forwarded repo=%q limit=%d", fake.gitRepo, fake.changesLimit)
	}
	if result.Branch != "main" || result.Total != 2 || len(result.Entries) != 2 {
		t.Fatalf("unexpected changes result: %+v", result)
	}
	if result.Entries[0].Status != " M" || result.Entries[1].Kind != dto.ChangeUntracked {
		t.Fatalf("unexpected entries: %+v", result.Entries)
	}
}

// TestBridgeWorkspaceDiffForwardsQueryAndTargets 验证只读 diff 通道的转发面（H1）：
// repo 与请求目标原样到应用层，结果原样回前端——桥接层不解释 diff（解释只有 workspace
// 域一处），也不缓存正文（按需拉取的意义就在这里）。
func TestBridgeWorkspaceDiffForwardsQueryAndTargets(t *testing.T) {
	t.Parallel()
	fake := newFakeApplication()
	fake.diff = dto.WorkspaceDiffResult{
		Diffs: []dto.WorkspaceDiffFile{{
			Path:   "src/main.go",
			Origin: dto.DiffOriginHead,
			Text:   "diff --git a/src/main.go b/src/main.go\n",
			Lines:  1,
			Bytes:  3,
		}},
		Filtered: 1,
	}
	bridge, err := NewBridge(fake.deps(), Options{Title: "Seelex Test", Version: "test"})
	if err != nil {
		t.Fatal(err)
	}

	query := dto.WorkspaceDiffQuery{
		Targets:    []dto.WorkspaceDiffTarget{{Path: "src/main.go", OldPath: "src/old.go"}},
		LimitLines: 200,
	}
	result, err := bridge.WorkspaceDiff("vendor/lib", query)
	if err != nil {
		t.Fatal(err)
	}
	if fake.gitRepo != "vendor/lib" {
		t.Fatalf("forwarded repo=%q", fake.gitRepo)
	}
	if len(fake.diffQuery.Targets) != 1 || fake.diffQuery.Targets[0].Path != "src/main.go" || fake.diffQuery.Targets[0].OldPath != "src/old.go" {
		t.Fatalf("forwarded targets=%+v", fake.diffQuery.Targets)
	}
	if fake.diffQuery.LimitLines != 200 {
		t.Fatalf("forwarded limit lines=%d", fake.diffQuery.LimitLines)
	}
	if len(result.Diffs) != 1 || result.Diffs[0].Path != "src/main.go" || result.Filtered != 1 {
		t.Fatalf("unexpected diff result: %+v", result)
	}
}

func TestBridgeWorkspaceGitCommitDetailForwardsHash(t *testing.T) {
	t.Parallel()
	fake := newFakeApplication()
	fake.gitCommit = dto.GitCommitDetail{
		Hash: "aaaa", ShortHash: "a1b2", Author: "Alice", Date: "08-29", Subject: "feat: commit view",
		Total: 1,
		Files: []dto.GitCommitFileEntry{{Path: "src/main.go", Kind: dto.ChangeModified, Status: "M", Letter: "M", Additions: 3, Deletions: 1}},
	}
	bridge, err := NewBridge(fake.deps(), Options{Title: "Seelex Test", Version: "test"})
	if err != nil {
		t.Fatal(err)
	}

	result, err := bridge.WorkspaceGitCommitDetail("vendor/lib", "aaaa", 50)
	if err != nil {
		t.Fatal(err)
	}
	if fake.gitRepo != "vendor/lib" || fake.gitCommitHash != "aaaa" || fake.gitLimit != 50 {
		t.Fatalf("forwarded repo=%q hash=%q limit=%d", fake.gitRepo, fake.gitCommitHash, fake.gitLimit)
	}
	if result.Total != 1 || len(result.Files) != 1 || result.Files[0].Path != "src/main.go" || result.Files[0].Additions != 3 {
		t.Fatalf("unexpected commit detail: %+v", result)
	}
}

func TestBridgeWorkspaceGitCommitFileContentForwardsHashPathAndLimit(t *testing.T) {
	t.Parallel()
	fake := newFakeApplication()
	fake.commitContent = dto.FileContent{Name: "main.go", Path: "src/main.go", Size: 4, Limit: 8, TextLike: true}
	bridge, err := NewBridge(fake.deps(), Options{Title: "Seelex Test", Version: "test"})
	if err != nil {
		t.Fatal(err)
	}

	content, err := bridge.WorkspaceGitCommitFileContent("vendor/lib", "aaaa", "src/main.go", 8)
	if err != nil {
		t.Fatal(err)
	}
	if fake.gitRepo != "vendor/lib" || fake.gitCommitHash != "aaaa" || fake.commitRel != "src/main.go" || fake.commitLimit != 8 {
		t.Fatalf("forwarded repo=%q hash=%q rel=%q limit=%d", fake.gitRepo, fake.gitCommitHash, fake.commitRel, fake.commitLimit)
	}
	if content.Path != "src/main.go" || !content.TextLike {
		t.Fatalf("unexpected commit file content: %+v", content)
	}
}

func TestBridgeWorkspaceFileContentForwardsPathAndLimit(t *testing.T) {
	t.Parallel()
	fake := newFakeApplication()
	fake.fileContent = dto.FileContent{Name: "main.go", Path: "src/main.go", Size: 4, Limit: 8, TextLike: true}
	bridge, err := NewBridge(fake.deps(), Options{Title: "Seelex Test", Version: "test"})
	if err != nil {
		t.Fatal(err)
	}

	content, err := bridge.WorkspaceFileContent("src/main.go", 8)
	if err != nil {
		t.Fatal(err)
	}
	if fake.fileRel != "src/main.go" || fake.fileLimit != 8 {
		t.Fatalf("forwarded rel=%q limit=%d", fake.fileRel, fake.fileLimit)
	}
	if content.Name != "main.go" || content.Path != "src/main.go" || content.TextLike != true {
		t.Fatalf("unexpected file content: %+v", content)
	}
}

func TestBridgeWorkspaceWriteFileForwardsPathAndContent(t *testing.T) {
	t.Parallel()
	fake := newFakeApplication()
	fake.writeResult = dto.FileWriteResult{Path: "src/main.go", Size: 5, Limit: 64 << 20}
	bridge, err := NewBridge(fake.deps(), Options{Title: "Seelex Test", Version: "test"})
	if err != nil {
		t.Fatal(err)
	}

	result, err := bridge.WorkspaceWriteFile("src/main.go", "hello")
	if err != nil {
		t.Fatal(err)
	}
	if fake.writeRel != "src/main.go" || fake.writeContent != "hello" {
		t.Fatalf("forwarded rel=%q content=%q", fake.writeRel, fake.writeContent)
	}
	if result.Path != "src/main.go" || result.Size != 5 {
		t.Fatalf("unexpected write result: %+v", result)
	}
}

// TestEmbeddedFilePreviewEditWiring：「文件详情」面板的编辑面必须在嵌入前端里
// 真的接起来——编辑器（Ctrl+S 保存）、保存通道（Bridge.WorkspaceWriteFile）、
// 脏关闭的保存选择弹窗三者缺一，用户看到的就是"能改字但存不回去"。
func TestEmbeddedFilePreviewEditWiring(t *testing.T) {
	t.Parallel()
	script, err := embeddedFrontend.ReadFile("frontend/dist/app.js")
	if err != nil {
		t.Fatalf("embedded frontend app.js: %v", err)
	}
	index, err := embeddedFrontend.ReadFile("frontend/dist/index.html")
	if err != nil {
		t.Fatalf("embedded frontend index.html: %v", err)
	}
	preview, err := embeddedFrontend.ReadFile("frontend/dist/file-preview.js")
	if err != nil {
		t.Fatalf("embedded frontend file-preview.js: %v", err)
	}
	previewSource := string(preview)
	if !strings.Contains(string(script), `invoke("WorkspaceWriteFile"`) {
		t.Fatal("文件详情编辑必须经 Bridge.WorkspaceWriteFile 落盘（不得只在前端留一份假保存）")
	}
	if !strings.Contains(string(script), "writer:") || !strings.Contains(string(script), "confirmSave") {
		t.Fatal("文件预览控制器必须接上写入面与脏关闭的保存选择")
	}
	if !strings.Contains(previewSource, "canEditPreview") || !strings.Contains(previewSource, "serializeEditableText") {
		t.Fatal("文件预览必须按可编辑判定与编码基线（EOL/BOM）写回，而不是把编辑器字符串直接落盘")
	}
	for _, id := range []string{"file-save-modal", "file-save-keep", "file-save-discard", "file-save-cancel"} {
		if !strings.Contains(string(index), `id="`+id+`"`) {
			t.Fatalf("缺少保存选择弹窗元素 %s", id)
		}
	}
}

// TestEmbeddedGitCommitDrilldownWiring：提交记录的两次下钻必须在嵌入前端里真的
// 接起来——点开某一条提交（文件清单）、再点开某个文件（那个提交时的内容）。三处
// 缺一，用户看到的就是"点了没反应"或"内容与抽屉串台"。
//
// 为什么"复用 file-preview 的只读渲染器"也在这里钉：历史版本绝不能落进带编辑面的
// 文件详情抽屉（同名文件会共用一枚 chip，一次 Ctrl+S 就能把历史版本写回工作区），
// 所以渲染分派必须只有一份（file-preview.renderReadOnlyContent），而不是在本面板
// 里重造第二套。
func TestEmbeddedGitCommitDrilldownWiring(t *testing.T) {
	t.Parallel()
	pageGit, err := embeddedFrontend.ReadFile("frontend/dist/page-git.js")
	if err != nil {
		t.Fatalf("embedded frontend page-git.js: %v", err)
	}
	view, err := embeddedFrontend.ReadFile("frontend/dist/git-log-view.js")
	if err != nil {
		t.Fatalf("embedded frontend git-log-view.js: %v", err)
	}
	pageGitSource := string(pageGit)
	viewSource := string(view)
	if !strings.Contains(pageGitSource, `invoke("WorkspaceGitCommitDetail"`) ||
		!strings.Contains(pageGitSource, `"WorkspaceGitCommitFileContent"`) {
		t.Fatal("提交记录下钻必须在 page-git.js 中经 Bridge.WorkspaceGitCommitDetail / WorkspaceGitCommitFileContent")
	}
	if !strings.Contains(pageGitSource, `from "./file-preview.js"`) ||
		!strings.Contains(pageGitSource, "renderReadOnlyContent(") ||
		!strings.Contains(viewSource, `from "./file-preview.js"`) ||
		!strings.Contains(viewSource, "renderReadOnlyContent") {
		t.Fatal("提交内文件内容必须复用 file-preview 的只读渲染器，不得重造第二套")
	}
	if strings.Contains(pageGitSource, "WorkspaceWriteFile") || strings.Contains(pageGitSource, "canEditPreview") ||
		strings.Contains(viewSource, "WorkspaceWriteFile") || strings.Contains(viewSource, "canEditPreview") {
		t.Fatal("提交内文件内容必须只读：不得出现任何写回或编辑入口")
	}
	for _, hook := range []string{"data-git-commit=", "data-git-file=", "data-git-back="} {
		if !strings.Contains(viewSource, hook) {
			t.Fatalf("提交记录三层视图缺少点击凭据 %s", hook)
		}
	}
}

func TestBridgeForwardsScheduledTaskCommands(t *testing.T) {
	t.Parallel()
	fake := newFakeApplication()
	bridge, err := NewBridge(fake.deps(), Options{Title: "Seelex Test", Version: "test"})
	if err != nil {
		t.Fatal(err)
	}

	created, err := bridge.ScheduleTask(assemble.ScheduledTaskSpec{
		Name: "抓职位", Kind: assemble.ScheduledTaskCommand,
		Command: "auto_get_jobs", Enabled: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if created.ID != "sched_1" || created.Name != "抓职位" {
		t.Fatalf("created = %+v", created)
	}
	if fake.scheduledSpec.Name != "抓职位" || fake.scheduledSpec.Command != "auto_get_jobs" {
		t.Fatalf("schedule not forwarded: %+v", fake.scheduledSpec)
	}

	runAt := time.Now().Add(time.Hour).Truncate(time.Second)
	if _, err := bridge.ScheduleTask(assemble.ScheduledTaskSpec{
		Name: "one-shot", Kind: assemble.ScheduledTaskPrompt, Prompt: "P", RunAt: runAt,
	}); err != nil {
		t.Fatal(err)
	}
	if !fake.scheduledSpec.RunAt.Equal(runAt) {
		t.Fatalf("one-shot runAt not forwarded: %+v", fake.scheduledSpec)
	}

	// 编辑：ID 是操作键，定义走同一份 spec 形状（面板新建/编辑共用一套控件）。
	updated, err := bridge.UpdateScheduledTask("sched_1", assemble.ScheduledTaskSpec{
		Name: "抓职位（改）", Kind: assemble.ScheduledTaskPrompt, Prompt: "换个提示词",
		WorkspaceID: "ws_1", PermissionTier: "auto", Plugins: []string{"cad"}, Enabled: true,
		ReasoningEffort: "low", LoopLimit: 48,
	})
	if err != nil {
		t.Fatal(err)
	}
	if updated.ID != "sched_1" || updated.Name != "抓职位（改）" {
		t.Fatalf("updated = %+v", updated)
	}
	if fake.updatedTaskID != "sched_1" || fake.scheduledSpec.Prompt != "换个提示词" || fake.scheduledSpec.WorkspaceID != "ws_1" {
		t.Fatalf("update not forwarded: id=%q spec=%+v", fake.updatedTaskID, fake.scheduledSpec)
	}
	// 装配（权限档位 + 插件）是定义的一部分，编辑时同样整份转发。
	if fake.scheduledSpec.PermissionTier != "auto" || len(fake.scheduledSpec.Plugins) != 1 || fake.scheduledSpec.Plugins[0] != "cad" {
		t.Fatalf("assembly not forwarded: %+v", fake.scheduledSpec)
	}
	// 执行参数（思考强度 / 循环次数）同样整份转发（默认值由 application 落，桥不改写）。
	if fake.scheduledSpec.ReasoningEffort != "low" || fake.scheduledSpec.LoopLimit != 48 {
		t.Fatalf("run params not forwarded: (%q, %d)", fake.scheduledSpec.ReasoningEffort, fake.scheduledSpec.LoopLimit)
	}

	if err := bridge.CancelScheduledTask("sched_1"); err != nil {
		t.Fatal(err)
	}
	if fake.cancelledTaskID != "sched_1" {
		t.Fatalf("cancel not forwarded: %q", fake.cancelledTaskID)
	}
}

func TestBridgeSearchHistoryForwardsQueryAndReturnsAuthoritativeResult(t *testing.T) {
	t.Parallel()
	fake := newFakeApplication()
	fake.searchResult = seelexctxsearch.Result{
		Query: "数据库优化", TotalUnits: 3, IndexedFrames: 2,
		Hits: []seelexctxsearch.Hit{{SegmentID: "compact-a", From: 0, To: 1, Score: 2.5,
			Records: []seelexctxsearch.ChatRecord{{Role: "user", Content: "聊聊数据库索引"}}}},
	}
	bridge, err := NewBridge(fake.deps(), Options{Title: "Seelex Test", Version: "test"})
	if err != nil {
		t.Fatal(err)
	}

	result, err := bridge.SearchHistory("数据库优化", 5)
	if err != nil {
		t.Fatal(err)
	}
	if fake.searchQuery != "数据库优化" || fake.searchLimit != 5 {
		t.Fatalf("search not forwarded: query=%q limit=%d", fake.searchQuery, fake.searchLimit)
	}
	if len(result.Hits) != 1 || result.Hits[0].SegmentID != "compact-a" {
		t.Fatalf("result not relayed as authoritative: %+v", result)
	}
}

// TestBridgeCancelChatForwardsOnce：取消对象的归属判断在 application 层
// （视图会话当前回合），Bridge 不得再用空 id 重试兜底。
func TestBridgeCancelChatForwardsOnce(t *testing.T) {
	fake := &recordingCancelApplication{fakeApplication: newFakeApplication()}
	deps := fake.fakeApplication.deps()
	deps.Turn = fake
	bridge, err := NewBridge(deps, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if cancelled, cancelErr := bridge.CancelChat("old-request"); cancelErr != nil || !cancelled {
		t.Fatal("CancelChat should forward the application result")
	}
	if len(fake.calls) != 1 || fake.calls[0] != "old-request" {
		t.Fatalf("cancel calls = %#v, want a single forwarded request id", fake.calls)
	}
}

// TestBridgeArchiveSessionForwardsOnce C2：ArchiveSession 只转发一次到
// application（门控在 application 层），Bridge 不重试、不伪造归档状态。
func TestBridgeArchiveSessionForwardsOnce(t *testing.T) {
	fake := newFakeApplication()
	bridge, err := NewBridge(fake.deps(), Options{})
	if err != nil {
		t.Fatal(err)
	}
	if err := bridge.ArchiveSession("session-a"); err != nil {
		t.Fatalf("ArchiveSession: %v", err)
	}
	if fake.archivedSession != "session-a" {
		t.Fatalf("archived session = %q, want session-a", fake.archivedSession)
	}
	if fake.catalogSettles != 1 {
		t.Fatalf("catalog settle waits = %d, want 1", fake.catalogSettles)
	}
}

// TestBridgeSessionReadAPIsForwardOnce C1：冷读宿主面（ListSessions /
// GetSessionTranscript）只转发一次，参数原样到达 application。
func TestBridgeSessionReadAPIsForwardOnce(t *testing.T) {
	fake := &sessionAwareFakeApplication{fakeApplication: newFakeApplication()}
	fake.snapshotMu.Lock()
	fake.snapshot.Sessions = []application.SessionInfo{{ID: "sess-a"}}
	fake.snapshotMu.Unlock()
	bridge, err := NewBridge(fake.deps(), Options{})
	if err != nil {
		t.Fatal(err)
	}
	if got := bridge.ListSessions(); len(got) != 1 || got[0].ID != "sess-a" {
		t.Fatalf("ListSessions relay = %+v", got)
	}
	if fake.listSessionsCalls != 1 {
		t.Fatalf("ListSessions calls = %d, want 1", fake.listSessionsCalls)
	}
	if _, err := bridge.GetSessionTranscript("sess-a", 3, 7); err != nil {
		t.Fatalf("GetSessionTranscript: %v", err)
	}
	if fake.transcriptSession != "sess-a" || fake.transcriptFrom != 3 || fake.transcriptTo != 7 {
		t.Fatalf("transcript range = %q %d..%d, want sess-a 3..7",
			fake.transcriptSession, fake.transcriptFrom, fake.transcriptTo)
	}
}

// serialResumeApp 记录 Resume 进入顺序并可阻塞首个切换。
type serialResumeApp struct {
	*fakeApplication
	mu      sync.Mutex
	started []string
	gate    chan struct{}
}

func (app *serialResumeApp) Resume(_ context.Context, sessionID string) error {
	app.mu.Lock()
	app.started = append(app.started, sessionID)
	app.mu.Unlock()
	<-app.gate
	return nil
}

// TestBridgeSwitchCommandsSerialize 忙时高频事件下并发点击多个会话时，切换
// 命令在 Bridge 串行执行（一次只处理一次切换/重订阅），避免交错。
func TestBridgeSwitchCommandsSerialize(t *testing.T) {
	fake := &serialResumeApp{
		fakeApplication: newFakeApplication(),
		gate:            make(chan struct{}),
	}
	deps := fake.fakeApplication.deps()
	deps.Resume = fake
	bridge, err := NewBridge(deps, Options{})
	if err != nil {
		t.Fatal(err)
	}
	firstDone := make(chan error, 1)
	go func() { firstDone <- bridge.ResumeSession("sess-a") }()
	deadline := time.Now().Add(time.Second)
	for {
		fake.mu.Lock()
		n := len(fake.started)
		fake.mu.Unlock()
		if n > 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("first switch never entered application")
		}
		time.Sleep(2 * time.Millisecond)
	}

	secondDone := make(chan error, 1)
	go func() { secondDone <- bridge.ResumeSession("sess-b") }()
	time.Sleep(30 * time.Millisecond)
	fake.mu.Lock()
	started := append([]string(nil), fake.started...)
	fake.mu.Unlock()
	if len(started) != 1 {
		t.Fatalf("concurrent switch entered application %d times before first finished: %v", len(started), started)
	}
	close(fake.gate)
	if err := <-firstDone; err != nil {
		t.Fatal(err)
	}
	if err := <-secondDone; err != nil {
		t.Fatal(err)
	}
	fake.mu.Lock()
	started = append([]string(nil), fake.started...)
	fake.mu.Unlock()
	if len(started) != 2 || started[0] != "sess-a" || started[1] != "sess-b" {
		t.Fatalf("serialized switch order = %v, want [sess-a sess-b]", started)
	}
}

// TestBridgeSettlesSessionCatalogBeforeReturning 会改变会话目录的命令必须在
// 目录刷新收敛后才返回给 renderer（C3）：否则前端只能靠"列表为空就回填上一次
// 列表"掩盖竞态。
func TestBridgeSettlesSessionCatalogBeforeReturning(t *testing.T) {
	commands := []struct {
		name   string
		invoke func(*Bridge) error
	}{
		{"BeginNewSession", func(bridge *Bridge) error { return bridge.BeginNewSession() }},
		{"DeleteSession", func(bridge *Bridge) error { return bridge.DeleteSession("session-a") }},
		{"ArchiveSession", func(bridge *Bridge) error { return bridge.ArchiveSession("session-a") }},
		{"ForkSessionLatest", func(bridge *Bridge) error {
			_, err := bridge.ForkSessionLatest("session-a")
			return err
		}},
		{"SetSessionMeta", func(bridge *Bridge) error {
			return bridge.SetSessionMeta("session-a", true, "alias", 1)
		}},
	}
	for _, command := range commands {
		command := command
		t.Run(command.name, func(t *testing.T) {
			fake := newFakeApplication()
			fake.catalogGate = make(chan struct{})
			bridge, err := NewBridge(fake.deps(), Options{})
			if err != nil {
				t.Fatal(err)
			}
			returned := make(chan error, 1)
			go func() { returned <- command.invoke(bridge) }()

			select {
			case err := <-returned:
				t.Fatalf("%s returned before the session catalog settled (err=%v)", command.name, err)
			case <-time.After(50 * time.Millisecond):
			}
			close(fake.catalogGate)
			select {
			case err := <-returned:
				if err != nil {
					t.Fatalf("%s: %v", command.name, err)
				}
			case <-time.After(5 * time.Second):
				t.Fatalf("%s did not return after the session catalog settled", command.name)
			}
			if fake.catalogSettles != 1 {
				t.Fatalf("catalog settle waits = %d, want exactly 1", fake.catalogSettles)
			}
		})
	}
}

type closeFakeApplication struct {
	*fakeApplication
	waitStarted    chan struct{}
	idle           chan struct{}
	mu             sync.Mutex
	beginCalls     int
	waitCalls      int
	cancelCalls    int
	cancelAllCalls int
	waitStartOnce  sync.Once
}

func (fake *closeFakeApplication) CancelChat(_ context.Context, requestID string) (bool, error) {
	fake.mu.Lock()
	fake.cancelled = requestID
	fake.cancelCalls++
	fake.mu.Unlock()
	// 模拟取消后收尾完成（旧宿主只有视图会话，取消即空闲）。
	select {
	case <-fake.idle:
	default:
		close(fake.idle)
	}
	return true, nil
}

func (fake *closeFakeApplication) CancelAllChats(_ context.Context) {
	fake.mu.Lock()
	fake.cancelAllCalls++
	fake.mu.Unlock()
	select {
	case <-fake.idle:
	default:
		close(fake.idle)
	}
}

func newCloseFakeApplication(running bool) *closeFakeApplication {
	fake := newFakeApplication()
	fake.snapshotMu.Lock()
	fake.snapshot.Chat.Running = running
	fake.snapshotMu.Unlock()
	return &closeFakeApplication{
		fakeApplication: fake,
		waitStarted:     make(chan struct{}),
		idle:            make(chan struct{}),
	}
}

func (fake *closeFakeApplication) BeginGracefulShutdown(_ context.Context) {
	fake.mu.Lock()
	fake.beginCalls++
	fake.mu.Unlock()
}

func (fake *closeFakeApplication) WaitForIdle(ctx context.Context) error {
	fake.mu.Lock()
	fake.waitCalls++
	fake.mu.Unlock()
	fake.waitStartOnce.Do(func() { close(fake.waitStarted) })
	select {
	case <-fake.idle:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// activityCloseFakeApplication 模拟生产 application.Service（G0c）：视图
// 快照可能空闲，但后台会话仍在运行；取消动作覆盖全部运行中会话。
type activityCloseFakeApplication struct {
	*closeFakeApplication
	anyRunning     bool
	cancelAllCalls int
}

func newActivityCloseFakeApplication(viewRunning, anyRunning bool) *activityCloseFakeApplication {
	return &activityCloseFakeApplication{
		closeFakeApplication: newCloseFakeApplication(viewRunning),
		anyRunning:           anyRunning,
	}
}

func (fake *activityCloseFakeApplication) AnyChatRunning(_ context.Context) bool {
	return fake.anyRunning
}

// CancelAllChats 模拟取消全部运行中会话：取消后各 runChat 收尾并把进程
// 标记 idle（WaitForIdle 因此收敛）。
func (fake *activityCloseFakeApplication) CancelAllChats(_ context.Context) {
	fake.mu.Lock()
	fake.cancelAllCalls++
	fake.mu.Unlock()
	select {
	case <-fake.idle:
	default:
		close(fake.idle)
	}
}

// TestTrayQuitWaitsForRunningChat —— P2 口径：**托盘"退出"**才等会话收尾。
//
// （关窗不再进入这条路径：关窗恒隐藏，见 tray_test.go 的判据 1/2/4。）
func TestTrayQuitWaitsForRunningChat(t *testing.T) {
	t.Parallel()
	fake := newCloseFakeApplication(true)
	quit := make(chan struct{}, 1)
	coordinator := newCloseCoordinator(fake, func() { quit <- struct{}{} })

	// 先关窗：只隐藏，绝不进入收尾——这是"关窗恒隐藏"的钉子。
	if !coordinator.BeforeClose() {
		t.Fatal("running chat must prevent native window close")
	}
	fake.mu.Lock()
	begun := fake.beginCalls
	fake.mu.Unlock()
	if begun != 0 {
		t.Fatalf("关窗不许拒新活（begin=%d）：关窗 ≠ 退出", begun)
	}
	go coordinator.QuitFromTray()
	select {
	case <-fake.waitStarted:
	case <-time.After(time.Second):
		t.Fatal("idle wait did not start")
	}
	select {
	case <-quit:
		t.Fatal("application quit before chat became idle")
	default:
	}

	close(fake.idle)
	select {
	case <-quit:
	case <-time.After(time.Second):
		t.Fatal("application did not quit after chat became idle")
	}
	if coordinator.BeforeClose() {
		t.Fatal("coordinator must permit the programmatic close")
	}
	fake.mu.Lock()
	defer fake.mu.Unlock()
	if fake.beginCalls != 1 || fake.waitCalls != 1 {
		t.Fatalf("unexpected close coordination calls: begin=%d wait=%d", fake.beginCalls, fake.waitCalls)
	}
}

// TestTrayQuitWaitsForBackgroundRunningChat G0c 回归（P2 口径）：视图会话空闲
// （Snapshot.Chat.Running=false）而后台会话在跑时，**托盘"退出"**仍要等后台会话
// 收尾——只等视图快照会让后台那一轮在进程退出时被硬切。
func TestTrayQuitWaitsForBackgroundRunningChat(t *testing.T) {
	t.Parallel()
	fake := newActivityCloseFakeApplication(false, true)
	quit := make(chan struct{}, 1)
	coordinator := newCloseCoordinator(fake, func() { quit <- struct{}{} })

	go coordinator.QuitFromTray()
	select {
	case <-fake.waitStarted:
	case <-time.After(time.Second):
		t.Fatal("idle wait did not start for background running chat")
	}
	select {
	case <-quit:
		t.Fatal("application quit while the background session was still running")
	default:
	}

	close(fake.idle)
	select {
	case <-quit:
	case <-time.After(time.Second):
		t.Fatal("application did not quit after the background session became idle")
	}
	fake.mu.Lock()
	defer fake.mu.Unlock()
	if fake.beginCalls != 1 || fake.waitCalls != 1 || fake.cancelAllCalls != 0 {
		t.Fatalf("unexpected close coordination calls: begin=%d wait=%d cancelAll=%d",
			fake.beginCalls, fake.waitCalls, fake.cancelAllCalls)
	}
}

// TestTrayQuitOnIdleQuitsImmediately —— 空闲时托盘"退出"仍走同一段收尾
// （拒新活一次后立刻退）。关窗在空闲时也只是隐藏（断言在 tray_test.go 判据 1）。
func TestTrayQuitOnIdleQuitsImmediately(t *testing.T) {
	t.Parallel()
	fake := newCloseFakeApplication(false)
	quit := make(chan struct{}, 1)
	coordinator := newCloseCoordinator(fake, func() { quit <- struct{}{} })
	coordinator.QuitFromTray()
	select {
	case <-quit:
	case <-time.After(time.Second):
		t.Fatal("空闲时托盘退出必须立刻收尾")
	}
	fake.mu.Lock()
	defer fake.mu.Unlock()
	if fake.beginCalls != 1 || fake.waitCalls != 0 {
		t.Fatalf("unexpected idle quit calls: begin=%d wait=%d", fake.beginCalls, fake.waitCalls)
	}
}

func TestTrayQuitCancelsStalledChatAndQuits(t *testing.T) {
	t.Parallel()
	fake := newCloseFakeApplication(true)
	quit := make(chan struct{}, 1)
	coordinator := newCloseCoordinatorWithTimeout(fake, func() { quit <- struct{}{} }, 10*time.Millisecond)

	go coordinator.QuitFromTray()
	select {
	case <-fake.waitStarted:
	case <-time.After(time.Second):
		t.Fatal("idle wait did not start")
	}
	select {
	case <-quit:
	case <-time.After(time.Second):
		t.Fatal("stalled chat did not force the native quit path")
	}
	if coordinator.BeforeClose() {
		t.Fatal("forced quit must permit the programmatic close")
	}
	fake.mu.Lock()
	defer fake.mu.Unlock()
	// 超时后取消全部运行中会话，随后等待取消收尾（第二次 WaitForIdle 立即返回）。
	if fake.beginCalls != 1 || fake.waitCalls != 2 || fake.cancelAllCalls != 1 || fake.cancelCalls != 0 {
		t.Fatalf("stalled close calls = begin:%d wait:%d cancelAll:%d cancel:%d",
			fake.beginCalls, fake.waitCalls, fake.cancelAllCalls, fake.cancelCalls)
	}
}

// TestCloseCoordinatorCancelsAllRunningSessionsAfterTimeout G0c 超时路径：
// 生产宿主取消全部运行中会话（不只视图），并等待其收尾（逐会话 flush）。
func TestTrayQuitCancelsAllRunningSessionsAfterTimeout(t *testing.T) {
	t.Parallel()
	fake := newActivityCloseFakeApplication(false, true)
	quit := make(chan struct{}, 1)
	coordinator := newCloseCoordinatorWithTimeout(fake, func() { quit <- struct{}{} }, 10*time.Millisecond)

	go coordinator.QuitFromTray()
	select {
	case <-fake.waitStarted:
	case <-time.After(time.Second):
		t.Fatal("idle wait did not start")
	}
	select {
	case <-quit:
	case <-time.After(time.Second):
		t.Fatal("stalled background chat did not force the native quit path")
	}
	if coordinator.BeforeClose() {
		t.Fatal("forced quit must permit the programmatic close")
	}
	fake.mu.Lock()
	defer fake.mu.Unlock()
	if fake.beginCalls != 1 || fake.waitCalls != 2 || fake.cancelAllCalls != 1 || fake.cancelCalls != 0 {
		t.Fatalf("stalled close calls = begin:%d wait:%d cancelAll:%d legacyCancel:%d",
			fake.beginCalls, fake.waitCalls, fake.cancelAllCalls, fake.cancelCalls)
	}
}

func TestBridgeRelaysApplicationEvents(t *testing.T) {
	t.Parallel()
	fake := newFakeApplication()
	bridge, err := NewBridge(fake.deps(), Options{})
	if err != nil {
		t.Fatal(err)
	}

	emitted := make(chan emittedEvent, 4)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	bridge.Start(ctx, func(_ context.Context, name string, payload any) {
		emitted <- emittedEvent{name: name, payload: payload}
	})
	defer bridge.Stop()

	ready := waitEmitted(t, emitted)
	if ready.name != "seelex:ready" {
		t.Fatalf("first event = %q, want seelex:ready", ready.name)
	}

	published := fake.hub.Publish(application.EventRuntimeChanged, 2, "", map[string]string{"plugin": "default"})
	relayed := waitEmitted(t, emitted)
	if relayed.name != eventName {
		t.Fatalf("relayed event name = %q, want %q", relayed.name, eventName)
	}
	event, ok := relayed.payload.(application.Event)
	if !ok {
		t.Fatalf("relayed payload type = %T", relayed.payload)
	}
	if event.ProtocolVersion != application.ProtocolVersion || event.Seq != published.Seq || event.Kind != published.Kind {
		t.Fatalf("relayed event = %#v, want %#v", event, published)
	}
}

func TestBridgeRelaysToolCompletedEventToFrontend(t *testing.T) {
	t.Parallel()
	fake := newFakeApplication()
	bridge, err := NewBridge(fake.deps(), Options{})
	if err != nil {
		t.Fatal(err)
	}

	emitted := make(chan emittedEvent, 4)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	bridge.Start(ctx, func(_ context.Context, name string, payload any) {
		emitted <- emittedEvent{name: name, payload: payload}
	})
	defer bridge.Stop()
	_ = waitEmitted(t, emitted)

	want := application.Message{
		ID: "tool-result-1", Role: "tool_result", Content: `{"stdout":"ok"}`,
		Tool: &application.ToolCall{ID: "tool-1", Name: "bash", Status: dto.ToolEventSuccess, Result: `{"stdout":"ok"}`},
	}
	published := fake.hub.Publish(application.EventToolCompleted, 2, "request-1", want)
	relayed := waitEmitted(t, emitted)
	if relayed.name != eventName {
		t.Fatalf("relayed event name = %q, want %q", relayed.name, eventName)
	}
	event, ok := relayed.payload.(application.Event)
	if !ok {
		t.Fatalf("relayed payload type = %T", relayed.payload)
	}
	// 同上：`RequestID` 不过界（见 bridge_session_test.go 的说明）。
	if event.Kind != application.EventToolCompleted || event.Seq != published.Seq {
		t.Fatalf("relayed tool completion = %#v, want %#v", event, published)
	}
	var got application.Message
	if err := json.Unmarshal(event.Payload, &got); err != nil {
		t.Fatal(err)
	}
	if got.Tool == nil || got.Tool.Name != "bash" || got.Tool.Status != dto.ToolEventSuccess || got.Tool.Result != want.Tool.Result {
		t.Fatalf("frontend tool completion payload = %#v", got)
	}
}

func TestBridgeRelaysSubagentToolEventsToSeelexEvent(t *testing.T) {
	t.Parallel()
	fake := newFakeApplication()
	bridge, err := NewBridge(fake.deps(), Options{})
	if err != nil {
		t.Fatal(err)
	}

	emitted := make(chan emittedEvent, 4)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	bridge.Start(ctx, func(_ context.Context, name string, payload any) {
		emitted <- emittedEvent{name: name, payload: payload}
	})
	defer bridge.Stop()
	_ = waitEmitted(t, emitted)

	payload := application.SubagentToolEvent{
		ID: "subtool-1", NodeID: "worker", Name: "read_file",
		Status: dto.ToolEventSuccess, Result: "done",
	}
	published := fake.hub.Publish(application.EventSubagentToolCompleted, 3, "request-1", payload)
	relayed := waitEmitted(t, emitted)
	if relayed.name != eventName {
		t.Fatalf("relayed event name = %q, want %q", relayed.name, eventName)
	}
	event, ok := relayed.payload.(application.Event)
	if !ok {
		t.Fatalf("relayed payload type = %T", relayed.payload)
	}
	// 同上：`RequestID` 不过界。
	if event.Kind != application.EventSubagentToolCompleted || event.Seq != published.Seq {
		t.Fatalf("relayed event = %#v, want subagent completion %#v", event, published)
	}
	var decoded application.SubagentToolEvent
	if err := json.Unmarshal(event.Payload, &decoded); err != nil {
		t.Fatal(err)
	}
	if decoded.ID != payload.ID || decoded.NodeID != payload.NodeID || decoded.Result != "done" {
		t.Fatalf("relayed subagent payload = %#v", decoded)
	}
}

func TestEmbeddedFrontendExists(t *testing.T) {
	t.Parallel()
	for _, name := range []string{
		"frontend/dist/index.html", "frontend/dist/app.js", "frontend/dist/components.js",
		"frontend/dist/protocol.js", "frontend/dist/client-state.js", "frontend/dist/conversation-view.js",
		"frontend/dist/chat-view.js", "frontend/dist/runtime-events.js", "frontend/dist/composer-knobs.js", "frontend/dist/knob-slider.js", "frontend/dist/release-window.js", "frontend/dist/plan-dsl.js", "frontend/dist/tree-fork.js", "frontend/dist/styles.css",
	} {
		if _, err := embeddedFrontend.ReadFile(name); err != nil {
			t.Fatalf("embedded frontend %q: %v", name, err)
		}
	}
	index, err := embeddedFrontend.ReadFile("frontend/dist/index.html")
	if err != nil {
		t.Fatal(err)
	}
	script, err := embeddedFrontend.ReadFile("frontend/dist/app.js")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(index), `id="session-list"`) || !strings.Contains(string(script), "renderSessions") {
		t.Fatal("embedded frontend does not include the session list")
	}
	// 无标题回退是「未命名会话」（2026-11-12 口径，QA 2026-11-13 M3 复核生效）：
	// 裸 session id 只属于 tooltip/调试面，不进侧栏条目正文；动作键仍用完整 id。
	// QA 2026-11-13 M3 整改后判据收敛为 sidebar.sessionDisplayTitle 一份
	// （别名 > 行名 > 标题记忆 > "未命名会话"），sessionRow 委托它并喂入标题
	// 记忆兜住"切走会话标题回退"。
	sidebar, err := embeddedFrontend.ReadFile("frontend/dist/sidebar.js")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(script), `sessionDisplayTitle(session, sessionTitleFromMemory(session.id))`) ||
		!strings.Contains(string(sidebar), `"未命名会话"`) ||
		!strings.Contains(string(script), `data-session="${escapeHtml(session.id)}"`) {
		t.Fatal("session list must render display names while keeping IDs as action keys")
	}
	if !strings.Contains(string(script), `from "./plan-dsl.js"`) {
		t.Fatal("embedded frontend does not load the Plan JSON DSL renderer")
	}
	if !strings.Contains(string(script), `invoke("AckEvents"`) ||
		!strings.Contains(string(script), `invoke("ReplayEvents"`) {
		t.Fatal("embedded frontend must report its applied delivery_seq and replay gaps incrementally (C4)")
	}
	if strings.Contains(string(script), "active-chat-sync") {
		t.Fatal("running-chat reconciliation must not fall back to periodic Snapshot polling")
	}
	if strings.Contains(string(script), "nodeDetailPollTimer") ||
		strings.Contains(string(script), "refreshNodeDetail(nodeID, generation), 2000") {
		t.Fatal("subagent detail must not fall back to 2s polling (G7)")
	}
	// 条目详情弹窗只保留三块数据面（会话记录/上下文/功能打点）：不再订阅
	// 第一视角流，也不再有流式生命周期（SubagentDetailStream* / seelex:subagent_live）。
	if !strings.Contains(string(script), `invoke("SubagentSessionDetail"`) {
		t.Fatal("subagent detail must be pulled through the SubagentSessionDetail data surface")
	}
	if strings.Contains(string(script), "SubagentDetailStreamStart") ||
		strings.Contains(string(script), "SubagentDetailStreamStop") ||
		strings.Contains(string(script), "seelex:subagent_live") ||
		strings.Contains(string(script), "nodeDetailLiveAssistant") {
		t.Fatal("detail window must not subscribe live streams (only conversation/context/instrumentation)")
	}
	if !strings.Contains(string(script), `from "./live-diag.js"`) ||
		!strings.Contains(string(script), "onDiag: stats => liveDiag.update(stats)") {
		t.Fatal("GUI must wire the live freshness diagnostic badge (event/refresh/gap/buffer counters)")
	}
	// 权限 v2 S4b（2026-11-22）：四模式单选 + 「允许操作电脑」开关是新的唯一入口。
	// 旧面（权限向量 / 档位芯片 / 旧档位键）必须彻底退场，新的桥面与快照字段必须
	// 真的被脚本消费——否则又会出现"桥方法在、界面不接"的空转链。
	for _, want := range []string{
		`invoke("SetPermissionProfile"`,
		`invoke("SetAllowDesktop"`,
		`invoke("SetAllowNet"`,
		`permission_profile`,
		`permission_profiles`,
		`allow_desktop`,
		`allow_net`,
	} {
		if !strings.Contains(string(script), want) {
			t.Fatalf("四模式入口必须接线，脚本缺少 %q", want)
		}
	}
	for _, gone := range []string{
		`PermissionVector`,
		`SetPermissionVector`,
		`SetPermissionTier`,
		`permission_tier`,
		`permissionVectorCommitted`,
	} {
		if strings.Contains(string(script), gone) {
			t.Fatalf("permission vector / tier UI must be gone, found %q", gone)
		}
	}
	// 四模式纯计算模块被 app.js 消费；旧 permission-tier.js 不得回流。
	if !strings.Contains(string(script), `from "./permission-profile.js"`) {
		t.Fatal("app.js must consume permission-profile.js (four-mode single source)")
	}
	if strings.Contains(string(script), `from "./permission-tier.js"`) {
		t.Fatal("app.js must not consume permission-tier.js after the permission panel retirement")
	}
	// index.html 侧：四模式单选宿主 + 桌面开关 + 计划模式静态提示必须在模板里；
	// 旧芯片 DOM（perm-toggle / perm-menu）不得回流。
	for _, want := range []string{
		`id="perm-profile-group"`,
		`id="allow-desktop"`,
		`id="perm-plan-hint"`,
		`计划模式：只读提案，写入会被拒绝`,
	} {
		if !strings.Contains(string(index), want) {
			t.Fatalf("index.html 缺少权限 v2 四模式入口节点 %q", want)
		}
	}
	for _, gone := range []string{`id="perm-toggle"`, `id="perm-menu"`, `class="perm-picker"`} {
		if strings.Contains(string(index), gone) {
			t.Fatalf("旧权限芯片 DOM 必须不在，found %q", gone)
		}
	}
	if !strings.Contains(string(script), `from "./perf-hooks.js"`) || !strings.Contains(string(script), `createPerfHooks`) || !strings.Contains(string(script), `invoke("PerfStats")`) || !strings.Contains(string(script), `invoke("ToolResultContent"`) {
		t.Fatal("embedded frontend must wire performance hooks and result_ref loading")
	}
	// 2026-10-31 用户口径：顶栏那串读数（连接点 / provider·model / 用量 / 两个诊断徽标）
	// 整批删掉，顶栏改成 exe 的标题栏。徽标宿主因此不该再出现在 index.html 里，而诊断
	// 数据面仍在（window.__seelexPerf / window.__seelexLiveDiag，见 app.js）。
	if strings.Contains(string(index), `id="perf-badge-host"`) || strings.Contains(string(index), `id="live-diag-host"`) {
		t.Fatal("topbar readouts are gone: badge hosts must not be in index.html")
	}
	if !strings.Contains(string(script), `window.__seelexPerf = perfHooks`) ||
		!strings.Contains(string(script), `window.__seelexLiveDiag = liveDiag`) {
		t.Fatal("diagnostics must stay reachable on window even though the badges are gone")
	}
	// 顶栏 = 窗口标题栏：系统标题栏由 Wails Frameless 去掉，键帽三件套与拖窗契约在
	// index.html（按钮）与 window-controls.js（接线）里。
	if !strings.Contains(string(index), `id="window-controls"`) ||
		!strings.Contains(string(index), `class="titlebar-drag"`) ||
		!strings.Contains(string(index), `id="window-close"`) {
		t.Fatal("embedded frontend must ship the frameless titlebar (drag area + window controls)")
	}
	if !strings.Contains(string(script), `from "./window-controls.js"`) ||
		!strings.Contains(string(script), `createWindowControls(`) {
		t.Fatal("window controls must be wired through ./window-controls.js")
	}
	components, err := embeddedFrontend.ReadFile("frontend/dist/components.js")
	if err != nil {
		t.Fatal(err)
	}
	componentSource := string(components)
	if !strings.Contains(componentSource, `class="tool-call-summary"`) ||
		!strings.Contains(componentSource, `data-tool-trajectory`) ||
		!strings.Contains(componentSource, `renderToolIODetail`) ||
		!strings.Contains(componentSource, `"入参 JSON"`) ||
		!strings.Contains(componentSource, `"出参 JSON"`) ||
		!strings.Contains(componentSource, `data-load-ref`) ||
		!strings.Contains(componentSource, `class="trajectory-json-value"`) ||
		!strings.Contains(componentSource, `reasoning_content`) {
		t.Fatal("chat view must render one-line tool rows with an expandable IN/OUT drawer linked to the trajectory view")
	}
	trajectory, err := embeddedFrontend.ReadFile("frontend/dist/trajectory.js")
	if err != nil {
		t.Fatal(err)
	}
	trajectorySource := string(trajectory)
	if !strings.Contains(trajectorySource, `renderToolIODetail`) ||
		!strings.Contains(trajectorySource, "renderTrajectoryInspector") ||
		!strings.Contains(trajectorySource, "trajectory-inspector-shell") ||
		!strings.Contains(trajectorySource, "limitText(output, 4000") ||
		!strings.Contains(trajectorySource, "renderToolIODetail({") {
		t.Fatal("trajectory inspector must reuse the shared input/output renderer and keep bounded previews")
	}
	if !strings.Contains(trajectorySource, "renderContextAxis") || !strings.Contains(trajectorySource, "trajectory-think") {
		t.Fatal("trajectory view must include the context axis and the full THINK panel")
	}
	planDsl, err := embeddedFrontend.ReadFile("frontend/dist/plan-dsl.js")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(planDsl), `data-node-tab="conversation"`) ||
		!strings.Contains(string(planDsl), `data-node-tab="context"`) ||
		!strings.Contains(string(planDsl), `data-node-tab="instrumentation"`) {
		t.Fatal("plan DSL detail modal must expose the conversation/context/instrumentation tabs")
	}
	if strings.Contains(string(planDsl), `data-node-tab="live"`) ||
		strings.Contains(string(planDsl), `data-node-tab="timeline"`) ||
		strings.Contains(string(planDsl), `data-node-tab="tools"`) ||
		strings.Contains(string(planDsl), `data-node-tab="output"`) ||
		strings.Contains(string(planDsl), "nodeDetailLiveAssistant") ||
		strings.Contains(string(planDsl), "renderNodeWorktree") {
		t.Fatal("detail modal must not render the removed live/timeline/tools/output/worktree surfaces")
	}
	// 轨迹多线谱与上下文轴分页：轨定义集中在 trajectory.AXIS_LANES，轴分页由
	// 滚轮翻页 + Shift+滚轮换页大小驱动（trajectory-view.js），页大小档位与
	// 页窗口计算是纯函数（可脱 DOM 单测）。
	if !strings.Contains(trajectorySource, "AXIS_LANES") ||
		!strings.Contains(trajectorySource, "AXIS_PAGE_SIZE_STEPS") ||
		!strings.Contains(trajectorySource, "resolveAxisPage") ||
		!strings.Contains(trajectorySource, "axisWheelStep") {
		t.Fatal("trajectory must define axis lanes plus wheel/page-size paging primitives")
	}
	trajectoryView, err := embeddedFrontend.ReadFile("frontend/dist/trajectory-view.js")
	if err != nil {
		t.Fatal(err)
	}
	trajectoryViewSource := string(trajectoryView)
	if !strings.Contains(trajectoryViewSource, `addEventListener("wheel"`) ||
		!strings.Contains(trajectoryViewSource, "event.shiftKey") ||
		!strings.Contains(trajectoryViewSource, "stepAxisPageSize") {
		t.Fatal("context axis must page on wheel and resize the page on Shift+wheel")
	}
	// 右侧索引只索引会话内**全量用户输入**：数据面来自 Bridge.SessionInputIndex，
	// 刻度表只认用户行（旧的多类别刻度归一化已删），点击未加载刻度必须经宿主
	// 回读通道（locateInput）再定位，不静默空转。
	if !strings.Contains(string(script), `invoke("SessionInputIndex"`) ||
		!strings.Contains(string(script), "locateInput: locateInputByReadBack") ||
		!strings.Contains(string(script), "conversationView.inputIndex(payload)") {
		t.Fatal("GUI must wire the full-session user-input index and its read-back locator")
	}
	wheel, err := embeddedFrontend.ReadFile("frontend/dist/conversation-wheel.js")
	if err != nil {
		t.Fatal(err)
	}
	wheelSource := string(wheel)
	if !strings.Contains(wheelSource, "isUserWheelKind") ||
		!strings.Contains(wheelSource, "planInputLocate") ||
		!strings.Contains(wheelSource, "locateInput") ||
		strings.Contains(wheelSource, "normalizeWheelKind") {
		t.Fatal("conversation wheel must index user inputs only and plan read-back locating")
	}
	// 节点详情已从二级弹窗迁为右栏详情子页（#node-detail-page .right-detail-source hidden），
	// 经 openDetailPage 挂载到页面宿主；内容按框内宽度自适应（overflow-wrap:anywhere）。
	if !strings.Contains(string(index), `id="node-detail-page" class="right-detail-source hidden"`) ||
		!strings.Contains(string(index), `class="modal-card node-detail-card"`) ||
		!strings.Contains(string(script), `openDetailPage(nodeDetailPageId(nodeKey), "node-detail-page"`) {
		t.Fatal("node detail must be mounted as a right-detail-source subpage via openDetailPage")
	}
	stylesCSS, err := embeddedFrontend.ReadFile("frontend/dist/styles.css")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(stylesCSS), "overflow-wrap: anywhere") {
		t.Fatal("detail modal content must auto-fit the host width")
	}
	if !strings.Contains(string(index), `data-icon="command"`) || !strings.Contains(string(index), `data-icon="send"`) {
		t.Fatal("primary GUI actions must use icon controls")
	}
	html := string(index)
	navStart := strings.Index(html, `<aside class="nav-panel"`)
	leftStart := strings.Index(html, `<aside class="left-panel task-panel panel">`)
	rightStart := strings.Index(html, `<aside class="right-panel panel">`)
	if navStart < 0 || leftStart < 0 || rightStart < 0 || leftStart < navStart {
		t.Fatal("embedded frontend sidebars are incomplete")
	}
	leftEnd := strings.Index(html[leftStart:], `</aside>`)
	rightEnd := strings.Index(html[rightStart:], `</aside>`)
	runtimeStart := strings.Index(html, `id="runtime-modal"`)
	reasoningStart := strings.Index(html, `id="reasoning-effort-control"`)
	loopStart := strings.Index(html, `id="loop-limit-control"`)
	if leftEnd < 0 || rightEnd < 0 || runtimeStart < 0 || reasoningStart < 0 || loopStart < 0 {
		t.Fatal("embedded frontend layout regions are incomplete")
	}
	leftPanel := html[leftStart : leftStart+leftEnd]
	rightPanel := html[rightStart : rightStart+rightEnd]
	runtimeModal := html[runtimeStart:]
	if !strings.Contains(leftPanel, `id="plugin-list"`) || strings.Contains(rightPanel, `id="plugin-list"`) || strings.Contains(runtimeModal, `id="plugin-list"`) {
		t.Fatal("plugins must be rendered in the task-list column, not the runtime modal")
	}
	if strings.Contains(leftPanel, `id="skill-list"`) || strings.Contains(runtimeModal, `id="skill-list"`) || !strings.Contains(html, `id="plugin-management"`) {
		t.Fatal("skills must be rendered in the middle plugin manager, not the task list or runtime modal")
	}
	// 运行参数分两处：思考强度贴发送键（在 composer 里，先于 Runtime modal），循环次数
	// 与「无限循环」勾选落在 Runtime modal 内——循环是运行期预算，改在运行状态弹窗里。
	// 一次同时改两项的 Effort 档位拉条已下线（档位只经 `/effort` 命令切换），这里一并
	// 钉"档位控件不许再回来"。
	if reasoningStart > runtimeStart || loopStart < runtimeStart ||
		strings.Contains(runtimeModal, `id="reasoning-effort-range"`) ||
		!strings.Contains(runtimeModal, `id="loop-limit-range"`) ||
		!strings.Contains(runtimeModal, `id="loop-limit-infinite"`) ||
		strings.Contains(html, `id="effort-control"`) ||
		!strings.Contains(string(script), "createComposerKnobs") {
		t.Fatal("思考强度必须在 composer（先于 Runtime modal），循环次数与「无限循环」必须在 Runtime modal 内，且档位滑杆不许再回到界面上")
	}
	pageStatus, err := embeddedFrontend.ReadFile("frontend/dist/page-status.js")
	if err != nil {
		t.Fatal(err)
	}
	pageFiles, err := embeddedFrontend.ReadFile("frontend/dist/page-files.js")
	if err != nil {
		t.Fatal(err)
	}
	pageWorkbench, err := embeddedFrontend.ReadFile("frontend/dist/page-workbench.js")
	if err != nil {
		t.Fatal(err)
	}
	rightPages, err := embeddedFrontend.ReadFile("frontend/dist/right-pages.js")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(rightPanel, `id="right-pages-host"`) ||
		!strings.Contains(rightPanel, `id="right-page-stack"`) ||
		!strings.Contains(string(rightPages), `id: "status"`) ||
		!strings.Contains(string(rightPages), `id: "files"`) ||
		!strings.Contains(string(pageFiles), `createWorkTreeView`) ||
		!strings.Contains(string(pageFiles), `WorkspaceFileCount`) {
		t.Fatal("right sidebar must host right-pages-host and wire status/files pages with worktree + file count")
	}
	if strings.Contains(html, `id="work-table-open"`) || strings.Contains(html, `id="work-table-modal"`) || !strings.Contains(string(rightPages), `id: "workbench"`) {
		t.Fatal("工作台必须内联渲染在右栏页面体系中，不再保留打开按钮或表格弹窗")
	}
	if !strings.Contains(string(pageWorkbench), "renderWorkbenchSummary(") {
		t.Fatal("工作台内联摘要必须由 page-workbench.js 接入 workbench-summary.js")
	}
	editorStart := strings.Index(html, `id="scheduled-editor"`)
	mainStart := strings.Index(html, `<main class="workspace">`)
	mainEnd := strings.Index(html[mainStart:], `</main>`)
	if editorStart < mainStart || mainStart < 0 || mainEnd < 0 || editorStart > mainStart+mainEnd {
		t.Fatal("定时任务编辑器必须挂在中间会话工作区，不得回到弹窗")
	}
	if strings.Contains(html, `id="scheduled-task-modal"`) || strings.Contains(html, `id="scheduled-table-modal"`) {
		t.Fatal("定时任务不得继续使用弹窗或表格弹窗")
	}
	if !strings.Contains(string(script), `invoke("BeginNewSession")`) || strings.Contains(string(script), `invoke("Submit", "/new")`) {
		t.Fatal("GUI new-session action must enter a lazy draft instead of eagerly creating a session")
	}
	if !strings.Contains(string(script), `invoke("BeginNewSessionInWorkspace", workspaceID)`) || strings.Contains(string(script), "await beginNewSession();\n    await invoke(\"BindWorkspace\", workspaceID);") {
		t.Fatal("workspace new-session must use one-step BeginNewSessionInWorkspace instead of BeginNewSession + BindWorkspace")
	}
	if !strings.Contains(string(script), `invoke("ResumeSession", sessionID)`) || strings.Contains(string(script), "/resume ${button.dataset.session}") {
		t.Fatal("GUI session rows must use the direct resume boundary")
	}
	if strings.Contains(string(script), "currentSession") || strings.Contains(string(script), "bindings") {
		t.Fatal("session-resume callback must use its render arguments, not undefined globals")
	}
	if strings.Contains(string(script), `session-draft-row`) || strings.Contains(string(script), `尚未创建 Session ID`) {
		t.Fatal("an unmaterialized draft must not create a row in the session list")
	}
	// 无标题回退「未命名会话」（2026-11-12 口径）：裸 session id 不进条目正文。
	// QA 2026-11-13 M3 整改后判据唯一份在 sidebar.sessionDisplayTitle（别名 >
	// 行名 > 标题记忆 > "未命名会话"），sessionRow 委托它并查标题记忆。
	// （sidebar.js 内容已在本函数上方读入，这里直接复用。）
	if !strings.Contains(string(script), `sessionDisplayTitle(session, sessionTitleFromMemory(session.id))`) ||
		!strings.Contains(string(sidebar), `"未命名会话"`) {
		t.Fatal("materialized session rows must show display names while retaining ID-only action keys")
	}
	if !strings.Contains(html, `id="command-modal"`) || !strings.Contains(string(script), "updateInlineSuggestions") {
		t.Fatal("embedded frontend does not include GUI command mode")
	}
	// 账户栏由右栏「状态」页（page-status.js）渲染，设置页保留只读总览（#settings-account-overview），左栏只留会话树。
	if strings.Contains(leftPanel, `id="account-list"`) || strings.Contains(html, `id="account-list"`) ||
		!strings.Contains(string(pageStatus), "status-account-row") || !strings.Contains(html, `id="settings-account-overview"`) {
		t.Fatal("账户栏必须由右栏状态页与设置页总览承载，左侧栏不得包含账户列表")
	}
	// 树/分叉统一走 tree-fork：不许再出现「├─ / └─ / │」这类字符画连线。
	treeFork, err := embeddedFrontend.ReadFile("frontend/dist/tree-fork.js")
	if err != nil {
		t.Fatal(err)
	}
	treeForkSource := string(treeFork)
	if !strings.Contains(treeForkSource, "export function treeRowAttrs") ||
		!strings.Contains(treeForkSource, "export function layoutCommitGraph") {
		t.Fatal("tree-fork 必须提供树轨与提交图泳道两套纯函数")
	}
	gitLogView, err := embeddedFrontend.ReadFile("frontend/dist/git-log-view.js")
	if err != nil {
		t.Fatal(err)
	}
	worktreeView, err := embeddedFrontend.ReadFile("frontend/dist/worktree-view.js")
	if err != nil {
		t.Fatal(err)
	}
	for _, source := range []string{string(planDsl), string(gitLogView), string(worktreeView)} {
		if !strings.Contains(source, `from "./tree-fork.js"`) {
			t.Fatal("Plan 树 / 提交记录 / 工作树都必须复用 tree-fork 的树轨")
		}
		if strings.Contains(source, "├─") || strings.Contains(source, "└─") {
			t.Fatal("层级连线不许用字符画（tree-fork 画真实树轨）")
		}
	}
	// 提交记录只吃结构化 parents：渲染层不再解释 --graph 的 graph 前缀。
	if !strings.Contains(string(gitLogView), "layoutCommitGraph") || strings.Contains(string(gitLogView), "line.graph") {
		t.Fatal("提交记录必须按 parents 拓扑画泳道，而不是贴 git --graph 的字符画")
	}
	// 会话条目：标题段 + 常驻 ⋯ 段，点 ⋯ 弹**浮层**菜单（不再向右撑出三个按钮）；
	// 时间/token 进 hover 提示（不再常显、不再砍成 5 字）。
	if !strings.Contains(string(script), "data-session-more=") ||
		!strings.Contains(string(script), "session-menu-item") ||
		!strings.Contains(string(script), "paintTip") ||
		strings.Contains(string(script), "truncateTitle") {
		t.Fatal("会话条目必须是「标题段 + ⋯ 浮层菜单」，时间/token 走 hover 提示")
	}
	if !strings.Contains(string(index), `id="ui-tooltip"`) {
		t.Fatal("共享提示气泡宿主必须存在（一条 DOM，委托触发）")
	}
	// Agent Team 面板**已退场**（2026-10-12 J-1a，用户裁决：`@<团队>` 手动召唤直接删除）：
	// 面板渲染件与它的两条测试下架、「状态」页的 `#team-section` 块删除、app.js 的 AgentTeam*
	// 调用族清零——只剩 AgentTeamRoleSnapshot（角色会话只读观察面：打开 + 刷新两处）。
	// 这里钉的是"退场不留半条通道"：原用户口径的断言若照旧写就是空壳（它断言的对象
	// 已经不存在），所以改成**退场守卫**——读得回任何一个退场资产，就是没删干净。
	if _, err := embeddedFrontend.ReadFile("frontend/dist/agent-team-view.js"); err == nil {
		t.Fatal("Agent Team 面板渲染件必须已下架（退场不留空壳文件）")
	}
	if _, err := embeddedFrontend.ReadFile("frontend/dist/agent-team-view.test.mjs"); err == nil {
		t.Fatal("面板渲染件的测试必须已下架")
	}
	for _, stale := range []string{"invalidateAgentTeam", "refreshAgentTeam", "renderAgentTeamPanel", "agentTeamView", "team-section", "[data-team-refresh]"} {
		if strings.Contains(string(script), stale) {
			t.Fatalf("app.js 不得再出现退场面标记：%s", stale)
		}
	}
	if strings.Contains(string(index), `id="team-section"`) || strings.Contains(string(index), `id="team-view"`) {
		t.Fatal("「状态」页的 Agent Team 折叠块必须整块删除")
	}
	// 团队看板已随 B10d 下线：page-workbench.js 与 app.js 不得再引用 renderTeamBoard 或 teamwork_board；
	// 角色会话只读观察面（role-session-view.js）与目标面板保留。
	for _, retired := range []string{"renderTeamBoard", "teamwork_board"} {
		if strings.Contains(string(pageWorkbench), retired) || strings.Contains(string(script), retired) {
			t.Fatalf("团队看板已退场，page-workbench.js / app.js 不得再引用 %q", retired)
		}
	}
	if _, err := embeddedFrontend.ReadFile("frontend/dist/role-session-view.js"); err != nil {
		t.Fatalf("角色会话只读观察面必须有落点（面板退场不等于读面退场）：%v", err)
	}
	if got := strings.Count(string(script), `invoke("AgentTeamRoleSnapshot"`); got != 2 {
		t.Fatalf("AgentTeamRoleSnapshot 只许剩 open + refresh 两处调用点，实际 %d 处", got)
	}
	// 右侧「状态」页由 page-status.js 承载条目化指标格（.status-metrics / .status-stat / .status-kv），
	// 旧键值表格 class="status-table" 已退场且不得回归；telemetry-panel.js 保留遥测卡纯渲染件。
	if !strings.Contains(string(pageStatus), "status-metrics") ||
		!strings.Contains(string(pageStatus), "status-stat") ||
		!strings.Contains(string(pageStatus), "status-kv") {
		t.Fatal("「状态」页必须由 page-status.js 渲染条目化指标（status-metrics / status-stat / status-kv）")
	}
	telemetryPanel, err := embeddedFrontend.ReadFile("frontend/dist/telemetry-panel.js")
	if err != nil {
		t.Fatalf("状态面板渲染件必须存在：%v", err)
	}
	telemetrySource := string(telemetryPanel)
	for _, want := range []string{"export function renderStatusTelemetryPanel", "data-tp-kpi=", "tp-mem-row"} {
		if !strings.Contains(telemetrySource, want) {
			t.Fatalf("遥测卡渲染件（telemetry-panel.js）缺 %q", want)
		}
	}
	if strings.Contains(telemetrySource, `class="status-table"`) ||
		strings.Contains(string(pageStatus), `class="status-table"`) ||
		strings.Contains(string(script), `class="status-table"`) {
		t.Fatal(`旧键值表格 class="status-table" 已退场，不得回归`)
	}
}

// TestEmbeddedWorkbenchInlineSummary：工作台不再用按钮 + 弹窗查看表格；
// Todo / Task / Subagent 直接渲染在右栏工作台页中，且三种信息语言由独立模块承载。
func TestEmbeddedWorkbenchInlineSummary(t *testing.T) {
	t.Parallel()
	page, err := embeddedFrontend.ReadFile("frontend/dist/index.html")
	if err != nil {
		t.Fatalf("embedded frontend index.html: %v", err)
	}
	html := string(page)
	if !strings.Contains(html, `id="right-pages-host"`) || !strings.Contains(html, `id="right-page-stack"`) {
		t.Fatal("right sidebar must host right-pages-host for inline workbench summary")
	}
	for _, banned := range []string{`id="work-table-open"`, `id="work-table-modal"`, `id="work-table-modal-view"`, `id="workbench-summary-view"`} {
		if strings.Contains(html, banned) {
			t.Fatalf("legacy work table modal / static workbench container must be removed, still contains %s", banned)
		}
	}
	script, err := embeddedFrontend.ReadFile("frontend/dist/app.js")
	if err != nil {
		t.Fatal(err)
	}
	pageWorkbench, err := embeddedFrontend.ReadFile("frontend/dist/page-workbench.js")
	if err != nil {
		t.Fatal(err)
	}
	rightPages, err := embeddedFrontend.ReadFile("frontend/dist/right-pages.js")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(rightPages), `from "./page-workbench.js"`) ||
		!strings.Contains(string(pageWorkbench), "renderWorkbenchSummary(") ||
		strings.Contains(string(script), "openWorkTable(") {
		t.Fatal("workbench page must render the inline summary via page-workbench.js and app must not own a work-table modal opener")
	}
	summary, err := embeddedFrontend.ReadFile("frontend/dist/workbench-summary.js")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`data-workbench-section="todo"`, "renderLongRunSection", `"Subagent"`, "暂时没有 todo 项"} {
		if !strings.Contains(string(summary), want) {
			t.Fatalf("workbench summary missing %q", want)
		}
	}
}

// TestEmbeddedScheduledToggleInline：新建定时任务弹窗的「创建后立即启用」开关与文案
// 必须在同一行。
//
// 现场（真机 2026-09-29）：勾选框在第 1 行、文案「创建后立即启用」掉到第 2 行。根因是
// 权重与顺序的双重失手——标记里两者同属 .settings-field（display: grid，按行铺子项），
// 而 .settings-field 在 styles.css 里更靠后、权重又不低于 .sched-toggle，于是
// .sched-toggle 的 display: flex 被盖掉。修法是把自己抬到 (0,2,0)：.settings-field.sched-toggle。
func TestEmbeddedScheduledToggleInline(t *testing.T) {
	t.Parallel()
	styles, err := embeddedFrontend.ReadFile("frontend/dist/styles.css")
	if err != nil {
		t.Fatalf("embedded frontend styles.css: %v", err)
	}
	source := string(styles)
	if !strings.Contains(source, ".settings-field.sched-toggle { display: flex;") {
		t.Fatal("开关行要用 .settings-field.sched-toggle（(0,2,0)）压过 .settings-field 的 grid，否则开关与文案分两行")
	}
	if strings.Contains(source, "\n.sched-toggle { display: flex;") {
		t.Fatal("裸 .sched-toggle 权重与 .settings-field 相同且更靠前，会被 grid 盖掉：改用 .settings-field.sched-toggle")
	}
}

// TestEmbeddedScheduledFormPromptOnly：中栏定时任务编辑器只做提示词任务。
//
// 现场（2026-10-07 用户口径）：「任务类型这个可以去掉了，只需要提示词的就够了」——
// 下拉里那个"命令（白名单脚本）"在这一版 dev 包里根本没有可用项（白名单为空，
// 见 docs/devlog/2026-09-29-scheduled-table-single-title-single-scroll.md §7），
// 留着只是让人多点一次。口径：类型/命令两个控件从标记里删除，提示词内容常驻
// （不再随类型切换），锚点三件（开始时间/星期几/每个周期按当前时间）必须齐。
func TestEmbeddedScheduledFormPromptOnly(t *testing.T) {
	t.Parallel()
	page, err := embeddedFrontend.ReadFile("frontend/dist/index.html")
	if err != nil {
		t.Fatalf("embedded frontend index.html: %v", err)
	}
	html := string(page)
	start := strings.Index(html, `<section id="scheduled-editor"`)
	if start < 0 {
		t.Fatal("找不到中栏定时任务编辑器")
	}
	body := html[start:]
	if end := strings.Index(body, `<!-- 消息队列宿主`); end > 0 {
		body = body[:end]
	}
	for _, banned := range []string{"sched-kind", "sched-command"} {
		if strings.Contains(body, banned) {
			t.Fatalf("新建弹窗不该再有任务类型/白名单命令控件：%s", banned)
		}
	}
	for _, want := range []string{
		`<label id="sched-prompt-field" class="settings-field">提示词内容`,
		`id="sched-anchor-field"`,
		`id="sched-start-clock"`,
		`id="sched-start-weekday"`,
		`id="sched-anchor-now"`,
		`id="sched-anchor-now-field"`,
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("定时任务编辑器缺少周期锚点/提示词字段：%s", want)
		}
	}
	// 周期单位要能选到"分钟"（1 分钟周期是冒烟与自测最常用的粒度）。
	if !strings.Contains(body, `<option value="minute">分钟</option>`) {
		t.Fatal("周期单位下拉缺「分钟」：1 分钟粒度的任务在编辑器里就建不出来")
	}
}

// TestEmbeddedScheduledFormCarriesWorkspacePicker：中栏编辑器要能选工作区。
//
// 现场（2026-10-07 用户口径）：「定时任务需要支持工作空间的装配，每次发起默认
// 新开会话」。落点是两件事：弹窗里给一个工作区下拉（空 = 不绑项目），载荷里
// 把选中的 ID 交给后端。这里只钉标记与接线，工作区名到 ID 的映射由视图模块
// （scheduled-tasks-view.js）与 node 用例负责。
func TestEmbeddedScheduledFormCarriesWorkspacePicker(t *testing.T) {
	t.Parallel()
	page, err := embeddedFrontend.ReadFile("frontend/dist/index.html")
	if err != nil {
		t.Fatalf("embedded frontend index.html: %v", err)
	}
	html := string(page)
	start := strings.Index(html, `<section id="scheduled-editor"`)
	if start < 0 {
		t.Fatal("找不到中栏定时任务编辑器")
	}
	body := html[start:]
	if end := strings.Index(body, `<!-- 消息队列宿主`); end > 0 {
		body = body[:end]
	}
	if !strings.Contains(body, `id="sched-workspace"`) {
		t.Fatal("定时任务编辑器缺少工作区下拉：定时任务就没法装配工作区")
	}
	// 权限模式与插件装配同样在弹窗里可选（默认模式空 = 后端按 confirm 处理）。
	// 执行参数（思考强度 / 循环次数）同理：留空 = 不声明，默认值由后端按默认档位落，
	// 前端只把用户填的值原样送出去。
	for _, want := range []string{`id="sched-permission"`, `id="sched-plugins"`, `id="sched-effort"`, `id="sched-loops"`} {
		if !strings.Contains(body, want) {
			t.Fatalf("定时任务编辑器缺少装配/执行参数控件：%s", want)
		}
	}
	app, err := embeddedFrontend.ReadFile("frontend/dist/app.js")
	if err != nil {
		t.Fatal(err)
	}
	appSource := string(app)
	if !strings.Contains(appSource, `workspaceId: elements["sched-workspace"]`) {
		t.Fatal("提交时必须把下拉里选的工作区递给 buildScheduledTaskSpec")
	}
	if !strings.Contains(appSource, "renderScheduledWorkspaceOptions") {
		t.Fatal("工作区下拉的选项要从快照的 workspaces 来（缺了它下拉永远是空的）")
	}
	if !strings.Contains(appSource, "renderScheduledAssemblyOptions") {
		t.Fatal("权限模式/插件选项要从快照的下发目录来（前端不自造模式名与插件名）")
	}
	if !strings.Contains(appSource, "permissionProfile: elements[\"sched-permission\"]") ||
		!strings.Contains(appSource, "plugins: [...(elements[\"sched-plugins\"]") {
		t.Fatal("提交时必须把两格装配递给 buildScheduledTaskSpec")
	}
	if !strings.Contains(appSource, "reasoningEffort: elements[\"sched-effort\"]") ||
		!strings.Contains(appSource, "loopLimit: elements[\"sched-loops\"]") {
		t.Fatal("提交时必须把两格执行参数（思考强度 / 循环次数）递给 buildScheduledTaskSpec")
	}
	if !strings.Contains(appSource, "REASONING_EFFORT_LEVELS") {
		t.Fatal("思考强度的停位要复用 composer 拉条的同一份清单（界面不该有第二套词）")
	}
}

// TestEmbeddedScheduledEditEntryWired：定时任务面板要有**编辑**入口，且提交时
// 走的是编辑链路（UpdateScheduledTask + 任务 ID）。
//
// 口径：编辑与新建共用同一套控件（同一个弹窗、同一份 buildScheduledTaskSpec
// 载荷），差别只在"提交时带不带 ID"。所以这里钉三件事——列表/表格里有编辑按钮、
// 视图模块给出「任务快照 → 表单字段」的唯一映射、app.js 按编辑态分派到
// UpdateScheduledTask。
func TestEmbeddedScheduledEditEntryWired(t *testing.T) {
	t.Parallel()
	view, err := embeddedFrontend.ReadFile("frontend/dist/scheduled-tasks-view.js")
	if err != nil {
		t.Fatal(err)
	}
	viewSource := string(view)
	if !strings.Contains(viewSource, `data-sched-edit="${escapeHtml(task.id)}"`) {
		t.Fatal("任务列表/表格缺少编辑按钮（data-sched-edit 携带任务 ID）")
	}
	if !strings.Contains(viewSource, "export function scheduledTaskFormFields(") {
		t.Fatal("「任务快照 → 表单字段」必须收在视图模块的 scheduledTaskFormFields（node 用例才钉得住来回）")
	}
	app, err := embeddedFrontend.ReadFile("frontend/dist/app.js")
	if err != nil {
		t.Fatal(err)
	}
	appSource := string(app)
	if !strings.Contains(appSource, `invoke("UpdateScheduledTask"`) {
		t.Fatal("编辑提交必须走 Bridge.UpdateScheduledTask")
	}
	if !strings.Contains(appSource, "scheduledTaskFormFields(") {
		t.Fatal("编辑打开时必须用 scheduledTaskFormFields 回填表单（否则编辑成了空白新建）")
	}
	// 同一个弹窗的两个模式：标题/按钮文案跟着走，但控件只有一套。
	if !strings.Contains(appSource, `elements["scheduled-task-modal-title"].textContent = editing`) {
		t.Fatal("弹窗标题要按编辑态切换（新建/编辑共用一套控件）")
	}
}

// TestEmbeddedScheduledPayloadDelegatedToView：弹窗载荷形状只有一处事实
// （scheduled-tasks-view.js 的 buildScheduledTaskSpec），app.js 只管把 DOM 值递进去。
//
// 现场（2026-10-07 用户报告）：周期模式提交报
//
//	error parsing arguments: parsing time "" as "2006-01-02T15:04:05Z07:00"
//
// ——app.js 当时把 runAt 就地拼成空串，而 Wails 的绑定层（vendor/…/dispatcher/
// calls.go → BoundMethod.ParseArgs）用 encoding/json 反序列化参数，DTO 的 runAt
// 是 time.Time：空串在 Go 侧执行之前就炸，用户只看到一句解析错误。
// 修法是把载荷组装收进视图模块并让 runAt 走 null，这条钉子钉住"分工"本身。
func TestEmbeddedScheduledPayloadDelegatedToView(t *testing.T) {
	t.Parallel()
	view, err := embeddedFrontend.ReadFile("frontend/dist/scheduled-tasks-view.js")
	if err != nil {
		t.Fatal(err)
	}
	viewSource := string(view)
	if !strings.Contains(viewSource, "export function buildScheduledTaskSpec(") {
		t.Fatal("载荷组装必须在 scheduled-tasks-view.js 的 buildScheduledTaskSpec 里（node 用例才钉得住）")
	}
	if !strings.Contains(viewSource, "runAt: null") {
		t.Fatal("周期模式的 runAt 必须写 null：空串会让 Wails 的参数反序列化当场失败")
	}
	app, err := embeddedFrontend.ReadFile("frontend/dist/app.js")
	if err != nil {
		t.Fatal(err)
	}
	appSource := string(app)
	if strings.Contains(appSource, "runAt:") {
		t.Fatal("app.js 不得自己拼 runAt（历史 bug：就地拼成空串）——交给 buildScheduledTaskSpec")
	}
	if !strings.Contains(appSource, "buildScheduledTaskSpec(") {
		t.Fatal("app.js 提交时必须走 buildScheduledTaskSpec，否则又会各自拼一份载荷")
	}
}

// TestScheduledTaskRunAtWireContract：把"空串会让整次调用进不去 Go"这件事钉在
// Go 侧——Wails 的 ParseArgs 就是 encoding/json 的一次 Unmarshal。
func TestScheduledTaskRunAtWireContract(t *testing.T) {
	t.Parallel()
	periodPayload := []byte(`{"name":"每天九点","kind":"prompt","interval":86400000000000,"periodUnit":"day","periodValue":1,"startClock":"09:00","startWeekday":0,"runAt":null,"prompt":"巡检","enabled":true}`)
	var spec dto.ScheduledTaskSpec
	if err := json.Unmarshal(periodPayload, &spec); err != nil {
		t.Fatalf("周期任务载荷必须能过 Wails 的 ParseArgs：%v", err)
	}
	if !spec.RunAt.IsZero() || spec.StartClock != "09:00" || spec.PeriodUnit != dto.PeriodDay {
		t.Fatalf("载荷解析结果不对：%+v", spec)
	}
	broken := []byte(`{"name":"每天九点","kind":"prompt","runAt":""}`)
	if err := json.Unmarshal(broken, &spec); err == nil {
		t.Fatal("空串 runAt 必须解析失败——这正是用户看到的那句解析错误，前端不许再发这种载荷")
	} else if !strings.Contains(err.Error(), "error parsing arguments") && !strings.Contains(err.Error(), `parsing time ""`) {
		t.Fatalf("解析失败的原因应当就是 time.Time 收到空串：%v", err)
	}
}

// TestEmbeddedScheduledToggleHasOwnSkin：勾选框要有自己的皮。
//
// 现场（2026-10-07，无窗口 Chrome headless 量测，见 docs/devlog/
// 2026-10-07-scheduled-task-anchor-and-toggle.md）：修前「创建后立即启用」这一行
//
//	行宽 120.3px（Pico 的 label:has([type=checkbox]) 给了 width: fit-content），
//	勾选框 67.3×32（吃着 .settings-field input 的文本输入皮：width:100% +
//	.app-shell 的 min-height:32px + background 简写），文案被压成三行，
//	而 :checked 的勾是 Pico 那张**白色** SVG 画在 --code-bg 浅底上——勾在不在都看不出。
//
// 修后：行回到整宽 454px，勾选框 15×15 原生控件 + accent-color，文案一行。
func TestEmbeddedScheduledToggleHasOwnSkin(t *testing.T) {
	t.Parallel()
	styles, err := embeddedFrontend.ReadFile("frontend/dist/styles.css")
	if err != nil {
		t.Fatal(err)
	}
	source := string(styles)
	// 行要钉回整宽：Pico 的 label:has([type=checkbox]) 是 (0,1,1)，(0,2,0) 才压得住。
	row := ".settings-field.sched-toggle { display: flex; align-items: center; gap: 8px; width: auto; cursor: pointer; }"
	if !strings.Contains(source, row) {
		t.Fatalf("开关行必须声明 width: auto 压掉 Pico 的 fit-content，缺：%s", row)
	}
	skin := ".settings-field.sched-toggle input[type=\"checkbox\"] {"
	at := strings.Index(source, skin)
	if at < 0 {
		t.Fatalf("勾选框必须有自己的一条皮（否则吃文本输入皮长成 67×32 的空方块）：%s", skin)
	}
	body := source[at:]
	if end := strings.Index(body, "}"); end >= 0 {
		body = body[:end]
	}
	for _, want := range []string{"appearance: auto;", "accent-color: var(--accent);", "min-height: 0;", "width: 15px;", "height: 15px;", "flex: none;"} {
		if !strings.Contains(body, want) {
			t.Fatalf("勾选框的皮里缺 %s（原生控件 + accent-color 才两种皮肤下都看得见勾）", want)
		}
	}
	// 旧那条把宽度交给文本输入皮的规则不许回来。
	if strings.Contains(source, "\n.sched-toggle input { width: auto; padding: 0; }") {
		t.Fatal("`.sched-toggle input` 与 `.settings-field input` 同权重且更靠前，会被 width:100% 盖掉：改用 `.settings-field.sched-toggle input[type=\"checkbox\"]`")
	}
}

// TestEmbeddedKnobSliderHitAreaOverlayOnRail：composer 两条运行参数拉条的隐形 range
// 必须保持"铺满滑轨的绝对定位覆盖层"，否则拖动位置与活塞填充错位。
//
// 现场（用户报告，当时那条 Effort 档位拉条）："拖动 effort 条的位置和 effort 条前端
// 显示的位置有差，拖动的位置在显示的位置偏右"。根因不在控件自己——`.syringe-input`
// 写着 position: absolute; inset: 0——而在 vendor/pico.min.css：它把 [role=group]
// 当"相邻输入组"，对组里的 input 写 `position:relative; flex:1 1 auto`（0-2-1）与
// `margin-left:-1px`（0-3-1）。`.syringe-input` 只有 0-1-0，压不过，于是隐形 range
// 不是覆盖层，而是作为 flex 项排在 .syringe-barrel 右边、只占滑轨一半宽：可见滑轨
// 整条点不到，唯一能拖的感应带落在滑轨**右侧**（拖动的位置因此总是比填充偏右）。
// 修法：12.9「Pico 的 role 组件归位」里用 0-4-1 的选择器把它钉回覆盖层。
// 档位拉条下线后（2026-10-08），这套几何由剩下的两条独立拉条继续承载，选择器一个字
// 都不用改（它们本来就用同一个 `.effort-control / .syringe-*` 形态）。
//
// 实测（headless Chrome/Edge 154，1440x900，连续拖动扫过整条滑轨）：
//
//	修前：输入盒 [961.7,987.1] 落在滑轨 [936.3,962.7] 右侧（宽 25.4 vs 26.4），
//	      轨内单击不改档位，|显示−拖动| 最大 16.4px；
//	修后：输入盒 == 滑轨盒（同起同止，宽 50.83），档位边界 17.1%/50.6%/86%
//	      （理想 16.7%/50%/83.3%），活塞右缘与拖动点偏差全轨最大 10.8px
//	      ——那是四档离散吸附的固有量（相邻两档相距 17px），不是错位。
func TestEmbeddedKnobSliderHitAreaOverlayOnRail(t *testing.T) {
	t.Parallel()
	styles, err := embeddedFrontend.ReadFile("frontend/dist/styles.css")
	if err != nil {
		t.Fatalf("embedded frontend styles.css: %v", err)
	}
	source := string(styles)

	// 归位规则必须按元素压在 Pico 的 [role=group] 之上（0-4-1 > 0-3-1），
	// 且把 Pico 偷走的三条属性都钉回去：定位、弹性、外边距。
	const pin = ".effort-control.knob-slider .effort-syringe > input.syringe-input {"
	at := strings.Index(source, pin)
	if at < 0 {
		t.Fatalf("Effort 的隐形 range 必须被钉回覆盖层，缺少归位规则：%s", pin)
	}
	body := source[at:]
	if end := strings.Index(body, "}"); end >= 0 {
		body = body[:end]
	}
	for _, want := range []string{"position: absolute;", "flex: none;", "margin: 0;"} {
		if !strings.Contains(body, want) {
			t.Fatalf("归位规则必须钉住 %s（Pico 会把 [role=group] 里的 input 改成相邻输入组样式：relative + flex:1 1 auto + margin-left:-1px）", want)
		}
	}

	// 覆盖层的几何仍由控件自己声明；几何一旦只写在归位规则里，换个挂载点就会失效。
	// 层叠走 styles.css 的阶梯 token（2026-10-30 起 z-index 不再写裸数字，见 layer-scale.test.mjs）。
	if !strings.Contains(source, ".syringe-input {\n  position: absolute;") ||
		!strings.Contains(source, ".syringe-input {\n  position: absolute;\n  z-index: var(--layer-local-2);\n  inset: 0;\n  width: 100%;\n  height: 100%;") {
		t.Fatal("`.syringe-input` 自己必须仍是 position: absolute + inset: 0 + 100% 铺满滑轨")
	}

	// Pico 那条规则只要还在，这条归位就不能删；它哪天没了/换了写法，这里要重新复核。
	pico, err := embeddedFrontend.ReadFile("frontend/dist/vendor/pico.min.css")
	if err != nil {
		t.Fatalf("embedded frontend vendor/pico.min.css: %v", err)
	}
	vendor := string(pico)
	if !strings.Contains(vendor, "[role=group] input:not([type=checkbox],[type=radio]),[role=group] select,[role=group]>*") ||
		!strings.Contains(vendor, "{position:relative;flex:1 1 auto;margin-bottom:0}") ||
		!strings.Contains(vendor, "margin-left:calc(var(--pico-border-width) * -1)") {
		t.Fatal("vendor/pico.min.css 的 [role=group] 输入组规则变了：请复核 12.9 的归位是否还压得住（`.syringe-input` 只有 0-1-0）")
	}

	// 归位选择器里的 `input.syringe-input` 必须与标记对得上，否则这条规则静默不生效。
	// 两条独立拉条（推理强度 / 循环次数）都得保持 <input id=... class="syringe-input" type="range">。
	page, err := embeddedFrontend.ReadFile("frontend/dist/index.html")
	if err != nil {
		t.Fatalf("embedded frontend index.html: %v", err)
	}
	for _, want := range []string{
		`id="reasoning-effort-range" class="syringe-input" type="range"`,
		`id="loop-limit-range" class="syringe-input" type="range"`,
	} {
		if !strings.Contains(string(page), want) {
			t.Fatalf("滑轨上的隐形 range 必须仍是 <input %s>：归位规则按元素+类名匹配它", want)
		}
	}
}

// TestEmbeddedLoopLimitBounds：循环次数的三个数字必须在同一条链上——
// 前端有限刻度上限（composer-knobs.js 的 LOOP_LIMIT_MAX）等于 max 档默认 loops 768；
// 隐形 range 的 max 是它的 index（767）；「无限循环」复用 limits.input_loop_limit 的
// 哨兵（9999，goal skill 的"≈无上限"）。改任一处而不改另两处，这里即红。
//
// 现场（2026-10-08 用户裁决）：循环次数不再是输入框底部的一条 1..9999 拉条——它上限
// 收敛到 max 档的 768，「无上限」改由「无限循环」勾选表达，控件本身挪进运行状态弹窗。
func TestEmbeddedLoopLimitBounds(t *testing.T) {
	t.Parallel()
	page, err := embeddedFrontend.ReadFile("frontend/dist/index.html")
	if err != nil {
		t.Fatal(err)
	}
	js, err := embeddedFrontend.ReadFile("frontend/dist/composer-knobs.js")
	if err != nil {
		t.Fatal(err)
	}
	knobs := string(js)
	if !strings.Contains(knobs, "LOOP_LIMIT_MAX = 768") {
		t.Fatal("有限循环上限必须与 max 档默认 loops（768）同源")
	}
	if !strings.Contains(knobs, "LOOP_LIMIT_INFINITE = 9999") {
		t.Fatal("「无限循环」必须复用 limits.input_loop_limit 的哨兵（9999），不另造后端字段")
	}
	html := string(page)
	if !strings.Contains(html, `id="loop-limit-range" class="syringe-input" type="range" min="0" max="767"`) {
		t.Fatal("循环次数隐形 range 的 max 必须是有限上限的 index（768-1 = 767）")
	}
	if !strings.Contains(html, `id="loop-limit-infinite"`) {
		t.Fatal("缺少「无限循环」勾选：无上限不该再靠把拉条推到 9999 来表达")
	}
}

// cssRuleBody 取出 `selector { ... }` 里花括号内的声明块（第一个选择器匹配处）。
func cssRuleBody(source, selector string) string {
	at := strings.Index(source, selector+" {")
	if at < 0 {
		return ""
	}
	body := source[at+len(selector)+2:]
	if end := strings.Index(body, "}"); end >= 0 {
		return body[:end]
	}
	return body
}

// cssDeclaration 取出声明块里某条属性的值。
func cssDeclaration(body, property string) string {
	at := strings.Index(body, property+":")
	if at < 0 {
		return ""
	}
	value := body[at+len(property)+1:]
	if end := strings.Index(value, ";"); end >= 0 {
		value = value[:end]
	}
	return strings.TrimSpace(value)
}

// cssTrackCount 数出 grid-template-columns 的轨道条数：`minmax(0, 1fr)` 这类函数里
// 的空格不算分隔，所以按括号深度切分。
func cssTrackCount(value string) int {
	depth, count := 0, 0
	inToken := false
	for _, r := range value {
		switch {
		case r == '(':
			depth++
		case r == ')':
			depth--
		case (r == ' ' || r == '\t') && depth == 0:
			inToken = false
			continue
		}
		if !inToken {
			count++
			inToken = true
		}
	}
	return count
}

// voidTags 是不带闭合标签的元素：数直接子元素时它们不占层级。
var voidTags = map[string]bool{
	"input": true, "img": true, "br": true, "hr": true, "meta": true, "link": true, "source": true, "wbr": true,
}

// elementInner 取出 id 对应元素的内部 HTML（不含自身的开闭标签）。
func elementInner(html, id string) (string, bool) {
	at := strings.Index(html, "id=\""+id+"\"")
	if at < 0 {
		return "", false
	}
	open := strings.IndexByte(html[at:], '>')
	if open < 0 {
		return "", false
	}
	start := at + open + 1
	depth := 1
	for i := start; i < len(html); {
		lt := strings.IndexByte(html[i:], '<')
		if lt < 0 {
			break
		}
		lt += i
		gt := strings.IndexByte(html[lt:], '>')
		if gt < 0 {
			break
		}
		gt += lt
		tag := strings.TrimSpace(html[lt+1 : gt])
		i = gt + 1
		name := tag
		if idx := strings.IndexAny(name, " \t\n\r"); idx >= 0 {
			name = name[:idx]
		}
		if strings.HasPrefix(tag, "/") {
			depth--
			if depth == 0 {
				return html[start:lt], true
			}
			continue
		}
		if strings.HasSuffix(tag, "/") || voidTags[name] {
			continue
		}
		depth++
	}
	return "", false
}

// directChildCount 数出一段 HTML 里**直接子元素**的个数（不计文本与自闭合标签）。
func directChildCount(inner string) int {
	depth, count := 0, 0
	for i := 0; i < len(inner); {
		lt := strings.IndexByte(inner[i:], '<')
		if lt < 0 {
			break
		}
		lt += i
		gt := strings.IndexByte(inner[lt:], '>')
		if gt < 0 {
			break
		}
		gt += lt
		tag := strings.TrimSpace(inner[lt+1 : gt])
		i = gt + 1
		name := tag
		if idx := strings.IndexAny(name, " \t\n\r"); idx >= 0 {
			name = name[:idx]
		}
		switch {
		case strings.HasPrefix(tag, "/"):
			depth--
		case strings.HasSuffix(tag, "/") || voidTags[name]:
			// 自闭合 / 空元素：不占层级
		default:
			if depth == 0 {
				count++
			}
			depth++
		}
	}
	return count
}

// TestEmbeddedLeftPanelScrollerChain：左栏保留两条纵向滚轮——会话列表与每个展开的
// 会话分组（项目粒度），只删掉多余的那条：面板自身。
//
// 现场（用户报告）："左侧栏的纵向滚动容器多开了"——根因是 .panel 自带
// overflow-y: auto，它是整条侧栏的长条滚轮，最显眼也最没用。
// 口径（用户纠正，别再改回去）："保留项目粒度下的滚轮以及会话列表的滚轮，对多余
// 出来的第三个滚轮进行删除"——分组那条是设计要的第一层，不能跟着一起删；面板
// overflow: hidden 只做高度容器，section 把高度让给列表（flex 列 + min-height: 0）。
//
// 追加现场（同一口径的下一环，2026-09-29）：口径是"项目抽屉之外还要有一条外层
// 滚轮"，而这条滚轮当时**从来不会出现**——列表是定高网格，grid-auto-rows 默认
// `auto` = `minmax(auto, max-content)`，auto 那条下限取项目的自动最小尺寸，而
// .session-group 是 overflow: hidden，自动最小尺寸为 0，于是抽屉总高超过列表高度
// 时网格**把大抽屉压扁**去凑容器高度，而不是溢出。实测（headless Chrome 1500x1040，
// 5 组）：抽屉盒 client 239 / scroll 349（每个大抽屉被裁掉 110px），而 .stack-list
// 的 scrollHeight == clientHeight，外层滚轮永不出现。`grid-auto-rows: max-content`
// 钉住行盒高度后：内容 1016 > 649，外层滚轮出现并可滚；抽屉盒 client == scroll。
func TestEmbeddedLeftPanelScrollerChain(t *testing.T) {
	t.Parallel()
	styles, err := embeddedFrontend.ReadFile("frontend/dist/styles.css")
	if err != nil {
		t.Fatalf("embedded frontend styles.css: %v", err)
	}
	source := string(styles)
	for _, want := range []string{
		".left-panel { display: flex; flex-direction: column; overflow: hidden; border-right: 1px solid var(--border); }",
		".sessions-section { flex: 1 1 auto; min-height: 0; display: flex; flex-direction: column; }",
		".sessions-section .stack-list { flex: 1 1 auto; min-height: 0; max-height: none; overflow-y: auto; padding-right: 2px; }",
		// 项目抽屉之外那条外层滚轮的前提：行盒按内容高排且不许被网格压扁
		// （align-content: start 管"不拉伸"，grid-auto-rows: max-content 管"不压扁"）。
		".stack-list { display: grid; align-content: start; grid-auto-rows: max-content; gap: 3px; }",
		".session-group-body {\n  display: grid;\n  gap: 3px;\n  padding: 3px 5px 5px;\n  max-height: min(42vh, 320px);\n  overflow-y: auto;",
	} {
		if !strings.Contains(source, want) {
			t.Fatalf("左栏的滚动链不完整（列表 + 项目粒度分组各一条，面板不滚），缺少规则：%s", want)
		}
	}
	if strings.Contains(source, ".stack-list { display: grid; align-content: start; gap: 3px; }") {
		t.Fatal("外层会话列表不得只写 align-content: start：缺 grid-auto-rows: max-content 时网格会把项目抽屉压扁（抽屉盒 239 < 内容 349），外层滚轮因此永不出现")
	}
	if strings.Contains(source, ".sessions-section .stack-list { max-height: 100%; overflow-y: auto;") {
		t.Fatal("会话列表不得再自限高 100%：限高与 section 里的标题叠加会把最后一行顶出面板、被 overflow: hidden 裁掉")
	}
	for _, banned := range []string{
		".left-panel { display: flex; flex-direction: column; overflow-y: auto",
		".left-panel { overflow-y: auto",
	} {
		if strings.Contains(source, banned) {
			t.Fatalf("面板自身不得再滚（那才是多余的那条长滚轮）：%s", banned)
		}
	}
}

// TestEmbeddedQueueSingleLineRows：消息队列的每条是一行（用户口径：形状照 Qoder 的
// 队列做法——折返箭头 + 单行正文 + 右侧动作），且这一行不许再自带滚动容器：旧卡片
// 有表头 + 正文区，正文区还写着 max-height + overflow: auto，是左栏同款的"嵌套滚动
// 容器"。正文走纯文本（块级 <p> 会让 text-overflow 失效），完整原文挂 data-tip。
func TestEmbeddedQueueSingleLineRows(t *testing.T) {
	t.Parallel()
	styles, err := embeddedFrontend.ReadFile("frontend/dist/styles.css")
	if err != nil {
		t.Fatalf("embedded frontend styles.css: %v", err)
	}
	source := string(styles)
	for _, want := range []string{
		"display: flex;\n  align-items: center;\n  gap: 8px;\n  margin: 0;\n  min-height: 32px;\n  padding: 4px 6px 4px 9px;\n  border: 1px solid var(--border-strong);\n  border-radius: var(--r-lg);\n  background: var(--surface);\n  box-shadow: none;",
		".queued-message-text { flex: 1 1 auto; min-width: 0; overflow: hidden; color: var(--muted); font-size: var(--text-sm); text-overflow: ellipsis; white-space: nowrap; }",
		".queued-message-flag { flex: none; color: var(--status-info); font: 700 12px var(--font-mono); letter-spacing: .06em; }",
	} {
		if !strings.Contains(source, want) {
			t.Fatalf("排队条必须是单行（一行放下箭头/正文/动作），缺少规则：%s", want)
		}
	}
	if strings.Contains(source, ".queued-message-body") {
		t.Fatal("排队条不得再有正文区（.queued-message-body）：它是那张又高又空卡片的一半，还自带 overflow: auto")
	}
	if strings.Contains(source, "--queue-peek") {
		t.Fatal("单行条不再用压边留白叠放（相邻条 margin-top: -1px 共用一条边），--queue-peek 应已删除")
	}
	components, err := embeddedFrontend.ReadFile("frontend/dist/components.js")
	if err != nil {
		t.Fatal(err)
	}
	script := string(components)
	for _, want := range []string{
		`"corner-down-right"`,
		`class="queued-message-lead"`,
		`class="queued-message-text"`,
		"function queueRowText",
	} {
		if !strings.Contains(script, want) {
			t.Fatalf("排队条的渲染缺少：%s", want)
		}
	}
	if strings.Contains(script, `<div class="queued-message-body">`) {
		t.Fatal("排队条不得再渲染表头/正文区结构")
	}
}

// TestEmbeddedChatQueueCardStack：聊天框与消息队列是同一套卡片语言（用户口径：
// "消息队列是像卡片一样叠放在聊天框上面，同时聊天框也是一个卡片"），叠放方式后来
// 按用户新口径改成"一叠单行条"（形状照 Qoder 的队列：一条一行），相邻条共用一条边
// 而不是压边留白；"点击激活"的阴影从一圈 accent 聚光改成卡片抬升（--shadow-lift）
// ——聚光在卡片语言里读起来像"选中/报错"，不像"正在输入"。
//
// 同时钉住档案夹 → 会话的拖拽接线（文件-drop 纯逻辑 + 工作树行的可拖标记），
// 这条链任何一环断掉都只是"拖了没反应"，没有报错可查，所以必须在测试里找得出来。
func TestEmbeddedChatQueueCardStack(t *testing.T) {
	t.Parallel()
	styles, err := embeddedFrontend.ReadFile("frontend/dist/styles.css")
	if err != nil {
		t.Fatalf("embedded frontend styles.css: %v", err)
	}
	source := string(styles)
	for _, want := range []string{
		"--shadow-lift:",
		".message-queue .queued-message + .queued-message { margin-top: -1px; }",
		// 顶部两角圆、底边直角：这一叠的底边贴在聊天框上沿（用户口径："消息队列的
		// 底部不支持圆角"、"顶部保持圆角"）。
		".message-queue .queued-message { border-radius: 0; }",
		".message-queue .queued-message:first-child { border-radius: var(--r-lg) var(--r-lg) 0 0; }",
		".message-queue.is-drop-target .queued-message,",
		".composer.is-drop-target {",
	} {
		if !strings.Contains(source, want) {
			t.Fatalf("聊天框/消息队列的叠放与拖放高亮缺少规则：%s", want)
		}
	}
	if strings.Contains(source, ".message-queue .queued-message:last-child") {
		t.Fatal("队列底边不得设圆角：这一叠的底边贴在聊天框上沿，只留顶部两角")
	}
	if strings.Count(source, ".composer:focus-within {") != 2 ||
		strings.Count(source, "box-shadow: var(--shadow-lift);") != 2 {
		t.Fatal("两处 .composer:focus-within（基础皮肤 + 对话框皮肤）都必须用卡片抬升阴影")
	}
	if strings.Contains(source, "--shadow-sm), var(--focus-glow)") {
		t.Fatal("聊天框激活不得再叠 accent 聚光：改用 --shadow-lift（卡片抬升）")
	}
	script, err := embeddedFrontend.ReadFile("frontend/dist/app.js")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(script), `from "./file-drop.js"`) ||
		!strings.Contains(string(script), "initFileDrop();") ||
		!strings.Contains(string(script), `const FILE_DROP_TARGETS = "#composer, .message-queue";`) ||
		!strings.Contains(string(script), `elements.composer.requestSubmit();`) {
		t.Fatal("档案夹拖文件到聊天框/队列的接线必须存在（file-drop.js + drop 委托 + 复用提交路径）")
	}
	worktree, err := embeddedFrontend.ReadFile("frontend/dist/worktree-view.js")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(worktree), `draggable="true" data-file-drag=`) {
		t.Fatal("工作树文件行必须可拖且携带相对路径（data-file-drag）")
	}
	drop, err := embeddedFrontend.ReadFile("frontend/dist/file-drop.js")
	if err != nil {
		t.Fatal(err)
	}
	for _, symbol := range []string{"FILE_DRAG_MIME", "normalizeDropPath", "dropPaths", "dropPlan", "fileQueueText"} {
		if !strings.Contains(string(drop), "export function "+symbol) && !strings.Contains(string(drop), "export const "+symbol) {
			t.Fatalf("file-drop.js 必须导出 %s（纯映射，供 node --test 钉住）", symbol)
		}
	}
}

func waitEmitted(t *testing.T, events <-chan emittedEvent) emittedEvent {
	t.Helper()
	select {
	case event := <-events:
		return event
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for GUI event")
		return emittedEvent{}
	}
}

func TestBridgeUpdateWorkItemStatusForwardsAndReturnsErrors(t *testing.T) {
	app := newFakeApplication()
	bridge, err := NewBridge(app.deps(), Options{})
	if err != nil {
		t.Fatal(err)
	}
	if err := bridge.UpdateWorkItemStatus("todo:0", "doing"); err != nil {
		t.Fatal(err)
	}
	if app.workItemID != "todo:0" || app.workItemStatus != "doing" {
		t.Fatalf("forwarded (%q, %q)", app.workItemID, app.workItemStatus)
	}

	app.workItemErr = errors.New("todolist: index out of range")
	if err := bridge.UpdateWorkItemStatus("todo:99", "done"); err == nil || err.Error() != "todolist: index out of range" {
		t.Fatalf("error must be transparent, got %v", err)
	}
}

func TestBridgeForwardsForkSession(t *testing.T) {
	app := newFakeApplication()
	bridge, err := NewBridge(app.deps(), Options{})
	if err != nil {
		t.Fatal(err)
	}
	childID, err := bridge.ForkSessionLatest("session-1")
	if err != nil {
		t.Fatal(err)
	}
	if app.forkedSession != "session-1" || childID != "child-session-1" {
		t.Fatalf("fork forwarded = %q child = %q", app.forkedSession, childID)
	}
}

// TestBridgeForwardsPermissionProfile：权限模式切换必须原样转发到 application 并
// 返回**真正生效的模式**（前端据此渲染当前模式，不猜方向）；桌面开关单独转发。
func TestBridgeForwardsPermissionProfile(t *testing.T) {
	t.Parallel()
	fake := newFakeApplication()
	bridge, err := NewBridge(fake.deps(), Options{})
	if err != nil {
		t.Fatal(err)
	}
	effective, err := bridge.SetPermissionProfile("auto_high")
	if err != nil {
		t.Fatalf("SetPermissionProfile: %v", err)
	}
	if effective != "auto_high" || fake.selectedProfile != "auto_high" {
		t.Fatalf("profile not forwarded: effective=%q selected=%q", effective, fake.selectedProfile)
	}
	if enabled, err := bridge.SetAllowDesktop(true); err != nil || !enabled {
		t.Fatalf("SetAllowDesktop = %v, %v", enabled, err)
	}
	if !fake.selectedDesktop {
		t.Fatal("desktop switch not forwarded to application")
	}
}

// TestBridgeGoalPauseContinueForwardToPullChannel 钉住目标面板 ⏸/⟳ 的桥面：
// 只透传到 owner（pull 通道写入口）、只返回 error、后端错误原样冒出来。
//
// 为什么只断言透传：按钮可点性由快照里每一帧的 continuation.can_pause/can_continue
// 决定（dto.GoalContinuationControlView），桥面不重算判据，也不回视图。
func TestBridgeGoalPauseContinueForwardToPullChannel(t *testing.T) {
	fake := newFakeApplication()
	bridge, err := NewBridge(fake.deps(), Options{})
	if err != nil {
		t.Fatal(err)
	}
	if err := bridge.GoalPause(); err != nil {
		t.Fatalf("GoalPause: %v", err)
	}
	if !fake.goalPaused {
		t.Fatal("GoalPause 没转发到 owner")
	}
	if err := bridge.GoalContinue(); err != nil {
		t.Fatalf("GoalContinue: %v", err)
	}
	if !fake.goalContinued {
		t.Fatal("GoalContinue 没转发到 owner")
	}
	// 后端拒绝（无 active goal / 能力未装配 / 该目标自己关掉了续跑）必须原样冒出来，
	// 不能变成"看起来成功"。
	fake.goalErr = errors.New("goal: 该目标的自动续跑未启用")
	if err := bridge.GoalPause(); err == nil {
		t.Fatal("后端报错必须原样冒出来")
	}
}
