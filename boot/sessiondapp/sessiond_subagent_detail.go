package sessiondapp

// sessiond_subagent_detail.go —— `execution.subagent_detail`（v25）在**宿主侧**的落点。
//
// 数据 owner 只有一个：`application/execution/subagentview.Coordinator.SubagentDetail`
// （子代理节点详情与 async 作业详情的唯一实现——mono 时代 GUI 直接调它，split 形态下
// GUI 经板走 host.invoke 隧道调到这里，判据零复制）。本文件只做搬运：解参 → 校验 →
// 调 Coordinator → 原样回（protocol.SubagentDetail）。状态/字节/末行/输出尾窗口的
// 判据都在 owner 里，这里新增一处判据就是第二份实现（复用纪律 §8）。
//
// session_id 在这里是**路由事实**：板已经按它选中了本宿主，宿主判据不读它
// （async 句柄按命名空间进程内单调，子代理节点按 id 自含解析——与 mono 同一口径）。
// 仍校验两段必填：坏参数在宿主侧也显式失败，不靠板侧判据兜底。

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/RedHuang-0622/seelex/application/assembly"
	apphub "github.com/RedHuang-0622/seelex/application/hub"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
)

// SessionSubagentDetailInvocations registers the v25 detail read on the host.
//
// 未装配 subagentview（ComponentsFor 返回的 SubagentView 为 nil）时返回 nil：
// 板子会转述宿主的 METHOD_NOT_IMPLEMENTED——"这个宿主不提供详情"是准确答案，
// 比一个恒空的成功回执诚实（与 SessionGoalInvocations 同一姿势）。
func SessionSubagentDetailInvocations(sessionAssembly *SessionAssembly) map[string]InvokeHandler {
	if sessionAssembly == nil || sessionAssembly.Application == nil {
		return nil
	}
	components := assembly.ComponentsFor(sessionAssembly.Application)
	coordinator := components.Execution.SubagentView
	if coordinator == nil {
		return nil
	}
	return map[string]InvokeHandler{
		apphub.UnitMethodSubagentDetail: func(ctx context.Context, raw json.RawMessage) (any, error) {
			var params contracthub.SubagentDetailParams
			if err := json.Unmarshal(raw, &params); err != nil {
				return nil, fmt.Errorf("subagent detail params: %w", err)
			}
			params.SessionID = strings.TrimSpace(params.SessionID)
			params.NodeID = strings.TrimSpace(params.NodeID)
			if err := params.Validate(); err != nil {
				return nil, err
			}
			return coordinator.SubagentDetail(params.NodeID)
		},
	}
}
