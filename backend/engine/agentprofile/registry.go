package agentprofile

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"

	"github.com/RedHuang-0622/seelex/contract/dto"
	contractport "github.com/RedHuang-0622/seelex/contract/port"
)

var _ contractport.AgentProfileCatalog = (*Registry)(nil)

var (
	ErrProfileNotFound        = errors.New("agentprofile: profile not found")
	ErrProfileDuplicate       = errors.New("agentprofile: profile id already exists")
	ErrProfileNotDispatchable = errors.New("agentprofile: main profile cannot be dispatched as subagent")
	ErrBuiltinImmutable       = errors.New("agentprofile: builtin profile cannot be deleted")
)

// Registry manages builtin, user, and project Agent Profiles with precedence
// project > user > builtin and returns immutable snapshots.
type Registry struct {
	builtinDir string
	userDir    string
	projectDir string

	mu       sync.RWMutex
	profiles map[string]dto.AgentProfile
}

// NewRegistry loads profiles from builtinDir, userDir, and projectDir in
// ascending precedence (project > user > builtin).
func NewRegistry(builtinDir, userDir, projectDir string) (*Registry, error) {
	r := &Registry{
		builtinDir: builtinDir,
		userDir:    userDir,
		projectDir: projectDir,
		profiles:   make(map[string]dto.AgentProfile),
	}
	if err := r.Reload(); err != nil {
		return nil, err
	}
	return r, nil
}

// Reload rescans all three tiers and atomically replaces the snapshot map.
func (r *Registry) Reload() error {
	next := make(map[string]dto.AgentProfile)
	tiers := []struct {
		dir    string
		origin string
	}{
		{r.builtinDir, OriginBuiltin},
		{r.userDir, OriginUser},
		{r.projectDir, OriginUser},
	}
	for _, tier := range tiers {
		items, err := LoadDir(tier.dir, tier.origin)
		if err != nil {
			return err
		}
		for _, item := range items {
			next[item.ID] = item
		}
	}
	r.mu.Lock()
	r.profiles = next
	r.mu.Unlock()
	return nil
}

// List returns all profiles sorted by ID.
func (r *Registry) List() []dto.AgentProfile {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]dto.AgentProfile, 0, len(r.profiles))
	for _, p := range r.profiles {
		out = append(out, cloneProfile(p))
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// Get returns a single profile snapshot by ID.
func (r *Registry) Get(id string) (dto.AgentProfile, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	p, ok := r.profiles[strings.TrimSpace(id)]
	if !ok {
		return dto.AgentProfile{}, false
	}
	return cloneProfile(p), true
}

// ResolveForDispatch resolves a dispatchable subagent profile snapshot.
// Main profiles are explicitly rejected.
func (r *Registry) ResolveForDispatch(id string) (dto.AgentProfile, error) {
	p, ok := r.Get(id)
	if !ok {
		return dto.AgentProfile{}, fmt.Errorf("%w: %q", ErrProfileNotFound, id)
	}
	if p.Kind == KindMain {
		return dto.AgentProfile{}, fmt.Errorf("%w: %q", ErrProfileNotDispatchable, id)
	}
	return p, nil
}

// ResolveDispatchInput 解析**派发侧的 profile 串**（档案里的 Launch.Profile /
// spec 的 role_name）：先按 id 解析——那是唯一正确写法；认不出再按**显示名**找一次。
//
// 为什么留后一条：2026-12 之前 hub 把 resolved.Name（显示名）写进了子会话 spec 与
// 溯源，老会话档案里存的就是 "Backend Coding" 这种串。用户裁决是「role 一律写 id，
// 显示名只在前端翻译」，但老档案不迁移：按名字找回同一个 profile 就能把旧子会话
// 照常拉起来，并在它下一次启动时把档案改写成 id（自愈）。
//
// 同名多个 profile 时**不猜**（宁可按 id 找不到的显式失败，也不要把子代理派成
// 另一个工种）：回原错误。
func (r *Registry) ResolveDispatchInput(raw string) (dto.AgentProfile, error) {
	p, err := r.ResolveForDispatch(raw)
	if err == nil {
		return p, nil
	}
	if !errors.Is(err, ErrProfileNotFound) {
		return dto.AgentProfile{}, err
	}
	want := strings.TrimSpace(raw)
	if want == "" {
		return dto.AgentProfile{}, err
	}
	var matched []dto.AgentProfile
	for _, item := range r.List() {
		if item.Kind == KindMain {
			continue
		}
		if strings.EqualFold(strings.TrimSpace(item.Name), want) {
			matched = append(matched, item)
		}
	}
	if len(matched) != 1 {
		return dto.AgentProfile{}, err
	}
	return r.ResolveForDispatch(matched[0].ID)
}

// MainAgentOverlay returns the standing prompt overlay from the main-agent profile,
// or empty string if no main-agent profile is registered.
func MainAgentOverlay(r *Registry) string {
	if r == nil {
		return ""
	}
	p, ok := r.Get("main-agent")
	if !ok {
		return ""
	}
	return strings.TrimSpace(p.SystemPrompt)
}

// Save upserts a user profile: updates if the ID already exists, otherwise creates it.
func (r *Registry) Save(p dto.AgentProfile) (dto.AgentProfile, error) {
	id := strings.TrimSpace(p.ID)
	if id == "" {
		return dto.AgentProfile{}, errors.New("agentprofile: id is required")
	}
	if _, exists := r.Get(id); exists {
		return r.Update(p)
	}
	return r.Create(p)
}

// Create writes a new user profile (rejects duplicate IDs).
func (r *Registry) Create(p dto.AgentProfile) (dto.AgentProfile, error) {
	p.ID = strings.TrimSpace(p.ID)
	if p.ID == "" {
		return dto.AgentProfile{}, errors.New("agentprofile: id is required")
	}
	if p.Kind == "" {
		p.Kind = KindSubagent
	}
	if p.Kind != KindMain && p.Kind != KindSubagent {
		return dto.AgentProfile{}, fmt.Errorf("agentprofile: invalid kind %q", p.Kind)
	}
	p.Origin = OriginUser
	p.PromptHash = ComputeHash(p)

	r.mu.Lock()
	defer r.mu.Unlock()
	if _, exists := r.profiles[p.ID]; exists {
		return dto.AgentProfile{}, fmt.Errorf("%w: %q", ErrProfileDuplicate, p.ID)
	}
	if err := r.persistLocked(p); err != nil {
		return dto.AgentProfile{}, err
	}
	r.profiles[p.ID] = cloneProfile(p)
	return cloneProfile(p), nil
}

// Update updates an existing profile (persisting user override when modifying builtin).
func (r *Registry) Update(p dto.AgentProfile) (dto.AgentProfile, error) {
	p.ID = strings.TrimSpace(p.ID)
	if p.ID == "" {
		return dto.AgentProfile{}, errors.New("agentprofile: id is required")
	}
	if p.Kind == "" {
		p.Kind = KindSubagent
	}
	p.Origin = OriginUser
	p.PromptHash = ComputeHash(p)

	r.mu.Lock()
	defer r.mu.Unlock()
	if _, exists := r.profiles[p.ID]; !exists {
		return dto.AgentProfile{}, fmt.Errorf("%w: %q", ErrProfileNotFound, p.ID)
	}
	if err := r.persistLocked(p); err != nil {
		return dto.AgentProfile{}, err
	}
	r.profiles[p.ID] = cloneProfile(p)
	return cloneProfile(p), nil
}

// Delete removes a user profile; builtin profiles cannot be deleted.
func (r *Registry) Delete(id string) error {
	id = strings.TrimSpace(id)
	r.mu.Lock()
	defer r.mu.Unlock()
	existing, exists := r.profiles[id]
	if !exists {
		return fmt.Errorf("%w: %q", ErrProfileNotFound, id)
	}
	if existing.Origin == OriginBuiltin {
		return fmt.Errorf("%w: %q", ErrBuiltinImmutable, id)
	}
	if targetDir := r.writableDir(); targetDir != "" {
		_ = os.RemoveAll(filepath.Join(targetDir, id))
	}
	delete(r.profiles, id)
	return nil
}

func (r *Registry) writableDir() string {
	if strings.TrimSpace(r.projectDir) != "" {
		return r.projectDir
	}
	return r.userDir
}

func (r *Registry) persistLocked(p dto.AgentProfile) error {
	dir := r.writableDir()
	if dir == "" {
		return nil
	}
	raw, err := FormatProfile(p)
	if err != nil {
		return err
	}
	profileDir := filepath.Join(dir, p.ID)
	if err := os.MkdirAll(profileDir, 0o755); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(profileDir, "agent.md"), raw, 0o644)
}

func cloneProfile(p dto.AgentProfile) dto.AgentProfile {
	out := p
	if len(p.Plugins) > 0 {
		out.Plugins = append([]string(nil), p.Plugins...)
	}
	if len(p.Skills) > 0 {
		out.Skills = append([]string(nil), p.Skills...)
	}
	if len(p.Requires) > 0 {
		out.Requires = append([]string(nil), p.Requires...)
	}
	return out
}
