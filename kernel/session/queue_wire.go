package session_runtime

import (
	"errors"

	"github.com/RedHuang-0622/seelex/contract/dto"
)

// durable queue（lifecycle 队列）在会话域的窄端口面。
//
// 语义（见 store/queue_consume.go 的凭据协议）：应用侧把队列中**全部**
// 待发项合并成一条提升为下一轮，因此"确认/失败/恢复"都以**该轮是否已发布**
// 为凭据，而不是以队列项自己的 request_id。
//
// 所有方法都是**可选能力**：存储未装配（非 v8 布局）时一律 no-op / ok=false，
// 应用侧行为与没有 durable queue 时完全一致（队列语义是纯增强，不改变本轮仍
// 走得通的路径）。
type SessionQueuePort interface {
	// QueueEnqueueWorkspace 把排队输入（连同提交身份）镜像落盘（先队列后草稿）。
	QueueEnqueueWorkspace(projectID, sessionID, requestID, content string, clientMsgIDs []string) error
	// QueueMarkConsumedWorkspace 提升批次时把本轮实际提升的条目（clientMsgIDs）
	// 标记为该轮消费；clientMsgIDs 为空退化为全部待发项。
	QueueMarkConsumedWorkspace(projectID, sessionID, turnID string, clientMsgIDs []string) error
	// QueueRemoveWorkspace 把被撤回的条目从 durable 镜像删除（撤回落盘）。
	QueueRemoveWorkspace(projectID, sessionID string, clientMsgIDs []string) error
	// QueueReorderWorkspace 按新的排队顺序重排 durable 镜像（换序落盘）。
	QueueReorderWorkspace(projectID, sessionID string, orderedClientMsgIDs []string) error
	// QueueConfirmConsumedWorkspace 该轮已发布 → 消费项出队。
	QueueConfirmConsumedWorkspace(projectID, sessionID, turnID string) error
	// QueueFailConsumedWorkspace 该轮未发布 → 消费项内容回草稿。
	QueueFailConsumedWorkspace(projectID, sessionID, turnID string) error
	// QueueRecoverItemsWorkspace 重启恢复（条目级结果）。
	QueueRecoverItemsWorkspace(projectID, sessionID string) (dto.QueueRecoveryReport, bool, error)
}

// SessionQueueBatchPort 是 durable 队列**批量追加**的可选能力面（就绪队列整批
// commit 的落盘侧）。
//
// 单独一个接口而不是并进 SessionQueuePort：批量追加是 M2 整批提交的新配套面，
// 老宿主未装配时整批 commit 响亮失败（不静默退化成逐条落盘——那会让「整批」在
// 崩溃恢复后变成 N 次独立提交）。
type SessionQueueBatchPort interface {
	// QueueAppendBatchWorkspace 把一批排队输入按同一顺序追加到 durable 镜像。
	QueueAppendBatchWorkspace(projectID, sessionID string, items []dto.QueueCommitItem) error
}

// queuePort 解析存储侧队列能力（未装配时 ok=false）。
func (c *Coordinator) queuePort() (SessionQueuePort, bool) {
	if c == nil || c.Core == nil {
		return nil, false
	}
	port, ok := c.Core.Deps.Sessions.(SessionQueuePort)
	if !ok {
		return nil, false
	}
	return port, true
}

// QueueEnqueueInput 把一条排队输入（连同提交身份）镜像到 durable queue（失败
// 不回滚内存队列：durable queue 是崩溃兜底，不是权威；权威始终是会话域队列）。
func (c *Coordinator) QueueEnqueueInput(location Location, sessionID, content string, clientMsgIDs []string) error {
	port, ok := c.queuePort()
	if !ok {
		return nil
	}
	return port.QueueEnqueueWorkspace(location.WorkspaceID, sessionID, "", content, clientMsgIDs)
}

// QueueMarkConsumedInput 提升批次为下一轮时标记消费：只标记本轮实际提升的
// 条目（promotedIDs），避免把提升窗口里新入队或已被撤回的条目误标为本轮已发。
func (c *Coordinator) QueueMarkConsumedInput(location Location, sessionID, turnID string, promotedIDs []string) error {
	port, ok := c.queuePort()
	if !ok || turnID == "" {
		return nil
	}
	return port.QueueMarkConsumedWorkspace(location.WorkspaceID, sessionID, turnID, promotedIDs)
}

// QueueRemoveInput 把被撤回的条目从 durable 队列镜像删除（撤回必须落盘）。
func (c *Coordinator) QueueRemoveInput(location Location, sessionID string, clientMsgIDs []string) error {
	port, ok := c.queuePort()
	if !ok || len(clientMsgIDs) == 0 {
		return nil
	}
	return port.QueueRemoveWorkspace(location.WorkspaceID, sessionID, clientMsgIDs)
}

// QueueReorderInput 按新的排队顺序重排 durable 队列镜像（换序必须落盘）。
func (c *Coordinator) QueueReorderInput(location Location, sessionID string, orderedClientMsgIDs []string) error {
	port, ok := c.queuePort()
	if !ok || len(orderedClientMsgIDs) == 0 {
		return nil
	}
	return port.QueueReorderWorkspace(location.WorkspaceID, sessionID, orderedClientMsgIDs)
}

// QueueAppendBatchInput 把一批排队输入按同一顺序镜像到 durable queue（就绪队列
// 整批 commit 的落盘侧）。失败不回滚内存队列（durable queue 是崩溃兜底，不是权威）。
//
// 未装配批量落盘面时返回错误（响亮失败）：静默跳过会让崩溃后整批输入丢失。
func (c *Coordinator) QueueAppendBatchInput(location Location, sessionID string, items []dto.QueueCommitItem) error {
	if len(items) == 0 {
		return nil
	}
	if c == nil || c.Core == nil || c.Core.Deps.Sessions == nil {
		return errors.New("session runtime: durable queue batch append is not assembled")
	}
	port, ok := c.Core.Deps.Sessions.(SessionQueueBatchPort)
	if !ok {
		return errors.New("session runtime: durable queue batch append is not assembled")
	}
	return port.QueueAppendBatchWorkspace(location.WorkspaceID, sessionID, items)
}

// QueueConfirmConsumedInput 该轮快照已发布 → 消费项出队。
func (c *Coordinator) QueueConfirmConsumedInput(location Location, sessionID, turnID string) error {
	port, ok := c.queuePort()
	if !ok || turnID == "" {
		return nil
	}
	return port.QueueConfirmConsumedWorkspace(location.WorkspaceID, sessionID, turnID)
}

// QueueFailConsumedInput 该轮未发布（失败）→ 消费项内容回草稿。
func (c *Coordinator) QueueFailConsumedInput(location Location, sessionID, turnID string) error {
	port, ok := c.queuePort()
	if !ok || turnID == "" {
		return nil
	}
	return port.QueueFailConsumedWorkspace(location.WorkspaceID, sessionID, turnID)
}

// QueueRecoverInputs 重启恢复生命周期的待发项：返回"已发送未确认需重发"的
// 输入正文（顺序保持队列顺序）。ok=false = 存储未装配/非 v8（正常空操作）。
func (c *Coordinator) QueueRecoverInputs(location Location, sessionID string) ([]dto.QueueItem, bool, error) {
	port, ok := c.queuePort()
	if !ok {
		return nil, false, nil
	}
	report, ok, err := port.QueueRecoverItemsWorkspace(location.WorkspaceID, sessionID)
	if err != nil || !ok {
		return nil, ok, err
	}
	return report.Resent, true, nil
}
