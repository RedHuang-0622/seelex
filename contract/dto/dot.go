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

// DotSpec 是创建/更新一个 Dot 的入参（wire 形状，由 dot.edit create 消费）。
type DotSpec struct {
	// Name 是 Dot 的展示名与身份名（与 plugin 名同词表：^[a-z0-9][a-z0-9_-]*$）。
	Name string `json:"name"`
	// Plugin 是身份包名（plugins/<name>/plugin.md）；空 = 未绑定身份包（unbound 也允许先建身份）。
	Plugin string `json:"plugin,omitempty"`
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
	return spec, nil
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
	// ConversationRef 是 Dot 自己的对话引用（v29，落 dots/<id>/dots_message/）。
	ConversationRef *DotConversationRef `json:"conversation_ref,omitempty"`
	// MasterSessionRef 是 master 会话的引用（Kind=main；Status=unbound 时为 nil；legacy 兼容只读）。
	MasterSessionRef *ConversationSessionRef `json:"master_session_ref,omitempty"`
	// MasterState 是 master 会话的运行态投影（v26 增量；板侧 dot.list 富化）。
	MasterState *DotMasterState `json:"master_state,omitempty"`
	CreatedAt   string          `json:"created_at,omitempty"`
	UpdatedAt   string          `json:"updated_at,omitempty"`
}
