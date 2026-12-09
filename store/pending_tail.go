package store

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"path/filepath"
	"sort"
	"time"

	storesession "github.com/RedHuang-0622/seelex/store/session"
)

// 草稿尾部（seq_draft）—— message 通道里「已 append、head 未发布」的那一段。
//
// 口径（与 my_design §2.0 规则 4、§3 message 通道一致）：
//   - head.LastSeq 是**发布点**：seq <= head.LastSeq = 已提交、对读者可见；
//   - seq >  head.LastSeq = 未提交草稿：写盘顺序先于发布点推进。提交路径
//     （reapUnpublishedLocked）按「未提交 ⇒ 清理」处理，避免与重试行重复；
//   - 崩溃后这段草稿**可以**被救回，但**绝不能被隐式提升**为已提交
//     （head_self_heal 的 D2 红线：读者自愈不得提升「append 完成但 head
//     未发布」的行）。因此只有本文件的**显式恢复入口**允许推进发布点。
//
// 恢复前置条件（基座校验）：草稿尾部必须恰好是发布点的连续后续——首行
// seq == head.LastSeq+1，且逐行 +1。任一条件不成立 = 基座断裂：只报告、
// 不发布、不隐式清理（把决策留给应用，清理走显式丢弃入口）。
const (
	PendingTailClean       = storesession.PendingTailClean
	PendingTailRecoverable = storesession.PendingTailRecoverable
	PendingTailRecovered   = storesession.PendingTailRecovered
	PendingTailGap         = storesession.PendingTailGap
	PendingTailDiscarded   = storesession.PendingTailDiscarded
	PendingTailIncomplete  = storesession.PendingTailIncomplete
)

// PendingTailReport 是一次草稿尾部探测/恢复的结果快照。
//
// Rows 是草稿行正文（按 seq 升序）；ExtraShards 是 head 未索引的分片文件
// 名（整个文件都是草稿，典型来源：分片滚动后、head 发布前崩溃）。
type PendingTailReport = storesession.PendingTailReport

// ---------- 探测 ----------

// messageShardFilesLocked 列出 message 目录下的分片文件，按文件名解析出的
// from_seq 升序（调用方持 messageMu）。
func (store *storeEngine) messageShardFilesLocked(key Key) ([]string, error) {
	return storesession.ListMessageShardFiles(store.messageDir(key))
}

// pendingTailLocked 读出「seq > head.LastSeq」的全部物理行（调用方持
// messageMu）。返回的 duplicate=true 表示同一 seq 被多个分片承载（数据
// 层面的不一致，只能报告不能发布）。
func (store *storeEngine) pendingTailLocked(key Key, head messageHead) ([]Event, []string, bool, error) {
	return scanPendingTailAt(store.messageDir(key), head)
}

// scanPendingTailAt 是草稿段读取的唯一实现（会话目录寻址，不依赖 Key/锁）：
// 启动扫描按枚举出的会话根调用它，普通探测按 key 调用 pendingTailLocked。
func scanPendingTailAt(dir string, head messageHead) ([]Event, []string, bool, error) {
	indexed := make(map[string]shardInfo, len(head.Shards))
	for _, shard := range head.Shards {
		indexed[filepath.Clean(shard.Path)] = shard
	}
	names, err := storesession.ListMessageShardFiles(dir)
	if err != nil {
		return nil, nil, false, err
	}
	var rows []Event
	var extra []string
	seen := make(map[uint64]bool)
	duplicate := false
	for _, name := range names {
		path := filepath.Join(dir, name)
		shard, isIndexed := indexed[filepath.Clean(name)]
		var fileRows []Event
		if !isIndexed {
			// head 未索引的分片文件：整个文件都是草稿（分片滚动后崩溃）。
			extra = append(extra, name)
			fileRows, err = readMessageRowsFileAt(path)
		} else if shard.Bytes > 0 && fileSize(path) > shard.Bytes {
			// 已发布前缀的字节数可信：只读发布点之后的新后缀。
			fileRows, err = readMessageRowsFileAtOffset(path, shard.Bytes)
		} else if shard.Bytes == 0 {
			// 老 head 没有字节水位，只能回退整片读取。
			fileRows, err = readMessageRowsFileAt(path)
		}
		if err != nil {
			return nil, nil, false, err
		}
		for _, row := range fileRows {
			if row.Seq <= head.LastSeq {
				continue // 已发布行
			}
			if seen[row.Seq] {
				duplicate = true
				continue
			}
			seen[row.Seq] = true
			rows = append(rows, row)
		}
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].Seq < rows[j].Seq })
	return rows, extra, duplicate, nil
}

// pendingTailReportLocked 是探测的锁内实现。
func (store *storeEngine) pendingTailReportLocked(key Key) (PendingTailReport, error) {
	head, err := store.readMessageHeadLocked(key)
	if err != nil {
		return PendingTailReport{}, err
	}
	rows, extra, duplicate, err := store.pendingTailLocked(key, head)
	if err != nil {
		return PendingTailReport{}, err
	}
	status, reason := storesession.ClassifyDeclaredPendingTail(head, rows, duplicate)
	report := PendingTailReport{
		SessionID:   key.SessionID,
		Status:      status,
		HeadSeq:     head.LastSeq,
		PendingSeq:  head.PendingSeq,
		Rows:        rows,
		ExtraShards: extra,
		Reason:      reason,
	}
	if len(rows) > 0 {
		report.TailFrom = rows[0].Seq
		report.TailTo = rows[len(rows)-1].Seq
	}
	return report, nil
}

// pendingTailReport 探测草稿尾部（只读，不发布、不清理）。
func (store *storeEngine) pendingTailReport(key Key) (PendingTailReport, error) {
	store.mu(key, moduleMessage).Lock()
	defer store.mu(key, moduleMessage).Unlock()
	return store.pendingTailReportLocked(key)
}

// ---------- 逐步 append（写者草稿尾） ----------

// draftBaseSeqLocked 返回"物理末行 seq"作为草稿续号基准（调用方持 messageMu）。
//
// 只读物理末分片：分片按 from_seq 有序、分片内 seq 递增，所以 from_seq 最大的
// 分片的最后一行就是物理末行。索引末分片可能已被写入草稿行（索引里的区间/计数
// 还停在发布时的值），因此只认文件内容、不认索引的 ToSeq。
func (store *storeEngine) draftBaseSeqLocked(key Key, head messageHead) (uint64, error) {
	seq, err := storesession.DraftBaseSeq(store.messageDir(key), head.LastSeq)
	if err != nil {
		return 0, err
	}
	if seq > head.LastSeq {
		return seq, nil
	}
	return head.LastSeq, nil
}

// appendDraftRowsLocked 逐步 append（写者草稿尾）：把行写进物理尾并 sync，但
// **不推进发布点**——head 不写、LastCommitID 不改，读者可见范围不变（长回合的
// 中间行不再需要读者侧等待一次"回合结束大重写"）。
//
// 与提交路径的差别只有两处：续号基准取物理末行（不是发布点）；不 reap（草稿行
// 正是要保留的内容）。发布/丢弃都只走显式入口（publishDraftTail /
// discardPendingTail），不存在隐式提升（head_self_heal 的 D2 红线）。
//
// 返回分配好 seq 并打上 commit_id 的行；调用方按返回顺序持有它们，直到本轮发布
// 或丢弃。
func (store *storeEngine) appendDraftRowsLocked(key Key, commitID string, rows []Event) ([]Event, error) {
	if len(rows) == 0 {
		return []Event{}, nil
	}
	if _, err := store.ensureLayoutGuide(key); err != nil {
		return nil, err
	}
	if commitID == "" {
		// S17/D13：存储层不现造随机凭据，按内容确定性推导。
		commitID = messageRowsCommitID(rows)
	}
	head, err := store.readMessageHeadLocked(key)
	if err != nil {
		return nil, err
	}
	locks := store.locks(key)
	base := head.LastSeq
	trusted := store.trustedTailFor(key, head)
	if cached := locks.draftTail.Load(); cached != nil && cached.ToSeq >= head.LastSeq {
		base = cached.ToSeq
		trusted = cached
	} else if trusted == nil {
		base, err = store.draftBaseSeqLocked(key, head)
		if err != nil {
			return nil, err
		}
	}
	delta, err := assignRowSeqs(rows, base, commitID)
	if err != nil {
		return nil, err
	}
	if len(delta) == 0 {
		return []Event{}, nil
	}
	written, err := store.writeShardRowsLocked(key, delta, trusted)
	if err != nil {
		return nil, err
	}
	if len(written) > 0 {
		last := written[len(written)-1]
		locks.draftTail.Store(&last)
	}
	// 整段写盘成功后再打「完整提交意图」标记：重启/正常关闭据此决定发布还是丢弃。
	if err := markPendingTailLocked(store, key, head, base, delta); err != nil {
		return nil, err
	}
	return delta, nil
}

// markPendingTailLocked 把整段草稿的末 seq 与校验和写进 head（不推进发布点：
// LastSeq/Shards/TotalRows 原样）。
//
// 校验和是**增量**的：连续草稿快照在上一段哈希状态上续写本次 delta，因此
// 每次 append 不需要重读/重解草稿分片（结构门禁 TestDraftSnapshotReusesTailPointer
// 钉住这一点）；只有在进程内哈希状态缺失（重启后遇到未标记草稿段）时才
// 回退为按盘上草稿段重建一次。
//
// 失败即上报：行已写盘但标记没落盘时，重启会走「旧 head 兼容路径」而不是
// 静默把未声明段当完整提交。
func markPendingTailLocked(store *storeEngine, key Key, head messageHead, base uint64, delta []Event) error {
	if len(delta) == 0 {
		return nil
	}
	locks := store.locks(key)
	hasher := locks.pendingHash
	if hasher == nil || locks.pendingNext != base+1 {
		if base != head.LastSeq {
			// 发布点之后已有未标记草稿行：只能从盘上重建一次哈希基底。
			rows, _, duplicate, err := store.pendingTailLocked(key, head)
			if err != nil {
				dropPendingDraftState(locks)
				return err
			}
			if duplicate {
				dropPendingDraftState(locks)
				return fmt.Errorf("session storage: pending-tail 标记失败：草稿段存在重复 seq（多个分片承载同一 seq）")
			}
			hasher = sha256.New()
			storesession.UpdatePendingTailChecksum(hasher, rows)
		} else {
			hasher = sha256.New()
		}
	}
	storesession.UpdatePendingTailChecksum(hasher, delta)
	marked := head
	marked.PendingSeq = delta[len(delta)-1].Seq
	marked.PendingSHA256 = hex.EncodeToString(hasher.Sum(nil))
	now := time.Now().UTC()
	if _, err := publishMessageHead(store, key, head.LastCommitID, marked, now); err != nil {
		dropPendingDraftState(locks)
		return err
	}
	locks.pendingHash = hasher
	locks.pendingNext = marked.PendingSeq + 1
	store.rememberMessageAnchor(key, marked)
	return nil
}

// dropPendingDraftState 作废该会话的草稿尾增量状态（发布/丢弃/reap/写失败后
// 都必须调用：下一段草稿必须重新建立哈希基底）。
func dropPendingDraftState(locks *sessionModuleLocks) {
	if locks == nil {
		return
	}
	locks.draftTail.Store(nil)
	locks.pendingHash = nil
	locks.pendingNext = 0
}

// appendDraftRows 是 appendDraftRowsLocked 的加锁入口（逐步 append 的公开面）。
func (store *storeEngine) appendDraftRows(key Key, commitID string, rows []Event) ([]Event, error) {
	store.mu(key, moduleMessage).Lock()
	defer store.mu(key, moduleMessage).Unlock()
	return store.appendDraftRowsLocked(key, commitID, rows)
}

// publishDraftTail 把本轮逐步 append 的草稿尾一次性发布（写者视角的发布入口，
// 与 recoverPendingTail 同一实现：基座校验通过才推进发布点，断裂只报告不发布）。
func (store *storeEngine) publishDraftTail(key Key) (PendingTailReport, error) {
	return store.recoverPendingTail(key)
}

// ---------- 显式恢复 / 显式丢弃 ----------

// recoverPendingTail 把基座一致的草稿尾部**显式发布**为已提交（L2 恢复）。
//   - clean                     → 空操作；
//   - recoverable               → 重建分片索引 + 推进发布点，返回 recovered；
//   - gap                       → 只报告，不发布、不清理。
//
// 发布凭据取草稿行自带的 commit_id（确定性；S17/D13 禁止现造随机凭据），
// 兜底由行内容推导；因此重复调用是幂等的（第二次探测即 clean）。
func (store *storeEngine) recoverPendingTail(key Key) (PendingTailReport, error) {
	store.mu(key, moduleMessage).Lock()
	defer store.mu(key, moduleMessage).Unlock()
	report, err := store.pendingTailReportLocked(key)
	if err != nil {
		return PendingTailReport{}, err
	}
	if report.Status != PendingTailRecoverable {
		return report, nil
	}
	head, err := store.readMessageHeadLocked(key)
	if err != nil {
		return PendingTailReport{}, err
	}
	if err := store.publishPendingTailLocked(key, head, report.Rows); err != nil {
		return PendingTailReport{}, err
	}
	report.Status = PendingTailRecovered
	report.Reason = ""
	return report, nil
}

// publishPendingTailLocked 重建分片索引并把草稿尾部提升为已发布，然后原子
// 发布 head（调用方持 messageMu，且已完成基座校验）。
//
// 与提交路径的差别只有一处：**不做 reap**——草稿行正是本次要保留的内容。
func (store *storeEngine) publishPendingTailLocked(key Key, head messageHead, rows []Event) error {
	published, err := buildPendingTailPublish(store.messageDir(key), head, rows)
	if err != nil {
		return err
	}
	now := time.Now().UTC()
	if _, err := publishMessageHead(store, key, published.LastCommitID, published, now); err != nil {
		return err
	}
	dropPendingDraftState(store.locks(key))
	store.rememberMessageAnchor(key, published)
	return nil
}

// buildPendingTailPublish 是「把草稿段提升为已发布」的唯一 head 组装实现：
// 从会话 message 目录重建分片索引 → ApplyPendingTailHead（发布点前移、清
// pending 标记）。调用方只负责选择 head 的发布地址（key 或显式会话根）。
func buildPendingTailPublish(dir string, head messageHead, rows []Event) (messageHead, error) {
	names, err := storesession.ListMessageShardFiles(dir)
	if err != nil {
		return messageHead{}, err
	}
	shards := make([]shardInfo, 0, len(names))
	total := uint64(0)
	for _, name := range names {
		path := filepath.Join(dir, name)
		fileRows, err := readMessageRowsFileAt(path)
		if err != nil {
			return messageHead{}, err
		}
		if len(fileRows) == 0 {
			continue
		}
		shards = append(shards, shardInfo{
			Path:    name,
			FromSeq: fileRows[0].Seq,
			ToSeq:   fileRows[len(fileRows)-1].Seq,
			Count:   len(fileRows),
			SHA256:  fileSHA256(path),
			Bytes:   fileSize(path),
		})
		total += uint64(len(fileRows))
	}
	return storesession.ApplyPendingTailHead(head, rows, shards, total, "", time.Now().UTC()), nil
}

// discardPendingTail 显式清理草稿尾部（与提交路径 reap 的清理口径一致），
// 使「丢弃」成为可观测、可审计的一次操作，而不是静默副作用。
func (store *storeEngine) discardPendingTail(key Key) (PendingTailReport, error) {
	store.mu(key, moduleMessage).Lock()
	defer store.mu(key, moduleMessage).Unlock()
	report, err := store.pendingTailReportLocked(key)
	if err != nil {
		return PendingTailReport{}, err
	}
	head, err := store.readMessageHeadLocked(key)
	if err != nil {
		return PendingTailReport{}, err
	}
	needReap := len(report.Rows) > 0
	needClear := head.PendingSeq > 0 || head.PendingSHA256 != ""
	if !needReap && !needClear {
		return report, nil
	}
	if needReap {
		if err := store.reapUnpublishedLocked(key, head); err != nil {
			return PendingTailReport{}, err
		}
	}
	if needClear {
		// 丢弃是显式动作：pending 标记必须一起清掉，否则下一次重启会把
		// 「已无行可读」当成又一次半截提交。
		cleared := head
		cleared.PendingSeq = 0
		cleared.PendingSHA256 = ""
		now := time.Now().UTC()
		if _, err := publishMessageHead(store, key, cleared.LastCommitID, cleared, now); err != nil {
			return PendingTailReport{}, err
		}
		store.rememberMessageAnchor(key, cleared)
	}
	report.Status = PendingTailDiscarded
	report.Reason = fmt.Sprintf("显式丢弃 %d 行草稿（%s）", len(report.Rows), report.Reason)
	return report, nil
}

// ---------- 仓库层（布局门控） ----------

func (repository *jsonRepository) pendingTailWorkspace(key Key) (PendingTailReport, bool, error) {
	if !repository.active(key) {
		return PendingTailReport{}, false, nil
	}
	report, err := repository.layout.pendingTailReport(key)
	if err != nil {
		return PendingTailReport{}, true, err
	}
	return report, true, nil
}

// appendDraftRowsWorkspace 追加运行期草稿后缀，但不推进 message head。
// 调用方只传内存 transcript 中尚未快照的 `(left,right]` 行。
func (repository *jsonRepository) appendDraftRowsWorkspace(key Key, rows []Event) ([]Event, bool, error) {
	if !repository.active(key) {
		return []Event{}, false, nil
	}
	assigned, err := repository.layout.appendDraftRows(key, "", rows)
	return assigned, true, err
}

func (repository *jsonRepository) recoverPendingTailWorkspace(key Key) (PendingTailReport, bool, error) {
	if !repository.active(key) {
		return PendingTailReport{}, false, nil
	}
	report, err := repository.layout.recoverPendingTail(key)
	if err != nil {
		return PendingTailReport{}, true, err
	}
	return report, true, nil
}

func (repository *jsonRepository) discardPendingTailWorkspace(key Key) (PendingTailReport, bool, error) {
	if !repository.active(key) {
		return PendingTailReport{}, false, nil
	}
	report, err := repository.layout.discardPendingTail(key)
	if err != nil {
		return PendingTailReport{}, true, err
	}
	return report, true, nil
}
