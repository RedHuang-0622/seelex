// 本文件是 HITL 可逆点（checkpoint）在**会话侧**的唯一实现：把 message 事件行
// 回退到某个已发布坐标（`last_seq`），使"批准前的会话"可以被恢复。
// （wi-p5-checkpoint；设计见 docs/arch/hitl-control-plane.md §3.2/§5 H2）
//
// 为什么是独立 owner 而不是新的 `Router` 方法：`Router`/`jsonRepository`/
// `storeEngine` 的公开方法数按 docs/arch/…/AGENTS.md §10 只许收缩。消费方
// （`application/hitl/checkpoint`）只需要"读 revision"和"回退到 revision"两个动作，
// 所以这里给一个单职责类型 `SessionRewinder`，由装配层注入，不向上帝类型加方法。
//
// 三条纪律：
//  1. **只回退到行仍在盘上的坐标**：目标 seq 低于 LRU 淘汰水位（`WatermarkSeq`）
//     时显式报错——那些行已经不在盘上了，静默"恢复成更短的历史"是伪造事实。
//  2. **回退是发布点操作，不是删除文件的操作**：先按保留行重写分片文件，再发布
//     head，最后由既有 `reapUnpublishedLocked` 删掉 head 不再索引的分片。物理清理
//     仍只有一条路径（reap），这里不新写第二套删除逻辑。
//  3. **不猜窗口/不猜事务**：分片滚动沿用 `settings.ShardRows()`；跨聚合的顺序
//     （工作树 + 会话 + 账本）由应用层编排，本层只做单一聚合的原子替换。
package store

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"time"
)

// ErrRewindBelowWatermark 表示回退目标已经被 LRU 淘汰，盘上没有这些行了。
//
// 这不是"参数写错了"：淘汰是既成事实，把历史"恢复"成更短的一段会让调用方以为
// 回滚成功。调用方要么换一个更近的恢复点，要么如实把这条恢复点标为不可用。
var ErrRewindBelowWatermark = errors.New("session storage: rewind target is below the retention watermark")

// ErrRewindTargetMissing 表示回退坐标上没有行（坐标越界或行被淘汰）。
var ErrRewindTargetMissing = errors.New("session storage: rewind target row is missing")

// SessionRevision 是一次会话内容快照的坐标（checkpoint 里"会话 revision"的
// 存储侧真相）。`LastSeq` 是已发布末行坐标，`TotalRows` 是盘上物理行数
// （LRU 淘汰后不含前缀空洞），`WatermarkSeq` 是淘汰水位。
type SessionRevision struct {
	ProjectID     string `json:"project_id"`
	SessionID     string `json:"session_id"`
	LastSeq       uint64 `json:"last_seq"`
	TotalRows     uint64 `json:"total_rows"`
	WatermarkSeq  uint64 `json:"watermark_seq"`
	LastMessageID string `json:"last_message_id,omitempty"`
}

// RewindReport 如实交代这次回退做了什么（回退前/后坐标 + 被丢弃的行数与分片）。
type RewindReport struct {
	Before        SessionRevision `json:"before"`
	After         SessionRevision `json:"after"`
	DiscardedRows uint64          `json:"discarded_rows"`
	DroppedShards []string        `json:"dropped_shards,omitempty"`
}

// SessionRewinder 是会话内容可逆点的存储侧 owner。
type SessionRewinder struct {
	router *Router
}

// NewSessionRewinder 在既有存储路由上装配回退面（不新开数据根、不复制布局）。
func NewSessionRewinder(router *Router) *SessionRewinder {
	return &SessionRewinder{router: router}
}

// Capture 读当前发布坐标（无锁 head 快照，与读面同一口径）。
func (rewinder *SessionRewinder) Capture(projectID, sessionID string) (SessionRevision, error) {
	if rewinder == nil || rewinder.router == nil {
		return SessionRevision{}, errors.New("session storage: session rewinder is not assembled")
	}
	var revision SessionRevision
	err := rewinder.router.withRepositoryAt(projectID, func(repository Repository, resolvedProjectID string) error {
		jsonRepository, ok := repository.(*jsonRepository)
		if !ok {
			return errors.New("session storage: session rewind requires the json session layout")
		}
		key := Key{ProjectID: resolvedProjectID, SessionID: sessionID}
		head, err := jsonRepository.layout.readMessageHead(key)
		if err != nil {
			return err
		}
		revision = revisionOfHead(key, head)
		return nil
	})
	if err != nil {
		return SessionRevision{}, err
	}
	return revision, nil
}

// Rewind 把会话回退到 lastSeq：保留 seq <= lastSeq 的行，丢弃其后的行。
//
// lastSeq >= 当前发布点时是**幂等空操作**（不报错、不改盘），让调用方可以安全重跑。
func (rewinder *SessionRewinder) Rewind(projectID, sessionID string, lastSeq uint64) (RewindReport, error) {
	if rewinder == nil || rewinder.router == nil {
		return RewindReport{}, errors.New("session storage: session rewinder is not assembled")
	}
	var report RewindReport
	err := rewinder.router.withRepositoryAt(projectID, func(repository Repository, resolvedProjectID string) error {
		jsonRepository, ok := repository.(*jsonRepository)
		if !ok {
			return errors.New("session storage: session rewind requires the json session layout")
		}
		engine := jsonRepository.layout
		key := Key{ProjectID: resolvedProjectID, SessionID: sessionID}
		lock := engine.mu(key, moduleMessage)
		lock.Lock()
		defer lock.Unlock()

		head, err := engine.readMessageHeadLocked(key)
		if err != nil {
			return err
		}
		report.Before = revisionOfHead(key, head)
		if lastSeq >= head.LastSeq {
			report.After = report.Before
			return nil
		}
		if lastSeq < head.WatermarkSeq {
			return fmt.Errorf("%w: target=%d watermark=%d", ErrRewindBelowWatermark, lastSeq, head.WatermarkSeq)
		}
		// 先把"已 append 未发布"的残留清掉，保证物理末分片 == head 索引末分片，
		// 后续按行重建分片时不会把草稿行一起固化成已发布行。
		if err := engine.reapUnpublishedLocked(key, head); err != nil {
			return err
		}
		var rows []Event
		if head.WatermarkSeq+1 <= head.LastSeq {
			rows, err = engine.readRowsLocked(key, head.WatermarkSeq+1, head.LastSeq)
			if err != nil {
				return err
			}
		}
		kept := make([]Event, 0, len(rows))
		for _, row := range rows {
			if row.Seq > lastSeq {
				break
			}
			kept = append(kept, row)
		}
		if len(kept) == 0 || kept[len(kept)-1].Seq != lastSeq {
			return fmt.Errorf("%w: target=%d", ErrRewindTargetMissing, lastSeq)
		}
		shards, err := rewriteMessageShards(engine, key, kept)
		if err != nil {
			return err
		}
		next := head
		next.Shards = shards
		next.LastSeq = lastSeq
		next.LastMessageID = kept[len(kept)-1].MessageID
		next.TotalRows = uint64(len(kept))
		now := time.Now().UTC()
		if _, err := publishMessageHead(engine, key, rolloutCommitID(lastSeq), next, now); err != nil {
			return err
		}
		// 物理清理只走 reap：删除 head 不再索引的分片（回退丢掉的行在此刻真正消失）。
		if err := engine.reapUnpublishedLocked(key, next); err != nil {
			return err
		}
		engine.rememberMessageAnchor(key, next)
		report.After = revisionOfHead(key, next)
		report.DiscardedRows = report.Before.TotalRows - report.After.TotalRows
		report.DroppedShards = droppedShardPaths(head.Shards, next.Shards)
		return nil
	})
	if err != nil {
		return RewindReport{}, err
	}
	return report, nil
}

// rewriteMessageShards 按保留行重写分片文件，返回新的分片索引。
//
// 分片文件名编码 from/to（`message_<from>_<to>.jsonl`），回退后末分片的真实行数
// 变少，沿用旧名会让名字与内容对不上；所以按行重建，让名字始终等于内容区间。
// 旧文件在这里**不删**：删除仍由 reap 按"head 未索引"统一处理，失败时也不会
// 留下半删状态——head 未发布前，旧分片仍是唯一可读的完整数据。
func rewriteMessageShards(engine *storeEngine, key Key, rows []Event) ([]shardInfo, error) {
	if err := os.MkdirAll(engine.messageDir(key), 0o700); err != nil {
		return nil, err
	}
	width := engine.settings.ShardRows()
	if width <= 0 {
		width = len(rows)
	}
	shards := make([]shardInfo, 0, len(rows)/width+1)
	for start := 0; start < len(rows); start += width {
		end := start + width
		if end > len(rows) {
			end = len(rows)
		}
		chunk := rows[start:end]
		path := engine.shardPath(key, chunk[0].Seq, chunk[len(chunk)-1].Seq)
		if err := writeShardFile(path, chunk); err != nil {
			return nil, err
		}
		shards = append(shards, shardInfo{
			Path:    filepath.Base(path),
			FromSeq: chunk[0].Seq,
			ToSeq:   chunk[len(chunk)-1].Seq,
			Count:   len(chunk),
			SHA256:  fileSHA256(path),
			Bytes:   fileSize(path),
		})
	}
	return shards, nil
}

// writeShardFile 用"整文件替换"写一个分片（先删后追加）。目标文件可能已是同名
// 旧分片（回退坐标落在分片边界上时内容相同），删除后重写等价于原地保留。
func writeShardFile(path string, rows []Event) error {
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return appendMessageRowsFile(path, rows)
}

// droppedShardPaths 列出回退后不再被索引的分片（报告用；真实删除由 reap 完成）。
func droppedShardPaths(before, after []shardInfo) []string {
	kept := make(map[string]struct{}, len(after))
	for _, shard := range after {
		kept[shard.Path] = struct{}{}
	}
	var dropped []string
	for _, shard := range before {
		if _, ok := kept[shard.Path]; !ok {
			dropped = append(dropped, shard.Path)
		}
	}
	sort.Strings(dropped)
	return dropped
}

// rolloutCommitID 是回退提交的确定性凭据（同一目标坐标重跑得到同一值）。
func rolloutCommitID(lastSeq uint64) string {
	return fmt.Sprintf("seelex-rewind-%d", lastSeq)
}

// revisionOfHead 把 head 折算成对外 revision（只暴露坐标，不暴露索引细节）。
func revisionOfHead(key Key, head messageHead) SessionRevision {
	return SessionRevision{
		ProjectID:     key.ProjectID,
		SessionID:     key.SessionID,
		LastSeq:       head.LastSeq,
		TotalRows:     head.TotalRows,
		WatermarkSeq:  head.WatermarkSeq,
		LastMessageID: head.LastMessageID,
	}
}
