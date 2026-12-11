package store

import (
	"errors"
	"time"

	"github.com/RedHuang-0622/seelex/contract/dto"
	storeroot "github.com/RedHuang-0622/seelex/store/root"
	storesession "github.com/RedHuang-0622/seelex/store/session"
)

// lifecycle 队列的「消费凭据」协议（durable queue 写入侧接线，L4 层）。
//
// 为什么需要它：应用侧把**队列里所有待发送项合并成一条**提升为下一轮
// （`combineChatRequests` 用 "\n---\n" 拼接，chat.go 的收尾提升路径），并为
// 这一整批**新造一个 requestID**（= 该轮 message 行的 TaskID）。因此队列项的
// 身份与「轮」的身份不是一对一：N 项 → 1 轮。
//
// 朴素接线的后果（两种都不可接受）：
//   - 以 item.RequestID 确认 → 已发布行的 TaskID 与项 ID 无关 → 永远确认不了
//     → 重启后 queueRecover 把已发送项当"未确认"重发 = **重复输入**；
//   - 在提升时就出队 → 提升与 message 发布之间崩溃 → 输入**彻底丢失**。
//
// 本协议把「消费」显式记录在项上（`consumed_by = turn_id`），确认/失败/恢复
// 都以「该轮是否已发布」为唯一凭据（S17/D13：凭据来自既有事实，不现造）：
//
//	queueMarkConsumed(turnID)   提升时：全部待发项 → state=sent, consumed_by=turnID
//	queueConfirmConsumed(turnID) 该轮 message 已发布 → 消费项出队（幂等）
//	queueFailConsumed(turnID)    该轮未发布（失败）→ 内容回草稿 + 出队
//	queueRecover()               重启：consumed_by 的轮已发布 → 出队；
//	                             未发布 → 回 queued 重发（README「已发送未确认
//	                             重启后重发」），并清空 consumed_by
//
// 未消费项（consumed_by 为空）在任何路径下都保持原样：恢复不得误判用户还没
// 发出的输入为"已发送"。

// queueMatchesConsumed reports whether a queued row belongs to the promoted
// batch identified by clientMsgIDs. Empty clientMsgIDs keeps the legacy
// "this whole turn" behaviour for callers that carry no submission identity.
func queueMatchesConsumed(item queueItem, clientMsgIDs []string) bool {
	if len(clientMsgIDs) == 0 {
		return true
	}
	for _, id := range item.ClientMsgIDs {
		for _, want := range clientMsgIDs {
			if id != "" && id == want {
				return true
			}
		}
	}
	return false
}

// QueueItem is the shared durable queue projection.
type QueueItem = dto.QueueItem

// QueueRecoveryReport is the compatibility name for the shared recovery DTO.
type QueueRecoveryReport = dto.QueueRecoveryReport

func queueItemView(item queueItem) QueueItem {
	return QueueItem{
		Seq:          item.Seq,
		ItemID:       item.ItemID,
		RequestID:    item.RequestID,
		TurnID:       item.ConsumedBy,
		Content:      item.Content,
		ClientMsgIDs: append([]string(nil), item.ClientMsgIDs...),
		State:        string(item.State),
		SendCount:    item.SendCount,
		CreatedAt:    item.CreatedAt,
	}
}

func queueItemsView(items []queueItem) []QueueItem {
	if len(items) == 0 {
		return nil
	}
	views := make([]QueueItem, 0, len(items))
	for _, item := range items {
		views = append(views, queueItemView(item))
	}
	return views
}

// queueMarkConsumed 只把**本轮实际提升的条目集合**标记为被 turnID 消费
// （clientMsgIDs 为空时退化为"全部 queued 项"，兼容无提交身份的调用方）。
// 判据是提交身份而不是条目状态：提升之后才入队的新输入、以及已被撤回的条目
// 都不属于本轮，绝不能被本轮"接管"后随确认出队而丢失。
func (store *storeEngine) queueMarkConsumed(key Key, turnID string, clientMsgIDs []string) error {
	if turnID == "" {
		return errors.New("session storage: queue consume requires a turn id")
	}
	store.mu(key, moduleLifecycle).Lock()
	defer store.mu(key, moduleLifecycle).Unlock()
	state, err := store.readLifecycleStateLocked(key)
	if err != nil {
		return err
	}
	marked := false
	for index := range state.Queue {
		item := state.Queue[index]
		if item.State != queueQueued || item.ConsumedBy != "" {
			continue
		}
		if !queueMatchesConsumed(item, clientMsgIDs) {
			continue
		}
		item.State = queueSent
		item.ConsumedBy = turnID
		item.SendCount++
		state.Queue[index] = item
		marked = true
	}
	if !marked {
		return nil // 幂等：没有待发项就不提交
	}
	// 草稿与队列的原子迁移（README「先队列后草稿」）：提升即清草稿。
	state.Draft = nil
	return store.publishLifecycleLocked(key, "lc-"+storeroot.RandomID(), state)
}

// QueueBatchItem 是 durable 队列批量追加的一条（正文 + 提交身份）。
//
// 它只带 durable 镜像真正需要的两样东西：正文与提交身份（client_msg_id）。附件
// 不落 durable 队列（与逐条追加口径一致：崩溃恢复回来的输入没有缩略图——宁可
// 「重启后这条排队消息没有缩略图」，也不给一条旧消息挂上不属于它的图）。
type QueueBatchItem struct {
	Content      string
	ClientMsgIDs []string
}

// QueueAppendBatchWorkspace 按同一顺序把一批排队输入追加到 durable 镜像
// （就绪队列整批 commit 的落盘侧：一次锁、一次提交，顺序与入参一致）。
//
// 自由函数而非 Router 方法：上帝类型只许收缩（plan §10.2）。非 v8 布局无操作
// （与 QueueEnqueueWorkspace 同口径）。
func QueueAppendBatchWorkspace(router *Router, projectID, sessionID string, items []QueueBatchItem) error {
	if len(items) == 0 {
		return nil
	}
	ok, err := router.withJSONRepositoryAt(projectID, func(repository *jsonRepository, projectID string) error {
		_, inner := queueAppendBatchInWorkspace(repository, Key{ProjectID: projectID, SessionID: sessionID}, items)
		return inner
	})
	if !ok {
		return err
	}
	return err
}

// queueAppendBatchInWorkspace 把一批排队输入写入 lifecycle 队列（布局门控）。
func queueAppendBatchInWorkspace(repository *jsonRepository, key Key, items []QueueBatchItem) (bool, error) {
	if !repository.active(key) {
		return false, nil
	}
	if err := queueAppendBatchItems(repository.layout, key, items); err != nil {
		return true, err
	}
	return true, nil
}

// queueRemoveItems 把被撤回的条目从 durable 镜像中删除（撤回的服务端镜像部分）。
// 撤回必须落盘，否则重启恢复会把它当"已发送未确认"重新放回队列。以自由函数
// 挂在根包（而非 storeEngine 方法）上：上帝类型只许收缩（plan §10.2）。
func queueRemoveItems(store *storeEngine, key Key, clientMsgIDs []string) error {
	store.mu(key, moduleLifecycle).Lock()
	defer store.mu(key, moduleLifecycle).Unlock()
	state, err := store.readLifecycleStateLocked(key)
	if err != nil {
		return err
	}
	state, changed := storesession.RemoveQueued(state, clientMsgIDs)
	if !changed {
		return nil
	}
	return store.publishLifecycleLocked(key, "lc-"+storeroot.RandomID(), state)
}

// queueReorderItems 把 durable 镜像按新的排队顺序重排（换序的服务端镜像部分）。
// 不落盘的话，本轮失败退回与重启恢复都会按入队顺序重建，用户换过的顺序回弹。
func queueReorderItems(store *storeEngine, key Key, orderedClientMsgIDs []string) error {
	store.mu(key, moduleLifecycle).Lock()
	defer store.mu(key, moduleLifecycle).Unlock()
	state, err := store.readLifecycleStateLocked(key)
	if err != nil {
		return err
	}
	state, changed := storesession.ReorderQueued(state, orderedClientMsgIDs)
	if !changed {
		return nil
	}
	return store.publishLifecycleLocked(key, "lc-"+storeroot.RandomID(), state)
}

// queueConfirmConsumed 该轮 message 已发布 → 该轮的消费项出队（幂等）。
func (store *storeEngine) queueConfirmConsumed(key Key, turnID string) error {
	if turnID == "" {
		return errors.New("session storage: queue confirm requires a turn id")
	}
	store.mu(key, moduleLifecycle).Lock()
	defer store.mu(key, moduleLifecycle).Unlock()
	state, err := store.readLifecycleStateLocked(key)
	if err != nil {
		return err
	}
	kept := make([]queueItem, 0, len(state.Queue))
	removed := false
	for _, item := range state.Queue {
		if item.ConsumedBy == turnID {
			removed = true
			continue
		}
		kept = append(kept, item)
	}
	if !removed {
		return nil
	}
	state.Queue = kept
	return store.publishLifecycleLocked(key, "lc-"+storeroot.RandomID(), state)
}

// queueFailConsumed 该轮未发布（失败）→ 该轮的消费项内容回草稿并出队
// （T-LC-05 的批次版：入队时"先队列后草稿"，失败时回到草稿）。
func (store *storeEngine) queueFailConsumed(key Key, turnID string) error {
	if turnID == "" {
		return errors.New("session storage: queue fail requires a turn id")
	}
	store.mu(key, moduleLifecycle).Lock()
	defer store.mu(key, moduleLifecycle).Unlock()
	state, err := store.readLifecycleStateLocked(key)
	if err != nil {
		return err
	}
	kept := make([]queueItem, 0, len(state.Queue))
	failed := make([]string, 0, len(state.Queue))
	for _, item := range state.Queue {
		if item.ConsumedBy == turnID {
			failed = append(failed, item.Content)
			continue
		}
		kept = append(kept, item)
	}
	if len(failed) == 0 {
		return nil
	}
	state.Queue = kept
	if len(kept) == 0 {
		state.Queue = nil
	}
	state.Draft = &draftItem{
		SessionID: key.SessionID,
		Content:   joinQueueContent(failed),
		State:     "发送失败退回",
		SavedAt:   time.Now().UTC(),
	}
	return store.publishLifecycleLocked(key, "lc-"+storeroot.RandomID(), state)
}

// queueItems 只读投影（UI/诊断用）。
func (store *storeEngine) queueItems(key Key) ([]queueItem, error) {
	store.mu(key, moduleLifecycle).Lock()
	defer store.mu(key, moduleLifecycle).Unlock()
	state, err := store.readLifecycleStateLocked(key)
	if err != nil {
		return nil, err
	}
	return state.Queue, nil
}

// queueRecoverItems 重启恢复（返回条目而非仅计数）：把"已发送未确认"的项
// 交回调用方重发，把"该轮已发布"的项出队。
func (store *storeEngine) queueRecoverItems(key Key) (QueueRecoveryReport, error) {
	store.mu(key, moduleLifecycle).Lock()
	defer store.mu(key, moduleLifecycle).Unlock()
	report := QueueRecoveryReport{SessionID: key.SessionID}
	resend, err := store.queueRecoverLocked(key, &report)
	if err != nil {
		return QueueRecoveryReport{}, err
	}
	report.Resent = queueItemsView(resend)
	return report, nil
}

// joinQueueContent 把失败批次的多个内容拼回一份草稿（与提升时的拼接口径
// 一致：separator 固定，便于用户可辨识地收回自己发过的内容）。
func joinQueueContent(contents []string) string {
	if len(contents) == 1 {
		return contents[0]
	}
	joined := ""
	for index, content := range contents {
		if index > 0 {
			joined += "\n---\n"
		}
		joined += content
	}
	return joined
}

// ---------- 仓库层（布局门控） ----------

// queueEnqueueWorkspace 把一条排队输入（连同提交身份）写入 lifecycle 队列（布局门控）。
func (repository *jsonRepository) queueEnqueueWorkspace(key Key, requestID, content string, clientMsgIDs []string) (bool, error) {
	if !repository.active(key) {
		return false, nil
	}
	if err := repository.layout.queueEnqueue(key, requestID, content, clientMsgIDs); err != nil {
		return true, err
	}
	return true, nil
}

func (repository *jsonRepository) queueMarkConsumedWorkspace(key Key, turnID string, clientMsgIDs []string) (bool, error) {
	if !repository.active(key) {
		return false, nil
	}
	if err := repository.layout.queueMarkConsumed(key, turnID, clientMsgIDs); err != nil {
		return true, err
	}
	return true, nil
}

// queueRemoveInWorkspace 把撤回的条目从 durable 镜像删除（布局门控）。
func queueRemoveInWorkspace(repository *jsonRepository, key Key, clientMsgIDs []string) (bool, error) {
	if !repository.active(key) {
		return false, nil
	}
	if err := queueRemoveItems(repository.layout, key, clientMsgIDs); err != nil {
		return true, err
	}
	return true, nil
}

// queueReorderInWorkspace 把 durable 镜像按新顺序重排（布局门控）。
func queueReorderInWorkspace(repository *jsonRepository, key Key, orderedClientMsgIDs []string) (bool, error) {
	if !repository.active(key) {
		return false, nil
	}
	if err := queueReorderItems(repository.layout, key, orderedClientMsgIDs); err != nil {
		return true, err
	}
	return true, nil
}

func (repository *jsonRepository) queueConfirmConsumedWorkspace(key Key, turnID string) (bool, error) {
	if !repository.active(key) {
		return false, nil
	}
	if err := repository.layout.queueConfirmConsumed(key, turnID); err != nil {
		return true, err
	}
	return true, nil
}

func (repository *jsonRepository) queueFailConsumedWorkspace(key Key, turnID string) (bool, error) {
	if !repository.active(key) {
		return false, nil
	}
	if err := repository.layout.queueFailConsumed(key, turnID); err != nil {
		return true, err
	}
	return true, nil
}

func (repository *jsonRepository) queueItemsWorkspace(key Key) ([]QueueItem, bool, error) {
	if !repository.active(key) {
		return nil, false, nil
	}
	items, err := repository.layout.queueItems(key)
	if err != nil {
		return nil, true, err
	}
	return queueItemsView(items), true, nil
}

func (repository *jsonRepository) queueRecoverItemsWorkspace(key Key) (QueueRecoveryReport, bool, error) {
	if !repository.active(key) {
		return QueueRecoveryReport{}, false, nil
	}
	report, err := repository.layout.queueRecoverItems(key)
	if err != nil {
		return QueueRecoveryReport{}, true, err
	}
	return report, true, nil
}
