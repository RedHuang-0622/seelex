// Package dot owns the persisted Dot registry: identity bindings between a
// resident master session, its identity plugin and its IM channel. It is the
// single writer of `<dataRoot>/dots/<dot_id>/dot.json` and `<dataRoot>/dots/_audit/dot-events.jsonl`.
//
// dot.go —— Dot 注册表（`<数据根>/dots/<dot_id>/dot.json`）与审计流水
// （`<数据根>/dots/_audit/dot-events.jsonl`）的落盘 owner；旧 `<数据根>/dot/` 仅保留只读导入。
//
// 领域归属证据（plan.md §1 / N5 拍板：独立小包）：
//
//  1. **内容是绑定关系**：Dot{ID, Name, Plugin, Channel, MasterSession, Status}
//     描述"哪个常驻 master 会话代表哪个 IM 渠道上的哪个身份"。它不属于
//     workspace binding（项目↔目录绑定，语义不同）、不属于会话聚合
//     （一 Dot 跨会话生灭）、不属于角色注册表（身份包是 plugin，不是 RoleSpec）。
//  2. **物理位置就是本领域子树**：`<数据根>/dot/`——Dot 是数据根级实体
//     （跨项目显式升级不在本设计内，plan §1），hub 是唯一写者（经板侧 dot.edit），
//     launcher 是读者（master 唤醒时解析身份）。
//  3. **读写语义**：整份原子替换（registry）+ 追加审计流水（events）——与
//     store/role 的 roles.json 同机制（store 家族对"注册表"形态的既有一份实现），
//     不用会话 layout head（Dot 不是会话作用域事实，不占 module_heads 名额）。
package dot

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	storeroot "github.com/RedHuang-0622/seelex/store/root"
)

// SchemaVersion 是 dots.json 的 schema 版本。版本不认识时写入显式报错
// （不静默降级），读侧照旧；旧文件必须可读。
const SchemaVersion = 1

// RegistryDir / RegistryFile / AuditDir / EventsFile 是物理位置的唯一定义。
const (
	RegistryDir  = "dot"
	RegistryFile = "dots.json"
	AuditDir     = "_audit"
	EventsFile   = "dot-events.jsonl"
)

// MaxBoundDots 是"N4：每数据根至多多少个 bound Dot"的默认上限（防 pinned 宿主
// 失控）。0 = 用 DefaultMaxBoundDots；调用方（板侧装配）可显式覆盖。
const DefaultMaxBoundDots = 8

// Status 是 Dot 的绑定状态词表（与 contract/dto.DotStatus 同词表；这里是持久层
// 的字面量，不 import contract——领域包依赖清单见 README）。
const (
	StatusBound   = "bound"
	StatusUnbound = "unbound"
)

// EventKind 是审计流水的条目词表（封闭；未知 kind 读面显式拒绝）。
const (
	EventCreated = "created"
	EventDeleted = "deleted"
	EventBound   = "bound"
	EventUnbound = "unbound"
)

var dotNamePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]*$`)

// DotProjectRoute 是一张"项目派工路由"行（v30 D9，字面量与 contract/dto
// 的 ProjectRouteEntry 同词表——领域包不 import contract，跨实现一致性由
// boot/hubapp 的翻译层与用例钉住）：什么样的活派给该项目的 Worker。
type DotProjectRoute struct {
	WorkspaceID        string `json:"workspace_id"`
	ProjectName        string `json:"project_name,omitempty"`
	ResponsibilityNote string `json:"responsibility_note,omitempty"`
}

// Dot 是一个 Dot 聚合（注册表里的一行）。ID 是唯一键：channel 身份（平台
// chat id）只是路由查找索引，binding 唯一键始终是 ID 与 SessionID。
type Dot struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	PluginName string `json:"plugin_name,omitempty"`
	ProjectID  string `json:"project_id,omitempty"`
	ChannelRef *Ref   `json:"channel_ref,omitempty"`
	// CustomPrompt 是自定义系统提示词（v30 D10）：身份包（plugin.md）之外的
	// 个性化追加段，宿主合成系统提示词时消费。
	CustomPrompt string `json:"custom_prompt,omitempty"`
	// ProjectMap 是多项目派工路由说明（v30 D9）：Dot 是管家不是工种，靠这张
	// 地图知道"什么样的活派给哪个项目的 Worker"。
	ProjectMap []DotProjectRoute `json:"project_map,omitempty"`
	// RoutingSummary 是多项目合并说明（职责边界与统筹口径；进 Dot 系统提示词）。
	RoutingSummary string `json:"routing_summary,omitempty"`
	// MasterSessionID 是该 Dot 当前活跃 master 会话；Status=unbound 时必须为空
	// （不变式：一个 Dot 同一时刻至多一个活跃 master 会话）。
	MasterSessionID string    `json:"master_session_id,omitempty"`
	Status          string    `json:"status"`
	CreatedAt       time.Time `json:"created_at,omitempty"`
	UpdatedAt       time.Time `json:"updated_at,omitempty"`
}

// Ref 是渠道绑定（平台 + 路由索引 + 展示名）。
type Ref struct {
	Platform string `json:"platform"`
	ChatID   string `json:"chat_id"`
	Title    string `json:"title,omitempty"`
}

// Registry 是 dots.json 的完整内容（整份替换型）。Configured 由读侧按文件存在性
// 推导、不落盘（store/role 同口径）。
type Registry struct {
	SchemaVersion int       `json:"schema_version"`
	Dots          []Dot     `json:"dots"`
	UpdatedAt     time.Time `json:"updated_at,omitempty"`
	Configured    bool      `json:"-"`
}

// Event 是审计流水的一行（追加；不回滚——事实账本）。
type Event struct {
	At     string `json:"at"`
	Kind   string `json:"kind"`
	DotID  string `json:"dot_id"`
	Name   string `json:"name,omitempty"`
	Detail string `json:"detail,omitempty"`
}

// Store 是 Dot 注册表持久化面。按路径写锁只串行化同路径的整份替换/追加。
type Store struct {
	locks sync.Map // path → *sync.Mutex
}

// New 构造 Dot 注册表持久化面。
func New() *Store {
	return &Store{}
}

// RegistryPath 返回旧注册表物理路径（仅用于只读导入兼容）。
func RegistryPath(dataRoot string) string {
	return filepath.Join(dataRoot, RegistryDir, RegistryFile)
}

// LegacyEventsPath 返回旧审计流水物理路径（仅用于只读导入兼容）。
func LegacyEventsPath(dataRoot string) string {
	return filepath.Join(dataRoot, RegistryDir, EventsFile)
}

// EventsPath 返回审计流水物理路径（`<数据根>/dots/_audit/dot-events.jsonl`）。
func EventsPath(dataRoot string) string {
	return filepath.Join(dataRoot, storeroot.DotsDirName, AuditDir, EventsFile)
}

// NewID 生成一个 Dot 身份（写侧盖章；调用方不得自带 ID）。
func NewID() string {
	return "dot-" + storeroot.RandomID()
}

func (s *Store) lock(path string) *sync.Mutex {
	value, _ := s.locks.LoadOrStore(path, &sync.Mutex{})
	return value.(*sync.Mutex)
}

// Normalize 校验并规整注册表：名字/插件词表、ID 唯一、状态不变式（bound ⇔
// MasterSessionID 非空）逐条显式拒绝（不静默丢弃，避免"写了但没生效"）；
// 按 Name 排序保证同一配置写出字节稳定。
//
// N4 的"bound Dot 上限"**不在这里**：那是业务预算（板侧 dot.edit create/bind 的
// 判据，见 CountBound + DefaultMaxBoundDots）——持久化机制只校验结构，
// 不拦旧文件的超限读数（读面必须如实显示）。
func Normalize(registry Registry) (Registry, error) {
	if registry.SchemaVersion == 0 {
		registry.SchemaVersion = SchemaVersion
	}
	if registry.SchemaVersion != SchemaVersion {
		return Registry{}, fmt.Errorf("store/dot: unsupported registry schema %d", registry.SchemaVersion)
	}
	seenID := make(map[string]struct{}, len(registry.Dots))
	seenName := make(map[string]struct{}, len(registry.Dots))
	dots := make([]Dot, 0, len(registry.Dots))
	for _, item := range registry.Dots {
		item, err := normalizeDot(item)
		if err != nil {
			return Registry{}, err
		}
		if _, ok := seenID[item.ID]; ok {
			return Registry{}, fmt.Errorf("store/dot: duplicate dot id %q", item.ID)
		}
		if _, ok := seenName[item.Name]; ok {
			return Registry{}, fmt.Errorf("store/dot: duplicate dot name %q", item.Name)
		}
		seenID[item.ID] = struct{}{}
		seenName[item.Name] = struct{}{}
		dots = append(dots, item)
	}
	sort.SliceStable(dots, func(i, j int) bool { return dots[i].Name < dots[j].Name })
	registry.Dots = dots
	return registry, nil
}

// CountBound 返回注册表里 bound 状态的 Dot 数（N4 预算的判据函数，唯一一份）。
func CountBound(registry Registry) int {
	return countBound(registry.Dots)
}

func countBound(dots []Dot) int {
	count := 0
	for _, item := range dots {
		if item.Status == StatusBound {
			count++
		}
	}
	return count
}

// normalizeDot 校验单行：名字词表、状态词表、bound ⇔ MasterSessionID 不变式。
func normalizeDot(item Dot) (Dot, error) {
	item.ID = strings.TrimSpace(item.ID)
	item.Name = strings.TrimSpace(item.Name)
	item.PluginName = strings.TrimSpace(item.PluginName)
	item.ProjectID = strings.TrimSpace(item.ProjectID)
	item.MasterSessionID = strings.TrimSpace(item.MasterSessionID)
	item.Status = strings.TrimSpace(item.Status)
	if item.ID == "" {
		return Dot{}, errors.New("store/dot: dot id is required")
	}
	if item.Name == "" || !dotNamePattern.MatchString(item.Name) {
		return Dot{}, fmt.Errorf("store/dot: dot name %q 非法（要求 %s）", item.Name, dotNamePattern)
	}
	if item.PluginName != "" && !dotNamePattern.MatchString(item.PluginName) {
		return Dot{}, fmt.Errorf("store/dot: dot plugin %q 非法（要求 %s）", item.PluginName, dotNamePattern)
	}
	if item.Status == "" {
		item.Status = StatusUnbound
	}
	if item.Status != StatusBound && item.Status != StatusUnbound {
		return Dot{}, fmt.Errorf("store/dot: dot status %q 不在词表内（bound|unbound）", item.Status)
	}
	if item.Status == StatusBound && item.MasterSessionID == "" {
		return Dot{}, fmt.Errorf("store/dot: dot %q status=bound 但没有 master 会话（不变式：一个 Dot 同一时刻至多一个活跃 master）", item.ID)
	}
	if item.Status == StatusUnbound && item.MasterSessionID != "" {
		return Dot{}, fmt.Errorf("store/dot: dot %q status=unbound 但残留 master 会话 %q（不变式违反）", item.ID, item.MasterSessionID)
	}
	if item.ChannelRef != nil {
		item.ChannelRef.Platform = strings.TrimSpace(item.ChannelRef.Platform)
		item.ChannelRef.ChatID = strings.TrimSpace(item.ChannelRef.ChatID)
		if item.ChannelRef.Platform == "" || item.ChannelRef.ChatID == "" {
			return Dot{}, fmt.Errorf("store/dot: dot %q 渠道绑定缺 platform/chat_id", item.ID)
		}
	}
	item.CustomPrompt = strings.TrimSpace(item.CustomPrompt)
	item.RoutingSummary = strings.TrimSpace(item.RoutingSummary)
	if len(item.ProjectMap) > 0 {
		seen := map[string]struct{}{}
		routes := make([]DotProjectRoute, 0, len(item.ProjectMap))
		for _, route := range item.ProjectMap {
			route.WorkspaceID = strings.TrimSpace(route.WorkspaceID)
			if route.WorkspaceID == "" {
				return Dot{}, fmt.Errorf("store/dot: dot %q project_map 缺 workspace_id", item.ID)
			}
			if _, ok := seen[route.WorkspaceID]; ok {
				return Dot{}, fmt.Errorf("store/dot: dot %q project_map workspace %q 重复", item.ID, route.WorkspaceID)
			}
			seen[route.WorkspaceID] = struct{}{}
			route.ProjectName = strings.TrimSpace(route.ProjectName)
			route.ResponsibilityNote = strings.TrimSpace(route.ResponsibilityNote)
			routes = append(routes, route)
		}
		item.ProjectMap = routes
	}
	return item, nil
}

// Read 从 `<数据根>/dots/*/dot.json` 聚合全部 Dot。目录或文件不存在返回
// Configured=false 的空注册表（未配置不是错误）；单个 dot.json 损坏显式报错。
func (s *Store) Read(dataRoot string) (Registry, error) {
	dotsRoot := filepath.Join(dataRoot, storeroot.DotsDirName)
	entries, err := os.ReadDir(dotsRoot)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return Registry{SchemaVersion: SchemaVersion}, nil
	case err != nil:
		return Registry{}, err
	}
	dots := make([]Dot, 0, len(entries))
	for _, entry := range entries {
		if !entry.IsDir() || entry.Name() == AuditDir {
			continue
		}
		rec, ok, err := s.ReadDotRecord(dataRoot, entry.Name())
		if err != nil {
			return Registry{}, err
		}
		if !ok {
			continue
		}
		dots = append(dots, rec.Dot)
	}
	if len(dots) == 0 {
		return Registry{SchemaVersion: SchemaVersion}, nil
	}
	sort.SliceStable(dots, func(i, j int) bool { return dots[i].Name < dots[j].Name })
	return Registry{
		SchemaVersion: SchemaVersion,
		Dots:          dots,
		Configured:    true,
	}, nil
}

// AppendEvent 追加一条审计事件（JSONL；崩溃残尾在读侧截断，写侧一次写一行）。
func (s *Store) AppendEvent(dataRoot string, event Event) error {
	if event.Kind == "" {
		return errors.New("store/dot: event kind is required")
	}
	switch event.Kind {
	case EventCreated, EventDeleted, EventBound, EventUnbound:
	default:
		return fmt.Errorf("store/dot: event kind %q 不在词表内", event.Kind)
	}
	if event.At == "" {
		event.At = time.Now().UTC().Format(time.RFC3339Nano)
	}
	line, err := json.Marshal(event)
	if err != nil {
		return err
	}
	path := EventsPath(dataRoot)
	lock := s.lock(path)
	lock.Lock()
	defer lock.Unlock()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	file, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	defer file.Close()
	if _, err := file.Write(append(line, '\n')); err != nil {
		return err
	}
	return file.Sync()
}

// ReadEvents 读全部审计事件（文件不存在 = 空账本；末尾无换行半行是崩溃残尾，
// 跳过不报错——账本语义：残尾行从未提交）。
func (s *Store) ReadEvents(dataRoot string) ([]Event, error) {
	data, err := os.ReadFile(EventsPath(dataRoot))
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return []Event{}, nil
	case err != nil:
		return nil, err
	}
	events := make([]Event, 0, 16)
	text := string(data)
	lines := strings.Split(text, "\n")
	for index, line := range lines {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		var event Event
		if err := json.Unmarshal([]byte(line), &event); err != nil {
			// 只允许最后一行残尾（半行 JSON 解析失败）：中间行坏 = 显式报错。
			if index == len(lines)-1 {
				break
			}
			return nil, fmt.Errorf("store/dot: decode dot event: %w", err)
		}
		events = append(events, event)
	}
	return events, nil
}
