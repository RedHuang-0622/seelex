package port

// turn.go —— 一轮输入的接受、取消、待批裁决（owner：`application/input` /
// `application/lifecycle` / `application/session`；板侧 unit：turnunit）。
//
// 三个接口都属于"一轮的生命周期"，但**主责不同**，所以不合并：
//
//	TurnControl         → turn.off / board.shutdown（本地视图态的两格不过界）
//	InteractionResolver → interaction.answer
//	SessionSubmitter    → turn.on{session_id}
//
// 形状来源：`gui/dependencies.go` 的同名接口（D2）。

import (
	"context"

	"github.com/RedHuang-0622/seelex/contract/dto"
)

// TurnControl 是回合与进程级活动面（唯一 owner：`application/lifecycle` 的
// Application）：关窗前的停机闸门、空闲等待、单会话/全会话取消。
//
// 五条方法都在同一个 owner 里，因此可以是一个端口；`AnyChatRunning` 读的是
// **全部会话单元**的权威状态（视图空闲、后台在跑也算活动），关窗路径不看快照
// 里的视图回合状态。
//
// 过界判定（plan §1 第 18 行）：`CancelChat` = `turn.off`、
// `BeginGracefulShutdown`/`CancelAllChats` = `board.shutdown`（boardunit 收口）；
// `AnyChatRunning` / `WaitForIdle` 读的是**本进程**的视图状态，不过界。
//
// D23：五条方法都带 `ctx` 作首参（端口是跨进程契约）。`beginGracefulShutdown` /
// `cancelAllChats` 这类零返回值的收口方法在 mono 形态下确实用不上 `ctx`，但那由
// `boot` 的适配器一行丢弃并写明理由，不在契约面上留一格异形。
type TurnControl interface {
	// BeginGracefulShutdown 是纯状态位写（置 draining）——本进程的视图态，没有可
	// 失败的动作，因此不返回 error（D21）。
	BeginGracefulShutdown(ctx context.Context)
	// AnyChatRunning 读本进程的会话单元状态（纯内存读），不返回 error（D21）。
	AnyChatRunning(ctx context.Context) bool
	// CancelAllChats 遍历已登记的 cancel 闭包逐个调用（纯内存动作，单个闭包无法
	// 失败），不返回 error（D21）；要"知道有没有停掉东西"请用 CancelChat。
	CancelAllChats(ctx context.Context)
	// CancelChat 是 `turn.off`：停掉当前视图会话的运行中回合。它在 split 形态下真的
	// 会失败（板子不可达 / 回执 accepted=false），mono 形态下也有"没有可停的回合"，
	// 所以带 error（D21）；bool 仍是"这一次真的停掉了回合"。
	CancelChat(ctx context.Context, requestID string) (bool, error)
	WaitForIdle(ctx context.Context) error
}

// InteractionResolver 裁决一条待决交互（唯一 owner：`application/session` 的
// InteractionApplication）。
type InteractionResolver interface {
	Resolve(ctx context.Context, interactionID, optionID string) error
}

// SessionSubmitter 向**指定**会话提交输入（唯一 owner：`application/session`
// 的 SubmitApplication）；与视图会话无关，因此显式带 sessionID。
//
// SubmitToSessionWithImages 是同一个 owner 的带图入口。mono 实现接收媒体 owner
// 解析出的元数据；split 实现把 ref 带到 `turn.on.attachments`，由目标 sessiond
// 在同一会话媒体分区解析，随这条输入一起落进用户消息。任何实现都不得在没有
// 图片通道时降级成纯文本提交。
//
// 注意与 `Submitter`（`local.go`）的分界：那一个是"提交给**当前视图**会话"，
// 视图会话是前端本地状态，永不过界（plan §1 第 17 行）。
type SessionSubmitter interface {
	SubmitToSession(ctx context.Context, sessionID, text string) error
	SubmitToSessionWithImages(ctx context.Context, sessionID, text string, images []dto.ComposerImage) error
}
