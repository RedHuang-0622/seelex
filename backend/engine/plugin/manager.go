package plugin

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"sync"

	"github.com/RedHuang-0622/seelex/backend/engine/skill"
)

type ToolBackend interface {
	DefinePlugin(name, description string, include, exclude []string) error
	UndefinePlugin(name string)
	ActivatePlugin(name string) error
	DeactivatePlugin()
	ActivePlugin() string
}

type MCPBackend interface {
	AttachMCPServer(ctx context.Context, name, transport, command string, args, env []string, url string) error
	DetachMCP(name string) error
}

type SkillBackend interface {
	PublishPluginSkills(pluginName string, skills []skill.Skill) error
	ClearPluginSkills(pluginName string)
	ActivatePluginSkills(pluginName string) error
	DeactivatePluginSkills() error
}

// Manager coordinates product plugin definitions with framework primitives.
type Manager struct {
	mu       sync.Mutex
	loader   *Loader
	tools    ToolBackend
	mcp      MCPBackend
	skills   SkillBackend
	plugins  map[string]Plugin
	current  string
	attached map[string][]string
	// curated 是本次启动从插件根读到的精选目录（来源读数的判定源）。零值 = 没读到
	// （自建根/用户树可以不带这份文件）⇒ 来源面一律留空，不编默认值。
	curated CuratedCatalog

	// activePrompt caches the hydrated Markdown body for at most the single active
	// plugin so idle sessiond processes do not retain inactive plugin bodies.
	activePromptName    string
	activePromptSize    int64
	activePromptModNano int64
	activePrompt        string
	activePromptLoaded  bool
}

func (m *Manager) clearActivePromptLocked() {
	m.activePromptName = ""
	m.activePromptSize = 0
	m.activePromptModNano = 0
	m.activePrompt = ""
	m.activePromptLoaded = false
}

func NewManager(loader *Loader, tools ToolBackend, mcp MCPBackend, skills SkillBackend) *Manager {
	return &Manager{
		loader: loader, tools: tools, mcp: mcp, skills: skills,
		plugins: make(map[string]Plugin), attached: make(map[string][]string),
	}
}

// SetCuratedCatalog 把本次启动读到的精选目录挂到 manager 上，供来源读数
// （SourceReading）使用。**不参与加载语义**：它只回答"这个插件是谁给的"，加载与否
// 仍只由 loader 的根链决定。目录缺席/损坏时传零值即可 —— 那时来源面留空，不编默认值。
func (m *Manager) SetCuratedCatalog(catalog CuratedCatalog) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.curated = catalog
}

// SourceReading 给出某个已加载插件「从哪来」的读数（机读 kind/url + 一行摘要）。
// 判定与文案全在 CuratedCatalog.ReadSource —— 本方法只取目录、不复制判定。
func (m *Manager) SourceReading(name string) (SourceReading, bool) {
	m.mu.Lock()
	catalog := m.curated
	m.mu.Unlock()
	return catalog.ReadSource(name)
}

func (m *Manager) Load() error {
	plugins, err := m.loader.LoadMetadataAll()
	if err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.plugins) != 0 {
		return fmt.Errorf("plugins already loaded")
	}

	loaded := make(map[string]Plugin, len(plugins))
	steps := make([]Step, 0, len(plugins)*2)
	for index := range plugins {
		p := plugins[index]
		steps = append(steps,
			Step{
				Name: fmt.Sprintf("define %q", p.Name),
				Do: func() error {
					return m.tools.DefinePlugin(p.Name, p.Description, p.Include, p.Exclude)
				},
				// 逆序回滚时清理该插件已发布的 skills 并撤销定义。
				Undo: func() error {
					m.skills.ClearPluginSkills(p.Name)
					m.tools.UndefinePlugin(p.Name)
					return nil
				},
			},
			Step{
				Name: fmt.Sprintf("publish skills %q", p.Name),
				Do:   func() error { return m.skills.PublishPluginSkills(p.Name, p.Skills) },
			},
		)
		loaded[p.Name] = p
	}
	if err := Transaction(steps...); err != nil {
		return err
	}
	m.plugins = loaded
	return nil
}

func (m *Manager) Activate(ctx context.Context, name string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	target, ok := m.plugins[name]
	if !ok {
		return fmt.Errorf("plugin %q not found", name)
	}
	if m.current == name {
		return nil
	}
	previous := m.plugins[m.current]

	// Runtime MCP names are plugin-qualified, so the target can be prepared
	// while the previous plugin remains fully usable. This gives rollback a
	// stable state instead of tearing down the old plugin first.
	// 目标 MCP 准备失败时不触及旧插件状态，直接返回。
	if err := m.attachLocked(ctx, target); err != nil {
		return err
	}
	err := Transaction(
		Step{
			Name: fmt.Sprintf("activate tools %q", name),
			Do:   func() error { return m.tools.ActivatePlugin(name) },
		},
		Step{
			Name: fmt.Sprintf("activate skills %q", name),
			Do:   func() error { return m.skills.ActivatePluginSkills(name) },
		},
		Step{
			Name: fmt.Sprintf("detach previous %q", m.current),
			Do:   func() error { return m.detachLocked(ctx, m.current) },
		},
	)
	if err != nil {
		cleanupErr := m.detachLocked(ctx, name)
		m.restoreToolPluginLocked(previous)
		return errors.Join(err, cleanupErr)
	}
	m.current = name
	m.clearActivePromptLocked()
	return nil
}

func (m *Manager) Deactivate(ctx context.Context) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	previous := m.plugins[m.current]
	// MCP 拆除失败时旧插件仍完整可用，直接返回。
	if err := m.detachLocked(ctx, m.current); err != nil {
		return err
	}
	err := Transaction(
		Step{
			Name: "deactivate tools",
			Do: func() error {
				m.tools.DeactivatePlugin()
				return nil
			},
		},
		Step{
			Name: "deactivate skills",
			Do:   func() error { return m.skills.DeactivatePluginSkills() },
		},
	)
	if err != nil {
		restoreErr := m.attachLocked(ctx, previous)
		m.restoreToolPluginLocked(previous)
		return errors.Join(err, restoreErr)
	}
	m.current = ""
	m.clearActivePromptLocked()
	return nil
}

func (m *Manager) Current() (Plugin, bool) {
	m.mu.Lock()
	p, ok := m.plugins[m.current]
	if !ok {
		m.mu.Unlock()
		return Plugin{}, false
	}
	if !p.promptLazy || p.Prompt != "" || p.FilePath == "" {
		m.mu.Unlock()
		return p, true
	}
	if m.activePromptLoaded &&
		m.activePromptName == p.Name &&
		m.activePromptSize == p.contentSize &&
		m.activePromptModNano == p.contentModTimeNano {
		p.Prompt = m.activePrompt
		p.promptLazy = false
		m.mu.Unlock()
		return p, true
	}
	name := p.Name
	filePath := p.FilePath
	size := p.contentSize
	modNano := p.contentModTimeNano
	m.mu.Unlock()

	prompt, err := readPluginPrompt(filePath)
	if err == nil {
		p.Prompt = prompt
		m.mu.Lock()
		if cur, exists := m.plugins[name]; exists &&
			m.current == name &&
			cur.contentSize == size &&
			cur.contentModTimeNano == modNano {
			m.activePromptName = name
			m.activePromptSize = size
			m.activePromptModNano = modNano
			m.activePrompt = prompt
			m.activePromptLoaded = true
		}
		m.mu.Unlock()
	}
	p.promptLazy = false
	return p, true
}

func (m *Manager) All() []Plugin {
	m.mu.Lock()
	defer m.mu.Unlock()
	result := make([]Plugin, 0, len(m.plugins))
	for _, p := range m.plugins {
		result = append(result, p)
	}
	sort.Slice(result, func(i, j int) bool { return result[i].Name < result[j].Name })
	return result
}

// ActivateFromCatalog 是"精选目录 → 运行时"的装配入口：先把 preset 解析成计划
// （`AssemblePreset` 对 pending 显式拒绝并点名来源），再复用既有事务路径 Activate。
// 拒绝发生在**任何副作用之前**：pending 不会先激活一半再报错。
//
// 全局单选（docs/2026-08-14-decoupling/05-plugin-dual-track-decision.md:71）仍是产品口径，
// 所以这里要求 preset 恰好解析出**一个**插件；多于一个说明目录被写成了"叠加"语义，
// 显式拒绝而不是悄悄只激活第一个。
func (m *Manager) ActivateFromCatalog(ctx context.Context, catalog CuratedCatalog, presetName string) error {
	if m == nil {
		return fmt.Errorf("装配被拒绝：manager 未配置")
	}
	m.mu.Lock()
	installed := make([]string, 0, len(m.plugins))
	for name := range m.plugins {
		installed = append(installed, name)
	}
	m.mu.Unlock()

	plan, err := catalog.AssemblePreset(presetName, installed)
	if err != nil {
		return err
	}
	if len(plan.Plugins) != 1 {
		return fmt.Errorf(
			"装配 preset %q 被拒绝：本产品仍是**全局单选**（docs/2026-08-14-decoupling/05-plugin-dual-track-decision.md:71），"+
				"preset 必须恰好切到一个插件，这里解析出 %v", presetName, plan.Plugins)
	}
	return m.Activate(ctx, plan.Plugins[0])
}

// ReloadReport 是一次 plugins_reload 的差异摘要（自迭代审计面）。
type ReloadReport struct {
	Added   []string `json:"added"`
	Removed []string `json:"removed"`
	Updated []string `json:"updated"`
	Active  string   `json:"active"`
	// CatalogRegistered 是本次**被登记进精选目录**的本机自建插件（发现 → 读回 → 落进
	// yaml 的回执面）。空 = 目录已与磁盘一致，没有需要补的簿记。
	CatalogRegistered []string `json:"catalog_registered,omitempty"`
}

// Reload 重新扫描磁盘插件目录并与当前状态 diff 后**事务式**应用：
//   - 新增 → DefinePlugin + PublishPluginSkills（不激活，保持现状语义）；
//   - 删除 → 若为 active 先 Deactivate，再 Undefine + ClearPluginSkills；
//   - 修改 → 若为 active：Deactivate → 替换 → 重新 Activate；否则直接替换；
//
// 任一步失败按快照回滚到上一个可用状态。
func (m *Manager) Reload(ctx context.Context) (ReloadReport, error) {
	if m == nil || m.loader == nil {
		return ReloadReport{}, fmt.Errorf("plugins_reload: loader is not configured")
	}
	next, err := m.loader.LoadMetadataAll()
	if err != nil {
		return ReloadReport{}, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.clearActivePromptLocked()

	previous := make(map[string]Plugin, len(m.plugins))
	for name, p := range m.plugins {
		previous[name] = p
	}
	previousCurrent := m.current
	previousAttached := make(map[string][]string, len(m.attached))
	for name, servers := range m.attached {
		previousAttached[name] = append([]string(nil), servers...)
	}

	nextMap := make(map[string]Plugin, len(next))
	for index := range next {
		nextMap[next[index].Name] = next[index]
	}
	diff := DiffState(m.plugins, nextMap)
	report := ReloadReport{
		Added: diff.Added, Removed: diff.Removed, Updated: diff.Updated,
	}
	rollback := func(cause error) (ReloadReport, error) {
		// best-effort 恢复快照：先拆当前态，再重建旧定义并恢复旧 active。
		if m.current != "" {
			_ = m.detachLocked(ctx, m.current)
			m.tools.DeactivatePlugin()
			_ = m.skills.DeactivatePluginSkills()
		}
		m.plugins = previous
		m.current = previousCurrent
		m.attached = previousAttached
		for name, p := range previous {
			_ = m.tools.DefinePlugin(name, p.Description, p.Include, p.Exclude)
			_ = m.skills.PublishPluginSkills(name, p.Skills)
		}
		if previousCurrent != "" {
			if p, ok := previous[previousCurrent]; ok {
				_ = m.attachLocked(ctx, p)
				_ = m.tools.ActivatePlugin(previousCurrent)
				_ = m.skills.ActivatePluginSkills(previousCurrent)
			}
		}
		return report, fmt.Errorf("plugins_reload: %w", cause)
	}

	// 1) 删除
	for _, name := range diff.Removed {
		if m.current == name {
			if err := m.detachLocked(ctx, name); err != nil {
				return rollback(err)
			}
			m.tools.DeactivatePlugin()
			_ = m.skills.DeactivatePluginSkills()
			m.current = ""
		}
		m.skills.ClearPluginSkills(name)
		m.tools.UndefinePlugin(name)
		delete(m.plugins, name)
		delete(m.attached, name)
	}

	// 2) 新增 / 修改（保持 next 的稳定顺序）
	updated := make(map[string]bool, len(diff.Updated))
	for _, name := range diff.Updated {
		updated[name] = true
	}
	for _, p := range next {
		_, existed := m.plugins[p.Name]
		if existed && !updated[p.Name] {
			continue
		}
		wasActive := m.current == p.Name
		if existed {
			if wasActive {
				if err := m.detachLocked(ctx, p.Name); err != nil {
					return rollback(err)
				}
				m.tools.DeactivatePlugin()
				_ = m.skills.DeactivatePluginSkills()
				m.current = ""
			}
			m.skills.ClearPluginSkills(p.Name)
			m.tools.UndefinePlugin(p.Name)
		}
		if err := m.tools.DefinePlugin(p.Name, p.Description, p.Include, p.Exclude); err != nil {
			return rollback(err)
		}
		if err := m.skills.PublishPluginSkills(p.Name, p.Skills); err != nil {
			return rollback(err)
		}
		m.plugins[p.Name] = p
		if wasActive {
			if err := m.attachLocked(ctx, p); err != nil {
				return rollback(err)
			}
			if err := m.tools.ActivatePlugin(p.Name); err != nil {
				return rollback(err)
			}
			if err := m.skills.ActivatePluginSkills(p.Name); err != nil {
				return rollback(err)
			}
			m.current = p.Name
		}
	}
	report.Active = m.current
	return report, nil
}

func (m *Manager) attachLocked(ctx context.Context, p Plugin) error {
	if p.Name == "" {
		return nil
	}
	attached := make([]string, 0, len(p.MCPServers))
	for _, server := range p.MCPServers {
		runtimeName := p.Name + "__" + server.Name
		if err := m.attachServerLocked(ctx, p, server); err != nil {
			var cleanupErr error
			for i := len(attached) - 1; i >= 0; i-- {
				cleanupErr = errors.Join(cleanupErr, m.mcp.DetachMCP(attached[i]))
			}
			return errors.Join(
				fmt.Errorf("plugin %q attach MCP %q: %w", p.Name, server.Name, err),
				cleanupErr,
			)
		}
		attached = append(attached, runtimeName)
	}
	m.attached[p.Name] = attached
	return nil
}

func (m *Manager) attachServerLocked(ctx context.Context, p Plugin, server MCPServer) error {
	runtimeName := p.Name + "__" + server.Name
	return m.mcp.AttachMCPServer(
		ctx, runtimeName, server.Transport, server.Command,
		server.Args, server.Env, server.URL,
	)
}

func (m *Manager) detachLocked(ctx context.Context, pluginName string) error {
	if pluginName == "" {
		return nil
	}
	names := m.attached[pluginName]
	detached := make([]string, 0, len(names))
	for i := len(names) - 1; i >= 0; i-- {
		if err := m.mcp.DetachMCP(names[i]); err != nil {
			var restoreErr error
			p := m.plugins[pluginName]
			for j := len(detached) - 1; j >= 0; j-- {
				server, ok := serverByRuntimeName(p, detached[j])
				if !ok {
					continue
				}
				restoreErr = errors.Join(restoreErr, m.attachServerLocked(ctx, p, server))
			}
			return errors.Join(
				fmt.Errorf("plugin %q detach MCP %q: %w", pluginName, names[i], err),
				restoreErr,
			)
		}
		detached = append(detached, names[i])
	}
	delete(m.attached, pluginName)
	return nil
}

func serverByRuntimeName(p Plugin, runtimeName string) (MCPServer, bool) {
	for _, server := range p.MCPServers {
		if p.Name+"__"+server.Name == runtimeName {
			return server, true
		}
	}
	return MCPServer{}, false
}

func (m *Manager) restoreToolPluginLocked(previous Plugin) {
	if previous.Name == "" {
		m.tools.DeactivatePlugin()
		_ = m.skills.DeactivatePluginSkills()
		return
	}
	_ = m.tools.ActivatePlugin(previous.Name)
	_ = m.skills.ActivatePluginSkills(previous.Name)
}
