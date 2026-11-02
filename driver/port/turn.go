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
type TurnControl interface {
	BeginGracefulShutdown()
	AnyChatRunning() bool
	CancelAllChats()
	CancelChat(requestID string) bool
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
// SubmitToSessionWithImages 是同一个 owner 的带图入口：图片元数据由端口按会话
// 媒体分区解析后传入，随这条输入一起落进用户消息（对话区据此画出缩略图）。
//
// 注意与 `Submitter`（`local.go`）的分界：那一个是"提交给**当前视图**会话"，
// 视图会话是前端本地状态，永不过界（plan §1 第 17 行）。
type SessionSubmitter interface {
	SubmitToSession(ctx context.Context, sessionID, text string) error
	SubmitToSessionWithImages(ctx context.Context, sessionID, text string, images []dto.ComposerImage) error
}
