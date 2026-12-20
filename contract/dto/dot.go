package dto

import (
	"fmt"
	"regexp"
	"strings"
)

// dot.go —— Dot（常驻 master 会话 + IM 驱动绑定）的**契约投影**。
//
// 设计事实源：docs/2026-11-20-seelex-dot-im/plan.md（C-2）。本文件只有 wire 形状
// 与词表，不含业务判据：Dot 聚合的状态机归 store/dot（唯一写者），本包只定义
// 驱动（GUI 管理面板 / im 驱动）与板之间交换的那一份投影。
//
// ID 唯一键纪律（Review 清单）：channel 身份（平台 chat id）只用于展示与**路由
// 查找的索引**；binding 与存储操作的唯一键仍是 DotID 与 SessionID。

// DotStatus 是 Dot 的绑定状态词表（封闭；未知值显式拒绝）。
//
//   - bound：已有活跃 master 会话（MasterSessionRef 非空）；
//   - unbound：master 会话已删除/未启动，Dot 身份仍在（可重新绑定）。
type DotStatus string

const (
	DotStatusBound   DotStatus = "bound"
	DotStatusUnbound DotStatus = "unbound"
)

// DotStatuses 返回状态词表（读面用）。
func DotStatuses() []string {
	return []string{string(DotStatusBound), string(DotStatusUnbound)}
}

// IsKnownDotStatus 判断状态是否在词表内。
func IsKnownDotStatus(status string) bool {
	for _, known := range DotStatuses() {
		if known == status {
			return true
		}
	}
	return false
}

// dotNamePattern 与 plugin 名同一正则（Dot 身份包就是 plugin 身份包，见 plan §4）。
var dotNamePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]*$`)

// DotChannel 是 Dot 的**渠道绑定投影**。
//
// Platform 是 IM 平台词表（telegram/slack/…，首发 telegram）；ChatID 是平台侧
// 会话键（chat id / thread id）——它只是路由查找的索引与展示名，不是存储键：
// 换绑走显式命令（dot.edit bind/unbind），binding 唯一键始终是 DotID。
type DotChannel struct {
	Platform string `json:"platform"`
	ChatID   string `json:"chat_id"`
	Title    string `json:"title,omitempty"`
}

// Validate 校验渠道绑定：平台与 chat id 必填。
func (c DotChannel) Validate() error {
	if strings.TrimSpace(c.Platform) == "" {
		return fmt.Errorf("dto: dot channel 缺少 platform")
	}
	if strings.TrimSpace(c.ChatID) == "" {
		return fmt.Errorf("dto: dot channel 缺少 chat_id")
	}
	return nil
}

// DotSpec 是创建/更新一个 Dot 的入参（wire 形状，由 dot.edit create/update 消费）。
type DotSpec struct {
	// Name 是 Dot 的展示名与身份名（与 plugin 名同词表：^[a-z0-9][a-z0-9_-]*$）。
	Name string `json:"name"`
	// Plugin 是身份包名（plugins/<name>/plugin.md）；空 = 未绑定身份包（unbound 也允许先建身份）。
	Plugin string `json:"plugin,omitempty"`
	// CustomPrompt 是自定义系统提示词（v30 D10）：与身份包（plugin.md）正文明晰
	// 分工——身份包是底座人格，CustomPrompt 是这具 Dot 的个性化追加段。
	CustomPrompt string `json:"custom_prompt,omitempty"`
	// ProjectMap 是多项目派工路由说明（v30 D9）：Dot 是管家不是工种，它靠这张
	// 地图知道"什么样的活派给哪个项目的 Worker"；WorkspaceID 是路由键。
	ProjectMap ProjectRoutingBundle `json:"project_map,omitempty"`
}

// NormalizeDotSpec 校验并规整 DotSpec：名字与词表必查，未知形状显式拒绝。
func NormalizeDotSpec(spec DotSpec) (DotSpec, error) {
	spec.Name = strings.TrimSpace(spec.Name)
	spec.Plugin = strings.TrimSpace(spec.Plugin)
	if spec.Name == "" {
		return DotSpec{}, fmt.Errorf("dto: dot 缺少 name")
	}
	if !dotNamePattern.MatchString(spec.Name) {
		return DotSpec{}, fmt.Errorf("dto: dot name %q 非法（要求 %s）", spec.Name, dotNamePattern)
	}
	if spec.Plugin != "" && !dotNamePattern.MatchString(spec.Plugin) {
		return DotSpec{}, fmt.Errorf("dto: dot plugin %q 非法（要求 %s）", spec.Plugin, dotNamePattern)
	}
	spec.CustomPrompt = strings.TrimSpace(spec.CustomPrompt)
	projectMap, err := NormalizeProjectRoutingBundle(spec.ProjectMap)
	if err != nil {
		return DotSpec{}, err
	}
	spec.ProjectMap = projectMap
	return spec, nil
}

// ProjectRouteEntry 是一张"项目派工路由"行：什么样的活派给该项目的 Worker。
// Dot 本体不看代码（Capability Stripping，v30 D8）——它只持路由知识。
type ProjectRouteEntry struct {
	// WorkspaceID 是目标项目工作区（Worker 真正挂载看/改代码的地方）。
	WorkspaceID string `json:"workspace_id"`
	// ProjectName 是展示名（防裸 id）。
	ProjectName string `json:"project_name,omitempty"`
	// RootPath 是工作区真实文件夹路径（打开文件夹直选时上送，板侧自动建档/去重并回填 WorkspaceID）。
	RootPath string `json:"root_path,omitempty"`
	// ResponsibilityNote 是派工判据说明（"什么样的活派给该项目"）。
	ResponsibilityNote string `json:"responsibility_note,omitempty"`
}

// ProjectRoutingBundle 是 Dot 的多项目派工路由地图（v30 D9）。
type ProjectRoutingBundle struct {
	// Projects 是逐项目路由行。
	Projects []ProjectRouteEntry `json:"projects,omitempty"`
	// MergedRoutingSummary 是多项目合并说明（职责边界与统筹口径；进 Dot 系统提示词）。
	MergedRoutingSummary string `json:"merged_routing_summary,omitempty"`
}

// NormalizeProjectRoutingBundle 校验路由地图：WorkspaceID 必填、去空白、去重。
func NormalizeProjectRoutingBundle(bundle ProjectRoutingBundle) (ProjectRoutingBundle, error) {
	bundle.MergedRoutingSummary = strings.TrimSpace(bundle.MergedRoutingSummary)
	if len(bundle.Projects) == 0 {
		return bundle, nil
	}
	seen := make(map[string]struct{}, len(bundle.Projects))
	projects := make([]ProjectRouteEntry, 0, len(bundle.Projects))
	for _, item := range bundle.Projects {
		item.WorkspaceID = strings.TrimSpace(item.WorkspaceID)
		if item.WorkspaceID == "" {
			return ProjectRoutingBundle{}, fmt.Errorf("dto: dot project_map 缺少 workspace_id")
		}
		if _, ok := seen[item.WorkspaceID]; ok {
			return ProjectRoutingBundle{}, fmt.Errorf("dto: dot project_map workspace_id %q 重复", item.WorkspaceID)
		}
		seen[item.WorkspaceID] = struct{}{}
		item.ProjectName = strings.TrimSpace(item.ProjectName)
		item.ResponsibilityNote = strings.TrimSpace(item.ResponsibilityNote)
		projects = append(projects, item)
	}
	bundle.Projects = projects
	return bundle, nil
}

// DotChatKind 是聊天会话的形态词表（v30，封闭；未知值显式拒绝）。
//
//   - direct：用户与单个 Dot 的私聊；
//   - group：多 Dot（可含人类成员）群聊；
//   - dot_a2a：Dot 传唤另一 Dot 的协作会话（dot_summon 产物）。
type DotChatKind string

const (
	DotChatKindDirect DotChatKind = "direct"
	DotChatKindGroup  DotChatKind = "group"
	DotChatKindDotA2A DotChatKind = "dot_a2a"
)

// DotChatKinds 返回形态词表（读面用）。
func DotChatKinds() []string {
	return []string{string(DotChatKindDirect), string(DotChatKindGroup), string(DotChatKindDotA2A)}
}

// IsKnownDotChatKind 判断形态是否在词表内。
func IsKnownDotChatKind(kind string) bool {
	for _, known := range DotChatKinds() {
		if known == kind {
			return true
		}
	}
	return false
}

// QuoteRef 是一条聊天消息的**引用回复**锚（v30 D5，一等公民）：消息可以指向
// 另一条消息（支持跨会话窗口引用），消费端据此渲染引用块并定位原文。
type QuoteRef struct {
	// SourceSessionID 是被引用消息所在的聊天会话（跨窗口引用时 ≠ 当前会话）。
	SourceSessionID string `json:"source_session_id"`
	// SourceMessageID 是被引用消息的事件行 id。
	SourceMessageID string `json:"source_message_id"`
	// SenderName 是被引用消息的发送者展示名（防裸 id）。
	SenderName string `json:"sender_name,omitempty"`
	// Excerpt 是被引用正文的短摘录（渲染用，不承载完整原文）。
	Excerpt string `json:"excerpt,omitempty"`
}

// Validate 校验引用锚：来源会话与消息 id 必填。
func (q QuoteRef) Validate() error {
	if strings.TrimSpace(q.SourceSessionID) == "" {
		return fmt.Errorf("dto: quote_ref 缺少 source_session_id")
	}
	if strings.TrimSpace(q.SourceMessageID) == "" {
		return fmt.Errorf("dto: quote_ref 缺少 source_message_id")
	}
	return nil
}

// MentionTargetKind 是 @ 点名的目标词表（封闭）。
type MentionTargetKind string

const (
	MentionTargetDot   MentionTargetKind = "dot"
	MentionTargetHuman MentionTargetKind = "human"
	MentionTargetAll   MentionTargetKind = "all"
)

// MentionRef 是消息里的**显式 @**（v30 D5）：群聊唤醒与多 @ 协同的唯一判据
// 来源（未 @ 不揽活铁律）；TargetKind=dot 时 TargetID 是 DotID。
type MentionRef struct {
	TargetKind  MentionTargetKind `json:"target_kind"`
	TargetID    string            `json:"target_id,omitempty"`
	DisplayName string            `json:"display_name,omitempty"`
}

// Validate 校验 @ 点名：词表 + dot 目标必须带 TargetID。
func (m MentionRef) Validate() error {
	switch m.TargetKind {
	case MentionTargetDot:
		if strings.TrimSpace(m.TargetID) == "" {
			return fmt.Errorf("dto: mention 目标为 dot 时缺少 target_id")
		}
		return nil
	case MentionTargetHuman, MentionTargetAll:
		return nil
	default:
		return fmt.Errorf("dto: mention target_kind %q 不在词表内（dot|human|all）", m.TargetKind)
	}
}

// ChatSessionView 是一条聊天会话的只读投影（v30）：dot.chat.list 回执行；
// 磁盘上唯一事实源在 store/chatsession（M1），本结构只定义 wire 形状。
type ChatSessionView struct {
	SessionID string `json:"session_id"`
	// Kind 是形态词表（direct|group|dot_a2a）。
	Kind DotChatKind `json:"kind"`
	// Title 是展示标题（防裸 id）。
	Title string `json:"title,omitempty"`
	// OwnerDotID 是会话归属 Dot（删权判据的唯一键）。
	OwnerDotID string `json:"owner_dot_id"`
	// CoordinatorDotID 是群聊的可选领导 Dot（仅负责拆解派活）。
	CoordinatorDotID string `json:"coordinator_dot_id,omitempty"`
	// Members 是在册成员 Dot（含 owner；顺序 = 加入顺序，顺位继承 S25 依赖它）。
	Members []string `json:"members,omitempty"`
	// ExternalEndpointPlatform / ExternalEndpointRoomID 预留外部 IM 渠道映射（本阶段只留格）。
	ExternalEndpointPlatform string `json:"external_endpoint_platform,omitempty"`
	ExternalEndpointRoomID   string `json:"external_endpoint_room_id,omitempty"`
	CreatedAt                string `json:"created_at,omitempty"`
	LastActiveAt             string `json:"last_active_at,omitempty"`
}

// DotOwnershipDigestView 是某 Dot 对某会话的主观所有权摘要投影（v30 裁决 1）。
// 摘要仅供跨会话查询工具读取，严禁注入聊天回合上下文（零注入门禁）。
type DotOwnershipDigestView struct {
	DotID     string `json:"dot_id"`
	SessionID string `json:"session_id"`
	// Role 是相对该会话的角色（owner|coordinator|member）。
	Role string `json:"role,omitempty"`
	// DigestContentHash 是上次生成摘要时会话的 HeadContentHash（脏池判据的输入）。
	DigestContentHash  string `json:"digest_content_hash,omitempty"`
	DigestWatermarkSeq uint64 `json:"digest_watermark_seq,omitempty"`
	// SubjectiveDreamDigest 是按该 Dot 职责视角提炼的导航摘要。
	SubjectiveDreamDigest string `json:"subjective_dream_digest,omitempty"`
	LastTouchedAt         string `json:"last_touched_at,omitempty"`
}

// WorkerPluginDefault 是 Worker 未显式选择插件时的生效插件名。
const WorkerPluginDefault = "default"

// EffectiveWorkerPlugin 是 Worker 生效插件名的唯一解析公式（AGENTS.md §8）：
// 去空白后为空一律落到 default；显式值只做 trim，不做别名/大小写/模糊回退。
// 账本归一化、派发期校验、Wake/launcher 与 worker sessiond 启动共用这一份。
func EffectiveWorkerPlugin(raw string) string {
	if plugin := strings.TrimSpace(raw); plugin != "" {
		return plugin
	}
	return WorkerPluginDefault
}

// WorkerAssignmentView 是任务 KV 里一个 Worker 的投影（v30，M3 消费）。
type WorkerAssignmentView struct {
	WorkerSessionID string `json:"worker_session_id"`
	// RoleID 是工种（backend/frontend/test 等）——工种归 Worker，Dot 是管家。
	RoleID string `json:"role_id,omitempty"`
	// Plugin 是 Worker 生效插件名（空输入落账为 default）。
	Plugin string `json:"plugin,omitempty"`
	// TargetWorkspaceID 是 Worker 挂载看/改代码的项目工作区。
	TargetWorkspaceID string `json:"target_workspace_id,omitempty"`
	WorktreePath      string `json:"worktree_path,omitempty"`
	Status            string `json:"status"`
	DeliveryReadState string `json:"delivery_read_state,omitempty"`
	OutputRef         string `json:"output_ref,omitempty"`
}

// TaskDispatchKVView 是一条任务派发记录的看板投影（v30 裁决 8）：
// K = 用户关键指令聊天消息锚点，V = 复数 Worker；归属派活 Dot 本体
// （同 Dot 跨窗口共享直读，跨 Dot 结构性拒绝 must-ask）。
type TaskDispatchKVView struct {
	DispatchID string `json:"dispatch_id"`
	// OwnerDotID 是派活管家（看板归属；他 Dot 直读必被拒）。
	OwnerDotID string `json:"owner_dot_id"`
	// K 锚定指令来源：聊天会话 + 指令消息。
	KeySessionID       string `json:"key_session_id"`
	KeyMessageID       string `json:"key_message_id"`
	KeyEventSeq        uint64 `json:"key_event_seq,omitempty"`
	InstructionSummary string `json:"instruction_summary,omitempty"`
	// Workers 是执行该任务的复数 Worker（看代码/改代码的执行体）。
	Workers []WorkerAssignmentView `json:"workers"`
	// AggregateState 是整单状态（running|review|settled|partial_failed）。
	AggregateState string `json:"aggregate_state,omitempty"`
	// BoardReadState 是看板阅读态（none|unread|read；Worker 完工置 unread，消费后置 read）。
	BoardReadState string `json:"board_read_state,omitempty"`
	UnreadCount    int    `json:"unread_count,omitempty"`
}

// DotMasterState 是 Dot 绑定的 master 会话的**运行态投影**（v26 增量；任务运行
// 看板的数据源之一）。所有字段都是板侧权威事实的**搬运**（状态机六态、D14 busy
// 词表），本结构不新增判据。
type DotMasterState struct {
	// State 是 hub 会话状态机六态之一（dormant/starting/active/idle/crashed/stopping）。
	State string `json:"state,omitempty"`
	// BusyReasons 是当前不可淘汰理由（D14 词表：turn_active / background_jobs /
	// awaiting_approval / subsession_alive / user_pinned）——"现在忙不忙、为什么"。
	BusyReasons []string `json:"busy_reasons,omitempty"`
	// Subsessions 是在册子会话（worker）数。
	Subsessions int `json:"subsessions,omitempty"`
	// LastActiveAt 是最近真实活动时间（RFC3339）。
	LastActiveAt string `json:"last_active_at,omitempty"`
	// Missing 为 true = 注册表绑定了 master 但索引里没有该行（冷启动未扫到 /
	// 会话已被删）：读面如实显示，不猜成任何一种活态。
	Missing bool `json:"missing,omitempty"`
}

// DotConversationRef 是 Dot 自己对话的引用（dots/<dot_id>/dots_message/，v29）。
type DotConversationRef struct {
	DotID     string `json:"dot_id"`
	SessionID string `json:"session_id"`
}

// DotPointerView 是 Dot 管辖的任务会话指针只读投影（v29，dot.session.list 回执）。
//
// Role 为相对查询方 Dot 的角色（"owner" | "guest"），用于前端置灰客场地不可执行的动作
// （如删除）；真实管辖权判定仍在板侧（store/dot.AuthorizePointerOp）。
type DotPointerView struct {
	ID          string              `json:"id"`
	SessionID   string              `json:"session_id"`
	WorkspaceID string              `json:"workspace_id,omitempty"`
	Owner       string              `json:"owner"`
	Grants      map[string][]string `json:"grants,omitempty"`
	State       string              `json:"state"`
	Role        string              `json:"role,omitempty"`
	CreatedAt   string              `json:"created_at,omitempty"`
	UpdatedAt   string              `json:"updated_at,omitempty"`
}

// DotView 是 Dot 的一行**只读投影**（dot.list 回执 / GUI 管理面板 / im 驱动路由共用）。
//
// 防裸 id 回归（GUI QA 三轮教训）：Name 是展示名；MasterSessionRef 复用
// ConversationSessionRef（Kind=main），消费端按 Kind 映射展示与线程。
type DotView struct {
	ID      string      `json:"id"`
	Name    string      `json:"name"`
	Plugin  string      `json:"plugin,omitempty"`
	Project string      `json:"project,omitempty"`
	Channel *DotChannel `json:"channel,omitempty"`
	Status  DotStatus   `json:"status"`
	// CustomPrompt 是自定义系统提示词（v30 D10 投影）。
	CustomPrompt string `json:"custom_prompt,omitempty"`
	// ProjectMap 是多项目派工路由说明（v30 D9 投影；行形状同 DotSpec.ProjectMap）。
	ProjectMap           []ProjectRouteEntry `json:"project_map,omitempty"`
	MergedRoutingSummary string              `json:"merged_routing_summary,omitempty"`
	// ConversationRef 是 Dot 自己的对话引用（v29，落 dots/<id>/dots_message/）。
	ConversationRef *DotConversationRef `json:"conversation_ref,omitempty"`
	// MasterSessionRef 是 master 会话的引用（Kind=main；Status=unbound 时为 nil；legacy 兼容只读）。
	MasterSessionRef *ConversationSessionRef `json:"master_session_ref,omitempty"`
	// MasterState 是 master 会话的运行态投影（v26 增量；板侧 dot.list 富化）。
	MasterState *DotMasterState `json:"master_state,omitempty"`
	CreatedAt   string          `json:"created_at,omitempty"`
	UpdatedAt   string          `json:"updated_at,omitempty"`
}

// FormatDotRoutingSummary 是 Dot「多项目派工路由说明 + 管辖工作区清单」的唯一格式化
// 函数（AGENTS.md §8）：hub 侧写 master spec 与 sessiond 侧人设切换共用它，确保任何
// Dot 回合都明确知道自己管辖哪些 workspace_id 及职责说明。
func FormatDotRoutingSummary(summary string, projects []ProjectRouteEntry) string {
	routingSummary := strings.TrimSpace(summary)
	if len(projects) == 0 {
		return routingSummary
	}
	lines := make([]string, 0, len(projects))
	for _, route := range projects {
		wsID := strings.TrimSpace(route.WorkspaceID)
		if wsID == "" {
			continue
		}
		label := strings.TrimSpace(route.ProjectName)
		if label == "" {
			label = wsID
		}
		line := fmt.Sprintf("- %s (workspace_id=%s)", label, wsID)
		if note := strings.TrimSpace(route.ResponsibilityNote); note != "" {
			line += ": " + note
		}
		lines = append(lines, line)
	}
	if len(lines) == 0 {
		return routingSummary
	}
	projectBlock := "管辖工作区清单：\n" + strings.Join(lines, "\n")
	if routingSummary == "" {
		return projectBlock
	}
	return routingSummary + "\n\n" + projectBlock
}
