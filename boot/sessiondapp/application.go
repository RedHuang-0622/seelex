package sessiondapp

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/RedHuang-0622/seelex/application"
	"github.com/RedHuang-0622/seelex/application/assembly"
	applicationexecution "github.com/RedHuang-0622/seelex/application/execution"
	apphub "github.com/RedHuang-0622/seelex/application/hub"
	assemble "github.com/RedHuang-0622/seelex/backend/engine/assemble"
	"github.com/RedHuang-0622/seelex/backend/engine/plugin"
	"github.com/RedHuang-0622/seelex/backend/engine/skill"
	"github.com/RedHuang-0622/seelex/backend/limit/overlay"
	toolreg "github.com/RedHuang-0622/seelex/backend/tool/registry"
	"github.com/RedHuang-0622/seelex/contract"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
	"github.com/RedHuang-0622/seelex/internal/host"
	"github.com/RedHuang-0622/seelex/internal/startup"
	"github.com/RedHuang-0622/seelex/store"
	storeboard "github.com/RedHuang-0622/seelex/store/board"
	storerole "github.com/RedHuang-0622/seelex/store/role"
	"github.com/RedHuang-0622/seelex/store/workspace"
)

// HostFactWriter persists sessiond-owned host events into the shared
// append-only event log. It lives here so boot/sessiondapp does not add another
// root-store import edge.
type HostFactWriter interface {
	Append(event contracthub.HostEvent) (uint64, error)
}

type hostFactWriter struct {
	store     *store.EventStore
	projectID string
	sessionID string
}

// NewHostFactWriter returns one writer per sessiond process so its sequence
// cache remains stable across approval, job, and workspace audit writes.
func (assembly *SessionAssembly) NewHostFactWriter(sessionID string) HostFactWriter {
	if assembly == nil || assembly.Store == nil || assembly.Store.Router == nil {
		return nil
	}
	return &hostFactWriter{
		store:     store.NewEventStore(assembly.Store.Router),
		projectID: sessionProjectID(assembly),
		sessionID: sessionID,
	}
}

func (writer *hostFactWriter) Append(event contracthub.HostEvent) (uint64, error) {
	if writer == nil || writer.store == nil {
		return 0, fmt.Errorf("sessiond host fact writer is not assembled")
	}
	return writer.store.AppendHostFactWorkspace(
		context.Background(), writer.projectID, writer.sessionID,
		store.HostFact{Kind: event.Kind, At: event.At, Payload: event.Payload},
	)
}

func InitSessionManager(router *store.Router, eng *host.EnginePort) *host.SessionManager {
	manager := host.NewSessionManager().WithRouter(router)
	manager.InjectSaveLoad(
		func(sessionID string) error { return router.Save(sessionID, eng.RawHistory()) },
		func(sessionID string) error {
			history, err := router.Load(sessionID)
			if err != nil {
				return err
			}
			return eng.ReplaceRawHistory(sessionID, history)
		},
	)
	return manager
}

type InitialSessionOptions struct {
	SessionID  string
	Draft      bool
	LiveEvents contract.LiveEventPublisher
}

func InitApplication(
	eng *host.EnginePort, runtime *assemble.Runtime, plugins *plugin.Manager,
	sessions *host.SessionManager, skills *skill.Registry,
	workspaces *workspace.Repo,
	events *application.EventHub, approval application.ApprovalBroker,
	boards *storeboard.SessionStore,
	rolePermissions *storerole.PermissionStore,
	roleSessions *store.RoleSessionAdapter,
	taskStates applicationexecution.TaskStateStore,
	// storePath 是数据根（`-store` 解析后的值）：运行期上限覆盖层与工具记录
	// 计数开关都落在它下面的 runtime-limits.json，所以它是**显式输入**而不是
	// 包级变量的隐含读取。
	storePath string,
	initialSession ...InitialSessionOptions,
) (*application.Service, error) {
	// 项目侧的连接配置 / 多环境 SSH 表读面注入给 Runtime：执行面的决策段按会话
	// 固定环境名解析本地/SSH 执行面；环境名由适配器注入，不来自模型工具参数。
	// Router 不认识项目配置，真正的实现就是这里这个 workspace 仓库。
	//
	// 顺序说明：Runtime 在 InitRuntime 里先建好（它要读账号档与 limits），环境表
	// 读面是**事后注入**的读面，所以这里是一个 setter 而不是构造参数——构造期注入
	// 会把 Runtime 的创建顺序绑死在 workspace 仓库上。
	runtime.SetWorkspaceEnvironmentPort(host.WorkspacePort{Repo: workspaces})
	// 会话固定环境：读装配层的写穿缓存，不逐次回放会话 SSH 状态的 JSONL——
	// 决策段跑在每一次工具调用上。
	runtime.SetSessionSSHEnvResolver(host.SessionSSHEnvResolver(sessions.Router()))

	sessionPort := host.SessionPort{
		Manager: sessions, Runtime: runtime, Boards: boards,
		RolePermissions: rolePermissions,
		RoleSessions:    roleSessions,
	}
	// 会话展示元数据（置顶/别名/排序位）按项目存一份 blob：与 SessionRecord 的
	// 落盘路径完全隔离，不会被回合结束的记录重建覆盖。
	sessionPort.Meta = store.NewSessionMetaStore(sessions.Router())
	// 会话级操作（删除/读历史）按会话绑定项目解析，避免视图切换后活跃
	// 写作用域变化导致删错/读错项目（R3 键漂移 + 列表污染根因）。
	sessionPort.SetWorkspaceResolver(func(sessionID string) string {
		if workspace, ok := workspaces.SessionWorkspace(sessionID); ok {
			return workspace.ID
		}
		return ""
	})
	// 已知项目来源：绑定缺失时归属解析按"数据实际所在"定位，都没有 = 未关联
	// （默认项目），绝不按活跃写作用域猜（视图切换会改变它）。
	sessionPort.SetProjectSource(func() []string {
		items := workspaces.List()
		ids := make([]string, 0, len(items))
		for _, item := range items {
			ids = append(ids, item.ID)
		}
		return ids
	})
	ports := ServicePorts(host.RuntimePort{Runtime: runtime})
	ports.TaskStates = taskStates
	var liveEvents contract.LiveEventPublisher
	if len(initialSession) > 0 {
		ports.InitialSessionID = initialSession[0].SessionID
		ports.InitialDraft = initialSession[0].Draft
		liveEvents = initialSession[0].LiveEvents
	}
	service, err := assembly.New(application.Dependencies{
		Engine: eng, Runtime: host.RuntimePort{Runtime: runtime},
		Plugins: host.PluginPort{Manager: plugins}, Skills: host.SkillPort{Registry: skills},
		Sessions: sessionPort, Workspace: host.WorkspacePort{Repo: workspaces},
		Events: events, Approval: approval,
		LiveEvents: liveEvents,
		// 员工提示词的一次有界优化（Agent Team 入职面板）：实现方是 Runtime
		// 主 completer；未配置账号/completer 时应用层返回可展示错误。
		RolePrompt: runtime,
		// 装配期分配员工权限（与用户权限同一张权责表）：装配团队时把在编员工落成
		// 各自的主体条目 emp_<角色名>，员工回合的工具判定与工具面都按它生效。
		EmployeePermissions: runtime,
		// 会话驻留窗口的落盘口：设置弹窗改的值写进数据根 runtime-limits.json，
		// 下次启动由 applyRuntimeLimitsOverlay 叠回 limits 之上。
		ReleaseWindowStore: overlay.StoreFile{Path: startup.RuntimeLimitsPath(storePath)},
		// 每账号上下文窗口的落盘口：同一个覆盖层文件的 account_windows 表
		// （设置 → 账号的挡位/自定义值）。
		AccountWindowStore: overlay.StoreFile{Path: startup.RuntimeLimitsPath(storePath)},
		// 手动添加账号（设置 → 账户 → 添加）：写账号档 + 热注册进运行时。路径取
		// startup.AccountsPath()——**与启动装载同一份**（二进制旁的 config/accounts.yaml
		// 优先，回退 CWD），否则会出现"界面加的那条不在启动读的那份里"。
		AccountAdmin: host.AccountAdmin{Path: startup.AccountsPath(), Runtime: runtime},
		// 工具记录计数开关的落盘口：同一个覆盖层文件的 tool_record_enabled 格。
		ToolRecordStore: overlay.StoreFile{Path: startup.RuntimeLimitsPath(storePath)},
		// 系统提示词的**环境段**：装配期解析一次"这台机器上 bash 工具实际落到哪个壳"，
		// 写进提示词（模型写命令前唯一的方言事实；2026-10-15 审计 D4）。解析结果进程内
		// 缓存，因此前缀逐轮稳定。
		EnvironmentSection: toolreg.ResolveShellFact().PromptSection(),
	}, ports)
	if err != nil {
		return nil, err
	}
	// 权限向量接管：把 (会话, 角色) → 生效权限向量的读面接进执行门。
	//
	// 这是"判定的输入只有一条"的接线口：owner（application/policy 的 RoleApplication）
	// 自己实现"登记优先、缺失按四级链路解析"，执行门只消费结论并按 policy 的格位表
	// 判定。decided=false（没登记、也没有任何一层表态）留给执行门按 ctx 身份派生
	// ——绝不在执行门里再造一份解析。
	if runtime != nil {
		roleOwner := assembly.ComponentsFor(service).Policy.Role
		runtime.SetRolePermissionVectorResolver(func(sessionID, role string) ([]string, bool, error) {
			vector, err := roleOwner.RolePermissionVector(sessionID, role)
			if err != nil {
				return nil, false, err
			}
			// 空向量 = "没有来源定过"（显式"全不给"由 `!tag` 向量表达，不是空集），
			// 因此这里把它报成 decided=false，让执行门落回 ctx 身份派生。
			return vector, len(vector) > 0, nil
		})
	}
	return service, nil
}

// SessionReadInvocations 是会话读面（`session.snapshot` / `session.history`）的**装配点**
// （W4）：在既有 store 句柄上装配两个单元读方法，不新开数据根。
//
// ## 为什么这一段住在 application.go，而不是 boot/sessiond_reads.go
//
// 本文件是本包唯一「把根 store 的具体类型适配成上层形状」的落点：`InitSessionManager`
// 就吃 `*store.Router`、`sessionPort.Meta` 用 `store.NewSessionMetaStore`、
// `InitApplication` 收 `store.RoleSessionAdapter`、末尾还有 `store/workspace` 绑定表的
// 适配——根 store 的类型面本来就只在这一处出现，所以这个文件**够格**拿根 store。
//
// M10 的 import ratchet 口径是「生产代码直接 import 根 store 的文件只许收缩」：把
// `store.NewSessionReads` / `store.SessionPage` / `store.SessionProjectLookup` 的构造
// 与 page→回执投影留在这里，`boot/sessiond_reads.go` 就只剩 `apphub` 与本包声明的窄接口
// `SessionPageReader`（一个 store 类型都不出现）。反过来，把适配写回 sessiond_reads.go
// 就是 +1 个根 store 消费者——那不是修好 ratchet，是把 ratchet 放宽一档。
//
// ## 为什么不挪进 store 的领域包（更彻底的方案为何不成立）
//
// 读面的锁序与布局解析全挂在 `*store.Router` 的**未导出**面上（`withRepositoryAt` /
// `jsonRepository` / `jsonRepository.sessionDir`）。挪进 `store/xxx` 领域包只有两条路：
// 把 Router 的私有面导出去（等于给所有人开一把内部锁），或让领域包反向 import 根 store
// ——而 `store/stores.go` 已经 import 各领域包，成环。两条都比「组合根留一处」更坏，
// 所以本次按最小修：组合根持有 store 类型，执行体只认窄接口。
func SessionReadInvocations(stores *store.Stores, storePath string, snapshotters ...FrontendSnapshotProvider) map[string]InvokeHandler {
	if stores == nil || stores.Router == nil {
		return nil
	}
	reads := store.NewSessionReads(stores.Router, sessionProjectLookup(filepath.Dir(storePath)))
	return sessionReadInvocations(storeSessionPageReader{reads: reads}, snapshotters...)
}

// storeSessionPageReader 把根 store 的会话读面折成宿主的 `SessionPageReader`。
//
// 它是 page→回执投影的**唯一**实现处：读出来的 `store.SessionPage` 只在这里变成线上
// 形状，宿主收件循环与它的单测都不再认识 store 的 paging 类型。
type storeSessionPageReader struct {
	reads *store.SessionReads
}

var _ SessionPageReader = storeSessionPageReader{}

func (reader storeSessionPageReader) Snapshot(ctx context.Context, sessionID string, limit int) (apphub.SessionContent, error) {
	page, err := reader.reads.Snapshot(ctx, sessionID, limit)
	if err != nil {
		return apphub.SessionContent{}, err
	}
	return sessionContentOf(page), nil
}

func (reader storeSessionPageReader) History(ctx context.Context, sessionID string, beforeSeq uint64, limit int) (apphub.SessionContent, error) {
	page, err := reader.reads.History(ctx, sessionID, beforeSeq, limit)
	if err != nil {
		return apphub.SessionContent{}, err
	}
	return sessionContentOf(page), nil
}

func (reader storeSessionPageReader) Events(
	ctx context.Context,
	sessionID string,
	afterSeq uint64,
	limit int,
	kinds []string,
) (contracthub.SessionEventsResult, error) {
	return reader.reads.Events(ctx, sessionID, afterSeq, limit, kinds)
}

// sessionContentOf 是端口投影的唯一实现（字段逐个搬，不重算语义）。
//
// `Limit` 是**本页实际行数**：快照恰好到底时它小于请求值，这是事实而不是错误；
// 服务端在 `Limit<=0`（空会话）时才回填调用方收敛后的值。
// `WindowSize` 故意留 0：窗口口径只有一个来源（`limits.history_window`），
// 由板侧服务端填，宿主不重复一次。
func sessionContentOf(page store.SessionPage) apphub.SessionContent {
	rows := make([]contracthub.ConversationRow, 0, len(page.Rows))
	for _, row := range page.Rows {
		rows = append(rows, contracthub.ConversationRow{
			RowSeq: row.Seq,
			// RowID 是同一逻辑单元的稳定身份（`message_id`）：驱动用它按内容对齐，
			// 空 = 这一行没有稳定身份，驱动必须退化成按 row_seq 对齐。
			RowID:   row.MessageID,
			Role:    row.Role,
			Content: row.Content,
			At:      row.CreatedAt,
		})
	}
	return apphub.SessionContent{
		SessionID: page.SessionID,
		Title:     page.Title,
		Limit:     len(rows),
		Rows:      rows,
		HasMore:   page.HasMore,
		SeamFound: page.SeamFound,
	}
}

// sessionProjectLookup 回答「这个会话属于哪个项目」。
//
// 每次调用都重新读盘，**刻意不缓存**：hub 与 GUI/sessiond 是两个进程，GUI 新建会话时
// 写的是 workspace_index.json；宿主缓存住一份绑定表，新会话在板上就永远表现为
// 「读不到历史」（而那是假事实）。一次读一个小 JSON 的代价远小于一个假读数。
func sessionProjectLookup(dataRoot string) store.SessionProjectLookup {
	return func(sessionID string) (string, bool) {
		repo, err := workspace.NewRepoWithStore(dataRoot)
		if err != nil {
			return "", false
		}
		bound, ok := repo.SessionWorkspace(sessionID)
		if !ok || strings.TrimSpace(bound.ID) == "" {
			return "", false
		}
		return bound.ID, true
	}
}

// persistedSessionExists reports whether the host's CLI session already has a
// durable message head. Keeping this store-facing check in the existing
// sessiond composition adapter preserves the M10 root-store import ratchet;
// the assembly path only consumes the boolean.
func persistedSessionExists(ctx context.Context, st *Store, storePath, sessionID string) (bool, error) {
	if st == nil || st.Router == nil {
		return false, fmt.Errorf("boot: session store is unavailable")
	}
	page, err := store.NewSessionReads(st.Router, sessionProjectLookup(filepath.Dir(storePath))).
		Snapshot(ctx, sessionID, 1)
	if err != nil {
		return false, err
	}
	return page.Total > 0 || strings.TrimSpace(page.Title) != "", nil
}
