package server

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/RedHuang-0622/seelex/application/hub/units/subagentunit"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
)

// 本文件是 `execution.subagent_list`（驱动 → 板，纯读、幂等）在板侧的落点。
//
// 数据源**只有一个**：索引行里的 `SessionEntry.Subsessions`
// （`contract/hub/board.go` 的可选投影，阶段 2 已把身份 + `Seq` + `State` 填进去）。
// 三条不许（docs/2026-11-09-subsession-dataflow §6.3/§6.4 的分界线）：
//   - **不建第二份子会话索引**：索引投影已经是唯一一份，多一份就得谈同步；
//   - **不向 worker 现场问**：列表走投影、详情走 `host.query{op:"subagent.detail"}` 的推送增量。
//     现场问会让一次翻列表变成 N 次跨进程往返，且宿主不在线时列表直接不可读；
//   - **不扫事件库**（`host.append` 时间线）：高频读数不该扫时间线，那是"回放一遍历史换列表"。
//
// 归属解析也不在这里新开一条路：本方法只按**请求里的 session_id** 取索引行
// （`s.sessionEntry`，与 `session.snapshot`/`session.history` 同一条读取路径），
// 不碰"会话 → 进程"的查找（那条归属解析只许 `sendHostFrame`/`hostConn` 那一族做）。
//
// 与 `board.state` **同源同形**：`boardStateResult.Sessions[].subsessions` 就是
// `SessionEntry.Subsessions` 原样序列化（`handleBoardState` 只经 `s.enrich` 补 busy 理由，
// 不碰 Subsessions），这里回的就是同一条投影里的同一类型 `SubsessionSummary`。
// 因此**不另定义 DTO**：回执直接是 `contracthub.SubagentListResult`。
// 为什么不把两条读面合并成一条：board.state 是**整块板**的快照（要 List + LRU 读数 +
// 索引重建报告），而这里是**单个会话**的一次有界读（Get 一行就够）。
// 合并会让"翻一个会话的子代理"变成"先把整块板扫一遍"，而驱动要的只是这一行。
//
// 线上现状（wi-m4-rest-faces 记账）：这是 `subagentunit` **唯一**一条驱动可调的方法，
// 三处对照齐全（契约 / 本文件的 handler / `driver/hubclient` 的 `(*Client).SubagentList`），
// 客户端侧台账在 `driver/hubclient/rest_faces.go` 的 `Subagents` 一格，判据在
// `test/driver_rest_faces_test.go`。同 unit 的 `SubagentInspector`（本进程记录与清理）不在线上。

// handleExecutionSubagentList 按会话读子代理列表。
//
// 纯读幂等的三件事（判据 4 打在这里）：
//  1. 只 `Index.Get` 一次，**不 Put**、不改索引（`Subsessions` 是拷出去的副本，
//     调用方 serialize 之后与索引行毫无共享）；
//  2. **不斥计数器**：`SubsessionCount` 只由 `spawned`/`exited` 的 ±delta 维护，
//     列表一个字都不碰；
//  3. **不摸 `LastActiveAt`**：读面不是活动（与 session.list / board.state 同一纪律，
//     否则空闲会话永远淘汰不掉，D13/§4.5 第 5 条）。
//
// 也不在 `sweepTrigger` 的白名单里：这条读面不该顺带触发淘汰扫描（那是写判定的前奏）。
func handleExecutionSubagentList(ctx context.Context, s *Server, _ *connState,
	frame contracthub.Frame) (any, *contracthub.ProtocolError) {
	var params contracthub.SubagentListParams
	if err := json.Unmarshal(paramsOrEmpty(frame), &params); err != nil {
		return nil, protocolError(LocalCodeBadFrame,
			"execution.subagent_list 参数无法解析: "+err.Error(),
			`参数形如 {"session_id":"s-..."}`)
	}
	params.SessionID = strings.TrimSpace(params.SessionID)
	if err := params.Validate(); err != nil {
		// 空 session_id 回本地 BAD_FRAME：契约里这条读面没有"全部会话"的语义，
		// 板子不该替驱动猜是哪个会话（13 个协议错误码一个都不加）。
		return nil, protocolError(LocalCodeBadFrame,
			"execution.subagent_list 参数非法: "+err.Error(),
			`参数形如 {"session_id":"s-..."}`+"；想看这块板有哪些会话用 session.list / board.state")
	}
	entry, protocol := s.sessionEntry(ctx, params.SessionID, contracthub.MethodExecutionSubagentList)
	if protocol != nil {
		return nil, protocol
	}
	// 回执形状直接取契约类型；`SessionID` 用索引行的身份（Get 就是按请求里的 ID 取的，
	// 两者逐字相同，回索引行的那一个是为了让回执自证"读的是哪一行投影"）。
	//
	// 形状判据（空集合回 `[]`、与索引行不共享底层数组）在
	// `subagentunit.ListProjection`；这里只调用，不重复判断。
	result := contracthub.SubagentListResult{
		SessionID:   entry.SessionID,
		Subsessions: subagentunit.ListProjection(entry.Subsessions),
	}
	// 不在这里调 result.Validate()：索引行在 Put 时已经逐条校验过摘要（`SessionEntry.Validate`），
	// 再校验一遍既拿不到新信息，还会把"索引里有一行坏数据"变成这条读面的失败。
	return &result, nil
}

// nonNilSubsessions 保证"没有子进程"回的是 `[]` 而不是 `null`。
//
// **搬家说明**：形状判据已经搬到 `subagentunit.ListProjection`（M3
// `wi-m3-server-narrow`）。这个名字保留下来只是因为它是既有判据
// （`subsession_test.go` 直接调它）直接用的名字；方法体一条语句、零判据，
// 谁在这里加第一个 `if`，谁就把判据复制成了第二份。
func nonNilSubsessions(subsessions []contracthub.SubsessionSummary) []contracthub.SubsessionSummary {
	return subagentunit.ListProjection(subsessions)
}
