package port

import (
	"context"

	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
)

// 本文件是**子代理读面**的驱动端口：一条线上方法 `execution.subagent_list`
// （驱动 → 板，纯读、幂等，只按会话过滤）。
//
// 两件事要说清（这两条都是本轮 wi-m3-wire 的判断，不是随手写的）：
//
//  1. **返回值就是契约类型，不复刻一份投影**。`Reads` / `Orphans` 那些端口用的
//     是本包自己的投影（`Snapshot` / `OrphanApproval`），因为它们的消费端是 TUI 的
//     历史形状（`protocol.Snapshot`）与孤儿面板，投影能砍掉驱动用不到的字段。
//     子代理读面反过来：渲染侧（`tui.SubagentLister`）已经**逐字**对齐
//     `contracthub.SubagentListResult`（"不自造 DTO"是 m3-front 的定论），再在
//     本包刻一份同形结构，就得在装配层加一层只会丢信息的转换，且以后契约加字段时
//     要改三处——那是第二份真相。所以这里直接用契约类型：**它不是实现包类型，
//     是线上形状本身**（依赖纪律见 `test/driver_imports_test.go`：驱动只该认
//     `contract/hub`）。
//
//  2. **带 ctx 与 error**：这是跨进程的一次读，"板子不在了"与"这个会话没有子代理"
//     必须是两件可区分的事（空列表是合法常态，err 非 nil 才是读失败）。
//
// 错误口径（与 `Reads` / `Answers` 一致）：板子的协议错误**原样上传**，不压平成
// 普通 error——`hubclient.CodeOf` 要靠它分出 `SESSION_NOT_FOUND`（会话不在了）与
// `BAD_FRAME`（驱动写错了）。
type Subagents interface {
	// SubagentList 读某个会话名下的子代理摘要列表（空列表 = 没有子代理，合法常态）。
	//
	// 摘要的 `State` / `Seq` / `UpdatedAt` 由板侧 `host.subsession.progress` 维护进
	// 同一份索引投影，所以"列表"与"详情"是同一份读数，不需要第二条通道。
	SubagentList(ctx context.Context, sessionID string) (contracthub.SubagentListResult, error)
}

// —— 线上现状（wi-m4-rest-faces 记账，台账 = `driver/hubclient/rest_faces.go` 的 `Subagents` 一格）——
//
// 三处对照**齐全**：契约 `contracthub.MethodExecutionSubagentList`（v7 起就在）、板侧
// `application/hub/server/subagent_rpc.go` 的 `handleExecutionSubagentList`、客户端
// `driver/hubclient/subagent.go` 的 `(*Client).SubagentList` → **已上线**
// （`test/driver_ports_grade_test.go` 记 `portWired`，线上方法名就是本文件正文那条）。
//
// 面板的"进度"不是第二条驱动方法：`host.subsession.progress`（host → board）把 state/seq
// 维护进同一份索引投影，所以"列表"与"详情"读的是同一份事实。真管道往返（空列表是合法常态）
// 与负向（未知会话 `SESSION_NOT_FOUND`、空 session_id 客户端就先拒）见
// `test/driver_rest_faces_test.go`。
