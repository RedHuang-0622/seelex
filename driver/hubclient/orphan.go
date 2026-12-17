package hubclient

import (
	"context"
	"fmt"
	"time"

	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
	"github.com/RedHuang-0622/seelex/driver/port"
)

// 本文件是**孤儿审批处置面**（`orphan.list` / `orphan.dispose`，契约 v4）的客户端。
//
// 两条纪律：
//   - 客户端**不判断孤儿**：是不是孤儿由板子拿盘面事实与活宿主表算，客户端只画
//     板子给的依据（`Basis`）。在本地再判一次，两个判据迟早给出相反的答案；
//   - 客户端**不缓存清单**：作废/认领之后必须重新 list——缓存一份会让人对着
//     已经处置过的卡再点一次。

// ListOrphans 拉孤儿清单（`orphan.list`）。
func (c *Client) ListOrphans(ctx context.Context) (port.OrphanList, error) {
	reply, err := c.call(ctx, contracthub.MethodOrphanList, map[string]any{})
	if err != nil {
		return port.OrphanList{}, err
	}
	var result contracthub.OrphanListResult
	if err := reply.DecodeResult(&result); err != nil {
		return port.OrphanList{}, fmt.Errorf("orphan.list 回执无法解析: %w", err)
	}
	return port.OrphanList{
		Approvals:   orphanApprovalsOf(result.Approvals),
		Claimed:     orphanApprovalsOf(result.Claimed),
		Failures:    append([]string(nil), result.Failures...),
		GeneratedAt: result.GeneratedAt,
	}, nil
}

// DisposeOrphan 处置一笔孤儿审批（`orphan.dispose`）。
//
// 回执里的 LedgerID 为空表示**没有入账**——驱动必须把那当成失败画，不许画成
// "已处理"：账本是这次处置唯一的凭证。
func (c *Client) DisposeOrphan(ctx context.Context, request port.OrphanDisposeRequest) (port.OrphanDisposeReceipt, error) {
	params := contracthub.OrphanDisposeParams{
		SessionID:   request.SessionID,
		DecisionID:  request.DecisionID,
		Action:      request.Action,
		Reason:      request.Reason,
		Actor:       request.Actor,
		Surface:     request.Surface,
		ClientMsgID: request.ClientMsgID,
	}
	if err := params.Validate(); err != nil {
		// 本地能判死的参数不发给板子（同 Snapshot 的取向）。
		return port.OrphanDisposeReceipt{}, err
	}
	reply, err := c.call(ctx, contracthub.MethodOrphanDispose, params)
	if err != nil {
		return port.OrphanDisposeReceipt{}, err
	}
	var result contracthub.OrphanDisposeResult
	if err := reply.DecodeResult(&result); err != nil {
		return port.OrphanDisposeReceipt{}, fmt.Errorf("orphan.dispose 回执无法解析: %w", err)
	}
	return port.OrphanDisposeReceipt{
		Accepted:   result.Accepted,
		SessionID:  result.SessionID,
		DecisionID: result.DecisionID,
		Action:     result.Action,
		LedgerID:   result.LedgerID,
		Durable:    result.Durable,
		Rewoken:    result.Rewoken,
		Note:       result.Note,
	}, nil
}

func orphanApprovalsOf(rows []contracthub.OrphanApproval) []port.OrphanApproval {
	out := make([]port.OrphanApproval, 0, len(rows))
	for _, row := range rows {
		approval := port.OrphanApproval{
			SessionID:  row.SessionID,
			DecisionID: row.DecisionID,
			OpenedAt:   row.OpenedAt,
			OpenedSeq:  row.OpenedSeq,
			Basis: port.OrphanBasis{
				OnDiskUnclosed: row.Basis.OnDiskUnclosed,
				OpenerHostDown: row.Basis.OpenerHostDown,
				OpenerHost:     row.Basis.OpenerHost,
				OpenerEpoch:    row.Basis.OpenerEpoch,
				LiveHost:       row.Basis.LiveHost,
				ObservedAt:     row.Basis.ObservedAt,
			},
			Reason:     row.Reason,
			Reattached: row.Reattached,
		}
		if row.Interaction != nil {
			options := make([]port.InteractionOption, 0, len(row.Interaction.Options))
			for _, option := range row.Interaction.Options {
				options = append(options, port.InteractionOption{ID: option.ID, Label: option.Label})
			}
			approval.Interaction = &port.Interaction{
				ID:       row.Interaction.ID,
				Question: row.Interaction.Question,
				Options:  options,
				Risk:     row.Interaction.Risk,
				ToolName: row.Interaction.ToolName,
				Preview:  row.Interaction.Preview,
				Timeout:  time.Duration(row.Interaction.TimeoutMS) * time.Millisecond,
				// 盘面事实（approval.opened 的载荷）自带提案：孤儿卡同样必须交出证据面，
				// "宿主不在了"不是"可以看不到理由"。
				Proposal:  append(row.Interaction.Proposal[:0:0], row.Interaction.Proposal...),
				Execution: append(row.Interaction.Execution[:0:0], row.Interaction.Execution...),
			}
		}
		out = append(out, approval)
	}
	return out
}
