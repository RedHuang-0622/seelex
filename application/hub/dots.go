package hub

import (
	"context"

	"github.com/RedHuang-0622/seelex/contract/dto"
)

// DotRegistry 是 Dot 注册表的**板侧窄端口**（端口由消费者定义：application/hub
// 只认这一份最小面，具体持久化由 boot/hubapp 用 store/dot 装配）。
//
// 设计事实源：docs/2026-11-20-seelex-dot-im/plan.md §1（聚合与不变式）/ N4 / N5。
// 不变式归属：结构性不变式（bound ⇔ MasterSessionID、名字唯一、词表）由 store/dot
// 的 Normalize 钉；**业务**不变式在这里的端口语义里逐条注明：
//   - master 会话删除 ⇒ Dot 置 unbound（Delete 的调用方——hub session.delete 链——
//     必须先问 BySession；端口不替调用方判"会话还活着"，那是 hub 的路由表事实）；
//   - channel 换绑必须走显式命令（BindChannel/UnbindChannel 是仅有的两个入口）；
//   - N4：Create/BindMaster 在 bound 数达 Limit() 时显式拒绝。
//
// nil = 未装配：板对 dot.list/dot.edit 显式回 METHOD_NOT_IMPLEMENTED（与
// SubsessionReclaimer 等端口的"缺装配显式失败"同一口径），绝不退化成空实现。
type DotRegistry interface {
	// List 返回全部 Dot（空表不是错误）。
	List(ctx context.Context) ([]dto.DotView, error)
	// Limit 返回本板允许的 bound Dot 上限（N4；读面也用它展示预算）。
	Limit() int
	// Create 新建一个 Dot（unbound，无渠道无 master）。重名显式拒绝。
	Create(ctx context.Context, spec dto.DotSpec, projectID string) (dto.DotView, error)
	// Update 编辑身份包（v30 D10：自定义提示词 / 多项目路由说明 / 名字）；渠道
	// 绑定与 master 绑定不动——那些是各自的显式生命周期命令。不存在显式拒绝。
	Update(ctx context.Context, id string, spec dto.DotSpec) (dto.DotView, error)
	// Delete 删除 Dot（含其审计行不再追加 created 类事实；master 绑定必须已解）。
	Delete(ctx context.Context, id string) error
	// BindChannel 换绑渠道（显式命令；一个渠道同一时刻只属一个 Dot——已被别的
	// Dot 绑定的渠道显式拒绝，防串线）。
	BindChannel(ctx context.Context, id string, channel dto.DotChannel) (dto.DotView, error)
	// UnbindChannel 解除渠道绑定。
	UnbindChannel(ctx context.Context, id string) (dto.DotView, error)
	// BindMaster 绑定 master 会话（start 用：先绑后唤醒；已绑定时显式拒绝——
	// 一个 Dot 同一时刻至多一个活跃 master）。
	BindMaster(ctx context.Context, id, sessionID string) (dto.DotView, error)
	// UnbindMaster 解除 master 绑定（stop / master 会话删除后的善后）。
	UnbindMaster(ctx context.Context, id string) (dto.DotView, error)
	// BySession 按 master 会话反查 Dot（launcher 唤醒时解析身份包用）。
	BySession(ctx context.Context, sessionID string) (dto.DotView, bool, error)
	// ByChannel 按渠道反查 Dot（im 驱动路由用；ChatID 只是索引，唯一键仍是 DotID）。
	ByChannel(ctx context.Context, platform, chatID string) (dto.DotView, bool, error)
}

// DotJurisdictionRefusal 允许 application/hub/server 从端口返回的错误里取出结构性拒绝码，
// 而不反向依赖 store/dot。
type DotJurisdictionRefusal interface {
	error
	JurisdictionCode() string
}

// DotSessionPointers 是 Dot 任务会话指针与管辖权的**板侧窄端口**（v29，消费者定义）。
//
// 实现位于 boot/hubapp/hub_dot_sessions.go（复用 store/dot.PointerStore 与唯一判定链
// AuthorizePointerOp）。
type DotSessionPointers interface {
	// Register 为派发出的任务会话登记 active 指针（同一 session 幂等）。
	Register(ctx context.Context, dotID, sessionID, workspaceID string) (dto.DotPointerView, error)
	// List 列出 dotID 拥有或被分享的全部指针（带相对 role="owner"|"guest"）。
	List(ctx context.Context, dotID string) ([]dto.DotPointerView, error)
	// Authorize 按唯一管辖权判定链校验 dotID 对 sessionID 执行 op 的资格。
	Authorize(ctx context.Context, dotID, sessionID, op string) (dto.DotPointerView, error)
	// End 结束指针（owner 或被授 end 权的 guest 可调；end 后不可 continue）。
	End(ctx context.Context, dotID, sessionID string) (dto.DotPointerView, error)
	// Share 把 active 指针分享给 guestDotID（只允许 continue / end，禁止 delete）。
	Share(ctx context.Context, dotID, sessionID, guestDotID string, grants []string) (dto.DotPointerView, error)
	// Revoke 撤销 guestDotID 的分享授权（仅 owner 可调）。
	Revoke(ctx context.Context, dotID, sessionID, guestDotID string) (dto.DotPointerView, error)
	// MarkSessionGone 在任务会话删除后打 session_gone 墓碑。
	MarkSessionGone(ctx context.Context, sessionID string) (bool, error)
	// OrphanByOwner 在 owner Dot 删除后将其名下 active 指针置为 orphan（只读）。
	OrphanByOwner(ctx context.Context, ownerDotID string) (int, error)
}

// ChatSessionLookup 是聊天会话索引的只读窄端口（v30 D4）：仲裁需要知道会话
// 形态与成员表。nil = 未装配：turn.on 对聊天会话按普通会话处理（v29 语义）。
type ChatSessionLookup interface {
	Get(ctx context.Context, sessionID string) (dto.ChatSessionView, bool, error)
}

// ChatContextBuffer 是群聊静默记账的旁路缓冲窄端口（v30 D4/S04）：Hub 写入，
// 宿主（唯一写者）在唤醒/回合开始时 Drain 归并进正式分片。nil = 未装配：
// 群聊未 @ 的回合退回普通投递（不静默丢消息）。
type ChatContextBuffer interface {
	Append(ctx context.Context, sessionID string, entry PendingChatEntry) error
}

// PendingChatEntry 是缓冲一行（形状与 store/chatsession 的 PendingContextEntry
// 同词表；application 层不 import store——翻译归 boot）。
type PendingChatEntry struct {
	SenderName           string
	Text                 string
	QuoteSourceSessionID string
	QuoteSourceMessageID string
	QuoteExcerpt         string
}

// ChatSessionManager 是聊天会话写面的板侧窄端口（v30 D4/S03/S08）：创建/邀请/
// 离开/删除/传唤。管辖权判据（owner 可删、member 禁删、非成员不可入）在端口
// 实现（boot/hubapp），本层只做协议翻译——与 DotRegistry 同一分工。
// nil = 未装配：dot.chat.* 显式回 CAPABILITY_MISSING。
type ChatSessionManager interface {
	List(ctx context.Context, dotID string) ([]dto.ChatSessionView, error)
	Create(ctx context.Context, input ChatCreateInput) (dto.ChatSessionView, error)
	Invite(ctx context.Context, sessionID, actorDotID, dotID, role string) (dto.ChatSessionView, error)
	Leave(ctx context.Context, sessionID, dotID string) (dto.ChatSessionView, error)
	Summon(ctx context.Context, callerDotID, targetDotID, openingLine string) (dto.ChatSessionView, error)
	Delete(ctx context.Context, sessionID, actorDotID string) error
}

// ChatCreateInput 是 dot.chat.create 的入参（形状与 contract/hub.DotChatCreateParams
// 同词表；application 层不 import 契约 handler 形状——翻译归 server 层）。
type ChatCreateInput struct {
	Kind             string
	Title            string
	OwnerDotID       string
	CoordinatorDotID string
	Members          []string
}

// 聊天管辖权结构性拒绝码（与 store/dot 的拒绝码同词表的字面量；S03）。
const (
	ChatRefusalNotInJurisdiction = "not_in_jurisdiction"
	ChatRefusalGuestCannotDelete = "guest_cannot_delete"
)
