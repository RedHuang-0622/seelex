// fork（M3）：fork session 与 fork subagent。
//
// 事实模型（my_design §4 I7/§8）：
//   - fork 起点必须 ≥ LRU watermark；拷贝 [watermark, from_message_id] 实际
//     行；更早区间由摘要承接（显式报错，不静默截断，T-FK-03）；
//   - fork session = 独立会话，子会话建立自己的 metadata；队列与 draft 不
//     拷贝（T-FK-01）；
//   - fork subagent = session/subagent_<hash>/ 子树（metadata/message/event
//     同构），无独立 big_tool_result（复用主会话 blob，T-FK-05/06）。
//
// 两条路的继承策略不同，改动前先认路（应用侧声明见
// application/core/session_runtime/fork.go 头部）：
//   - fork session：深拷贝 + 子会话自己的 refs 索引；应用侧
//     `Coordinator.PrepareFork` 把可达 ref 裁到切断点，读取受索引约束——
//     `jsonRepository.ReadToolResult` 对不在索引里的 ref 返回 not-exist；
//   - fork subagent：复用主会话 blob（T-FK-05/06），派发链不经过应用侧
//     `Coordinator.PrepareFork`，因此没有"按 ref 裁剪可达集合"这一步。
package store

import (
	"encoding/json"
	"errors"
	storeroot "github.com/RedHuang-0622/seelex/store/root"
	"os"
	"path/filepath"

	storesession "github.com/RedHuang-0622/seelex/store/session"
)

// forkCommitID 将「一次逻辑操作」映射成幂等凭据（§2.0 规则 4、
// D13）。凭据必须由操作身份推出而非存储层现造：随机 → 发布失败后的重放认不出
// 同一操作而留下重复行；常量 → 不同操作互判重复而整次丢弃。
func forkCommitID(childKey Key) string { return "fork-" + childKey.SessionID }

// forkSession 从父会话 fromSeq 深拷贝独立子会话（起点 ≥ watermark）。
func (store *storeEngine) forkSession(parentKey, childKey Key, fromSeq uint64) error {
	retention, err := store.readRetentionHead(parentKey)
	if err != nil {
		return err
	}
	childExists := false
	if _, err := store.readMessageHead(childKey); err == nil {
		childExists = store.sessionExists(childKey)
	}
	if err := storesession.ValidateForkStart(
		parentKey.ProjectID, parentKey.SessionID, childKey.ProjectID, childKey.SessionID,
		retention.WatermarkSeq, fromSeq, childExists,
	); err != nil {
		return err
	}
	rows, err := store.readRows(parentKey, 1, fromSeq)
	if err != nil {
		return err
	}
	commitID := forkCommitID(childKey)
	if len(rows) > 0 {
		copied := make([]Event, len(rows))
		for index := range rows {
			copied[index] = rows[index]
			copied[index].CommitID = commitID
		}
		if _, err := store.messageCommit(childKey, commitID, copied); err != nil {
			_ = os.RemoveAll(store.sessionRoot(childKey))
			return err
		}
	} else if _, err := store.messageCommit(childKey, commitID, nil); err != nil {
		return err
	}
	// 栈快照：按 history 锚重建「该点」的栈（active 只含进入坐标 ≤ from 的条目，
	// 归档只含弹栈坐标 ≤ from 的条目，T-FK-02）。
	journal := store.stackJournal()
	store.dropSessionCaches(childKey)
	var snapshot []StackItemRecord
	for _, kind := range []StackKind{StackKindPlan, StackKindTask, StackKindGoal} {
		active, archived, err := stackSnapshotAt(journal, parentKey, kind, fromSeq)
		if err != nil {
			_ = os.RemoveAll(store.sessionRoot(childKey))
			return err
		}
		snapshot = append(snapshot, active...)
		if err := stackRestoreSnapshot(journal, childKey, kind, active, archived); err != nil {
			_ = os.RemoveAll(store.sessionRoot(childKey))
			return err
		}
	}
	// 父会话写 fork EVENT（审计/血缘）。
	payload, _ := json.Marshal(map[string]any{
		"child_id": childKey.SessionID, "child_kind": "fork_session",
		"from_message": lastMessageID(rows),
		"copy_range":   map[string]any{"from_seq": uint64(1), "to_seq": fromSeq},
		"stack_items":  len(snapshot),
	})
	_, _ = store.structuralEventCommit(parentKey, commitID, []structuralEvent{{
		Kind: structuralEventFork, AnchorSeq: fromSeq, AnchorMessageID: lastMessageID(rows), Payload: payload,
	}})
	return nil
}

func lastMessageID(rows []Event) string {
	if len(rows) == 0 {
		return ""
	}
	return rows[len(rows)-1].MessageID
}

func (store *storeEngine) sessionExists(key Key) bool {
	_, err := os.Stat(filepath.Join(store.sessionRoot(key), "metadata", "guide.json"))
	return err == nil
}

// deleteSession 删除整个会话目录（Reset/归档语义；显式键路径）。目录删除后
// 会话级内存读投影必须作废，否则读者会继续看到已删除会话的栈投影。
// 写权边界（D11）：sessiond 不得删别人的会话（显式拒绝，见 writescope.go）。
func (store *storeEngine) deleteSession(key Key) error {
	if err := guardWriteScope(store, key, "删除"); err != nil {
		return err
	}
	root := store.sessionRoot(key)
	if _, err := os.Stat(root); errors.Is(err, os.ErrNotExist) {
		return nil
	}
	defer store.dropSessionCaches(key)
	return storeroot.RemoveAllWithBackoff(root)
}
