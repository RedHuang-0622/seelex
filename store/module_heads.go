// 会话存储布局：metadata 模块化 head + guide 读索引（my_design §2/§3）。
//
// 布局事实（新架构）：
//   - 会话目录内 metadata/guide.json 只做读索引/路由（低频），模块各自
//     head 独立成 metadata/<module>.json；
//   - 模块 head = 该模块提交发布点：先 append 数据，再原子替换所属模块
//     json（I5）；reader 打开模块文件后校验 schema/checksum，不匹配重读
//     一次（自愈读，I9）；
//   - 写锁按模块：message/event/compact/stack/lifecycle/retention 各自
//     独立锁，模块间不互相阻塞（T-M1-05）。
package store

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	storeartifact "github.com/RedHuang-0622/seelex/store/artifact"
	storeboard "github.com/RedHuang-0622/seelex/store/board"
	storecontext "github.com/RedHuang-0622/seelex/store/context"
	storelayout "github.com/RedHuang-0622/seelex/store/internal/layout"
	storerecord "github.com/RedHuang-0622/seelex/store/record"
	storerole "github.com/RedHuang-0622/seelex/store/role"
	storeroot "github.com/RedHuang-0622/seelex/store/root"
	storesession "github.com/RedHuang-0622/seelex/store/session"
	"hash"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"sync/atomic"
	"time"
)

// 会话存储布局版本常量（guide/schema 演进时递增；旧版本文件只读兼容由
// jsonRepository 布局分派承担，见 json_layout.go）。
const (
	layoutVersion = storelayout.LayoutVersion
	schemaVersion = storelayout.SchemaVersion
)

// module 是 metadata 模块 ID（模块文件路径一律由枚举名推导，
// guide 不再登记模块地址，§2.0 规则 3 / D9 / S14）。
type storageModule = storelayout.ModuleID

const (
	moduleMessage storageModule = "message"
	moduleEvent   storageModule = "event"
	moduleCompact storageModule = "compact"
	// §2.0/D6/S16：栈 head 按 kind 拆成三个模块文件与三把锁，跨 kind 提交
	// 不再共享串行点。
	moduleStackPlan storageModule = "stack_plan"
	moduleStackTask storageModule = "stack_task"
	moduleStackGoal storageModule = "stack_goal"
	moduleLifecycle storageModule = "lifecycle"
	moduleRetention storageModule = "retention"
	moduleSubagent  storageModule = "subagent"
	// §2.1/S19：会话侧 system prompt 快照（低频内容，规则 1 例外）。
	moduleSystem storageModule = "system"
	// §2.5.5/S24：引擎续跑快照（整份替换型内容，E.2 白名单）。
	moduleCheckpoint storageModule = "checkpoint"
	moduleMedia      storageModule = "media"
	moduleToolRefs   storageModule = "toolrefs"
	// moduleTeamwork 是 teamwork 的硬编排计划（leader + 异步 worker，
	// docs/arch/teamwork-leader-worker-architecture.md §4.6）：head 即 plan.json
	// （整份替换型内容，谁、什么顺序）；同模块的数据文件 teamwork/events.jsonl
	// 是派发 / 里程碑 / retire 的**追加审计面**（只追加、不重写）。
	//
	// 模块身份由 owner 定义（store/teamwork.ModuleID）：根包只做同身份 alias，
	// 不保留第二份字符串常量。
	moduleTeamwork storageModule = storelayout.ModuleTeamwork
	// moduleBoardGoal / moduleBoardTeam 是两块看板的**会话粒度元数据 + 快照**
	// （docs/arch/session-board-metadata-lifecycle.md）：board_goal.json /
	// board_team.json。它们**不是领域事实源**——不进任何判定，只服务"重启后快照
	// 还能恢复"与看板的开/关生命周期。拆成两个模块而不是一个：两块看板由不同子系统
	// 写（goal 域 / teamwork 域），共用一个模块就是给它们造一个共享串行点。
	moduleBoardGoal storageModule = "board_goal"
	moduleBoardTeam storageModule = "board_team"
	// moduleCompaction 是本会话的**压缩记录**通道（compaction-records.jsonl +
	// metadata/compaction.json 水位）：一行一次压缩（成功记录或失败痕）。它与
	// moduleCompact（帧摘要水位）是两件事：帧是模型侧的检索素材，记录是可见面
	// （右栏压缩栈 / 轨迹压缩轨 / 保留窗口起点）的事实源。record 通道退役后
	// （v8/S20），压缩记录只能住在这里。
	moduleCompaction storageModule = "compaction"
)

// guide 是会话读索引/路由（不持有模块数据，I9）。模块清单变更（首写某
// 模块文件）时低频更新。
type layoutGuide = storelayout.Guide

// moduleHeadFile 是 metadata/<module>.json 的统一信封：payload 是各模块
// 自有结构；checksum 由 writer 在发布时计算，reader 校验失败重读一次。
type moduleHeadFile = storelayout.Head

// storeEngine 是 会话存储布局 JSON 引擎。root 与 jsonRepository.root 同语义
// （sessions-json 根目录）；settings 为零值时补 §11 默认值。
//
// 并发语义：写锁按“会话 × 模块”分片（单会话单写者、跨会话并行）；同会话
// 不同模块互不阻塞，不设全会话/全仓库写锁。sessionMu 注册表本身只承担
// 取锁指针的短临界区（registryMu），数据保护全部落在各会话模块锁上。
type storeEngine struct {
	root      string
	settings  storeroot.Settings
	layout    *storelayout.Layout
	artifacts *storeartifact.Store
	contexts  *storecontext.Store
	boards    *storeboard.SessionStore
	records   *storerecord.Store
	// scope 是本引擎的写权边界（D11，见 writescope.go）。nil = 全权（hub /
	// 单进程主程序 / 测试）；非 nil 时只允许写 scope.SessionID 那一个会话。
	// 子引擎（subagent / 角色子树）不继承它：它们的根就是从主会话目录里派生出来的
	// 子树，物理上不可能写到别人的会话里去。
	scope *storesession.WriteScope
	// teamwork / roles 是共享同一个 layout 的领域持久化面：组合根只装配它们，
	// 具体读写与判据留在各自领域包（M8 起根包不再持有这两份实现）。
	roles *storerole.Store

	registryMu sync.RWMutex
	sessionMu  map[string]*sessionModuleLocks
	// stack 是栈通道后端的延迟归因累加器（构造时创建，只读引用无竞争）。
	stack *stackStats
	// event 是 EVENT 写路径归因累加器（T-EV-05：shardReads 必须保持 0）。
	event *eventStats
	// shardCache 缓存已发布且带内容摘要（path+bytes+sha256）的只读分片解码结果，
	// 消除高频并发读/会话切换对同一分片的重复磁盘 I/O 与 JSONL 反序列化。
	shardCache *storesession.ShardCache
}

// sessionModuleLocks 是单个会话的模块锁集合与只属于该会话的短临界区状态。
//
// 锁口径：
//   - 每个模块一把锁（§2.0 规则 2）→ 模块间互不阻塞；模块与锁**一对一**，
//     任何枚举值没有对应 case 都是编程错误（见 mutexFor 的 default）；
//   - guideMu 只保护本会话 metadata 目录/guide 注册（原实现是仓库级
//     metaMu：任一会话注册模块会让所有会话的提交排队）；
//   - stackViews 是栈通道提交时发布的不可变读投影（actor 出口），读者既不
//     取锁也不打开文件句柄。
type sessionModuleLocks struct {
	// key 是创建本会话锁集时的会话键：关闭时 flush 草稿段需要它（会话根到
	// Key 不能反解——项目目录名是哈希）。
	key        Key
	stackViews [4]atomic.Pointer[stackView]
	// anchor 是 message 通道最近一次发布的坐标（栈通道取锚用，避免打开
	// metadata/message.json）。
	anchor atomic.Pointer[messageAnchorPoint]
	// draftTail 是周期草稿快照的末分片指针。它只缓存索引已核对的
	// shardInfo，使连续 `(left,right]` 快照不需要反复解码同一分片。
	draftTail atomic.Pointer[shardInfo]
	// pendingHash / pendingNext 是草稿段校验和的**增量**状态：连续 append 时
	// 直接在上一段哈希上续写（不重读分片）；pendingNext 是"下一行期望 seq"
	// （即已哈希行的末 seq+1），对不上就重建。
	pendingHash hash.Hash
	pendingNext uint64
}

// readSelfHealHook 是自愈读的测试钩子：head 首次校验失败后、重读前被
// 调用（生产路径不设置；测试用它模拟 writer 在两次读取之间完成原子替换）。
var readSelfHealHook func()

// newSubsessionEngine 构造**只含机制**的引擎：数据根、布局、锁分片、message/
// event/lifecycle 通道与归因累加器。子树（subagent / role）只需要这些能力，
// 因此组合根用它，而不是递归地再装配一份 artifact/context/teamwork/role。
// root 不存在时延后到首个会话提交再创建（与 jsonRepository 惰性建目录一致）。
func newSubsessionEngine(root string, settings storeroot.Settings) *storeEngine {
	return &storeEngine{
		root:       filepath.Clean(root),
		settings:   storeroot.ResolveSettings(settings),
		layout:     storelayout.New(root),
		sessionMu:  make(map[string]*sessionModuleLocks),
		stack:      &stackStats{},
		event:      &eventStats{},
		shardCache: storesession.NewShardCache(128),
	}
}

// newStoreEngine 构造会话存储布局引擎：= 机制（newSubsessionEngine）+ 领域面。
func newStoreEngine(root string, settings storeroot.Settings) *storeEngine {
	store := newSubsessionEngine(root, settings)
	store.artifacts = storeartifact.New(store.layout, store.settings)
	store.contexts = storecontext.New(store.layout)
	store.boards = storeboard.NewSessionStore(store.layout)
	store.records = storerecord.New(store.layout)
	store.roles = storerole.New(store.layout)
	return store
}

// locks 返回（必要时创建）该会话的模块锁与短临界区状态集合。
func (store *storeEngine) locks(key Key) *sessionModuleLocks {
	id := store.layout.SessionRoot(layoutScope(key))
	store.registryMu.RLock()
	locks := store.sessionMu[id]
	store.registryMu.RUnlock()
	if locks != nil {
		return locks
	}
	store.registryMu.Lock()
	defer store.registryMu.Unlock()
	if locks = store.sessionMu[id]; locks != nil {
		return locks
	}
	locks = &sessionModuleLocks{key: key}
	store.sessionMu[id] = locks
	return locks
}

// mu 返回指定会话 + 模块的锁（按会话分片；注册表短临界区，不参与 IO）。
func (store *storeEngine) mu(key Key, mod storageModule) *sync.Mutex {
	if !validStorageModule(mod) {
		panic(fmt.Sprintf("store: 未映射的存储模块 %q（新增模块必须登记 validStorageModule，禁止静默别名）", mod))
	}
	return store.layout.Lock(layoutScope(key), mod)
}

// moduleForStackKind 返回栈 kind 的模块 head 枚举（S16：head 按 kind 分文件）。
func moduleForStackKind(kind StackKind) storageModule {
	switch kind {
	case StackKindTask:
		return moduleStackTask
	case StackKindGoal:
		return moduleStackGoal
	case StackKindSubagent:
		return moduleSubagent
	default:
		return moduleStackPlan
	}
}

func validStorageModule(mod storageModule) bool {
	switch mod {
	case moduleMessage, moduleEvent, moduleCompact,
		moduleStackPlan, moduleStackTask, moduleStackGoal,
		moduleLifecycle, moduleRetention, moduleSubagent,
		moduleSystem, moduleCheckpoint, moduleMedia,
		moduleToolRefs, moduleTeamwork, moduleBoardGoal, moduleBoardTeam, moduleCompaction:
		return true
	default:
		return false
	}
}

// layout 判定：目录内存在 metadata/guide.json = 新布局。
func isLayoutSessionDir(sessionRoot string) bool {
	return storelayout.IsSessionDir(sessionRoot)
}

// sessionRoot 返回会话 会话存储布局的物理根（与旧 manifest 布局同会话目录，
// 便于 List/Delete 同时枚举新旧会话）。
func (store *storeEngine) sessionRoot(key Key) string {
	return store.layout.SessionRoot(layoutScope(key))
}

func (store *storeEngine) metadataDir(key Key) string {
	return store.layout.MetadataDir(layoutScope(key))
}

func (store *storeEngine) modulePath(key Key, module storageModule) string {
	return store.layout.ModulePath(layoutScope(key), module)
}

func (store *storeEngine) guidePath(key Key) string {
	return store.layout.GuidePath(layoutScope(key))
}

func layoutScope(key Key) storelayout.Scope {
	return storelayout.Scope{ProjectID: key.ProjectID, SessionID: key.SessionID}
}

func layoutScopeFor(store *storeEngine, key Key) storelayout.Scope {
	scope := layoutScope(key)
	if store != nil && store.scope != nil && store.scope.SessionID == key.SessionID {
		scope.Subsession = store.scope.Subsession
		scope.Ephemeral = store.scope.Ephemeral
	}
	return scope
}

// ensureLayoutGuide 创建会话 会话存储布局目录并写入 guide.json（幂等：已存在直接
// 读取返回）。guide 是唯一由本方法创建的模块注册点。
//
// 所有写路径都会先经过这里（message/event/lifecycle/stack/compact 都走
// ensureLayoutGuide 再提交），所以**写权边界就判在这里**：会话宿主写别人的会话时
// 得到的是一条显式拒绝，而不是在自己的进程里悄悄把别人的目录建出来。
func (store *storeEngine) ensureLayoutGuide(key Key) (layoutGuide, error) {
	if err := guardWriteScope(store, key, "写"); err != nil {
		return layoutGuide{}, err
	}
	return store.layout.EnsureGuide(layoutScopeFor(store, key))
}

// headChecksum 计算模块 head 的校验指纹：对信封（不含 checksum 字段）
// 的稳定序列化取 sha256。reader 用解析后的信封重算比较，不依赖文件原始
// 字节序。
func headChecksum(head moduleHeadFile) (string, error) {
	return storelayout.Checksum(head)
}

// publishModuleHead 原子发布模块 head（调用方持对应模块锁）。返回发布后
// 的 commit_id 与 checksum。
func (store *storeEngine) publishModuleHead(key Key, mod storageModule, commitID string, payload any, updatedAt time.Time) (string, error) {
	return store.layout.Publish(layoutScope(key), mod, commitID, payload, updatedAt)
}

// readModuleHeadFile 读模块 head（缺失返回 fs.ErrNotExist）——自愈读的
// **无锁入口**，供不持该模块锁的调用方使用。
//
// 快路径零锁：一次读成功即返回（绝大多数调用不取任何锁）。reader 校验
// schema/session/module 与 checksum；一次不匹配（例如 writer 正在原子替换、
// 读到旧文件）则重读一次（guide 自愈读语义，I9）。两次都失败才走重建慢路径，
// 而重建发布**必须持该模块锁**——否则会覆盖并发 writer 刚发布的 head（丢
// 更新），或把「append 完成但 head 未发布」的行提升为已提交（D2）。
//
// 取不到锁时不抢锁、不发布，只重读一次后上报原始错误。TryLock 语义使本入口
// 在任何调用栈下都不会自锁死；代价是锁被他人持有时退化为有界失败（持锁的
// writer 发布后 head 即自愈，下一次读即可成功）。
func (store *storeEngine) readModuleHeadFile(key Key, module storageModule) (moduleHeadFile, error) {
	return store.readModuleHeadFileHeal(key, module, false)
}

// readModuleHeadFileLocked 是自愈读的**持锁入口**：调用方必须已持该模块锁
// （与本包既有 *Locked 命名同口径）。不取锁（否则自锁死），直接在锁内重建
// 发布——持锁的提交路径用它，head 损坏时才在原地自愈而不是把错误上抛。
func (store *storeEngine) readModuleHeadFileLocked(key Key, module storageModule) (moduleHeadFile, error) {
	return store.readModuleHeadFileHeal(key, module, true)
}

// readModuleHeadFileHeal 是两条自愈读入口的共享实现；lockHeld 表示调用方已持
// 该模块锁（true 时不得再取锁）。
func (store *storeEngine) readModuleHeadFileHeal(key Key, module storageModule, lockHeld bool) (moduleHeadFile, error) {
	return store.layout.ReadWithHeal(
		layoutScope(key),
		module,
		lockHeld,
		func() *sync.Mutex { return store.mu(key, module) },
		readSelfHealHook,
		func(cause error) error {
			_, err := store.repairModuleHeadLocked(key, module, cause)
			return err
		},
	)
}

// retryRawHeadOrCause 在模块锁不可得时重读一次：成功即返回，仍失败上报原始
// 校验错误（有界失败，优于在锁外发布）。
func (store *storeEngine) retryRawHeadOrCause(key Key, module storageModule, cause error) (moduleHeadFile, error) {
	head, err := store.readModuleHeadFileRaw(key, module)
	if err == nil || errors.Is(err, fs.ErrNotExist) {
		return head, err
	}
	return moduleHeadFile{}, cause
}

// retryHeadAfterLock 在拿到/持有模块锁后重读一次：writer 可能刚发布了合法
// head，此时无需重建。
func (store *storeEngine) retryHeadAfterLock(key Key, module storageModule) (moduleHeadFile, bool) {
	head, err := store.readModuleHeadFileRaw(key, module)
	if err == nil || errors.Is(err, fs.ErrNotExist) {
		return head, true
	}
	return moduleHeadFile{}, false
}

// readModuleHeadFileRaw 读一次模块 head 并校验 schema/session/module/checksum。
// 严格只读：不自愈、不取锁、不发布。
func (store *storeEngine) readModuleHeadFileRaw(key Key, module storageModule) (moduleHeadFile, error) {
	return store.layout.ReadHead(layoutScope(key), module)
}

// readHeadEnvelopeLenient 宽容读 head 信封（自愈重建的字段取回通道）：只要求
// JSON 可解、模块/会话对得上；不校验 checksum、不触发自愈（否则自愈会递归）。
func (store *storeEngine) readHeadEnvelopeLenient(key Key, module storageModule) (moduleHeadFile, bool) {
	return store.layout.ReadLenientHead(layoutScope(key), module)
}

// carryModuleHeadCommitID 从（可能已损坏的）旧 head 信封原样取回提交凭据。
// 自愈重建不是一次执行提交，不得让会话 generation（layout-<commit_id>，
// fork 血缘来源）漂移——与 setMessageTitleStored 的同一规则。
func (store *storeEngine) carryModuleHeadCommitID(key Key, module storageModule) string {
	envelope, ok := store.readHeadEnvelopeLenient(key, module)
	if !ok {
		return ""
	}
	return envelope.CommitID
}

// repairModuleHeadLocked 按数据文件重建模块 head 并原子发布（§2.0 规则 3 /
// S15）。**调用方必须已持该模块锁**：重建结果与 writer 的发布必须互斥。cause
// 是触发重建的原始校验错误——重建失败时原样上报，不返回旧值也不判损坏。
//
// message/event/compact/compaction/stack_* 有完整数据文件可重建；其余模块
// （lifecycle 自带 lc-repair、retention/subagent/media 无独立数据文件）保留
// 原错误。
func (store *storeEngine) repairModuleHeadLocked(key Key, module storageModule, cause error) (moduleHeadFile, error) {
	if err := store.repairModuleHeadFromData(key, module); err != nil {
		return moduleHeadFile{}, cause
	}
	head, ok := store.retryHeadAfterLock(key, module)
	if !ok {
		return moduleHeadFile{}, cause
	}
	return head, nil
}

// repairModuleHeadFromData 按数据文件重建模块 head 并原子发布（S15）。
// 调用方必须已持该模块锁（见 repairModuleHeadLocked）。
func (store *storeEngine) repairModuleHeadFromData(key Key, module storageModule) error {
	var payload any
	switch module {
	case moduleMessage:
		head, err := store.rebuildMessageHeadFromData(key)
		if err != nil {
			return err
		}
		payload = head
	case moduleEvent:
		head, err := store.rebuildEventHeadFromData(key)
		if err != nil {
			return err
		}
		payload = head
	case moduleCompact:
		head, err := store.rebuildCompactHeadFromData(key)
		if err != nil {
			return err
		}
		payload = head
	case moduleCompaction:
		head, err := store.rebuildCompactionHeadFromData(key)
		if err != nil {
			return err
		}
		payload = head
	case moduleStackPlan, moduleStackTask, moduleStackGoal, moduleSubagent:
		kind := moduleStackKindOf(module)
		head, err := store.rebuildStackKindHeadFromData(key, kind)
		if err != nil {
			return err
		}
		payload = head
	default:
		return fmt.Errorf("session storage: no data-file rebuild for module %q", module)
	}
	// 提交凭据沿用旧 head：自愈重建不是一次执行提交，generation 不漂移（旧
	// 信封不可解时才退回显式的修复标记）。
	commitID := store.carryModuleHeadCommitID(key, module)
	if commitID == "" {
		commitID = "self-heal-repair"
	}
	_, err := store.publishModuleHead(key, module, commitID, payload, time.Now().UTC())
	return err
}

// rebuildMessageHeadFromData 从 message/*.jsonl 分片重建 message head。
func (store *storeEngine) rebuildMessageHeadFromData(key Key) (messageHead, error) {
	head := emptyMessageHead(key)
	// 只存在于 head、分片文件里没有的字段，重建前先原样取回：
	//   - Meta（标题/创建时间等目录枚举面）——否则一次自愈就把标题抹掉，
	//     目录刷新退回"读正文猜标题"；
	//   - Floor（当前发言角色）——否则群聊发言权高亮在自愈后消失；
	//   - WatermarkSeq/WatermarkMessageID（LRU 淘汰水位）——否则"锚 ≤ 水位
	//     视为已淘汰区引用"的判定失效，已回收的旧引用重新被判损坏；
	//   - LastCommitID（本次提交凭据）。
	// 数值派生字段（TotalRows/Shards/LastSeq/TokenCount/ShardCount/UpdatedAt）
	// 由下面的重建覆盖，不取回。
	if envelope, ok := store.readHeadEnvelopeLenient(key, moduleMessage); ok {
		if carried, err := decodeHeadPayload[messageHead](envelope); err == nil {
			head.Meta = carried.Meta
			head.Floor = carried.Floor
			head.WatermarkSeq = carried.WatermarkSeq
			head.WatermarkMessageID = carried.WatermarkMessageID
			head.LastCommitID = carried.LastCommitID
		}
	}
	dir := store.messageDir(key)
	entries, err := os.ReadDir(dir)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return head, nil
		}
		return messageHead{}, err
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Name() < entries[j].Name() })
	now := time.Now().UTC()
	tokens := 0
	for _, entry := range entries {
		if entry.IsDir() || !isMessageShardFile(entry.Name()) {
			continue
		}
		rows, readErr := readMessageRowsFileAt(filepath.Join(dir, entry.Name()))
		if readErr != nil {
			return messageHead{}, readErr
		}
		if len(rows) == 0 {
			continue
		}
		shard := shardInfo{
			Path: entry.Name(), FromSeq: rows[0].Seq, ToSeq: rows[len(rows)-1].Seq,
			Count: len(rows), Bytes: fileSize(filepath.Join(store.messageDir(key), entry.Name())),
		}
		head.Shards = append(head.Shards, shard)
		head.TotalRows += uint64(len(rows))
		if shard.ToSeq > head.LastSeq {
			head.LastSeq = shard.ToSeq
		}
		for _, row := range rows {
			tokens += row.TokenCount
			if row.MessageID != "" {
				head.LastMessageID = row.MessageID
			}
		}
	}
	head.Meta.TokenCount = tokens
	head.Meta.ShardCount = len(head.Shards)
	head.Meta.SessionID = key.SessionID
	if head.Meta.CreatedAt.IsZero() {
		head.Meta.CreatedAt = now
	}
	head.Meta.UpdatedAt = now
	return head, nil
}

// rebuildEventHeadFromData 从 event/*.jsonl 分片重建 event head。
func (store *storeEngine) rebuildEventHeadFromData(key Key) (eventHeadRecord, error) {
	head := emptyEventHead(key)
	dir := store.structuralEventDir(key)
	entries, err := os.ReadDir(dir)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return head, nil
		}
		return eventHeadRecord{}, err
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Name() < entries[j].Name() })
	for _, entry := range entries {
		if entry.IsDir() || !isEventShardFile(entry.Name()) {
			continue
		}
		rows, readErr := readStructuralEventsAt(filepath.Join(dir, entry.Name()))
		if readErr != nil {
			return eventHeadRecord{}, readErr
		}
		if len(rows) == 0 {
			continue
		}
		info := eventShardInfo{
			Path: entry.Name(), FromID: rows[0].EventID, ToID: rows[len(rows)-1].EventID,
			Count: len(rows), Bytes: 0,
		}
		head.Shards = append(head.Shards, info)
		head.Total += uint64(len(rows))
		if info.ToID > head.LastID {
			head.LastID = info.ToID
		}
		head.LastCommitID = rows[len(rows)-1].CommitID
	}
	return head, nil
}

// rebuildCompactHeadFromData 从 session/compact.jsonl 重建 compact head。
func (store *storeEngine) rebuildCompactHeadFromData(key Key) (compactHeadRecord, error) {
	head := compactHeadRecord{SessionID: key.SessionID}
	rows, err := readCompactFrameRows(store.compactFilePath(key))
	if err != nil {
		return compactHeadRecord{}, err
	}
	head.FrameCount = len(rows)
	if len(rows) > 0 {
		last := rows[len(rows)-1]
		head.LastFrameID = last.FrameID
		head.LastMessageTo = last.MessageTo
		head.LastSeq = last.MessageToSeq
		head.LatestFrame = &last
	}
	return head, nil
}

// moduleStackKindOf 反查栈模块对应的 kind。
func moduleStackKindOf(module storageModule) StackKind {
	switch module {
	case moduleStackTask:
		return StackKindTask
	case moduleStackGoal:
		return StackKindGoal
	case moduleSubagent:
		return StackKindSubagent
	default:
		return StackKindPlan
	}
}

// rebuildStackKindHeadFromData 从该 kind 的 active/history.jsonl 重建栈
// head 水位（revision 取行内最大；active_count/history_count 按行数）。
func (store *storeEngine) rebuildStackKindHeadFromData(key Key, kind StackKind) (stackModuleHead, error) {
	head := stackModuleHead{SessionID: key.SessionID, Kinds: make(map[StackKind]stackWatermark)}
	const unbounded uint64 = ^uint64(0)
	active, err := readStackRowsFile(store.stackActivePath(key, kind), unbounded)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return stackModuleHead{}, err
	}
	history, err := readStackRowsFile(store.stackHistoryPath(key, kind), unbounded)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return stackModuleHead{}, err
	}
	water := stackWatermark{ActiveCount: len(active), HistoryCount: uint64(len(history))}
	for _, row := range active {
		if row.Revision > water.HeadSeq {
			water.HeadSeq = row.Revision
		}
	}
	for _, row := range history {
		if row.Revision > water.HeadSeq {
			water.HeadSeq = row.Revision
		}
	}
	if size, statErr := fileSizeOrZero(store.stackHistoryPath(key, kind)); statErr == nil {
		water.HistoryBytes = size
	}
	head.HeadSeq = water.HeadSeq
	head.Kinds[kind] = water
	return head, nil
}

// readCompactFrameRows 读取 compact.jsonl 的完整帧行（崩溃残尾跳过）。
func readCompactFrameRows(path string) ([]compactFrameRecord, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return []compactFrameRecord{}, nil
		}
		return nil, err
	}
	segments := bytes.Split(data, []byte{'\n'})
	rows := make([]compactFrameRecord, 0, len(segments))
	for index, segment := range segments {
		if index == len(segments)-1 && len(bytes.TrimSpace(segment)) > 0 {
			continue // 崩溃残尾
		}
		segment = bytes.TrimSpace(segment)
		if len(segment) == 0 {
			continue
		}
		var row compactFrameRecord
		if json.Unmarshal(segment, &row) != nil {
			continue
		}
		rows = append(rows, row)
	}
	return rows, nil
}

// decodeHeadPayload 把模块 head 的 payload 解码到 target。
func decodeHeadPayload[T any](head moduleHeadFile) (T, error) {
	var out T
	if len(head.Payload) == 0 {
		return out, nil
	}
	if err := json.Unmarshal(head.Payload, &out); err != nil {
		return out, fmt.Errorf("session storage: decode %s head payload: %w", head.ModuleID, err)
	}
	return out, nil
}

// commitModuleHead 是通用模块提交：先确保布局，再原子发布模块 head。
// 调用方传入对应模块锁（stack/lifecycle/retention/subagent 等无独立数据
// 文件的模块 head 也用此入口）。
func (store *storeEngine) commitModuleHead(key Key, mod storageModule, commitID string, payload any) error {
	return store.layout.Commit(layoutScope(key), mod, commitID, payload, time.Now().UTC())
}

// commitContentModule 整份替换型内容模块（system/checkpoint）写入：模块 head
// 信封即内容（rename 成功 = 发布；不配独立数据文件，规则 1 例外）。
func (store *storeEngine) commitContentModule(key Key, mod storageModule, payload any) error {
	return store.commitModuleHead(key, mod, modulePayloadCommitID(mod, payload), payload)
}

// modulePayloadCommitID 按模块 head payload 内容确定性推导凭据（S17/D13：
// 存储层不现造随机号，也不使用常量）。
func modulePayloadCommitID(mod storageModule, payload any) string {
	return storelayout.PayloadCommitID(mod, payload)
}

// readModuleHeadPayload 读取通用模块 head 并解码 payload；缺失时返回
// 零值 + fs.ErrNotExist。无锁入口：不持该模块锁的调用方用它。
func readModuleHeadPayload[T any](store *storeEngine, key Key, module storageModule) (T, error) {
	var zero T
	headFile, err := store.readModuleHeadFile(key, module)
	if err != nil {
		return zero, err
	}
	return decodeHeadPayload[T](headFile)
}

// readOptionalModuleHead 读一个**可选**模块 head：head 还没写过 = 这个模块还没有任何
// 事实，于是返回**零值 + nil**（"不存在"是状态，不是 IO 错误；见
// docs/arch/absent-state-reads.md）。
//
// 只给"缺失即空"这一档用；按显式 id 的查找读面（如 ReadNodeSession）不在这里——
// 调用方点名了一个应当存在的东西，"它不在"就是错误。
func readOptionalModuleHead[T any](store *storeEngine, key Key, module storageModule) (T, error) {
	payload, err := readModuleHeadPayload[T](store, key, module)
	if err != nil && errors.Is(err, os.ErrNotExist) {
		var zero T
		return zero, nil
	}
	return payload, err
}

// readModuleHeadPayloadLocked 是 readModuleHeadPayload 的持锁版本：调用方必须
// 已持该模块锁（自愈重建会因此在锁内发布）。
func readModuleHeadPayloadLocked[T any](store *storeEngine, key Key, module storageModule) (T, error) {
	var zero T
	headFile, err := store.readModuleHeadFileLocked(key, module)
	if err != nil {
		return zero, err
	}
	return decodeHeadPayload[T](headFile)
}

// deleteModule 删除模块 head 与对应数据目录（短窗口崩溃/审计模拟用；
// 数据通道由对应模块锁保护）。
func (store *storeEngine) deleteModule(key Key, module storageModule) error {
	if err := os.Remove(store.modulePath(key, module)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	switch module {
	case moduleMessage:
		return os.RemoveAll(store.messageDir(key))
	case moduleEvent:
		return os.RemoveAll(store.structuralEventDir(key))
	}
	return nil
}

// stackHead 的历史职责已迁出：条目内容落 session/{plan,task,goal}/
// {active,history}.jsonl，metadata/stack.json 只存水位，见 stack_channel.go。
