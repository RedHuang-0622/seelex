package host

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"math"
	"path/filepath"
	"strings"
	"time"

	applicationconversation "github.com/RedHuang-0622/seelex/application/conversation"
	applicationcontext "github.com/RedHuang-0622/seelex/application/conversation/context"
	assemble "github.com/RedHuang-0622/seelex/backend/engine/assemble"
	"github.com/RedHuang-0622/seelex/backend/engine/plugin"
	"github.com/RedHuang-0622/seelex/backend/engine/skill"
	"github.com/RedHuang-0622/seelex/contract"
	"github.com/RedHuang-0622/seelex/contract/dto"
	protocol "github.com/RedHuang-0622/seelex/contract/protocol"
	sessionruntime "github.com/RedHuang-0622/seelex/kernel/session"
	"github.com/RedHuang-0622/seelex/middle/protocol/model"
	"github.com/RedHuang-0622/seelex/store"
	storeboard "github.com/RedHuang-0622/seelex/store/board"
	storerole "github.com/RedHuang-0622/seelex/store/role"
	storesession "github.com/RedHuang-0622/seelex/store/session"
	"github.com/RedHuang-0622/seelex/store/workspace"
)

type PluginPort struct{ Manager *plugin.Manager }

func (port PluginPort) Activate(ctx context.Context, name string) error {
	return port.Manager.Activate(ctx, name)
}
func (port PluginPort) Deactivate(ctx context.Context) error { return port.Manager.Deactivate(ctx) }
func (port PluginPort) Current() (model.PluginInfo, bool) {
	current, ok := port.Manager.Current()
	if !ok {
		return model.PluginInfo{}, false
	}
	return port.pluginInfo(current), true
}
func (port PluginPort) All() []model.PluginInfo {
	plugins := port.Manager.All()
	result := make([]model.PluginInfo, 0, len(plugins))
	for _, item := range plugins {
		result = append(result, port.pluginInfo(item))
	}
	return result
}

// pluginInfo 把加载器的 Plugin 投影成应用模型，并补上「从哪来」两个面：
//   - SourceRoot 是**载入位置**（RootDir；多根 first-wins 后就是链上先出现的那个根）；
//   - SourceKind/SourceURL 是**来源类型**，判定来自 manager 挂着的精选目录
//     （plugin.CuratedCatalog.ReadSource，与 SourceSummary 同源同一次判定）。
//
// 未登记（目录里没这个名字 / 目录根本没读到）⇒ 两项留空，**不编默认值**：缺失来源与
// "随发行包（builtin）"是两件完全不同的事，编一个默认值就等于伪造出处。
func (port PluginPort) pluginInfo(item plugin.Plugin) model.PluginInfo {
	info := adaptPlugin(item)
	info.SourceRoot = item.RootDir
	if reading, ok := port.Manager.SourceReading(item.Name); ok {
		info.SourceKind, info.SourceURL = reading.Kind, reading.URL
	}
	return info
}

type WorkspacePort struct{ Repo *workspace.Repo }

func (port WorkspacePort) Create(name, rootPath, gitRemote string) (model.WorkspaceInfo, error) {
	w, err := port.Repo.Create(name, rootPath, gitRemote)
	if err != nil {
		return model.WorkspaceInfo{}, err
	}
	return port.adapt(w), nil
}
func (port WorkspacePort) Get(id string) (model.WorkspaceInfo, error) {
	w, err := port.Repo.Get(id)
	if err != nil {
		return model.WorkspaceInfo{}, err
	}
	return port.adapt(w), nil
}
func (port WorkspacePort) List() []model.WorkspaceInfo {
	list := port.Repo.List()
	out := make([]model.WorkspaceInfo, len(list))
	for i, w := range list {
		out[i] = port.adapt(w)
	}
	return out
}
func (port WorkspacePort) Delete(id string) error { return port.Repo.Delete(id) }
func (port WorkspacePort) BindSession(sessionID, workspaceID string) {
	port.Repo.BindSession(sessionID, workspaceID)
}
func (port WorkspacePort) UnbindSession(sessionID string) {
	port.Repo.UnbindSession(sessionID)
}
func (port WorkspacePort) SessionWorkspace(sessionID string) (model.WorkspaceInfo, bool) {
	w, ok := port.Repo.SessionWorkspace(sessionID)
	if !ok {
		return model.WorkspaceInfo{}, false
	}
	return port.adapt(w), true
}
func (port WorkspacePort) AllBindings() map[string]string {
	return port.Repo.AllBindings()
}
func (port WorkspacePort) DetectGitRemote(rootPath string) string {
	return workspace.DetectGitRemote(rootPath)
}

// WorkspaceTreePort 实现：转发给 Repo（工作树只读元数据；root/relPath 的
// containment 与忽略规则在 workspace 域内保证）。
func (port WorkspacePort) ListTree(root, relPath string, depth int) (dto.TreeListing, error) {
	return port.Repo.ListTree(root, relPath, depth)
}

func (port WorkspacePort) CountFiles(root string) (dto.TreeCount, error) {
	return port.Repo.CountFiles(root)
}

func (port WorkspacePort) GitLog(root string, limit int) (dto.GitLogResult, error) {
	return port.Repo.GitLog(root, limit)
}

func (port WorkspacePort) GitChanges(root string, limit int) (dto.WorkspaceChangesResult, error) {
	return port.Repo.GitChanges(root, limit)
}

func (port WorkspacePort) GitCommitDetail(root, hash string, limit int) (dto.GitCommitDetail, error) {
	return port.Repo.GitCommitDetail(root, hash, limit)
}

// WorkspaceGitReposPort 实现：转发给 Repo（工作区内多仓库发现；BFS 边界与
// 剪枝规则在 workspace 域内保证，只返回相对路径与分支名）。
func (port WorkspacePort) GitRepos(root string, limit int) (dto.GitReposResult, error) {
	return port.Repo.GitRepos(root, limit)
}

// WorkspaceFilePort 实现：转发给 Repo（文件预览读取；root/relPath
// containment、敏感过滤与上限在 workspace 域内保证）。
func (port WorkspacePort) ReadFile(root, relPath string, limit int64) (dto.FileContent, error) {
	return port.Repo.ReadFile(root, relPath, limit)
}

func (port WorkspacePort) GitCommitFileContent(root, hash, relPath string, limit int64) (dto.FileContent, error) {
	return port.Repo.GitCommitFileContent(root, hash, relPath, limit)
}

// WorkspaceFileWritePort 实现：转发给 Repo（文件详情编辑保存；可见性边界与
// 原子发布在 workspace 域内保证）。
func (port WorkspacePort) WriteFile(root, relPath string, content []byte) (dto.FileWriteResult, error) {
	return port.Repo.WriteFile(root, relPath, content)
}

// adapt 把存储层的工作区记录翻成应用层摘要，并带上**连接配置摘要**。
//
// 为什么在这里读 Connection：口令与非秘密字段分两个文件存（workspace_index.json
// 与 workspace_secrets.json），摘要里的 `*PasswordSet` 必须来自密文库；把这一步
// 放在适配层，可以让 model.WorkspaceInfo 只暴露"有没有口令"，永不携带明文。
func (port WorkspacePort) adapt(item workspace.Info) model.WorkspaceInfo {
	out := model.WorkspaceInfo{
		ID:        item.ID,
		Name:      workspaceDisplayName(item.RootPath, item.Name),
		RootPath:  item.RootPath,
		GitRemote: item.GitRemote,
	}
	if item.SSH != nil {
		out.SSH = &model.WorkspaceSSHInfo{
			Host: item.SSH.Host, Port: item.SSH.Port, User: item.SSH.User,
			// 远端工作目录（对端 POSIX 绝对路径；空 = 未配置）也随摘要上去：
			// 装配层要靠它折算 SSHEndpoint.RemoteRoot（路径门在远端面上的取根口径）。
			RemoteRoot: item.SSH.RemoteRoot,
		}
	}
	if item.Git != nil {
		out.Git = &model.WorkspaceGitInfo{Username: item.Git.Username, Kind: item.Git.Kind}
	}
	// 密文库不可用（或读失败）不该让工作区列表读不出来：那只是"不知道有没有口令"，
	// 布尔保持 false，UI 会显示"未设置"——比整个列表报错可接受得多。
	if conn, err := port.Repo.Connection(item.ID); err == nil {
		out.SSHPasswordSet = conn.SSHPass
		out.GitPasswordSet = conn.GitPass
	}
	return out
}

// WorkspaceConnection 实现 contract.WorkspaceConnectionPort：读连接配置。
func (port WorkspacePort) WorkspaceConnection(id string) (model.WorkspaceConnection, error) {
	conn, err := port.Repo.Connection(id)
	if err != nil {
		return model.WorkspaceConnection{}, err
	}
	return adaptConnection(conn), nil
}

// SetWorkspaceConnection 实现 contract.WorkspaceConnectionPort：写连接配置。
// 口令三态在适配层还原成存储层的指针语义（nil = 不改）。
func (port WorkspacePort) SetWorkspaceConnection(id string, change model.WorkspaceConnectionChange) (model.WorkspaceConnection, error) {
	update := workspace.ConnectionUpdate{}
	if change.SSH != nil {
		update.SSH = &workspace.SSHEndpoint{
			Host: change.SSH.Host, Port: change.SSH.Port, User: change.SSH.User,
			// 远端工作目录是写面的一部分（存储层会做 POSIX 绝对路径校验：
			// 相对路径直接拒，不替人猜一个根）。
			RemoteRoot: change.SSH.RemoteRoot,
		}
	}
	if change.Git != nil {
		update.Git = &workspace.GitAccess{Username: change.Git.Username, Kind: change.Git.Kind}
	}
	if change.ClearSSHPassword {
		empty := ""
		update.SSHPassword = &empty
	} else if change.SSHPassword != "" {
		password := change.SSHPassword
		update.SSHPassword = &password
	}
	if change.ClearGitPassword {
		empty := ""
		update.GitPassword = &empty
	} else if change.GitPassword != "" {
		password := change.GitPassword
		update.GitPassword = &password
	}
	conn, err := port.Repo.SetConnection(id, update)
	if err != nil {
		return model.WorkspaceConnection{}, err
	}
	return adaptConnection(conn), nil
}

func adaptConnection(conn workspace.Connection) model.WorkspaceConnection {
	out := model.WorkspaceConnection{SSHPasswordSet: conn.SSHPass, GitPasswordSet: conn.GitPass}
	if conn.SSH != nil {
		out.SSH = &model.WorkspaceSSHInfo{
			Host: conn.SSH.Host, Port: conn.SSH.Port, User: conn.SSH.User,
			RemoteRoot: conn.SSH.RemoteRoot,
		}
	}
	if conn.Git != nil {
		out.Git = &model.WorkspaceGitInfo{Username: conn.Git.Username, Kind: conn.Git.Kind}
	}
	return out
}

func workspaceDisplayName(rootPath, fallback string) string {
	cleaned := filepath.Clean(strings.TrimSpace(rootPath))
	name := strings.TrimSpace(filepath.Base(cleaned))
	if name == "" || name == "." || name == string(filepath.Separator) || name == "/" || name == `\` {
		return strings.TrimSpace(fallback)
	}
	return name
}

type SkillPort struct{ Registry *skill.Registry }

func (port SkillPort) Get(name string) (model.SkillInfo, bool) {
	item, ok := port.Registry.Get(name)
	if !ok {
		return model.SkillInfo{}, false
	}
	return adaptSkill(item), true
}
func (port SkillPort) All() []model.SkillInfo {
	skills := port.Registry.All()
	result := make([]model.SkillInfo, 0, len(skills))
	for _, item := range skills {
		result = append(result, adaptSkill(item))
	}
	return result
}

type SessionPort struct {
	Manager *SessionManager
	Runtime *assemble.Runtime
	// workspaceResolver 解析会话绑定的项目（workspace.Repo 装配注入；
	// Delete/LoadHistory 等会话级操作按归属项目落键，避免删错/读错作用域）。
	workspaceResolver func(sessionID string) string
	// projectSource 提供应用已知项目列表（workspace.Repo.List）：绑定缺失时
	// 归属解析按"数据实际所在"定位，未找到即未关联（默认项目）。
	projectSource func() []string
	// Meta 是项目级会话展示元数据存取（wiring/bootstrap 装配）。它是指针：SessionPort
	// 会被值拷贝进 Dependencies，共享同一个实例才共用其读改写串行化。
	Meta *store.SessionMetaStore
	// Boards is the session-board owner injected by the composition root.
	Boards *storeboard.SessionStore
	// RolePermissions is the Role permission-registration owner. It must be
	// injected once per data root so its in-process entry cache remains shared.
	RolePermissions *storerole.PermissionStore
	RoleSessions    *store.RoleSessionAdapter
}

// SetSessionMeta 实现 session.SessionMetaPort：写单个会话的展示元数据到其归属
// 项目 blob（零值语义即清除条目）。
func (port SessionPort) SetSessionMeta(sessionID string, meta model.SessionMeta) error {
	if port.Meta == nil {
		return errors.New("session meta storage is not assembled")
	}
	projectID := port.granular().ResolveProjectForSession(sessionID)
	_, err := port.Meta.Set(projectID, sessionID, adaptSessionMetaToStore(meta))
	return err
}

// SessionMeta 实现 session.SessionMetaPort：读单个会话的展示元数据。
func (port SessionPort) SessionMeta(sessionID string) (model.SessionMeta, error) {
	if port.Meta == nil {
		return model.SessionMeta{}, errors.New("session meta storage is not assembled")
	}
	projectID := port.granular().ResolveProjectForSession(sessionID)
	metas, err := port.Meta.Meta(projectID)
	if err != nil {
		return model.SessionMeta{}, err
	}
	return adaptSessionMetaFromStore(metas[sessionID]), nil
}

// SessionPermissionTier 实现 session.SessionSettingPort：读单会话的权限档位设置
// （空 = 该会话从未选择）。
func (port SessionPort) SessionPermissionTier(sessionID string) (string, error) {
	if port.Meta == nil {
		return "", errors.New("session meta storage is not assembled")
	}
	projectID := port.granular().ResolveProjectForSession(sessionID)
	return port.Meta.PermissionTier(projectID, sessionID)
}

// SetSessionPermissionTier 实现 session.SessionSettingPort：写单会话的权限档位设置
// （与展示元数据同一份项目级 blob，但只动档位字段）。
func (port SessionPort) SetSessionPermissionTier(sessionID, tier string) error {
	if port.Meta == nil {
		return errors.New("session meta storage is not assembled")
	}
	projectID := port.granular().ResolveProjectForSession(sessionID)
	_, err := port.Meta.SetPermissionTier(projectID, sessionID, tier)
	return err
}

// applySessionMetas 把项目 blob 里的展示元数据盖到目录枚举结果上。缺 blob 或
// 读失败都不阻断目录：元数据只影响排序与标题显示。
func (port SessionPort) applySessionMetas(projectID string, infos []model.SessionInfo) []model.SessionInfo {
	if port.Meta == nil {
		return infos
	}
	metas, err := port.Meta.Meta(projectID)
	if err != nil || len(metas) == 0 {
		return infos
	}
	for index := range infos {
		infos[index].Meta = adaptSessionMetaFromStore(metas[infos[index].ID])
	}
	return infos
}

func adaptSessionMetaToStore(meta model.SessionMeta) store.SessionDisplayMeta {
	return store.SessionDisplayMeta{Pinned: meta.Pinned, Alias: meta.Alias, SortOrder: meta.SortOrder}
}

func adaptSessionMetaFromStore(meta store.SessionDisplayMeta) model.SessionMeta {
	return model.SessionMeta{Pinned: meta.Pinned, Alias: meta.Alias, SortOrder: meta.SortOrder}
}

// SetWorkspaceResolver 注入会话绑定项目解析器（boot 装配点）。
func (port *SessionPort) SetWorkspaceResolver(resolver func(sessionID string) string) {
	if port == nil {
		return
	}
	port.workspaceResolver = resolver
}

// SetProjectSource 注入已知项目列表（boot 装配点）。
func (port *SessionPort) SetProjectSource(source func() []string) {
	if port == nil {
		return
	}
	port.projectSource = source
}

// granular 返回会话粒度存储入口（Router 为物理布局，暴露层为
// session:<id> 五片 API；adapters.SessionManager 不再承担存储桥）。
func (port SessionPort) granular() *store.SessionGranularStore {
	st := store.NewSessionGranularStore(port.Manager.Router())
	st.SetWorkspaceResolver(port.workspaceResolver)
	st.SetProjectSource(port.projectSource)
	return st
}

// AttachSessionContext 装配会话 context 模块（system prompt + 四栈）：
// 创建按 sessionID 的 SessionContextStore，加载持久化记录并挂接到 Runtime，
// 使下一轮 prompt 组装（stackBlocks）能使用持久化的 Plan/Task/Skill/Compact
// 栈。损坏/不兼容的 context 显式失败（不静默降级成内存栈）。
//
// 落盘键必须在这里绑定（R3 键漂移）：store 是**会话级**存储，它读写的
// system prompt / 压缩帧 / 四栈只属于这个会话。入参 workspaceID（调用方给出的
// 会话定位）此前被整条丢掉、也不注入解析器，于是 store 回退到 Router 的活跃写
// 作用域＝"用户现在在看哪个项目"，后台会话的上下文就写进了视图项目——同一会话
// 在第二个项目目录里长出 message head，目录枚举按项目分格 ⇒ 前端多出一行"没有
// fork 指令的第二个会话"（现场：project-03b5… 里三份只有 guide.json + system.json
// 的壳目录）。
func (port SessionPort) AttachSessionContext(workspaceID, sessionID string) error {
	st := store.NewSessionContextStore(port.Manager.Router(), sessionID)
	resolveWorkspace := port.sessionContextWorkspace(workspaceID, sessionID)
	st.SetWorkspaceResolver(resolveWorkspace)
	if err := st.Load(context.Background()); err != nil {
		return fmt.Errorf("load session context %q: %w", sessionID, err)
	}
	var boards *storeboard.BoundStore
	if port.Boards != nil {
		boards = port.Boards.Bind(dto.SessionKey{ProjectID: resolveWorkspace(), SessionID: sessionID})
	}
	port.Runtime.AttachSessionContextStore(st, boards)
	return nil
}

// sessionContextWorkspace 返回会话 context 落盘用的项目键解析器：
//
//	port.workspaceResolver（workspace.Repo 绑定，权威）
//	  → 调用方给出的 workspaceID（该会话自己的定位）
//	    → ""（未关联会话 = 默认项目）
//
// 三个分支都不是活跃写作用域：视图切换不得改变会话的落盘键。
func (port SessionPort) sessionContextWorkspace(workspaceID, sessionID string) func() string {
	fallback := strings.TrimSpace(workspaceID)
	return func() string {
		if port.workspaceResolver != nil {
			if projectID := strings.TrimSpace(port.workspaceResolver(sessionID)); projectID != "" {
				return projectID
			}
		}
		return fallback
	}
}

// DetachSessionContext 解绑当前会话的 context 模块（离开会话时调用，
// Runtime 退回内存态，防止四栈串到下一个会话）。
func (port SessionPort) DetachSessionContext() {
	port.Runtime.AttachSessionContextStore(nil)
}

func (port SessionPort) SaveCurrent(id string) error     { return port.Manager.SaveCurrent(id) }
func (port SessionPort) Resume(id string) error          { return port.Manager.Resume(id) }
func (port SessionPort) SetWorkspace(workspaceID string) { port.Manager.SetWorkspace(workspaceID) }
func (port SessionPort) Workspace() string               { return port.Manager.Workspace() }

// Delete 以会话粒度删除会话（resolve 项目绑定后整键删除）。
func (port SessionPort) Delete(id string) error {
	granular := port.granular()
	return granular.Delete(granular.ResolveProjectForSession(id), id)
}

func (port SessionPort) LoadHistory(id string) ([]contract.EngineMessage, error) {
	router := port.Manager.Router()
	if router == nil {
		return nil, nil
	}
	projectID := port.granular().ResolveProjectForSession(id)
	history := store.NewDurableHistory(router, id)
	history.SetWorkspaceResolver(func() string { return projectID })
	messages, err := history.Load(context.Background())
	if err != nil {
		return nil, err
	}
	return adaptMessages(messages), nil
}

func (port SessionPort) LoadHistoryRange(id string, offset, limit int) ([]contract.EngineMessage, int, error) {
	router := port.Manager.Router()
	if router == nil {
		return nil, 0, nil
	}
	projectID := port.granular().ResolveProjectForSession(id)
	messages, total, err := router.LoadRangeWorkspace(projectID, id, offset, limit)
	if err != nil {
		return nil, 0, err
	}
	return adaptMessages(messages), total, nil
}

func (port SessionPort) MessageCount(id string) (int, error) {
	_, total, err := port.LoadHistoryRange(id, 0, 0)
	return total, err
}

// 派生会话的目录口径见 kernel/session/derived.go（IsDerivedSessionID）：这类会话
// 不进左侧列表，因此这里不再有 ResolveDerivedProject（2026-10-30 整条退场）。
// 读写键判据不变——仍走 ResolveProjectForSession，且不跟随父会话。

// SaveSessionTitle / SessionTitle 实现会话标题的持久化读写面
// （session_runtime.SessionTitlePort，运行时按能力断言取用）：标题写穿会话头
// （目录枚举面），读回只打开会话头、不读消息分片。写路径的项目归属按会话
// 绑定解析（R3：不以 Router 活跃写作用域为准，否则视图切换会写错项目）。
func (port SessionPort) SaveSessionTitle(sessionID, title string) error {
	granular := port.granular()
	return granular.SaveSessionTitle(granular.ResolveProjectForSession(sessionID), sessionID, title)
}

// SessionTitle 按调用方给出的项目（目录枚举格）只读会话标题；projectID 为空
// 即默认项目格，不额外解析归属（枚举方已经知道项目）。
func (port SessionPort) SessionTitle(projectID, sessionID string) (string, bool, error) {
	return port.granular().SessionTitle(projectID, sessionID)
}

// FirstUserInputs 实现 session_runtime.FirstUserInputPort：会话最早的若干条
// 用户输入正文（标题回填用；有界读——只打开首个消息分片）。projectID 由目录
// 枚举格显式给出（不再按会话绑定二次解析：那是一次 O(会话数) 的索引扫描）。
func (port SessionPort) FirstUserInputs(projectID, sessionID string, limit int) ([]string, bool, error) {
	return port.granular().FirstUserInputs(projectID, sessionID, limit)
}

// 编译期契约：标题读写面必须在 SessionPort 上落地——运行时按能力断言取用，
// 缺方法会让"标题持久化"静默失效（目录又退回读正文猜标题）。
var _ interface {
	SaveSessionTitle(sessionID, title string) error
	SessionTitle(projectID, sessionID string) (string, bool, error)
	FirstUserInputs(projectID, sessionID string, limit int) ([]string, bool, error)
} = SessionPort{}

// List 返回项目索引下的会话列表（project = 会话集合）。
func (port SessionPort) List() []model.SessionInfo {
	// List 语义 = 当前写作用域下的会话（与 Router active scope 一致）；
	// 目录全量枚举（含默认项目）走 SessionGranularPort.SessionsOf。
	infos, err := port.granular().SessionsOf(port.Manager.Workspace())
	if err != nil {
		return nil
	}
	return port.applySessionMetas(port.Manager.Workspace(), adaptGranularInfos(infos))
}

// SessionsOf 实现 session_runtime.SessionGranularPort：按项目索引枚举会话。
func (port SessionPort) SessionsOf(projectID string) []model.SessionInfo {
	infos, err := port.granular().SessionsOf(projectID)
	if err != nil {
		return nil
	}
	return port.applySessionMetas(projectID, adaptGranularInfos(infos))
}

func (port SessionPort) SaveSessionRecord(id string, record model.SessionRecord) error {
	payload, err := json.Marshal(record)
	if err != nil {
		return fmt.Errorf("encode session record: %w", err)
	}
	return port.granular().SaveRecordRaw("", id, payload)
}

// SaveSessionRecordWorkspace 在显式项目作用域下写会话 record（物理布局
// 显式键；会话粒度存储入口统一经 SessionGranularStore）。
func (port SessionPort) SaveSessionRecordWorkspace(projectID, id string, record model.SessionRecord) error {
	payload, err := json.Marshal(record)
	if err != nil {
		return fmt.Errorf("encode session record: %w", err)
	}
	return port.granular().SaveRecordRaw(projectID, id, payload)
}

func (port SessionPort) SaveSessionSnapshot(
	id string,
	providerHistory []contract.EngineMessage,
	record model.SessionRecord,
	events []model.TranscriptEvent,
	results []model.StoredToolResult,
) error {
	_ = providerHistory
	return port.saveSessionTurnCommit("", id, record, events, results)
}

// LoadEventRangeWorkspace 按 EventSeq 范围读取事件流（fork 切断点解析用）。
func (port SessionPort) LoadEventRangeWorkspace(projectID, sessionID string, fromSeq, toSeq uint64) ([]store.Event, error) {
	if port.Manager == nil || port.Manager.Router() == nil {
		return []store.Event{}, nil
	}
	events, err := port.Manager.Router().LoadEventRangeWorkspace(projectID, sessionID, fromSeq, toSeq)
	if err != nil {
		if store.IsSessionNotFound(err) {
			return []store.Event{}, nil
		}
		return nil, err
	}
	return events, nil
}

// LoadToolResultsWorkspace 枚举会话 tool-results 通道全部结果（fork 深拷贝
// 物理复制用）。
func (port SessionPort) LoadToolResultsWorkspace(projectID, sessionID string) ([]store.ToolResult, error) {
	if port.Manager == nil || port.Manager.Router() == nil {
		return []store.ToolResult{}, nil
	}
	results, err := port.Manager.Router().ListToolResultsWorkspace(projectID, sessionID)
	if err != nil {
		if store.IsSessionNotFound(err) {
			return []store.ToolResult{}, nil
		}
		return nil, err
	}
	return results, nil
}

// SaveSessionSnapshotWorkspace 在显式项目作用域下原子写入会话快照
// （fork 深拷贝写入子会话键用；不改变 active write scope）。
func (port SessionPort) SaveSessionSnapshotWorkspace(
	projectID, sessionID string,
	providerHistory []contract.EngineMessage,
	record model.SessionRecord,
	events []model.TranscriptEvent,
	results []model.StoredToolResult,
) error {
	_ = providerHistory
	if err := port.saveSessionTurnCommit(projectID, sessionID, record, events, results); err != nil {
		return err
	}
	if ref := record.ForkedFrom; ref != nil {
		if err := store.NewStackStore(port.Manager.Router()).ForkStacks(
			ref.ParentWorkspaceID, ref.ParentSessionID, projectID, sessionID, ref.ForkPoint.EventSeq,
		); err != nil {
			return fmt.Errorf("fork session stacks: %w", err)
		}
	}
	return nil
}

// LoadContextStateWorkspace 读取会话 context 模块（显式项目作用域）。
func (port SessionPort) LoadContextStateWorkspace(projectID, sessionID string) ([]byte, error) {
	if port.Manager == nil || port.Manager.Router() == nil {
		return []byte{}, nil
	}
	return port.Manager.Router().LoadContextStateWorkspace(projectID, sessionID)
}

// SaveContextStateWorkspace 保存会话 context 模块（显式项目作用域；fork
// 四栈深拷贝写入子会话用）。
func (port SessionPort) SaveContextStateWorkspace(projectID, sessionID string, state []byte) error {
	if port.Manager == nil || port.Manager.Router() == nil {
		return nil
	}
	return port.Manager.Router().SaveContextStateWorkspace(projectID, sessionID, state)
}

// CurrentGenerationWorkspace 返回会话当前已发布 generation（fork 血缘
// forked_from_generation 来源）。
func (port SessionPort) CurrentGenerationWorkspace(projectID, sessionID string) (string, error) {
	if port.Manager == nil || port.Manager.Router() == nil {
		return "", nil
	}
	return port.Manager.Router().CurrentGenerationWorkspace(projectID, sessionID)
}

func (port SessionPort) LoadTranscriptTailWorkspace(workspaceID, id string, tokenBudget, maxUnits int) ([]model.TranscriptEvent, error) {
	if port.Manager == nil || port.Manager.Router() == nil {
		return []model.TranscriptEvent{}, nil
	}
	events, err := port.Manager.Router().LoadEventTailWorkspace(workspaceID, id, tokenBudget, maxUnits)
	if err != nil {
		if store.IsSessionNotFound(err) {
			return []model.TranscriptEvent{}, nil
		}
		return nil, err
	}
	return adaptTranscriptEvents(events), nil
}

// AssembleWireHistoryWorkspace 实现 session_runtime.SessionWireAssemblerPort：
// v8 会话走 R2 装配（compact 摘要 + 尾窗 + 最近 K 条尝试）；非 v8/后端返回
// ok=false，装配方回退旧链路。
func (port SessionPort) AssembleWireHistoryWorkspace(projectID, sessionID string, budget, k int) ([]contract.EngineMessage, bool, error) {
	if port.Manager == nil || port.Manager.Router() == nil {
		return nil, false, nil
	}
	messages, ok, err := store.NewWireStore(port.Manager.Router()).AssembleWireWorkspace(projectID, sessionID, budget, k)
	if err != nil || !ok {
		return nil, ok, err
	}
	return adaptMessages(messages), true, nil
}

// LifecycleRecoverWorkspace 实现 session_runtime.SessionLifecycleRecoverPort。
func (port SessionPort) LifecycleRecoverWorkspace(projectID, sessionID string) (int, bool, error) {
	if port.Manager == nil || port.Manager.Router() == nil {
		return 0, false, nil
	}
	return port.Manager.Router().LifecycleRecoverWorkspace(projectID, sessionID)
}

// QueueEnqueueWorkspace 把一条排队输入镜像落盘（durable queue 写入侧：
// 会话运行中接受的输入先入队，失败时由存储层回草稿）。
func (port SessionPort) QueueEnqueueWorkspace(projectID, sessionID, requestID, content string) error {
	if port.Manager == nil || port.Manager.Router() == nil {
		return nil
	}
	return port.Manager.Router().QueueEnqueueWorkspace(projectID, sessionID, requestID, content)
}

// QueueMarkConsumedWorkspace 实现 durable queue 的「消费凭据」写入侧：
// 提升批次为下一轮时，把队列中全部待发送项标记为该轮消费。
func (port SessionPort) QueueMarkConsumedWorkspace(projectID, sessionID, turnID string) error {
	if port.Manager == nil || port.Manager.Router() == nil {
		return nil
	}
	return port.Manager.Router().QueueMarkConsumedWorkspace(projectID, sessionID, turnID)
}

// QueueConfirmConsumedWorkspace 该轮 message 已发布 → 消费项出队。
func (port SessionPort) QueueConfirmConsumedWorkspace(projectID, sessionID, turnID string) error {
	if port.Manager == nil || port.Manager.Router() == nil {
		return nil
	}
	return port.Manager.Router().QueueConfirmConsumedWorkspace(projectID, sessionID, turnID)
}

// QueueFailConsumedWorkspace 该轮未发布（失败）→ 消费项内容回草稿并出队。
func (port SessionPort) QueueFailConsumedWorkspace(projectID, sessionID, turnID string) error {
	if port.Manager == nil || port.Manager.Router() == nil {
		return nil
	}
	return port.Manager.Router().QueueFailConsumedWorkspace(projectID, sessionID, turnID)
}

// QueueItemsWorkspace 读 lifecycle 队列投影。
func (port SessionPort) QueueItemsWorkspace(projectID, sessionID string) ([]dto.QueueItem, bool, error) {
	if port.Manager == nil || port.Manager.Router() == nil {
		return nil, false, nil
	}
	return port.Manager.Router().QueueItemsWorkspace(projectID, sessionID)
}

// QueueRecoverItemsWorkspace 重启恢复队列（条目级结果：重发项/出队项/待发项）。
func (port SessionPort) QueueRecoverItemsWorkspace(projectID, sessionID string) (dto.QueueRecoveryReport, bool, error) {
	if port.Manager == nil || port.Manager.Router() == nil {
		return store.QueueRecoveryReport{}, false, nil
	}
	return port.Manager.Router().QueueRecoverItemsWorkspace(projectID, sessionID)
}

// PendingMessageTailWorkspace 探测 message 通道草稿尾部（seq_draft 只读
// 探测；调用方据此决定 L2 恢复策略）。
//
// 返回纯 DTO：应用层（application/assembly）不得依赖 store 类型，映射职责
// 收敛在本适配器（与 S27 的 role/schedule 端口收口同口径）。
func (port SessionPort) PendingMessageTailWorkspace(projectID, sessionID string) (dto.PendingMessageTailReport, bool, error) {
	if port.Manager == nil || port.Manager.Router() == nil {
		return dto.PendingMessageTailReport{}, false, nil
	}
	report, ok, err := port.Manager.Router().PendingMessageTailWorkspace(projectID, sessionID)
	return pendingTailDTO(report), ok, err
}

// RecoverPendingMessageTailWorkspace 显式恢复草稿尾部（基座一致才发布）。
func (port SessionPort) RecoverPendingMessageTailWorkspace(projectID, sessionID string) (dto.PendingMessageTailReport, bool, error) {
	if port.Manager == nil || port.Manager.Router() == nil {
		return dto.PendingMessageTailReport{}, false, nil
	}
	report, ok, err := port.Manager.Router().RecoverPendingMessageTailWorkspace(projectID, sessionID)
	return pendingTailDTO(report), ok, err
}

// DiscardPendingMessageTailWorkspace 显式丢弃草稿尾部。
func (port SessionPort) DiscardPendingMessageTailWorkspace(projectID, sessionID string) (dto.PendingMessageTailReport, bool, error) {
	if port.Manager == nil || port.Manager.Router() == nil {
		return dto.PendingMessageTailReport{}, false, nil
	}
	report, ok, err := port.Manager.Router().DiscardPendingMessageTailWorkspace(projectID, sessionID)
	return pendingTailDTO(report), ok, err
}

// AppendDraftSnapshotWorkspace 把 transcript 后缀映射成 message 事件行并写入
// 草稿尾；返回实际追加行数。
func (port SessionPort) AppendDraftSnapshotWorkspace(projectID, sessionID string, events []model.TranscriptEvent) (int, bool, error) {
	if port.Manager == nil || port.Manager.Router() == nil {
		return 0, false, nil
	}
	rows, ok, err := port.Manager.Router().AppendMessageDraftWorkspace(
		projectID, sessionID, storeTranscriptEvents(events),
	)
	return len(rows), ok, err
}

// pendingTailDTO 把存储层报告映射成跨层 DTO（正文行本身不跨层：应用侧只需要
// 状态/行数/区间来做「探测 → 决策 → 恢复|丢弃」与向用户呈现）。
func pendingTailDTO(report store.PendingTailReport) dto.PendingMessageTailReport {
	return dto.PendingMessageTailReport{
		SessionID:       report.SessionID,
		Status:          report.Status,
		HeadSeq:         report.HeadSeq,
		TailFrom:        report.TailFrom,
		TailTo:          report.TailTo,
		RowCount:        report.RowCount(),
		ExtraShardCount: len(report.ExtraShards),
		Reason:          report.Reason,
	}
}

// ---------- R2/R4 群聊角色会话适配（Application 可选能力面） ----------

func (port SessionPort) roleRouter(mainSessionID string) (*store.Router, string, error) {
	if port.Manager == nil || port.Manager.Router() == nil {
		return nil, "", errors.New("session storage is not assembled")
	}
	if strings.TrimSpace(mainSessionID) == "" {
		return nil, "", errors.New("main session ID is required")
	}
	projectID := port.granular().ResolveProjectForSession(mainSessionID)
	return port.Manager.Router(), projectID, nil
}

// ── R2/R4 角色会话与定时插话（S27：端口签名只用 dto 纯 DTO）────────────

func (port SessionPort) CreateRoleSession(mainSessionID, roleName, roleSessionID string, joinSeq uint64) (dto.RoleSessionInfo, error) {
	_, projectID, err := port.roleRouter(mainSessionID)
	if err != nil {
		return dto.RoleSessionInfo{}, err
	}
	info, err := port.RoleSessions.CreateRoleSessionWorkspace(projectID, mainSessionID, roleName, roleSessionID, joinSeq)
	if err != nil {
		return dto.RoleSessionInfo{}, err
	}
	return dto.RoleSessionInfo{
		MainSessionID: info.MainSessionID, RoleName: info.RoleName,
		RoleSessionID: info.RoleSessionID, Root: info.Root,
	}, nil
}

func (port SessionPort) AppendRoleDraft(mainSessionID, roleName, roleSessionID string, rows []dto.RoleDraftRow) error {
	_, projectID, err := port.roleRouter(mainSessionID)
	if err != nil {
		return err
	}
	return port.RoleSessions.AppendRoleDraftWorkspace(projectID, mainSessionID, roleName, roleSessionID,
		storeRoleDraftRows(rows))
}

func (port SessionPort) ReadRoleDraft(mainSessionID, roleName, roleSessionID string) ([]dto.RoleDraftRow, error) {
	_, projectID, err := port.roleRouter(mainSessionID)
	if err != nil {
		return nil, err
	}
	rows, err := port.RoleSessions.ReadRoleDraftWorkspace(projectID, mainSessionID, roleName, roleSessionID)
	if err != nil {
		return nil, err
	}
	return roleDraftRows(rows), nil
}

func (port SessionPort) SyncRoleDraft(mainSessionID, roleName, roleSessionID string, order []string) (dto.RoleDraftSyncResult, error) {
	_, projectID, err := port.roleRouter(mainSessionID)
	if err != nil {
		return dto.RoleDraftSyncResult{}, err
	}
	result, err := port.RoleSessions.SyncRoleDraftWorkspace(projectID, mainSessionID, roleName, roleSessionID, order)
	if err != nil {
		return dto.RoleDraftSyncResult{}, err
	}
	return dto.RoleDraftSyncResult{
		CommitID: result.CommitID, SyncedRows: result.SyncedRows, LastSeq: result.LastSeq,
		LastMessageID: result.LastMessageID, AlreadySynced: result.AlreadySynced,
	}, nil
}

func (port SessionPort) AppendRoleSessionRows(mainSessionID, roleName, roleSessionID string, rows []dto.RoleRow) error {
	_, projectID, err := port.roleRouter(mainSessionID)
	if err != nil {
		return err
	}
	return port.RoleSessions.AppendRoleSessionRowsWorkspace(projectID, mainSessionID, roleName, roleSessionID,
		storeRoleRows(rows))
}

func (port SessionPort) ReadRoleSessionRows(mainSessionID, roleName, roleSessionID string) ([]dto.RoleRow, error) {
	_, projectID, err := port.roleRouter(mainSessionID)
	if err != nil {
		return nil, err
	}
	rows, err := port.RoleSessions.ReadRoleSessionRowsWorkspace(projectID, mainSessionID, roleName, roleSessionID)
	if err != nil {
		return nil, err
	}
	return roleRows(rows), nil
}

func (port SessionPort) RoleSnapshot(mainSessionID, roleName, roleSessionID string) (dto.RoleSnapshot, error) {
	_, projectID, err := port.roleRouter(mainSessionID)
	if err != nil {
		return dto.RoleSnapshot{}, err
	}
	snapshot, err := port.RoleSessions.RoleSnapshotWorkspace(projectID, mainSessionID, roleName, roleSessionID)
	if err != nil {
		return dto.RoleSnapshot{}, err
	}
	return roleSnapshot(snapshot), nil
}

func (port SessionPort) AssembleRoleWire(mainSessionID, roleName, roleSessionID string, budget, k int) (dto.RoleWireSnapshot, error) {
	_, projectID, err := port.roleRouter(mainSessionID)
	if err != nil {
		return dto.RoleWireSnapshot{}, err
	}
	snapshot, err := port.RoleSessions.AssembleRoleWireWorkspace(projectID, mainSessionID, roleName, roleSessionID, budget, k)
	if err != nil {
		return dto.RoleWireSnapshot{}, err
	}
	return roleWireSnapshot(snapshot), nil
}

func (port SessionPort) SetLifecycleOrder(sessionID, policy string, roles []string) error {
	_, projectID, err := port.roleRouter(sessionID)
	if err != nil {
		return err
	}
	return port.RoleSessions.SetLifecycleOrderWorkspace(projectID, sessionID, policy, roles)
}

func (port SessionPort) SetRoleLifecycle(mainSessionID, roleName, roleSessionID string, joinSeq uint64, ref *dto.CompactFrameRef) error {
	_, projectID, err := port.roleRouter(mainSessionID)
	if err != nil {
		return err
	}
	return port.RoleSessions.SetRoleLifecycleWorkspace(projectID, mainSessionID, roleName, roleSessionID, joinSeq,
		storeCompactRef(ref))
}

func (port SessionPort) ListRoleSessions(mainSessionID string) ([]string, error) {
	_, projectID, err := port.roleRouter(mainSessionID)
	if err != nil {
		return nil, err
	}
	return port.RoleSessions.ListRoleSessionsWorkspace(projectID, mainSessionID)
}

func (port SessionPort) ScheduleRegister(sessionID string, payload dto.ScheduleEventPayload) error {
	router, projectID, err := port.roleRouter(sessionID)
	if err != nil {
		return err
	}
	return router.ScheduleRegisterWorkspace(projectID, sessionID, payload)
}

func (port SessionPort) ScheduleCancel(sessionID string, payload dto.ScheduleEventPayload) error {
	router, projectID, err := port.roleRouter(sessionID)
	if err != nil {
		return err
	}
	return router.ScheduleCancelWorkspace(projectID, sessionID, payload)
}

func (port SessionPort) ScheduleFire(sessionID string, payload dto.ScheduleEventPayload) error {
	router, projectID, err := port.roleRouter(sessionID)
	if err != nil {
		return err
	}
	return router.ScheduleFireWorkspace(projectID, sessionID, payload)
}

// ── DTO ↔ 存储映射（S27）：存储类型只在本文件出现 ────────────────────

func storeRoleRows(rows []dto.RoleRow) []store.Event {
	stored := make([]store.Event, len(rows))
	for index, row := range rows {
		calls := make([]store.EventToolCall, len(row.ToolCalls))
		for callIndex, call := range row.ToolCalls {
			calls[callIndex] = store.EventToolCall{ID: call.ID, Name: call.Name, Arguments: call.Arguments}
		}
		stored[index] = store.Event{
			Seq: row.Seq, TaskID: row.TaskID, MessageID: row.MessageID, Kind: row.Kind, Role: row.Role,
			ReasoningContent: row.ReasoningContent, Content: row.Content, ToolCallID: row.ToolCallID,
			Name: row.Name, ToolCalls: calls, ResultRef: row.ResultRef, TokenCount: row.TokenCount,
			CreatedAt: row.CreatedAt, CommitID: row.CommitID, InOutJSON: row.InOutJSON,
			WireMaterial: row.WireMaterial, RoleName: row.RoleName, RoleSessionID: row.RoleSessionID,
			RoundID: row.RoundID, UnitSeq: row.UnitSeq,
		}
	}
	return stored
}

func roleRows(events []store.Event) []dto.RoleRow {
	rows := make([]dto.RoleRow, len(events))
	for index, event := range events {
		calls := make([]dto.RoleToolCall, len(event.ToolCalls))
		for callIndex, call := range event.ToolCalls {
			calls[callIndex] = dto.RoleToolCall{ID: call.ID, Name: call.Name, Arguments: call.Arguments}
		}
		rows[index] = dto.RoleRow{
			Seq: event.Seq, TaskID: event.TaskID, MessageID: event.MessageID, Kind: event.Kind,
			Role: event.Role, ReasoningContent: event.ReasoningContent, Content: event.Content,
			ToolCallID: event.ToolCallID, Name: event.Name, ToolCalls: calls,
			ResultRef: event.ResultRef, TokenCount: event.TokenCount, CreatedAt: event.CreatedAt,
			CommitID: event.CommitID, InOutJSON: event.InOutJSON, WireMaterial: event.WireMaterial,
			RoleName: event.RoleName, RoleSessionID: event.RoleSessionID,
			RoundID: event.RoundID, UnitSeq: event.UnitSeq,
		}
	}
	return rows
}

func storeRoleDraftRows(rows []dto.RoleDraftRow) []storerole.DraftRow {
	stored := make([]storerole.DraftRow, len(rows))
	for index, row := range rows {
		stored[index] = storerole.DraftRow{
			RoundID: row.RoundID, RoleName: row.RoleName, RoleSessionID: row.RoleSessionID,
			UnitSeq: row.UnitSeq, MessageID: row.MessageID,
			Event: storeRoleRows([]dto.RoleRow{row.Event})[0],
		}
	}
	return stored
}

func roleDraftRows(rows []storerole.DraftRow) []dto.RoleDraftRow {
	drafts := make([]dto.RoleDraftRow, len(rows))
	for index, row := range rows {
		drafts[index] = dto.RoleDraftRow{
			RoundID: row.RoundID, RoleName: row.RoleName, RoleSessionID: row.RoleSessionID,
			UnitSeq: row.UnitSeq, MessageID: row.MessageID,
			Event: roleRows([]store.Event{row.Event})[0],
		}
	}
	return drafts
}

func storeCompactRef(ref *dto.CompactFrameRef) *store.CompactRef {
	if ref == nil {
		return nil
	}
	return &store.CompactRef{FrameID: ref.FrameID, AppliedSeq: ref.AppliedSeq}
}

func compactRef(ref *store.CompactRef) *dto.CompactFrameRef {
	if ref == nil {
		return nil
	}
	return &dto.CompactFrameRef{FrameID: ref.FrameID, AppliedSeq: ref.AppliedSeq}
}

func roleSnapshot(snapshot store.RoleSnapshot) dto.RoleSnapshot {
	out := dto.RoleSnapshot{
		MainSessionID: snapshot.MainSessionID, RoleName: snapshot.RoleName,
		RoleSessionID: snapshot.RoleSessionID, Root: snapshot.Root,
		JoinSeqID: snapshot.JoinSeqID, CompactRef: compactRef(snapshot.CompactRef),
		OrderPolicy: snapshot.OrderPolicy, OrderRoles: append([]string(nil), snapshot.OrderRoles...),
		MainHeadCommitID: snapshot.MainHeadCommitID, MainHeadSeq: snapshot.MainHeadSeq,
		MainRows: roleRows(snapshot.MainRows), RoleRows: roleRows(snapshot.RoleRows),
		DraftRows:             roleDraftRows(snapshot.DraftRows),
		PrefixCutSeq:          snapshot.PrefixCutSeq,
		VisibleMainRows:       snapshot.VisibleMainRows,
		OutsidePrefixMainRows: snapshot.OutsidePrefixMainRows,
		UnassignedRoleRows:    snapshot.UnassignedRoleRows,
		DesignWarnings:        append([]string(nil), snapshot.DesignWarnings...),
	}
	if snapshot.Floor != nil {
		out.Floor = &dto.RoleFloor{
			RoleName: snapshot.Floor.RoleName, RoleSessionID: snapshot.Floor.RoleSessionID,
			RoundID: snapshot.Floor.RoundID, Seq: snapshot.Floor.Seq, UpdatedAt: snapshot.Floor.UpdatedAt,
		}
	}
	return out
}

func roleWireSnapshot(snapshot store.RoleWireSnapshot) dto.RoleWireSnapshot {
	messages := make([]dto.RoleWireMessage, len(snapshot.Messages))
	for index, message := range snapshot.Messages {
		calls := make([]dto.RoleToolCall, len(message.ToolCalls))
		for callIndex, call := range message.ToolCalls {
			calls[callIndex] = dto.RoleToolCall{ID: call.ID, Name: call.Name, Arguments: call.Arguments}
		}
		messages[index] = dto.RoleWireMessage{
			Role: message.Role, Content: message.Content, ReasoningContent: message.ReasoningContent,
			ToolCalls: calls, ToolCallID: message.ToolCallID, Name: message.Name,
			ResultRef: message.ResultRef, Seq: message.Seq, Internal: message.Internal,
			Repair: message.Repair, Attempt: message.Attempt,
		}
	}
	return dto.RoleWireSnapshot{
		MainSessionID: snapshot.MainSessionID, RoleName: snapshot.RoleName,
		RoleSessionID: snapshot.RoleSessionID, AppliedSeq: snapshot.AppliedSeq,
		Messages: messages, NeedCompact: snapshot.NeedCompact, PrefixDigest: snapshot.PrefixDigest,
		TailStartSeq: snapshot.TailStartSeq, FrameApplied: snapshot.FrameApplied,
		Open: snapshot.Open, PendingRows: snapshot.PendingRows,
		DesignWarnings: append([]string(nil), snapshot.DesignWarnings...),
	}
}

func (port SessionPort) LoadToolResultWorkspace(workspaceID, id, resultRef string) (model.StoredToolResult, error) {
	result, err := port.granular().ToolResult(workspaceID, id, resultRef)
	if err != nil {
		return model.StoredToolResult{}, err
	}
	return model.StoredToolResult{
		ToolResultRef: model.ToolResultRef{
			Ref: result.Ref, Tool: result.Tool, Digest: result.Digest, Size: result.Size,
			TokenCount: result.TokenCount, CreatedAt: result.CreatedAt,
		},
		Content: result.Content,
	}, nil
}

func storeTranscriptEvents(events []model.TranscriptEvent) []store.Event {
	stored := make([]store.Event, len(events))
	for index, event := range events {
		calls := make([]store.EventToolCall, len(event.ToolCalls))
		for callIndex, call := range event.ToolCalls {
			calls[callIndex] = store.EventToolCall{ID: call.ID, Name: call.Name, Arguments: call.Arguments}
		}
		stored[index] = store.Event{
			Seq: event.Seq, TaskID: event.TaskID, MessageID: event.MessageID, Role: event.Role,
			Kind: event.Kind, ReasoningContent: event.ReasoningContent, Content: event.Content,
			ProviderContent: event.ProviderContent,
			ToolCallID:      event.ToolCallID, Name: event.Name, ToolCalls: calls,
			ResultRef: event.ResultRef, TokenCount: event.TokenCount,
			WireMaterial: event.WireMaterial, CreatedAt: event.CreatedAt,
			RoleName: event.RoleName, RoleSessionID: event.RoleSessionID,
			RoundID: event.RoundID, UnitSeq: event.UnitSeq,
			ConfigRole: event.ConfigRole, ConfigModel: event.ConfigModel, ConfigProvider: event.ConfigProvider,
		}
	}
	return stored
}

func adaptTranscriptEvents(events []store.Event) []model.TranscriptEvent {
	adapted := make([]model.TranscriptEvent, len(events))
	for index, event := range events {
		calls := make([]model.TranscriptToolCall, len(event.ToolCalls))
		for callIndex, call := range event.ToolCalls {
			calls[callIndex] = model.TranscriptToolCall{ID: call.ID, Name: call.Name, Arguments: call.Arguments}
		}
		adapted[index] = model.TranscriptEvent{
			Seq: event.Seq, TaskID: event.TaskID, MessageID: event.MessageID, Role: event.Role,
			Kind: event.Kind, ReasoningContent: event.ReasoningContent, Content: event.Content,
			ProviderContent: event.ProviderContent,
			ToolCallID:      event.ToolCallID, Name: event.Name, ToolCalls: calls,
			ResultRef: event.ResultRef, TokenCount: event.TokenCount,
			WireMaterial: event.WireMaterial, CreatedAt: event.CreatedAt,
			RoleName: event.RoleName, RoleSessionID: event.RoleSessionID,
			RoundID: event.RoundID, UnitSeq: event.UnitSeq,
			ConfigRole: event.ConfigRole, ConfigModel: event.ConfigModel, ConfigProvider: event.ConfigProvider,
		}
	}
	return adapted
}

func storeToolResults(results []model.StoredToolResult) []store.ToolResult {
	stored := make([]store.ToolResult, len(results))
	for index, result := range results {
		stored[index] = store.ToolResult{
			Ref: result.Ref, Tool: result.Tool, Content: result.Content, Digest: result.Digest,
			Size: result.Size, TokenCount: result.TokenCount, CreatedAt: result.CreatedAt,
		}
	}
	return stored
}

// compactionRecordPayloads 把会话记录里的压缩记录投影成存储通道的原始行。
//
// 为什么落在这条通道：压缩记录过去只活在 record.Execution.Task 里，而 v8/S20
// 已停写/停读 state 通道（SaveRecordRaw 只写穿 status/title），于是「压缩帧在、
// 压缩记录不在」——重启后前端右栏整条为空、保留窗口起点归零。record 在写快照时
// 一定带着这份列表（TaskStateFor 按会话取），所以在构建 Commit 的同一处顺手把它
// 交给存储层，是唯一不需要新增写点、也不会两处漂移的落点。
//
// 传**全量**列表：存储层按自己的水位（已发布行数）只追加尾部的增量，重复提交同一
// 份列表是幂等空操作。
func compactionRecordPayloads(record model.SessionRecord) []json.RawMessage {
	if record.Execution.Task == nil || len(record.Execution.Task.ContextCompactions) == 0 {
		return nil
	}
	payloads := make([]json.RawMessage, 0, len(record.Execution.Task.ContextCompactions))
	for _, compaction := range record.Execution.Task.ContextCompactions {
		payload, err := json.Marshal(compaction)
		if err != nil {
			// 单条记录编不出来不该让整次落盘失败：跳过它，剩下的记录照常落盘
			// （压缩记录是可见面事实，不是装配依赖）。
			continue
		}
		payloads = append(payloads, payload)
	}
	return payloads
}

// adaptCompactionRecords 把压缩记录通道的原始行还原成应用侧记录。解析不了的行
// 跳过——一条坏行不该让整条压缩栈从可见面上消失。
func adaptCompactionRecords(payloads []json.RawMessage) []model.ContextCompaction {
	records := make([]model.ContextCompaction, 0, len(payloads))
	for _, payload := range payloads {
		var record model.ContextCompaction
		if json.Unmarshal(payload, &record) != nil {
			continue
		}
		records = append(records, record)
	}
	return records
}

// LoadCompactionRecordsWorkspace 读取会话的持久压缩记录（应用侧可见面事实源）。
// 读不出来返回空列表：冷恢复按「这个会话还没压过」处理，绝不因此让恢复整体失败。
func (port SessionPort) LoadCompactionRecordsWorkspace(workspaceID, id string) ([]model.ContextCompaction, error) {
	if port.Manager == nil || port.Manager.Router() == nil {
		return []model.ContextCompaction(nil), nil
	}
	records, _, err := port.Manager.Router().LoadCompactionRecordsWorkspace(workspaceID, id)
	if err != nil {
		if store.IsSessionNotFound(err) {
			// 显式零值：记录不存在 = nil（调用方一律看 len / range）；门禁禁的是裸 `return nil, nil`。
			return []model.ContextCompaction(nil), nil
		}
		return nil, err
	}
	return adaptCompactionRecords(records), nil
}

func (port SessionPort) LoadSessionRecord(id string) (model.SessionRecord, error) {
	granular := port.granular()
	workspaceID := granular.ResolveProjectForSession(id)
	return port.LoadSessionRecordWorkspace(workspaceID, id)
}

func (port SessionPort) LoadSessionRecordWorkspace(workspaceID, id string) (model.SessionRecord, error) {
	record, _, err := port.loadProjectedSessionRecord(workspaceID, id, 1)
	return record, err
}

// LoadSessionResumeRecordWorkspace 是冷加载专用读面：有 compact 指针时只
// 派生指针之后的可见后缀，并带回完整总数；没有 compact 指针时与完整 record
// 派生语义相同。bool=false 表示存储未提供 v8 布局能力。
func (port SessionPort) LoadSessionResumeRecordWorkspace(workspaceID, id string) (model.SessionRecord, int, bool, error) {
	if port.Manager == nil || port.Manager.Router() == nil {
		return model.SessionRecord{}, 0, false, nil
	}
	frames, handled, err := port.Manager.Router().CompactFramesWorkspace(workspaceID, id)
	if err != nil {
		if store.IsSessionNotFound(err) {
			return model.SessionRecord{}, 0, false, nil
		}
		return model.SessionRecord{}, 0, handled, err
	}
	if !handled {
		return model.SessionRecord{}, 0, false, nil
	}
	fromSeq := uint64(1)
	if len(frames) > 0 {
		fromSeq = frames[len(frames)-1].MessageToSeq + 1
	}
	record, total, err := port.loadProjectedSessionRecord(workspaceID, id, fromSeq)
	return record, total, true, err
}

// loadProjectedSessionRecord 读取原始 message 行，并调用 Kernel Session 的
// 唯一投影构造 record；Store 不参与 conversation 语义。
func (port SessionPort) loadProjectedSessionRecord(workspaceID, sessionID string, fromSeq uint64) (model.SessionRecord, int, error) {
	if fromSeq == 0 {
		fromSeq = 1
	}
	summary, ok, err := port.granular().LoadSession(workspaceID, sessionID)
	if err != nil {
		return model.SessionRecord{}, 0, err
	}
	if !ok {
		return model.SessionRecord{}, 0, fs.ErrNotExist
	}
	events, err := port.LoadEventRangeWorkspace(workspaceID, sessionID, fromSeq, math.MaxUint64)
	if err != nil {
		if store.IsSessionNotFound(err) {
			return model.SessionRecord{}, 0, fs.ErrNotExist
		}
		return model.SessionRecord{}, 0, err
	}
	messages := sessionruntime.ProjectConversationEvents(events, sessionruntime.ConversationProjectionPolicy{
		IsInternal: applicationcontext.IsInternalContent,
	})
	status, ok := dto.ParseSessionStatus(summary.Status.String())
	if !ok {
		status = dto.SessionStatusUnknown
	}
	record := model.SessionRecord{
		Version: 3,
		ID:      sessionID,
		Title:   model.SessionTitle{Value: summary.Title, Source: "message_head"},
		Status:  status,
		Conversation: model.ConversationRecord{
			Messages:      messages,
			TotalMessages: len(messages) + int(fromSeq-1),
			UpdatedAt:     summary.UpdatedAt,
		},
		UpdatedAt: summary.UpdatedAt,
	}
	return record, record.Conversation.TotalMessages, nil
}

// deriveSessionRecord 从该会话自身的事件流构造最小 SessionRecord（S20：
// 保证每个会话的可见会话域只来自自己的持久事实）。
func (port SessionPort) deriveSessionRecord(workspaceID, sessionID string) (model.SessionRecord, error) {
	record, _, err := port.loadProjectedSessionRecord(workspaceID, sessionID, 1)
	return record, err
}

func (port SessionPort) LoadConversationRangeWorkspace(workspaceID, id string, offset, limit int) ([]model.Message, int, error) {
	record, _, err := port.loadProjectedSessionRecord(workspaceID, id, 1)
	if err != nil {
		return nil, 0, err
	}
	messages := record.Conversation.Messages
	total := len(messages)
	if offset < 0 {
		offset = 0
	}
	if offset > total {
		offset = total
	}
	end := offset + limit
	if limit <= 0 || end > total {
		end = total
	}
	return append([]model.Message(nil), messages[offset:end]...), total, nil
}

func decodeSessionRecord(payload []byte, sessionID string) (model.SessionRecord, error) {
	var version struct {
		Version int `json:"version"`
	}
	if err := json.Unmarshal(payload, &version); err != nil {
		return model.SessionRecord{}, fmt.Errorf("decode session state header: %w", err)
	}
	if version.Version == 1 {
		var archive model.SessionArchive
		if err := json.Unmarshal(payload, &archive); err != nil {
			return model.SessionRecord{}, fmt.Errorf("decode legacy session archive: %w", err)
		}
		return migrateSessionArchive(sessionID, archive), nil
	}
	var record model.SessionRecord
	if err := json.Unmarshal(payload, &record); err != nil {
		return model.SessionRecord{}, fmt.Errorf("decode session record: %w", err)
	}
	if record.Version == 2 && record.ID == sessionID {
		return record, nil
	}
	if record.Version == 3 && record.ID == sessionID {
		return record, nil
	}
	return model.SessionRecord{}, fmt.Errorf("unsupported session state version %d", version.Version)
}

func migrateSessionArchive(sessionID string, archive model.SessionArchive) model.SessionRecord {
	record := model.SessionRecord{
		Version: 2,
		ID:      sessionID,
		Title: model.SessionTitle{
			Value:       archive.Name,
			Source:      "legacy_history",
			FinalizedAt: archive.UpdatedAt,
		},
		Conversation: model.ConversationRecord{
			Messages:  archive.Conversation,
			UpdatedAt: archive.UpdatedAt,
		},
		Execution: model.SessionExecutionRecord{
			Task:         archive.Task,
			ReadFiles:    archive.ReadFiles,
			Continuation: archive.Continuation,
		},
		UpdatedAt: archive.UpdatedAt,
	}
	if archive.Plan != nil || archive.PlanArguments != "" {
		record.ActivePlanID = "legacy-plan"
		record.PlanStack = []model.SessionPlanFrame{{
			ID:        record.ActivePlanID,
			Plan:      archive.Plan,
			Arguments: archive.PlanArguments,
			LoadedAt:  archive.UpdatedAt,
			UpdatedAt: archive.UpdatedAt,
		}}
	}
	return record
}
func adaptGranularInfos(sessions []store.SessionInfo) []model.SessionInfo {
	result := make([]model.SessionInfo, 0, len(sessions))
	for _, item := range sessions {
		result = append(result, model.SessionInfo{
			ID:     item.ID,
			Name:   item.Title,
			Status: sessionStatusOfRecord(item.Status),
			// 时间线字段随枚举摘要透传：目录行日期/token 必须来自 manifest
			// 真实值，不能在此置零（否则快照里 updated_at 恒为
			// 0001-01-01T00:00:00Z，侧栏日期退化成占位符）。
			UpdatedAt:  item.UpdatedAt,
			TokenCount: item.TokenCount,
		})
	}
	return result
}

func adaptPlugin(item plugin.Plugin) model.PluginInfo {
	info := model.PluginInfo{Name: item.Name, Description: item.Description, Prompt: item.Prompt}
	if len(item.Skills) > 0 {
		info.Skills = make([]model.SkillInfo, 0, len(item.Skills))
		for _, sk := range item.Skills {
			info.Skills = append(info.Skills, adaptSkill(sk))
		}
	}
	return info
}
func adaptSkill(item skill.Skill) model.SkillInfo {
	return model.SkillInfo{Name: item.Name, Description: item.Description, Prompt: item.Prompt}
}

type turnStoreCommitAdapter struct {
	writer *store.CommitWriter
}

func (adapter turnStoreCommitAdapter) WriteArtifacts(_ context.Context, projectID, sessionID string, results []protocol.StoredToolResult) error {
	return adapter.writer.WriteArtifacts(context.Background(), projectID, sessionID, storeToolResults(results))
}

func (adapter turnStoreCommitAdapter) WriteMessages(_ context.Context, projectID, sessionID string, events []protocol.TranscriptEvent) error {
	return adapter.writer.WriteMessages(context.Background(), projectID, sessionID, storeTranscriptEvents(events))
}

func (adapter turnStoreCommitAdapter) WriteCompactions(_ context.Context, projectID, sessionID string, records []json.RawMessage) error {
	return adapter.writer.WriteCompactions(context.Background(), projectID, sessionID, records)
}

func (port SessionPort) saveSessionTurnCommit(
	projectID, sessionID string,
	record model.SessionRecord,
	events []model.TranscriptEvent,
	results []model.StoredToolResult,
) error {
	commit := applicationconversation.NewTurnStoreCommit(turnStoreCommitAdapter{
		writer: store.NewCommitWriter(port.Manager.Router()),
	})
	return commit.Commit(context.Background(), applicationconversation.TurnStoreCommitBatch{
		ProjectID: projectID, SessionID: sessionID,
		ToolResults: results, Events: events, Compactions: compactionRecordPayloads(record),
	})
}

// TurnRowWriter 把**宿主直跑回合**投影成会话行（store 的 message 通道）。
//
// 为什么在宿主这一侧：宿主跑的回合走引擎直路（`EngineTurnRunner` →
// `EnginePort.ChatStreamFor`），不经过应用层的回合提交，于是应用层那条
// `CommitWriter.WriteMessages` 没有调用者——盘上 `metadata/message.json`
// 只有一张空 head（W7 现场：total_rows 恒 0）。行语义在 `store/session`，
// seq 续号与发布在 `store` 的 message 写路径，这里只做"项目归属解析 + 调用"。
type TurnRowWriter struct {
	router   *store.Router
	projects *store.SessionGranularStore
}

// NewTurnRowWriter 绑定本进程打开的那一份存储（不另开数据根）。
func NewTurnRowWriter(router *store.Router) *TurnRowWriter {
	if router == nil {
		return nil
	}
	return &TurnRowWriter{router: router, projects: store.NewSessionGranularStore(router)}
}

// AppendTurn 落这一轮的行（幂等：同一 turn_id 重复投递不重复写）。
//
// 项目归属在这里解析（绑定优先 → 数据实际所在 → 未关联/默认项目）：落错项目格
// 不是"少一行"，而是同一会话多出一份点不开的幽灵目录。
func (writer *TurnRowWriter) AppendTurn(
	sessionID, turnID, input, reply string, replyKnown bool, startedAt, finishedAt time.Time,
) error {
	if writer == nil || writer.router == nil {
		return nil
	}
	projectID := ""
	if writer.projects != nil {
		projectID = writer.projects.ResolveProjectForSession(sessionID)
	}
	_, err := store.AppendTurnConversation(writer.router, projectID, storesession.TurnConversation{
		SessionID: sessionID, TurnID: turnID, Input: input, Reply: reply,
		ReplyKnown: replyKnown, StartedAt: startedAt, FinishedAt: finishedAt,
	})
	return err
}
