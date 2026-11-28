// Package im 是第四个前端驱动（与 gui / tui / headless 平级）：把一个 IM 平台
// （首发 Telegram）接到 hub 的驱动端口上，让一个常驻的 Dot master 会话通过
// 聊天软件被人驱动与观察。
//
// 域纪律（plan.md §1，test/im_imports_gate_test.go 是机器判据）：
//   - 本包是 **frontend 域**：可随时生灭（崩溃 / 断线 / 升级都不影响会话照跑，
//     R1/R2 常驻铁律）；只渲染 + 只发命令，不复制业务状态机；
//   - 禁 import `application/*`、`backend/*`、`store/*`、`boot/*`——允许的依赖
//     只有标准库、`contract/*`、`driver/port`、`driver/hubclient`（tui 门禁同款）；
//   - 鉴权在本包（plan §6.4 红线 1）：平台 token / 发送者白名单 / 身份映射是
//     驱动的职责；hub 与会话只见"已鉴权的驱动命令"。
//
// 结构：adapter.go（平台抽象）+ telegram.go（首发平台）+ driver.go（主循环）
// + corr.go（幂等账本）+ config.go（凭据配置）。入口在
// `boot/frontendapp/entry/split_frontend_im.go`（`im` build tag）。
package im

import (
	"context"
	"time"

	"github.com/RedHuang-0622/seelex/contract/dto"
)

// Adapter 是一个 IM 平台的**最小面**（plan §5.1：ChannelAdapter，首发一个平台，
// 后续平台按需再加——词表随平台增长，抽象面保持这三件事）。
//
// 面向**平台侧事实**：Updates/Send 只谈"平台消息"，不谈会话/回合/Dot——那些
// 是 driver.go 的职责。这样接第二个平台时（slack.go）不会把平台差异漏进主循环。
type Adapter interface {
	// Platform 是平台词表名（telegram / slack / …；与 dot 注册表 ChannelRef.Platform
	// 同一字面量）。
	Platform() string
	// Updates 返回入站消息流（长轮询/回调都行）。通道关闭 = 驱动退出。
	// 实现方自己负责重试与背压（平台侧天然 store-and-forward：断线消息缓存在
	// 平台，重连后拉取 + corr 去重，plan §3.3）。
	Updates(ctx context.Context) <-chan Incoming
	// Send 发送一条出站消息（文本；媒体随 M3 扩展）。
	Send(ctx context.Context, msg Outgoing) error
	// Close 释放平台资源（长轮询连接等）；幂等。
	Close() error
}

// Incoming 是一条入站消息（平台 → 驱动）。
type Incoming struct {
	// ChatID 是平台侧会话键（telegram chat id / slack channel id）。
	// 它只是路由查找的索引；绑定唯一键是 DotID（ID 纪律不变）。
	ChatID string
	// ChatTitle 是展示名（群名/对话名；路由不读它）。
	ChatTitle string
	// MessageID 是平台侧消息 id——**corr 的唯一来源**（R-D2：重连重放时
	// 按它去重，平台消息 id 稳定且平台侧保证不丢）。
	MessageID string
	// SenderID / SenderName 是发送者身份（白名单判据 + 展示）。
	SenderID   string
	SenderName string
	// Text 是正文（M1 只投递文本；媒体在 M3 经 media.attach 落盘后以引用进 turn）。
	Text string
	// Quote 是被回复消息的引用锚（v30 D5 防腐契约：平台 reply 语义 → 结构化
	// QuoteRef；外部平台适配器按各自 API 解析，GUI 原生面直接带）。
	Quote *dto.QuoteRef
	// Mentions 是显式 @ 点名（v30 D5）：群聊唤醒判据的唯一结构化来源。
	Mentions []dto.MentionRef
}

// Outgoing 是一条出站消息（驱动 → 平台）。
type Outgoing struct {
	ChatID string
	Text   string
	// ReplyTo 是回复锚点（平台消息 id；空 = 新开一条）。
	ReplyTo string
	// Quote 是结构化引用回复（v30 D5）：平台 adapter 据此渲染引用块/调用平台
	// reply API；nil = 无引用。
	Quote *dto.QuoteRef
	// Mentions 是显式 @ 点名（v30 D5）：平台 adapter 据此生成平台 @ 格式。
	Mentions []dto.MentionRef
}

// incomingTimeout 是单条入站处理的兜底预算（驱动不因一个坏消息卡死主循环）。
const incomingTimeout = 30 * time.Second
