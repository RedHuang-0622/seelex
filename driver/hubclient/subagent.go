package hubclient

import (
	"context"
	"fmt"

	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
	protocol "github.com/RedHuang-0622/seelex/contract/protocol"
)

// 本文件是**子代理读面**的客户端实现：`execution.subagent_list`（列表）与
// `execution.subagent_detail`（详情，v25）两条命令（驱动 → 板，纯读、幂等）。
// 前者是 `port.Subagents` 的线上实现，后者是 `port.SubagentDetailReader` 的线上
// 实现，编译期断言在 `client.go`。
//
// 三条口径（与 `read.go` 的读面同一套，别在这里另立一套）：
//   - 参数本地先 `Validate()`：`session_id`/`node_id` 空着就发出去，只会换回一条
//     `BAD_FRAME`，让"驱动写错了"看起来像"板子坏了"；
//   - **回执要验收**：列表回执 `SubagentListResult.Validate()` 逐条校验摘要
//     （`sub_id` 必填、state 在词表内）。板子回了一份不合法的摘要时，驱动宁可报错
//     也不要把坏行画成"没有子代理"——后者会让人以为子进程根本没起来。详情回执的
//     形状核在板侧已做（解不开 protocol.SubagentDetail 显式 READ_FAILED），
//     "不在册"（Found=false）是合法答案，驱动原样交给弹窗，不折成错误；
//   - **协议错误原样上传**：未知会话回 `SESSION_NOT_FOUND`，这里不包装、不压平，
//     `CodeOf` 才分得出"会话不在了"（该重读列表）与"板子坏了"（该等重连）。

// SubagentList 读某个会话名下的子代理摘要列表（`execution.subagent_list`）。
//
// 空列表 = 该会话没有子代理（合法常态，板子回 `"subsessions":[]` 而不是 null）。
// 会话不存在时返回的错误是板子的协议错误（`SESSION_NOT_FOUND`），不是本地错误。
func (c *Client) SubagentList(ctx context.Context, sessionID string) (contracthub.SubagentListResult, error) {
	params := contracthub.SubagentListParams{SessionID: sessionID}
	if err := params.Validate(); err != nil {
		return contracthub.SubagentListResult{}, err
	}
	reply, err := c.call(ctx, contracthub.MethodExecutionSubagentList, params)
	if err != nil {
		// 不包一层：`*contracthub.ProtocolError` 必须能被 errors.As 取出来。
		return contracthub.SubagentListResult{}, err
	}
	var result contracthub.SubagentListResult
	if err := reply.DecodeResult(&result); err != nil {
		return contracthub.SubagentListResult{}, fmt.Errorf("execution.subagent_list 回执无法解析: %w", err)
	}
	if err := result.Validate(); err != nil {
		return contracthub.SubagentListResult{}, fmt.Errorf("execution.subagent_list 回执不合法: %w", err)
	}
	return result, nil
}

// SubagentDetail 读一个子代理节点/后台作业行的详情（`execution.subagent_detail`，v25）。
//
// `sessionID` 是隧道路由键（板按它把请求转发到归属 sessiond），`nodeID` 是宿主侧
// 行身份（`async:<句柄>` 或子代理节点 id），板不解释。作业已结束被驱逐时回执的
// `Async.Found=false`——这是"不在册"的准确答案，不是错误。
func (c *Client) SubagentDetail(ctx context.Context, sessionID, nodeID string) (*protocol.SubagentDetail, error) {
	params := contracthub.SubagentDetailParams{SessionID: sessionID, NodeID: nodeID}
	if err := params.Validate(); err != nil {
		return nil, err
	}
	reply, err := c.call(ctx, contracthub.MethodExecutionSubagentDetail, params)
	if err != nil {
		// 不包一层：`*contracthub.ProtocolError` 必须能被 errors.As 取出来。
		return nil, err
	}
	var result protocol.SubagentDetail
	if err := reply.DecodeResult(&result); err != nil {
		return nil, fmt.Errorf("execution.subagent_detail 回执无法解析: %w", err)
	}
	return &result, nil
}
