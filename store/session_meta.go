package store

import (
	"encoding/json"
	"sync"
)

// SessionDisplayMeta 是项目级会话元数据（置顶、别名、手动排序位），外加**会话级
// 用户设置**（主会话权限模式 PermissionProfile 与「允许操作电脑」开关
// PermissionAllowDesktop）。它们属于"用户怎么看这个会话 / 用户给这个会话选了什么"，
// 不是执行事实，因此不进 SessionRecord（Record 会被回合结束的整体重建覆盖），而是
// 落在项目级 blob 里。
//
// 展示字段与会话级设置共用一份 blob（一次读拿到一个项目的全部条目），但**写入面
// 分开**：Set 只替换展示字段、SetPermissionProfile / SetPermissionAllowDesktop 只写
// 各自的设置，互不覆盖——否则"取消置顶"会顺手抹掉用户的权限模式。
type SessionDisplayMeta struct {
	Pinned    bool   `json:"pinned,omitempty"`
	Alias     string `json:"alias,omitempty"`
	SortOrder int    `json:"sort_order,omitempty"`
	// PermissionProfile 是主会话在本会话的权限模式（dto.PermissionProfile* 的四值；
	// 空 = 该会话从未选择 → 运行时回退进程默认模式）。它是用户选择，跨重启必须记住。
	PermissionProfile string `json:"permission_profile,omitempty"`
	// PermissionAllowDesktop 是「允许操作电脑」收窄开关（按会话持久化，默认 false）。
	// 它不是第五个模式：关掉时宿主在 Judge 之外拒绝 Desktop 效果的调用。
	PermissionAllowDesktop bool `json:"permission_allow_desktop,omitempty"`
	// PermissionAllowNet 是「允许联网」开关（按会话持久化，默认 false）。它不是第五个
	// 模式：只决定 workspace_write 档的沙箱效果表是否含 Net（上游唯一效果表）。
	PermissionAllowNet bool `json:"permission_allow_net,omitempty"`
	// legacy: 仅读时映射。PermissionTier 是旧持久化键（manual/edit/auto/full），
	// 只在"会话里只有它、没有 permission_profile"时被读成模式；写入侧一律只写
	// PermissionProfile，并在写入时清空本字段（不产生第二份状态）。
	PermissionTier string `json:"permission_tier,omitempty"`
}

// Empty 报告元数据是否已无信息量（调用方据此删除条目而不是写零值）。
func (meta SessionDisplayMeta) Empty() bool {
	return !meta.Pinned && meta.Alias == "" && meta.SortOrder == 0 &&
		meta.PermissionProfile == "" && !meta.PermissionAllowDesktop &&
		!meta.PermissionAllowNet && meta.PermissionTier == ""
}

// sessionMetaKey 是项目级元数据 blob 借用的伪会话键。JSON/SQLite 后端按
// (project, session) 键存 state 通道，且目录枚举只认有 manifest 的会话目录，
// 因此这个键不会作为会话出现在目录里（不造幽灵会话）。
const sessionMetaKey = "seelex:project:session-meta"

// SessionMetaStore 读写项目级会话展示元数据 blob。
//
// 一个项目一份 blob：读一次即拿到该项目所有会话的元数据（目录富化只需一次读），
// 写是读-改-写，因此进程内用 mu 串行化（桌面单进程即足够，跨进程写竞争不在
// 当前形态范围内）。
type SessionMetaStore struct {
	router *Router
	mu     sync.Mutex
}

// NewSessionMetaStore 构造项目级元数据存储；router 为 nil 时读写退化为空操作。
func NewSessionMetaStore(router *Router) *SessionMetaStore {
	return &SessionMetaStore{router: router}
}

// Meta 返回指定项目下 sessionID → 元数据 的映射（无记录时返回空映射）。
func (store *SessionMetaStore) Meta(projectID string) (map[string]SessionDisplayMeta, error) {
	result := map[string]SessionDisplayMeta{}
	if store == nil || store.router == nil {
		return result, nil
	}
	store.mu.Lock()
	defer store.mu.Unlock()
	return store.load(projectID)
}

// Set 写入/清除单个会话的**展示**元数据（置顶/别名/排序位），返回更新后的整个项目
// 映射。meta 的三项展示字段为零值即清除这三项；条目是否整条删除取决于合并后的结果
// （会话级设置字段由 SetPermissionProfile / SetPermissionAllowDesktop 单独维护，
// 本方法不触碰——否则"取消置顶"会顺手把用户的权限模式抹掉）。
func (store *SessionMetaStore) Set(projectID, sessionID string, meta SessionDisplayMeta) (map[string]SessionDisplayMeta, error) {
	if store == nil || store.router == nil {
		return map[string]SessionDisplayMeta{}, nil
	}
	store.mu.Lock()
	defer store.mu.Unlock()

	current, err := store.load(projectID)
	if err != nil {
		return nil, err
	}
	merged := current[sessionID]
	merged.Pinned, merged.Alias, merged.SortOrder = meta.Pinned, meta.Alias, meta.SortOrder
	if merged.Empty() || sessionID == "" {
		delete(current, sessionID)
	} else {
		current[sessionID] = merged
	}
	payload, err := json.Marshal(current)
	if err != nil {
		return nil, err
	}
	if err := store.router.SaveSessionDisplayMetaWorkspace(projectID, payload); err != nil {
		return nil, err
	}
	return current, nil
}

// SetPermissionProfile 写入单个会话的**权限模式**（会话级用户设置；不影响置顶/
// 别名/排序位与桌面开关），返回写入后的该会话条目。profile 为空即清除模式选择。
//
// 写入即迁移：同一次写入清空旧的 legacy `permission_tier` 字段——会话一旦被写，
// 就只有模式这一份状态，不会出现"模式与旧档位各留一个值"的第二事实源。
func (store *SessionMetaStore) SetPermissionProfile(projectID, sessionID, profile string) (SessionDisplayMeta, error) {
	if store == nil || store.router == nil || sessionID == "" {
		return SessionDisplayMeta{}, nil
	}
	store.mu.Lock()
	defer store.mu.Unlock()

	current, err := store.load(projectID)
	if err != nil {
		return SessionDisplayMeta{}, err
	}
	entry := current[sessionID]
	entry.PermissionProfile = profile
	entry.PermissionTier = ""
	if entry.Empty() {
		delete(current, sessionID)
		entry = SessionDisplayMeta{}
	} else {
		current[sessionID] = entry
	}
	payload, err := json.Marshal(current)
	if err != nil {
		return SessionDisplayMeta{}, err
	}
	if err := store.router.SaveSessionDisplayMetaWorkspace(projectID, payload); err != nil {
		return SessionDisplayMeta{}, err
	}
	return entry, nil
}

// SetPermissionAllowDesktop 写入单个会话的「允许操作电脑」开关（不影响模式与展示
// 字段），返回写入后的该会话条目。
func (store *SessionMetaStore) SetPermissionAllowDesktop(projectID, sessionID string, allow bool) (SessionDisplayMeta, error) {
	if store == nil || store.router == nil || sessionID == "" {
		return SessionDisplayMeta{}, nil
	}
	store.mu.Lock()
	defer store.mu.Unlock()

	current, err := store.load(projectID)
	if err != nil {
		return SessionDisplayMeta{}, err
	}
	entry := current[sessionID]
	entry.PermissionAllowDesktop = allow
	if entry.Empty() {
		delete(current, sessionID)
		entry = SessionDisplayMeta{}
	} else {
		current[sessionID] = entry
	}
	payload, err := json.Marshal(current)
	if err != nil {
		return SessionDisplayMeta{}, err
	}
	if err := store.router.SaveSessionDisplayMetaWorkspace(projectID, payload); err != nil {
		return SessionDisplayMeta{}, err
	}
	return entry, nil
}

// MigrateSession 把单个会话在 fromProjectID（通常是未关联 ""）中的展示元数据与
// 会话级设置迁移到 toProjectID，并从 fromProjectID 移除该条目（先写目标再删源，
// 写目标失败时不删源；目标已有非零字段时不覆盖）。返回是否发生实际迁移。
func (store *SessionMetaStore) MigrateSession(fromProjectID, toProjectID, sessionID string) (bool, error) {
	if store == nil || store.router == nil || sessionID == "" || fromProjectID == toProjectID {
		return false, nil
	}
	store.mu.Lock()
	defer store.mu.Unlock()

	fromMap, err := store.load(fromProjectID)
	if err != nil {
		return false, err
	}
	entry, ok := fromMap[sessionID]
	if !ok || entry.Empty() {
		return false, nil
	}

	toMap, err := store.load(toProjectID)
	if err != nil {
		return false, err
	}
	merged := mergeSessionDisplayMeta(toMap[sessionID], entry)
	if !merged.Empty() {
		toMap[sessionID] = merged
		toPayload, err := json.Marshal(toMap)
		if err != nil {
			return false, err
		}
		if err := store.router.SaveSessionDisplayMetaWorkspace(toProjectID, toPayload); err != nil {
			return false, err
		}
	}

	delete(fromMap, sessionID)
	fromPayload, err := json.Marshal(fromMap)
	if err != nil {
		return false, err
	}
	if err := store.router.SaveSessionDisplayMetaWorkspace(fromProjectID, fromPayload); err != nil {
		return false, err
	}
	return true, nil
}

func mergeSessionDisplayMeta(target, source SessionDisplayMeta) SessionDisplayMeta {
	if !target.Pinned && source.Pinned {
		target.Pinned = true
	}
	if target.Alias == "" && source.Alias != "" {
		target.Alias = source.Alias
	}
	if target.SortOrder == 0 && source.SortOrder != 0 {
		target.SortOrder = source.SortOrder
	}
	if target.PermissionProfile == "" && source.PermissionProfile != "" {
		target.PermissionProfile = source.PermissionProfile
		target.PermissionTier = ""
	}
	if !target.PermissionAllowDesktop && source.PermissionAllowDesktop {
		target.PermissionAllowDesktop = true
	}
	if !target.PermissionAllowNet && source.PermissionAllowNet {
		target.PermissionAllowNet = true
	}
	if target.PermissionProfile == "" && target.PermissionTier == "" && source.PermissionTier != "" {
		target.PermissionTier = source.PermissionTier
	}
	return target
}

// PermissionProfile 读取单个会话的权限模式（空 = 从未选择，运行时回退进程默认）。
//
// 读时兼容：会话里只有旧 `permission_tier` 时原样返回旧值，由消费方
// （kernel/limit/profile 注入的映射函数）折算成模式——存储层不做值翻译，避免把
// 唯一映射实现复制成第二份。
func (store *SessionMetaStore) PermissionProfile(projectID, sessionID string) (string, error) {
	metas, err := store.Meta(projectID)
	if err != nil {
		return "", err
	}
	entry := metas[sessionID]
	if entry.PermissionProfile != "" {
		return entry.PermissionProfile, nil
	}
	return entry.PermissionTier, nil
}

// SetPermissionAllowNet 写入单个会话的「允许联网」开关（不影响模式、桌面开关与
// 展示字段），返回写入后的该会话条目。
func (store *SessionMetaStore) SetPermissionAllowNet(projectID, sessionID string, allow bool) (SessionDisplayMeta, error) {
	if store == nil || store.router == nil || sessionID == "" {
		return SessionDisplayMeta{}, nil
	}
	store.mu.Lock()
	defer store.mu.Unlock()

	current, err := store.load(projectID)
	if err != nil {
		return SessionDisplayMeta{}, err
	}
	entry := current[sessionID]
	entry.PermissionAllowNet = allow
	if entry.Empty() {
		delete(current, sessionID)
		entry = SessionDisplayMeta{}
	} else {
		current[sessionID] = entry
	}
	payload, err := json.Marshal(current)
	if err != nil {
		return SessionDisplayMeta{}, err
	}
	if err := store.router.SaveSessionDisplayMetaWorkspace(projectID, payload); err != nil {
		return SessionDisplayMeta{}, err
	}
	return entry, nil
}

// PermissionAllowDesktop 读取单个会话的「允许操作电脑」开关（缺省 false）。
func (store *SessionMetaStore) PermissionAllowDesktop(projectID, sessionID string) (bool, error) {
	metas, err := store.Meta(projectID)
	if err != nil {
		return false, err
	}
	return metas[sessionID].PermissionAllowDesktop, nil
}

// PermissionAllowNet 读取单个会话的「允许联网」开关（缺省 false）。
func (store *SessionMetaStore) PermissionAllowNet(projectID, sessionID string) (bool, error) {
	metas, err := store.Meta(projectID)
	if err != nil {
		return false, err
	}
	return metas[sessionID].PermissionAllowNet, nil
}

// load 读取 blob；调用方持有 mu。缺键/反序列化失败都按"无元数据"处理：展示
// 元数据缺失只影响排序与标题，不得让目录整体失败。
func (store *SessionMetaStore) load(projectID string) (map[string]SessionDisplayMeta, error) {
	result := map[string]SessionDisplayMeta{}
	payload, err := store.router.LoadSessionDisplayMetaWorkspace(projectID)
	if err != nil || len(payload) == 0 {
		return result, nil
	}
	if err := json.Unmarshal(payload, &result); err != nil {
		return map[string]SessionDisplayMeta{}, nil
	}
	if result == nil {
		result = map[string]SessionDisplayMeta{}
	}
	return result, nil
}
