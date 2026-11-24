package account

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"sync"

	"github.com/RedHuang-0622/Seele/accountpool"
	"github.com/RedHuang-0622/Seele/agent"
	"github.com/RedHuang-0622/Seele/types"

	"github.com/RedHuang-0622/seelex/contract/dto"
	"github.com/RedHuang-0622/seelex/internal/config"
	"github.com/RedHuang-0622/seelex/internal/model"
)

// Account 是账号路由摘要（GUI/快照消费）。
type Account struct {
	Name      string
	Provider  string
	Model     string
	Disabled  bool
	Role      string
	APIKeySet bool
	Fallback  bool
}

// Manager 收拢 Runtime 的账号路由状态：账号规格、限额、选中账号与 provider
// 过滤、P2C 池引用。自带锁，跨域协作经 Selector 闭包注入。
type Manager struct {
	mu             sync.RWMutex
	specs          map[string]model.AccountSpec
	limits         map[string]config.AccountLimits
	defaultID      string
	selectedID     string
	providerFilter string
	roleAccounts   map[model.AccountRole]string
	pool           *accountpool.P2CPool[agent.Completer]
	cooldown       *CooldownTracker
}

// NewManager 构造账号管理器。
func NewManager(specs []model.AccountSpec, limits map[string]config.AccountLimits, defaultID string, pool *accountpool.P2CPool[agent.Completer]) *Manager {
	m := &Manager{
		specs:        make(map[string]model.AccountSpec, len(specs)),
		limits:       limits,
		defaultID:    defaultID,
		roleAccounts: make(map[model.AccountRole]string),
		pool:         pool,
		cooldown:     NewCooldownTracker(),
	}
	for _, spec := range specs {
		m.specs[spec.Name] = spec
	}
	return m
}

// Cooldown 返回账号管理器持有的冷却追踪器（nil 安全）。
func (m *Manager) Cooldown() *CooldownTracker {
	if m == nil {
		return nil
	}
	return m.cooldown
}

// SetRoleAccount 固定某个账号角色优先使用的账号。账号必须存在且确实属于该角色；
// 空 account 清除固定，回到角色池选择。
func (m *Manager) SetRoleAccount(role model.AccountRole, account string) error {
	if m == nil {
		return fmt.Errorf("seelex: account manager is unavailable")
	}
	account = strings.TrimSpace(account)
	m.mu.Lock()
	defer m.mu.Unlock()
	if account == "" {
		delete(m.roleAccounts, role)
		return nil
	}
	spec, ok := m.specs[account]
	if !ok {
		return fmt.Errorf("seelex: account %q does not exist", account)
	}
	if spec.Role != role {
		return fmt.Errorf("seelex: account %q belongs to role %q, not %q", account, spec.Role, role)
	}
	m.roleAccounts[role] = account
	return nil
}

// Select 切换主链路选中账号（provider 过滤跟随账号规格）；未知账号返回 false。
func (m *Manager) Select(name string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	spec, ok := m.specs[name]
	if !ok {
		return false
	}
	m.selectedID = spec.Name
	m.providerFilter = spec.Provider
	return true
}

// Add 登记一个新账号的规格与预算（界面「手动添加账号」的热注册落点：账号档刚多了
// 一条，不重启也要能选中、能承流）。
//
// 三条判据：① 空名拒绝；② 重名**报错而不是覆盖**——覆盖会让"刚加的那条"悄悄替换掉
// 一条正在承流的账号；③ 不动选中项与默认账号：加账号不等于切账号。
func (m *Manager) Add(spec model.AccountSpec, limits config.AccountLimits) error {
	if m == nil {
		return fmt.Errorf("seelex: account manager is unavailable")
	}
	name := strings.TrimSpace(spec.Name)
	if name == "" {
		return fmt.Errorf("seelex: account name is empty")
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, exists := m.specs[name]; exists {
		return fmt.Errorf("seelex: account %q already exists", name)
	}
	spec.Name = name
	m.specs[name] = spec
	if m.limits == nil {
		m.limits = make(map[string]config.AccountLimits)
	}
	m.limits[name] = limits
	return nil
}

// Spec 返回一个账号规格的只读拷贝。
func (m *Manager) Spec(name string) (model.AccountSpec, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	spec, ok := m.specs[strings.TrimSpace(name)]
	return spec, ok
}

// Replace 原位替换一个账号规格与限额。名称是身份，角色不允许借编辑迁移；
// 选中账号的 provider 过滤随规格更新，账号列表仍然读同一个池条目。
func (m *Manager) Replace(spec model.AccountSpec, limits config.AccountLimits) error {
	if m == nil {
		return fmt.Errorf("seelex: account manager is unavailable")
	}
	name := strings.TrimSpace(spec.Name)
	m.mu.Lock()
	defer m.mu.Unlock()
	old, exists := m.specs[name]
	if !exists {
		return fmt.Errorf("seelex: account %q does not exist", name)
	}
	if old.Role != spec.Role {
		return fmt.Errorf("seelex: account %q cannot move from role %q to %q", name, old.Role, spec.Role)
	}
	spec.Name = name
	m.specs[name] = spec
	if m.limits == nil {
		m.limits = make(map[string]config.AccountLimits)
	}
	m.limits[name] = limits
	if m.selectedID == name {
		m.providerFilter = spec.Provider
	}
	m.cooldown.Clear(name)
	return nil
}

// Remove 移除账号管理器里的规格，并清掉所有指向它的选择与默认槽。
func (m *Manager) Remove(name string) error {
	if m == nil {
		return fmt.Errorf("seelex: account manager is unavailable")
	}
	name = strings.TrimSpace(name)
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, exists := m.specs[name]; !exists {
		return fmt.Errorf("seelex: account %q does not exist", name)
	}
	delete(m.specs, name)
	delete(m.limits, name)
	if m.selectedID == name {
		m.selectedID = ""
		m.providerFilter = ""
	}
	if m.defaultID == name {
		m.defaultID = ""
	}
	for role, account := range m.roleAccounts {
		if account == name {
			delete(m.roleAccounts, role)
		}
	}
	m.cooldown.Clear(name)
	return nil
}

// SetSelected 设置选中账号（不校验规格；plan 分支冻结路径用）。
func (m *Manager) SetSelected(name string) {
	m.mu.Lock()
	m.selectedID = name
	m.mu.Unlock()
}

// Selected 返回当前选中账号。
func (m *Manager) Selected() string {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.selectedID
}

// SetProvider 切换 provider 过滤；非空时清除固定账号，让 P2C 在过滤集内选择。
func (m *Manager) SetProvider(provider string) {
	m.mu.Lock()
	m.providerFilter = provider
	if provider != "" {
		m.selectedID = ""
	}
	m.mu.Unlock()
}

// Provider 返回当前 provider 过滤；未过滤时回退默认账号的 provider。
func (m *Manager) Provider() string {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if m.providerFilter != "" {
		return m.providerFilter
	}
	if spec, ok := m.specs[m.defaultID]; ok {
		return spec.Provider
	}
	return ""
}

// Accounts 返回账号池条目的路由摘要（按名称排序）。
func (m *Manager) Accounts() []Account {
	if m.pool == nil {
		return nil
	}
	m.mu.RLock()
	specs := make(map[string]model.AccountSpec, len(m.specs))
	for name, spec := range m.specs {
		specs[name] = spec
	}
	m.mu.RUnlock()
	entries := m.pool.Entries()
	result := make([]Account, 0, len(entries))
	for _, entry := range entries {
		spec := specs[entry.Snapshot.ID]
		role := spec.Role
		if role == "" {
			role = model.AccountRoleFromName(entry.Snapshot.ID)
		}
		result = append(result, Account{
			Name:      entry.Snapshot.ID,
			Provider:  entry.Snapshot.Metadata["provider"],
			Model:     entry.Snapshot.Metadata["model"],
			Disabled:  entry.Snapshot.Disabled,
			Role:      string(role),
			APIKeySet: spec.APIKey != "",
			Fallback:  spec.Fallback,
		})
	}
	sort.Slice(result, func(i, j int) bool { return result[i].Name < result[j].Name })
	return result
}

// Specs 返回账号规格列表（只读拷贝）。
func (m *Manager) Specs() []model.AccountSpec {
	m.mu.RLock()
	defer m.mu.RUnlock()
	specs := make([]model.AccountSpec, 0, len(m.specs))
	for _, spec := range m.specs {
		specs = append(specs, spec)
	}
	return specs
}

// Limits 返回当前账号（选中或默认）的限额；未知回退默认值。
func (m *Manager) Limits() config.AccountLimits {
	m.mu.RLock()
	accountID := m.selectedID
	if accountID == "" {
		accountID = m.defaultID
	}
	limits, ok := m.limits[accountID]
	m.mu.RUnlock()
	if ok {
		return limits
	}
	return config.AccountLimits{ContextWindow: config.DefaultContextWindow, MaxOutputTokens: config.DefaultMaxOutputTokens}
}

// LimitsFor 返回**指定账号**在账号档里自报的限额；未知账号回退默认值（与 Limits
// 同一口径，只是不跟"当前选中"走）。界面按账号显示窗口时需要它：逐账号读各自的
// 自报值，而不是拿当前账号的值顶替。
func (m *Manager) LimitsFor(name string) config.AccountLimits {
	m.mu.RLock()
	limits, ok := m.limits[name]
	m.mu.RUnlock()
	if ok {
		return limits
	}
	return config.AccountLimits{ContextWindow: config.DefaultContextWindow, MaxOutputTokens: config.DefaultMaxOutputTokens}
}

// Selector 返回主链路共享的账号选择器闭包：把请求条件转换为
// accountpool.AcquireRequest。P2C 池负责实际选择与租赁。
// 子代理请求（ctx 含 SceneScope）优先走节点账号解析：按角色 + branchID
// 走确定性 hash（ResolveForBranch 逻辑）。
func (m *Manager) Selector() func(ctx context.Context, messages []types.Message, tools []types.Tool) accountpool.AcquireRequest {
	return func(ctx context.Context, _ []types.Message, _ []types.Tool) accountpool.AcquireRequest {
		if scope := dto.SceneScopeFromContextOrEmpty(ctx); scope.SceneID != "" {
			return m.nodeRequest(scope)
		}
		m.mu.RLock()
		selected := m.selectedID
		provider := m.providerFilter
		agentAccount := m.roleAccounts[model.RoleAgent]
		m.mu.RUnlock()
		request := accountpool.AcquireRequest{}
		if selected != "" {
			request.AccountID = selected
		} else if agentAccount != "" {
			request.AccountID = agentAccount
		}
		filterProvider := ""
		if provider != "" && request.AccountID == "" {
			filterProvider = provider
			if request.Metadata == nil {
				request.Metadata = make(map[string]string)
			}
			request.Metadata["provider"] = provider
		}
		// 主链路角色约束（2026-10-09 口径）：主会话请求的角色是 agent——未固定
		// 账号时，负载只在 **agent 角色的账号**里做（P2C 在这个子集内选），不跨
		// 角色。仅在未固定账号（SetProvider 模式）时叠加 provider 过滤，避免固定
		// 账号失败时被旧 provider 锁死而无法回退到其他 provider 的健康 agent 账号。
		if predicate := m.mainChainRolePredicate(filterProvider); predicate != nil {
			request.Predicate = predicate
		}
		return m.applyCooldown(request)
	}
}

// applyCooldown 在仍有健康账号可用时，避开处于冷却期内的账号（若当前固定账号
// 在冷却中则取消固定，改由池在剩余健康账号中选取）。若所有候选均已冷却，则保留
// 原请求以便上层触发并输出明确的耗尽错误。
func (m *Manager) applyCooldown(request accountpool.AcquireRequest) accountpool.AcquireRequest {
	if m == nil || m.pool == nil || m.cooldown == nil {
		return request
	}
	cooling := m.cooldown.CoolingDownIDs()
	if len(cooling) == 0 {
		return request
	}
	hasHealthy := false
	for _, entry := range m.pool.Entries() {
		if entry.Snapshot.Disabled || cooling[entry.Snapshot.ID] {
			continue
		}
		if request.Predicate != nil && !request.Predicate(entry.Snapshot) {
			continue
		}
		if request.Metadata != nil && !matchesMetadata(entry.Snapshot.Metadata, request.Metadata) {
			continue
		}
		hasHealthy = true
		break
	}
	if !hasHealthy {
		return request
	}
	if request.AccountID != "" && cooling[request.AccountID] {
		request.AccountID = ""
	}
	prev := request.Predicate
	request.Predicate = func(snapshot accountpool.AccountSnapshot) bool {
		if cooling[snapshot.ID] {
			return false
		}
		return prev == nil || prev(snapshot)
	}
	return request
}

func matchesMetadata(actual, required map[string]string) bool {
	for k, v := range required {
		if actual[k] != v {
			return false
		}
	}
	return true
}

// mainChainRolePredicate 返回主链路（无 SceneScope）的角色约束谓词：只允许
// agent 角色的账号（有 provider 过滤时再叠加 provider 维度）。没有可用候选时
// 返回 nil（不约束），调用方保持原语义。
func (m *Manager) mainChainRolePredicate(provider string) func(accountpool.AccountSnapshot) bool {
	ids := make(map[string]bool)
	for _, entry := range ForRole(m.pool, model.RoleAgent) {
		if provider != "" && entry.Snapshot.Metadata["provider"] != provider {
			continue
		}
		ids[entry.Snapshot.ID] = true
	}
	if len(ids) == 0 {
		return nil
	}
	return func(snapshot accountpool.AccountSnapshot) bool {
		return ids[snapshot.ID]
	}
}

// nodeRequest 按节点作用域解析账号租赁请求：binding 显式 AccountID 直接
// pin；否则按 role + planID:branchID 确定性 hash 选择。
func (m *Manager) nodeRequest(scope dto.SceneScope) accountpool.AcquireRequest {
	request := accountpool.AcquireRequest{}
	m.mu.RLock()
	pinned := m.roleAccounts[scope.Role]
	m.mu.RUnlock()
	if pinned != "" {
		request.AccountID = pinned
		return m.applyCooldown(request)
	}
	if scope.BranchID == "" {
		// 无显式 branch 钉扎（fork 双子代理/plan 默认）：按角色选当前仍有
		// 并发余量的账号，让并发节点分散到空闲槽而不是确定性哈希撞车排队。
		if accountID, ok := leastBusyForRole(m.pool, scope.Role); ok {
			request.AccountID = accountID
		}
		return m.applyCooldown(request)
	}
	// 分支保留确定性哈希：同分支同 seed 恒等，维持前缀缓存。
	accountID, err := ResolveForBranch(m.pool, scope.Role, ":"+scope.BranchID)
	if err == nil {
		request.AccountID = accountID
	}
	return m.applyCooldown(request)
}
