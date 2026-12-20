// Package skill loads and manages Seelex directory-based skills.
package skill

import (
	"fmt"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"

	model "github.com/RedHuang-0622/seelex/contract/protocol"
)

var emptySkillSlice = []Skill{}

// Skill is a prompt package rooted at a directory containing SKILL.md.
type Skill struct {
	Name           string `json:"name"`
	Description    string `json:"description"`
	WhenToUse      string `json:"when_to_use,omitempty"`
	Prompt         string `json:"prompt"`
	FilePath       string `json:"file_path"`
	RootDir        string `json:"root_dir"`
	LegacyFlatFile bool   `json:"legacy_flat_file,omitempty"`

	// promptLazy marks a metadata-only catalog entry whose Markdown body should
	// be read on demand from FilePath when activated or fetched via Get.
	promptLazy bool
	// contentSize and contentModTimeNano capture the file stat seen at load time
	// so reflect.DeepEqual (e.g. plugin.DiffState on reload) detects body-only edits.
	contentSize        int64
	contentModTimeNano int64
}

// LoadPrompt returns the skill's Markdown prompt, loading it on demand from
// FilePath when the Skill was populated via metadata-only catalog loading.
func (s Skill) LoadPrompt() (string, error) {
	if !s.promptLazy || s.Prompt != "" || s.FilePath == "" {
		return s.Prompt, nil
	}
	return readSkillPrompt(s.FilePath)
}

// ToInfo projects the skill into the protocol DTO (single field-mapping point
// shared by sessionadapter.AdaptSkill and assemble.skillInfosOf).
func (s Skill) ToInfo() model.SkillInfo {
	info := model.SkillInfo{
		Name:        s.Name,
		Description: s.Description,
		WhenToUse:   s.WhenToUse,
		Prompt:      s.Prompt,
	}
	if s.FilePath != "" || s.RootDir != "" {
		info.Address = &model.SkillAddress{SkillFile: s.FilePath, RootDir: s.RootDir}
	}
	return info
}

// ResourcePath resolves a skill-relative resource without allowing root escape.
func (s Skill) ResourcePath(relative string) (string, error) {
	if s.RootDir == "" {
		return "", fmt.Errorf("skill %q has no root directory", s.Name)
	}
	if filepath.IsAbs(relative) {
		return "", fmt.Errorf("skill resource path must be relative")
	}
	root, err := filepath.Abs(s.RootDir)
	if err != nil {
		return "", fmt.Errorf("skill resource root: %w", err)
	}
	target, err := filepath.Abs(filepath.Join(root, filepath.Clean(relative)))
	if err != nil {
		return "", fmt.Errorf("skill resource path: %w", err)
	}
	rel, err := filepath.Rel(root, target)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("skill resource escapes root")
	}
	return target, nil
}

// Registry combines global skills with the currently active plugin skills.
type Registry struct {
	mu           sync.RWMutex
	manual       map[string]Skill
	loaded       map[string]Skill
	loaders      []*Loader
	pluginSkills map[string]map[string]Skill
	activePlugin string
	snapshot     atomic.Pointer[[]Skill]
}

func NewRegistry() *Registry {
	return &Registry{
		manual:       make(map[string]Skill),
		loaded:       make(map[string]Skill),
		pluginSkills: make(map[string]map[string]Skill),
	}
}

func (r *Registry) rebuildAllLocked() {
	var next []Skill
	if r.activePlugin != "" {
		next = sortedSkills(r.pluginSkills[r.activePlugin])
	} else {
		merged := make(map[string]Skill, len(r.loaded)+len(r.manual))
		for name, s := range r.loaded {
			merged[name] = s
		}
		for name, s := range r.manual {
			merged[name] = s
		}
		next = sortedSkills(merged)
	}
	if len(next) == 0 {
		r.snapshot.Store(&emptySkillSlice)
		return
	}
	// Pin capacity to length so accidental append by a caller cannot alias the snapshot.
	next = next[:len(next):len(next)]
	r.snapshot.Store(&next)
}

func (r *Registry) Register(s Skill) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.manual[s.Name] = s
	r.rebuildAllLocked()
}

func (r *Registry) Remove(name string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.manual, name)
	delete(r.loaded, name)
	r.rebuildAllLocked()
}

func (r *Registry) Get(name string) (Skill, bool) {
	r.mu.RLock()
	var s Skill
	var ok bool
	if r.activePlugin != "" {
		s, ok = r.pluginSkills[r.activePlugin][name]
	} else if m, exists := r.manual[name]; exists {
		s, ok = m, true
	} else {
		s, ok = r.loaded[name]
	}
	r.mu.RUnlock()
	if !ok {
		return Skill{}, false
	}
	return hydrateSkill(s), true
}

// hydrateSkill loads a lazily-loaded prompt body once for callers that need the
// full skill (activation / Get). Catalog-only callers use PluginSkillsFor without
// hydration so prompt files are not read until needed.
func hydrateSkill(s Skill) Skill {
	if s.promptLazy && s.Prompt == "" && s.FilePath != "" {
		if prompt, err := readSkillPrompt(s.FilePath); err == nil {
			s.Prompt = prompt
		}
		s.promptLazy = false
	}
	return s
}

// VisibleSkillsFor 是「角色装配范围 → 技能表」的唯一判据：
//   - plugins 非空：只返回这些已装配插件的技能并集（PluginSkillsFor，不读全局
//     activePlugin），同名技能按 plugins 顺序先到先得；
//   - plugins 为空：回退到 activePlugin 视图（All），保持主代理/未装配宿主既有行为。
//
// 系统提示词目录（TeammateSkillCatalog）、skill_activate 候选/未知提示与角色范围
// 激活共用本方法，不各自判断 activePlugin 与装配集合的优先级。
func (r *Registry) VisibleSkillsFor(plugins []string) []Skill {
	if r == nil {
		return nil
	}
	if len(plugins) == 0 {
		return r.All()
	}
	return r.PluginSkillsFor(plugins)
}

// GetForAssembly 在 VisibleSkillsFor 的范围内按名查技能，并像 Get 一样补全懒加载
// 正文。角色装配集合非空时绝不回退到 activePlugin（防越界激活装配外技能）。
func (r *Registry) GetForAssembly(plugins []string, name string) (Skill, bool) {
	if r == nil {
		return Skill{}, false
	}
	if len(plugins) == 0 {
		return r.Get(name)
	}
	for _, item := range r.VisibleSkillsFor(plugins) {
		if item.Name == name {
			return hydrateSkill(item), true
		}
	}
	return Skill{}, false
}

// All returns a pre-sorted, read-only snapshot of all currently visible skills.
// Callers must not mutate the returned slice in place.
func (r *Registry) All() []Skill {
	if p := r.snapshot.Load(); p != nil {
		return *p
	}
	return emptySkillSlice
}

func (r *Registry) AddLoader(loader *Loader) error {
	skills, err := loader.LoadMetadataAll()
	if err != nil {
		return err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.loaders = append(r.loaders, loader)
	for _, s := range skills {
		r.loaded[s.Name] = s
	}
	r.rebuildAllLocked()
	return nil
}

func (r *Registry) Reload() error {
	r.mu.RLock()
	loaders := append([]*Loader(nil), r.loaders...)
	r.mu.RUnlock()

	loaded := make(map[string]Skill)
	for _, loader := range loaders {
		skills, err := loader.LoadMetadataAll()
		if err != nil {
			return err
		}
		for _, s := range skills {
			if _, exists := loaded[s.Name]; !exists {
				loaded[s.Name] = s
			}
		}
	}
	r.mu.Lock()
	r.loaded = loaded
	r.rebuildAllLocked()
	r.mu.Unlock()
	return nil
}

func (r *Registry) SetPluginSkills(pluginName string, skills []Skill) {
	mapped := make(map[string]Skill, len(skills))
	for _, s := range skills {
		mapped[s.Name] = s
	}
	r.mu.Lock()
	r.pluginSkills[pluginName] = mapped
	if r.activePlugin == pluginName {
		r.rebuildAllLocked()
	}
	r.mu.Unlock()
}

func (r *Registry) ClearPluginSkills(pluginName string) {
	r.mu.Lock()
	delete(r.pluginSkills, pluginName)
	if r.activePlugin == pluginName {
		r.activePlugin = ""
		r.rebuildAllLocked()
	}
	r.mu.Unlock()
}

func (r *Registry) ActivatePlugin(pluginName string) {
	r.mu.Lock()
	r.activePlugin = pluginName
	r.rebuildAllLocked()
	r.mu.Unlock()
}

func (r *Registry) ActivatePluginSkills(pluginName string) error {
	r.ActivatePlugin(pluginName)
	return nil
}

func (r *Registry) DeactivatePlugin() {
	r.mu.Lock()
	r.activePlugin = ""
	r.rebuildAllLocked()
	r.mu.Unlock()
}

func (r *Registry) DeactivatePluginSkills() error {
	r.DeactivatePlugin()
	return nil
}

func (r *Registry) PublishPluginSkills(pluginName string, skills []Skill) error {
	r.SetPluginSkills(pluginName, skills)
	return nil
}

func (r *Registry) Count() int {
	if p := r.snapshot.Load(); p != nil {
		return len(*p)
	}
	return 0
}

// PluginSkillsFor 返回**指定插件集合**的技能（按 name 排序；未发布的插件名跳过，
// 同名技能按入参顺序先到先得）。
//
// 只读投影：它既不读也不改 activePlugin，Get/All 的既有掩蔽语义（有激活插件时只
// 返回该插件的技能）逐字不变——这条是给"按会话装配"的员工面用的**侧路**（一个
// teammate 装配了哪几个插件，就见哪几份技能目录），不是第二个全局激活态。
// 全局单选（switch_plugin）那条路仍然只有 root 一个写入者。
func (r *Registry) PluginSkillsFor(names []string) []Skill {
	if r == nil || len(names) == 0 {
		return nil
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	merged := make(map[string]Skill)
	for _, raw := range names {
		for name, s := range r.pluginSkills[strings.TrimSpace(raw)] {
			if _, exists := merged[name]; !exists {
				merged[name] = s
			}
		}
	}
	return sortedSkills(merged)
}

func sortedSkills(skills map[string]Skill) []Skill {
	result := make([]Skill, 0, len(skills))
	for _, s := range skills {
		result = append(result, s)
	}
	sort.Slice(result, func(i, j int) bool { return result[i].Name < result[j].Name })
	return result
}
