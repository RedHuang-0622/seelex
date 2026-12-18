package gui

// driver_stubs.go —— split 形态下 **GUI 没有来源**的那些格（D7 的边缘口径）。
//
// 纪律（与 `boot/split_frontend_tui.go` 的 splitUnwired* 同一条）：
//
//   - **不许返回空列表 / 零值假装成功**。有 error 通道的方法一律返回
//     `*UnwiredError`，文案点名"缺哪个端口 / 对应板上哪条 RPC"（映射表见
//     `gui/driver_deps.go` 的文件头）；
//   - 六个读法**没有 error 通道**（`Prompts.Layers` / `Switches.SessionReleaseWindow` /
//     `ToolRecords.Board|Enabled` / `WorkItems.SessionLive|SessionPage` 是 D21 判定的
//     "纯内存读"）：这些格只能返回零值，所以第一次被读时由 `noteUnwiredOnce` 打一行
//     原因（一格一次，不刷屏）——**零值 = 这一面在本形态不存在**，不是"读到了空数据"。
//
// 这些桩是**机械的**：一个接口一个类型，方法签名逐字照抄 `driver/port`。签名漂移由
// 每个类型下面那行 `var _ port.X = X{}` 在编译期挡住（改 driver/port 就必须回来改这里）。
// 手抄 84 个方法会抄错，所以正文按 `driver/port/*.go` 的 AST 生成；判据是编译期断言
// 加上 `gui/driver_deps_test.go` 里"每一格都必须回得出缺什么"的用例。
//
// 未接线的判断依据（为什么这些格不能接）写在每一格的注释里，与 `driver/port` 各文件
// 末尾的"线上现状"记账同源：`board.shutdown`/`session.*`/`turn.*`/`interaction.answer`/
// `execution.subagent_list` 之外，板侧今天**没有**方法。

import (
	"context"
	"log"
	"sync"

	"github.com/RedHuang-0622/seelex/contract/dto"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
	protocol "github.com/RedHuang-0622/seelex/contract/protocol"
	"github.com/RedHuang-0622/seelex/driver/port"
)

// UnwiredError 是"这一格在 split 形态下没有来源"的机器可判读形状。
//
// 为什么要有类型而不只是一句话：`errors.As` 让调用方（GUI 的错误提示层 / boot 的
// 装配自检 / 测试）能区分"这块功能没搬过来"与"这次调用失败"——两者的处置完全不同
// （前者该改文案并退场，后者该重试或报错）。
type UnwiredError struct {
	// Grid 是界面上那一格（例如 "账号管理（Accounts）｜port.Accounts"）。
	Grid string
	// Reason 说清缺哪个端口、板上对应哪条 RPC（或"板上没有这条 RPC"）。
	Reason string
}

func (e *UnwiredError) Error() string {
	return "split 形态下这一格没有来源：" + e.Grid + " 未接线 —— " + e.Reason
}

// unwiredGrid 是每个桩内嵌的那一格：一切"未接线"的措辞都从这里出，桩方法体只写一行。
type unwiredGrid struct {
	grid   string
	reason string
}

func (u unwiredGrid) unwiredError() error {
	return &UnwiredError{Grid: u.grid, Reason: u.reason}
}

// noteUnwiredOnce 给"没有 error 通道"的读法留一行原因（一格只打一次）。
//
// 为什么不是静默返回零值：那会让"面板空白"看起来像"这里真的没有内容"。
func (u unwiredGrid) noteUnwired() {
	noteUnwiredOnce(u.grid, u.reason)
}

var (
	unwiredNotesMu sync.Mutex
	unwiredNotes   = map[string]bool{}
)

func noteUnwiredOnce(grid, reason string) {
	unwiredNotesMu.Lock()
	seen := unwiredNotes[grid]
	unwiredNotes[grid] = true
	unwiredNotesMu.Unlock()
	if seen {
		return
	}
	log.Printf("gui: %s 未接线 —— %s", grid, reason)
}

// —— 会话分叉（Fork） ——
// 缺 port.SessionForker 的 owner：板上没有 session.fork（C3/D25 不为端口造方法），分叉只在本机形态成立
type unwiredSessionFork struct{ unwiredGrid }

var _ port.SessionForker = unwiredSessionFork{}

func newUnwiredSessionFork() unwiredSessionFork {
	return unwiredSessionFork{unwiredGrid: unwiredGrid{grid: "会话分叉（Fork）｜port.SessionForker", reason: "缺 port.SessionForker 的 owner：板上没有 session.fork（C3/D25 不为端口造方法），分叉只在本机形态成立"}}
}

func (u unwiredSessionFork) ForkLatest(a0 context.Context, a1 string) (v0 string, err error) {
	err = u.unwiredError()
	return
}

// —— 删除会话（Delete） ——
// 缺 port.SessionDeleter 的 owner：板上没有 session.delete；session.evict 只释放驻留、不删记录（列表里仍在），两义不可互顶
type unwiredSessionDelete struct{ unwiredGrid }

var _ port.SessionDeleter = unwiredSessionDelete{}

func newUnwiredSessionDelete() unwiredSessionDelete {
	return unwiredSessionDelete{unwiredGrid: unwiredGrid{grid: "删除会话（Delete）｜port.SessionDeleter", reason: "缺 port.SessionDeleter 的 owner：板上没有 session.delete；session.evict 只释放驻留、不删记录（列表里仍在），两义不可互顶"}}
}

func (u unwiredSessionDelete) Delete(a0 context.Context, a1 string) (err error) {
	err = u.unwiredError()
	return
}

// —— 归档会话（Archive） ——
// 缺 port.SessionArchiver 的 owner：板上没有 session.archive
type unwiredSessionArchive struct{ unwiredGrid }

var _ port.SessionArchiver = unwiredSessionArchive{}

func newUnwiredSessionArchive() unwiredSessionArchive {
	return unwiredSessionArchive{unwiredGrid: unwiredGrid{grid: "归档会话（Archive）｜port.SessionArchiver", reason: "缺 port.SessionArchiver 的 owner：板上没有 session.archive"}}
}

func (u unwiredSessionArchive) Archive(a0 context.Context, a1 string) (err error) {
	err = u.unwiredError()
	return
}

// —— 新草稿入口（Draft） ——
// 缺 port.DraftStarter 的 owner：板上只有 session.create（要驱动自己分配 SID），而草稿入口的语义是本地视图切到一个新草稿，本轮不接
type unwiredDraft struct{ unwiredGrid }

var _ port.DraftStarter = unwiredDraft{}

func newUnwiredDraft() unwiredDraft {
	return unwiredDraft{unwiredGrid: unwiredGrid{grid: "新草稿入口（Draft）｜port.DraftStarter", reason: "缺 port.DraftStarter 的 owner：板上只有 session.create（要驱动自己分配 SID），而草稿入口的语义是本地视图切到一个新草稿，本轮不接"}}
}

func (u unwiredDraft) Begin(a0 context.Context) (err error) {
	err = u.unwiredError()
	return
}

// —— 账号管理（Accounts） ——
// 缺 port.Accounts 的 owner：板上没有 account.* 方法（契约方法表里也没有），账号面退场
type unwiredAccounts struct{ unwiredGrid }

var _ port.Accounts = unwiredAccounts{}

func newUnwiredAccounts() unwiredAccounts {
	return unwiredAccounts{unwiredGrid: unwiredGrid{grid: "账号管理（Accounts）｜port.Accounts", reason: "缺 port.Accounts 的 owner：板上没有 account.* 方法（契约方法表里也没有），账号面退场"}}
}

func (u unwiredAccounts) AddAccount(a0 context.Context, a1 dto.AccountDraft) (v0 dto.AccountAddResult, err error) {
	err = u.unwiredError()
	return
}

func (u unwiredAccounts) AccountDetails(a0 context.Context, a1 string) (v0 dto.AccountDetails, err error) {
	err = u.unwiredError()
	return
}

func (u unwiredAccounts) UpdateAccount(a0 context.Context, a1 dto.AccountUpdate) (v0 dto.AccountDetails, err error) {
	err = u.unwiredError()
	return
}

func (u unwiredAccounts) DeleteAccount(a0 context.Context, a1 string) (v0 dto.AccountDetails, err error) {
	err = u.unwiredError()
	return
}

func (u unwiredAccounts) AccountBalance(a0 context.Context, a1 string) (v0 dto.AccountBalance, err error) {
	err = u.unwiredError()
	return
}

func (u unwiredAccounts) SelectAccount(a0 context.Context, a1 string) (err error) {
	err = u.unwiredError()
	return
}

func (u unwiredAccounts) SetAccountWindow(a0 context.Context, a1 string, a2 int) (v0 int, err error) {
	err = u.unwiredError()
	return
}

// —— 策略旋钮（Switches） ——
// 缺 port.Switches 的 owner：板上没有 policy.* 方法（权限档与 composer 旋钮没有线上方法）
type unwiredSwitches struct{ unwiredGrid }

var _ port.Switches = unwiredSwitches{}

func newUnwiredSwitches() unwiredSwitches {
	return unwiredSwitches{unwiredGrid: unwiredGrid{grid: "策略旋钮（Switches）｜port.Switches", reason: "缺 port.Switches 的 owner：板上没有 policy.* 方法（权限档与 composer 旋钮没有线上方法）"}}
}

func (u unwiredSwitches) SetFullAccess(a0 context.Context, a1 bool) (v0 bool, err error) {
	err = u.unwiredError()
	return
}

func (u unwiredSwitches) SetPermissionProfile(a0 context.Context, a1 string) (v0 string, err error) {
	err = u.unwiredError()
	return
}

func (u unwiredSwitches) SetAllowDesktop(a0 context.Context, a1 bool) (v0 bool, err error) {
	err = u.unwiredError()
	return
}

func (u unwiredSwitches) SetAllowNet(a0 context.Context, a1 bool) (v0 bool, err error) {
	err = u.unwiredError()
	return
}

func (u unwiredSwitches) SwitchEffort(a0 context.Context, a1 string) (err error) {
	err = u.unwiredError()
	return
}

func (u unwiredSwitches) SetReasoningEffort(a0 context.Context, a1 string) (err error) {
	err = u.unwiredError()
	return
}

func (u unwiredSwitches) SetLoopLimit(a0 context.Context, a1 int) (err error) {
	err = u.unwiredError()
	return
}

func (u unwiredSwitches) SetSessionReleaseWindow(a0 context.Context, a1 int) (v0 int, err error) {
	err = u.unwiredError()
	return
}

func (u unwiredSwitches) SessionReleaseWindow(a0 context.Context) (v0 int) {
	u.noteUnwired()
	return
}

func (u unwiredSwitches) SwitchPlugin(a0 context.Context, a1 string) (err error) {
	err = u.unwiredError()
	return
}

func (u unwiredSwitches) ReloadPlugins(a0 context.Context) (err error) {
	err = u.unwiredError()
	return
}

func (u unwiredSwitches) ReadPluginDocument(a0 context.Context, a1, a2, a3 string) (r0 dto.PluginDocument, err error) {
	err = u.unwiredError()
	return
}

// —— 目标面板（Goals） ——
// 缺 port.Goals 的 owner：板上没有 goal.pause / goal.continue
type unwiredGoals struct{ unwiredGrid }

var _ port.Goals = unwiredGoals{}

func newUnwiredGoals() unwiredGoals {
	return unwiredGoals{unwiredGrid: unwiredGrid{grid: "目标面板（Goals）｜port.Goals", reason: "缺 port.Goals 的 owner：板上没有 goal.pause / goal.continue"}}
}

func (u unwiredGoals) GoalPause(a0 context.Context) (err error) {
	err = u.unwiredError()
	return
}

func (u unwiredGoals) GoalContinue(a0 context.Context) (err error) {
	err = u.unwiredError()
	return
}

// —— 角色设置（RoleSettings） ——
// 缺 port.RoleSettings 的 owner：板上没有 policy.read / policy.write
type unwiredRoleSettings struct{ unwiredGrid }

var _ port.RoleSettings = unwiredRoleSettings{}

func newUnwiredRoleSettings() unwiredRoleSettings {
	return unwiredRoleSettings{unwiredGrid: unwiredGrid{grid: "角色设置（RoleSettings）｜port.RoleSettings", reason: "缺 port.RoleSettings 的 owner：板上没有 policy.read / policy.write"}}
}

func (u unwiredRoleSettings) RoleAccount(a0 context.Context, a1 string, a2 string) (v0 string, v1 bool, err error) {
	err = u.unwiredError()
	return
}

func (u unwiredRoleSettings) SetRoleAccount(a0 context.Context, a1 string, a2 string, a3 string) (err error) {
	err = u.unwiredError()
	return
}

// —— 输入补全（Completion） ——
// 缺 port.Completion：这一格永不过界（本机输入补全），板上不会有方法；split 形态下补全面板会在这里收到原因
type unwiredCompletion struct{ unwiredGrid }

var _ port.Completion = unwiredCompletion{}

func newUnwiredCompletion() unwiredCompletion {
	return unwiredCompletion{unwiredGrid: unwiredGrid{grid: "输入补全（Completion）｜port.Completion", reason: "缺 port.Completion：这一格永不过界（本机输入补全），板上不会有方法；split 形态下补全面板会在这里收到原因"}}
}

func (u unwiredCompletion) Suggestions(a0 context.Context, a1 string) (v0 []dto.Suggestion, err error) {
	err = u.unwiredError()
	return
}

// —— prompt 前缀层（Prompts） ——
// 缺 port.Prompts：这一格永不过界（私有指令前缀不得下发），板上不会有方法；面板按空列表退场
type unwiredPrompts struct{ unwiredGrid }

var _ port.Prompts = unwiredPrompts{}

func newUnwiredPrompts() unwiredPrompts {
	return unwiredPrompts{unwiredGrid: unwiredGrid{grid: "prompt 前缀层（Prompts）｜port.Prompts", reason: "缺 port.Prompts：这一格永不过界（私有指令前缀不得下发），板上不会有方法；面板按空列表退场"}}
}

func (u unwiredPrompts) Layers(a0 context.Context) (v0 []dto.PromptLayer) {
	u.noteUnwired()
	return
}

// —— 进程性能读数（Perf） ——
// 缺 port.PerfReader：这一格永不过界（本机进程指标），板上不会有方法
type unwiredPerf struct{ unwiredGrid }

var _ port.PerfReader = unwiredPerf{}

func newUnwiredPerf() unwiredPerf {
	return unwiredPerf{unwiredGrid: unwiredGrid{grid: "进程性能读数（Perf）｜port.PerfReader", reason: "缺 port.PerfReader：这一格永不过界（本机进程指标），板上不会有方法"}}
}

func (u unwiredPerf) PerfStats(a0 context.Context) (v0 protocol.PerfStats, err error) {
	err = u.unwiredError()
	return
}

// —— 编辑消息并分叉（MessageEdit） ——
// 缺 port.MessageEdit 的 owner：板上没有 session.edit_and_fork
type unwiredMessageEdit struct{ unwiredGrid }

var _ port.MessageEdit = unwiredMessageEdit{}

func newUnwiredMessageEdit() unwiredMessageEdit {
	return unwiredMessageEdit{unwiredGrid: unwiredGrid{grid: "编辑消息并分叉（MessageEdit）｜port.MessageEdit", reason: "缺 port.MessageEdit 的 owner：板上没有 session.edit_and_fork"}}
}

func (u unwiredMessageEdit) EditUserMessageAndFork(a0 context.Context, a1 string, a2 protocol.EditUserMessageForkRequest) (v0 protocol.EditUserMessageForkResult, err error) {
	err = u.unwiredError()
	return
}

// —— 排队输入编辑（Queue） ——
// 缺 port.Queue 的 owner：板上没有 queue.reorder / queue.recall
type unwiredQueue struct{ unwiredGrid }

var _ port.Queue = unwiredQueue{}

func newUnwiredQueue() unwiredQueue {
	return unwiredQueue{unwiredGrid: unwiredGrid{grid: "排队输入编辑（Queue）｜port.Queue", reason: "缺 port.Queue 的 owner：板上没有 queue.reorder / queue.recall"}}
}

func (u unwiredQueue) ReorderQueuedInput(a0 context.Context, a1 string, a2 int, a3 int) (err error) {
	err = u.unwiredError()
	return
}

func (u unwiredQueue) RecallQueuedInput(a0 context.Context, a1 string, a2 int) (v0 string, err error) {
	err = u.unwiredError()
	return
}

func (u unwiredQueue) QueueCommit(
	a0 context.Context,
	a1 string,
	a2 []protocol.QueueCommitItem,
) (v0 protocol.QueueCommitReceipt, err error) {
	err = u.unwiredError()
	return
}

// —— 统一会话读写（Conversation） ——
// 缺 port.ConversationSessions 的 owner：板上没有 conversation.view / conversation.chat / conversation.recover
type unwiredConversation struct{ unwiredGrid }

var _ port.ConversationSessions = unwiredConversation{}

func newUnwiredConversation() unwiredConversation {
	return unwiredConversation{unwiredGrid: unwiredGrid{grid: "统一会话读写（Conversation）｜port.ConversationSessions", reason: "缺 port.ConversationSessions 的 owner：板上没有 conversation.view / conversation.chat / conversation.recover"}}
}

func (u unwiredConversation) View(a0 context.Context, a1 dto.ConversationSessionRef, a2 dto.ConversationViewRequest) (v0 dto.SessionRecordPage, err error) {
	err = u.unwiredError()
	return
}

func (u unwiredConversation) Chat(a0 context.Context, a1 dto.ConversationSessionRef, a2 dto.ConversationChatRequest) (v0 dto.ChatReceipt, err error) {
	err = u.unwiredError()
	return
}

func (u unwiredConversation) Recover(a0 context.Context, a1 dto.ConversationSessionRef) (v0 dto.SessionRecovery, err error) {
	err = u.unwiredError()
	return
}

// —— 历史检索（HistorySearch） ——
// 缺 port.HistorySearch 的 owner：板上没有 history.search
type unwiredHistorySearch struct{ unwiredGrid }

var _ port.HistorySearch = unwiredHistorySearch{}

func newUnwiredHistorySearch() unwiredHistorySearch {
	return unwiredHistorySearch{unwiredGrid: unwiredGrid{grid: "历史检索（HistorySearch）｜port.HistorySearch", reason: "缺 port.HistorySearch 的 owner：板上没有 history.search"}}
}

func (u unwiredHistorySearch) SearchHistory(a0 context.Context, a1 string, a2 int) (v0 dto.SearchResult, err error) {
	err = u.unwiredError()
	return
}

// —— 工具结果引用（References） ——
// 缺 port.References 的 owner：板上没有 reference.tool_result
type unwiredReferences struct{ unwiredGrid }

var _ port.References = unwiredReferences{}

func newUnwiredReferences() unwiredReferences {
	return unwiredReferences{unwiredGrid: unwiredGrid{grid: "工具结果引用（References）｜port.References", reason: "缺 port.References 的 owner：板上没有 reference.tool_result"}}
}

func (u unwiredReferences) ToolResultContent(a0 context.Context, a1 string, a2 int, a3 int) (v0 protocol.ToolResultPage, err error) {
	err = u.unwiredError()
	return
}

// —— 工作区查询（WorkspaceCatalog） ——
// 缺 port.WorkspaceCatalog 的 owner：板上没有 workspace.read
type unwiredWorkspaceCatalog struct{ unwiredGrid }

var _ port.WorkspaceCatalog = unwiredWorkspaceCatalog{}

func newUnwiredWorkspaceCatalog() unwiredWorkspaceCatalog {
	return unwiredWorkspaceCatalog{unwiredGrid: unwiredGrid{grid: "工作区查询（WorkspaceCatalog）｜port.WorkspaceCatalog", reason: "缺 port.WorkspaceCatalog 的 owner：板上没有 workspace.read"}}
}

func (u unwiredWorkspaceCatalog) WorkspaceGitRepos(a0 context.Context) (v0 dto.GitReposResult, err error) {
	err = u.unwiredError()
	return
}

func (u unwiredWorkspaceCatalog) GitLog(a0 context.Context, a1 string, a2 int) (v0 dto.GitLogResult, err error) {
	err = u.unwiredError()
	return
}

func (u unwiredWorkspaceCatalog) Changes(a0 context.Context, a1 string, a2 int) (v0 dto.WorkspaceChangesResult, err error) {
	err = u.unwiredError()
	return
}

func (u unwiredWorkspaceCatalog) Diff(a0 context.Context, a1 string, a2 dto.WorkspaceDiffQuery) (v0 dto.WorkspaceDiffResult, err error) {
	err = u.unwiredError()
	return
}

func (u unwiredWorkspaceCatalog) CommitDetail(a0 context.Context, a1 string, a2 string, a3 int) (v0 dto.GitCommitDetail, err error) {
	err = u.unwiredError()
	return
}

func (u unwiredWorkspaceCatalog) CommitFileContent(a0 context.Context, a1 string, a2 string, a3 string, a4 int64) (v0 dto.FileContent, err error) {
	err = u.unwiredError()
	return
}

func (u unwiredWorkspaceCatalog) CreateWorkspaces(a0 context.Context, a1 []dto.WorkspaceCreateRequest) (v0 dto.WorkspaceCreateBatchResult, err error) {
	err = u.unwiredError()
	return
}

// —— 工作区写面（WorkspaceActions） ——
// 缺 port.WorkspaceActions 的 owner：板上没有 workspace.write（跨进程还要先过权限档与审计）
type unwiredWorkspaceActions struct{ unwiredGrid }

var _ port.WorkspaceActions = unwiredWorkspaceActions{}

func newUnwiredWorkspaceActions() unwiredWorkspaceActions {
	return unwiredWorkspaceActions{unwiredGrid: unwiredGrid{grid: "工作区写面（WorkspaceActions）｜port.WorkspaceActions", reason: "缺 port.WorkspaceActions 的 owner：板上没有 workspace.write（跨进程还要先过权限档与审计）"}}
}

func (u unwiredWorkspaceActions) CreateWorkspace(a0 context.Context, a1 string, a2 string, a3 string) (err error) {
	err = u.unwiredError()
	return
}

func (u unwiredWorkspaceActions) BindWorkspace(a0 context.Context, a1 string) (err error) {
	err = u.unwiredError()
	return
}

func (u unwiredWorkspaceActions) UnbindWorkspace(a0 context.Context) (err error) {
	err = u.unwiredError()
	return
}

func (u unwiredWorkspaceActions) Tree(a0 context.Context, a1 string, a2 int) (v0 dto.TreeListing, err error) {
	err = u.unwiredError()
	return
}

func (u unwiredWorkspaceActions) FileCount(a0 context.Context) (v0 dto.TreeCount, err error) {
	err = u.unwiredError()
	return
}

func (u unwiredWorkspaceActions) FileContent(a0 context.Context, a1 string, a2 int64) (v0 dto.FileContent, err error) {
	err = u.unwiredError()
	return
}

func (u unwiredWorkspaceActions) WriteFile(a0 context.Context, a1 string, a2 string) (v0 dto.FileWriteResult, err error) {
	err = u.unwiredError()
	return
}

// —— 输入框图片（Composer） ——
// 缺 port.ComposerMedia 的 owner：板上没有 media.attach / media.read
type unwiredComposerMedia struct{ unwiredGrid }

var _ port.ComposerMedia = unwiredComposerMedia{}

func newUnwiredComposerMedia() unwiredComposerMedia {
	return unwiredComposerMedia{unwiredGrid: unwiredGrid{grid: "输入框图片（Composer）｜port.ComposerMedia", reason: "缺 port.ComposerMedia 的 owner：板上没有 media.attach / media.read"}}
}

func (u unwiredComposerMedia) AttachUserImage(a0 context.Context, a1 dto.ComposerImageRequest) (v0 dto.ComposerImage, err error) {
	err = u.unwiredError()
	return
}

func (u unwiredComposerMedia) MediaFilePath(a0 context.Context, a1 string, a2 string) (v0 string, err error) {
	err = u.unwiredError()
	return
}

func (u unwiredComposerMedia) ResolveUserImages(a0 context.Context, a1 string, a2 []string) (v0 []dto.ComposerImage, err error) {
	err = u.unwiredError()
	return
}

func (u unwiredComposerMedia) ReadUserImage(a0 context.Context, a1 string, a2 string) (v0 dto.ComposerImageData, err error) {
	err = u.unwiredError()
	return
}

// 文档三格（v31）与图片同一条纪律：没有 owner 就显式报错。
func (u unwiredComposerMedia) AttachUserDocument(a0 context.Context, a1 dto.ComposerDocumentRequest) (v0 dto.ComposerDocument, err error) {
	err = u.unwiredError()
	return
}

func (u unwiredComposerMedia) ResolveUserDocuments(a0 context.Context, a1 string, a2 []string) (v0 []dto.ComposerDocument, err error) {
	err = u.unwiredError()
	return
}

func (u unwiredComposerMedia) ReadUserDocument(a0 context.Context, a1 string, a2 string) (v0 dto.ComposerDocumentData, err error) {
	err = u.unwiredError()
	return
}

// —— 定时任务（Schedules） ——
// 缺 port.ScheduledTasks 的 owner：板上没有 schedule.list / schedule.edit
type unwiredSchedules struct{ unwiredGrid }

var _ port.ScheduledTasks = unwiredSchedules{}

func newUnwiredSchedules() unwiredSchedules {
	return unwiredSchedules{unwiredGrid: unwiredGrid{grid: "定时任务（Schedules）｜port.ScheduledTasks", reason: "缺 port.ScheduledTasks 的 owner：板上没有 schedule.list / schedule.edit"}}
}

func (u unwiredSchedules) ScheduleTask(a0 context.Context, a1 dto.ScheduledTaskSpec) (v0 *dto.ScheduledTaskStatus, err error) {
	err = u.unwiredError()
	return
}

func (u unwiredSchedules) UpdateScheduledTask(a0 context.Context, a1 string, a2 dto.ScheduledTaskSpec) (v0 *dto.ScheduledTaskStatus, err error) {
	err = u.unwiredError()
	return
}

func (u unwiredSchedules) CancelScheduledTask(a0 context.Context, a1 string) (err error) {
	err = u.unwiredError()
	return
}

// —— 工作项/teammate（WorkItems） ——
// 缺 port.WorkItems 的 owner：板上没有 work_item.board / work_item.write
type unwiredWorkItems struct{ unwiredGrid }

var _ port.WorkItems = unwiredWorkItems{}

func newUnwiredWorkItems() unwiredWorkItems {
	return unwiredWorkItems{unwiredGrid: unwiredGrid{grid: "工作项/teammate（WorkItems）｜port.WorkItems", reason: "缺 port.WorkItems 的 owner：板上没有 work_item.board / work_item.write"}}
}

func (u unwiredWorkItems) WorkItemExecution(a0 context.Context, a1 string, a2 string, a3 dto.ConversationViewRequest) (v0 dto.WorkItemExecutionView, err error) {
	err = u.unwiredError()
	return
}

func (u unwiredWorkItems) TeammateInspection(a0 context.Context, a1 string, a2 string) (v0 dto.TeammateInspectionView, err error) {
	err = u.unwiredError()
	return
}

func (u unwiredWorkItems) SessionLive(a0 context.Context, a1 string) (v0 dto.TeammateSessionLiveView) {
	u.noteUnwired()
	return
}

func (u unwiredWorkItems) SessionPage(a0 context.Context, a1 string, a2 int, a3 int) (v0 dto.TeammateSessionLiveView) {
	u.noteUnwired()
	return
}

func (u unwiredWorkItems) UpdateWorkItemStatus(a0 context.Context, a1 string, a2 string) (err error) {
	err = u.unwiredError()
	return
}

// —— 子代理详情/清理（Subagents） ——
// v25 起这一格只剩两个兜底身份：ClearTree 是写面不过界（板上没有 execution.subagent_clear，
// 清理判据与回执语义都留在本进程），Detail 已迁线上窄面 SubagentDetail
// （driver/port/subagent_detail.go）——桥先走那一格，只有装配面没提供它时才落到这里。
type unwiredSubagentInspector struct{ unwiredGrid }

var _ port.SubagentInspector = unwiredSubagentInspector{}

func newUnwiredSubagentInspector() unwiredSubagentInspector {
	return unwiredSubagentInspector{unwiredGrid: unwiredGrid{grid: "子代理详情/清理（Subagents）｜port.SubagentInspector", reason: "详情读已迁线上窄面 port.SubagentDetailReader（execution.subagent_detail）；这一格只剩 ClearTree——它是写面、有副作用且无回执，板上没有 execution.subagent_clear，split 形态下显式不接线"}}
}

func (u unwiredSubagentInspector) Detail(a0 context.Context, a1 string) (v0 *protocol.SubagentDetail, err error) {
	err = u.unwiredError()
	return
}

func (u unwiredSubagentInspector) ClearTree(a0 context.Context) (err error) {
	err = u.unwiredError()
	return
}

// —— 角色会话观察（RoleSessions） ——
// 缺 port.RoleSessionReader 的 owner：板上没有 role_session.read
type unwiredRoleSessions struct{ unwiredGrid }

var _ port.RoleSessionReader = unwiredRoleSessions{}

func newUnwiredRoleSessions() unwiredRoleSessions {
	return unwiredRoleSessions{unwiredGrid: unwiredGrid{grid: "角色会话观察（RoleSessions）｜port.RoleSessionReader", reason: "缺 port.RoleSessionReader 的 owner：板上没有 role_session.read"}}
}

func (u unwiredRoleSessions) RoleSnapshot(a0 context.Context, a1 string, a2 string, a3 string) (v0 dto.RoleSnapshot, err error) {
	err = u.unwiredError()
	return
}

// —— 工具台账（ToolRecords） ——
// 缺 port.ToolRecords 的 owner：板上没有 tool_record.board
type unwiredToolRecords struct{ unwiredGrid }

var _ port.ToolRecords = unwiredToolRecords{}

func newUnwiredToolRecords() unwiredToolRecords {
	return unwiredToolRecords{unwiredGrid: unwiredGrid{grid: "工具台账（ToolRecords）｜port.ToolRecords", reason: "缺 port.ToolRecords 的 owner：板上没有 tool_record.board"}}
}

func (u unwiredToolRecords) Board(a0 context.Context) (v0 protocol.ToolRecordBoard) {
	u.noteUnwired()
	return
}

func (u unwiredToolRecords) Enabled(a0 context.Context) (v0 bool) {
	u.noteUnwired()
	return
}

func (u unwiredToolRecords) SetEnabled(a0 context.Context, a1 bool) (v0 bool, err error) {
	err = u.unwiredError()
	return
}

// —— Dot 任务看板（DotTaskBoard） ——
// 缺 port.DotTaskBoard 的 owner：板上对应 dot.dispatch.list（v30 M4/S19）。
// 右栏「群聊 Todo / Dot Todo」是它的两个消费面；缺端口时必须回得出缺哪条 RPC，
// 不许 nil deref（2026-11-30 用户旅程验收：装配表漏了这一格，真桥一调就 panic）。
type unwiredDotTaskBoard struct{ unwiredGrid }

var _ port.DotTaskBoard = unwiredDotTaskBoard{}

func newUnwiredDotTaskBoard() unwiredDotTaskBoard {
	return unwiredDotTaskBoard{unwiredGrid: unwiredGrid{
		grid:   "Dot 任务看板（DotTaskBoard）｜port.DotTaskBoard",
		reason: "缺 port.DotTaskBoard 的 owner：板上对应 dot.dispatch.list（v30 M4/S19）",
	}}
}

func (u unwiredDotTaskBoard) ListDotDispatches(ctx context.Context, dotID string, markRead bool) ([]dto.TaskDispatchKVView, error) {
	return nil, u.unwiredError()
}

func (u unwiredDotTaskBoard) CancelDotDispatch(ctx context.Context, actorDotID, dispatchID string) (contracthub.DotCancelDispatchResult, error) {
	return contracthub.DotCancelDispatchResult{}, u.unwiredError()
}

func (u unwiredDotTaskBoard) ResumeDotWorker(ctx context.Context, actorDotID, workerSessionID, consentMessageID, mandateUpgrade string) (contracthub.DotResumeWorkerResult, error) {
	return contracthub.DotResumeWorkerResult{}, u.unwiredError()
}

// —— Dot 聊天窗口（DotChatSessions） ——
// 缺 port.DotChatSessions 的 owner：板上对应 dot.chat.list（v30 M4/S19）。
type unwiredDotChatSessions struct{ unwiredGrid }

var _ port.DotChatSessions = unwiredDotChatSessions{}

func newUnwiredDotChatSessions() unwiredDotChatSessions {
	return unwiredDotChatSessions{unwiredGrid: unwiredGrid{
		grid:   "Dot 聊天窗口（DotChatSessions）｜port.DotChatSessions",
		reason: "缺 port.DotChatSessions 的 owner：板上对应 dot.chat.list（v30 M4/S19）",
	}}
}

func (u unwiredDotChatSessions) ListDotChatSessions(ctx context.Context, dotID string) ([]dto.ChatSessionView, error) {
	return nil, u.unwiredError()
}

func (u unwiredDotChatSessions) CreateDotChat(ctx context.Context, ownerDotID, kind, title, coordinatorDotID string, memberDotIDs []string) (dto.ChatSessionView, error) {
	return dto.ChatSessionView{}, u.unwiredError()
}

func (u unwiredDotChatSessions) InviteDotChat(ctx context.Context, sessionID, actorDotID, dotID, role string) (dto.ChatSessionView, error) {
	return dto.ChatSessionView{}, u.unwiredError()
}

func (u unwiredDotChatSessions) LeaveDotChat(ctx context.Context, sessionID, dotID string) (dto.ChatSessionView, error) {
	return dto.ChatSessionView{}, u.unwiredError()
}

func (u unwiredDotChatSessions) DeleteDotChat(ctx context.Context, sessionID, actorDotID string) error {
	return u.unwiredError()
}

// —— 提示词优化（PromptOptimizer） ——
// 缺 port.PromptOptimizer 的 owner：板上对应 prompt.optimize（v30 M4/D11，
// 板侧是 host.invoke 隧道，判据在宿主进程的 application/promptopt）。
// 三处「优化」入口（Dot 系统提示词 / 子代理 Role / 用户输入）共用这一格。
type unwiredPromptOptimizer struct{ unwiredGrid }

var _ port.PromptOptimizer = unwiredPromptOptimizer{}

func newUnwiredPromptOptimizer() unwiredPromptOptimizer {
	return unwiredPromptOptimizer{unwiredGrid: unwiredGrid{
		grid:   "提示词优化（PromptOptimizer）｜port.PromptOptimizer",
		reason: "缺 port.PromptOptimizer 的 owner：板上对应 prompt.optimize（v30 M4/D11）",
	}}
}

func (u unwiredPromptOptimizer) OptimizePrompt(ctx context.Context, sessionID string, request dto.PromptOptimizeRequest) (dto.PromptOptimizeResult, error) {
	return dto.PromptOptimizeResult{}, u.unwiredError()
}

// —— 外挂监控（Telemetry） ——
// 缺 port.Telemetry 的 owner：板上对应 telemetry.configure / telemetry.status。
type unwiredTelemetry struct{ unwiredGrid }

var _ port.Telemetry = unwiredTelemetry{}

func newUnwiredTelemetry() unwiredTelemetry {
	return unwiredTelemetry{unwiredGrid: unwiredGrid{
		grid:   "外挂监控（Telemetry）｜port.Telemetry",
		reason: "缺 port.Telemetry 的 owner：板上对应 telemetry.configure / telemetry.status",
	}}
}

func (u unwiredTelemetry) ConfigureTelemetry(ctx context.Context, cfg dto.TelemetryConfig) (contracthub.TelemetryConfigureResult, error) {
	return contracthub.TelemetryConfigureResult{}, u.unwiredError()
}

func (u unwiredTelemetry) TelemetryStatus(ctx context.Context) (contracthub.TelemetryStatusResult, error) {
	return contracthub.TelemetryStatusResult{}, u.unwiredError()
}
