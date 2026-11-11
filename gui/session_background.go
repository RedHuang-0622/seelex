package gui

import (
	"context"
	"errors"
	"sort"
	"time"

	"github.com/RedHuang-0622/seelex/driver/port"
)

// session_background.go —— 会话书签的**后台同步**（B4，2026-11-07）。
//
// 场景：用户在会话 A 运行中切去看 B。A 的 durable 行还在持续落盘，而视图层只在
// "切回来"那一刻才读板——切回时若 A 已被 LRU 淘汰或基线漂移，只能整份重装。
// 本文件让驱动按**每会话书签**周期性 Attach 非当前会话（≤8 个），把 watermark
// 一直推到最新：切回时书签是新的，attach 回执只有空补读页，基线安装近乎零成本。
//
// 边界（刻意如此，不做的事写明防止后人加回来）：
//   - **只推进书签，不缓存行数据**：行渲染永远走 attach 基线 → boardview 一条
//     投影路径；在驱动里再存一份行 = 第二份投影实现，必漂（AGENTS §8）。
//   - **不渲染、不发事件**：后台同步的结果只落 bookmark；用户切回时由正常
//     快照路径看到最新内容。
//   - **淘汰失效不用专门订阅**：会话被 LRU 淘汰后 attach 会回 resync=full（换
//     代）或 HOST_UNREACHABLE（无宿主）——前者就地换书签，后者进退避。淘汰事
//     实的板级广播（lru.go 已有 `{"kind":"evicted"}` board_event）当前订阅键是
//     会话过滤的，收不到 @board 流；书签路径已覆盖正确性，广播消费留待订阅
//     模型需要它时再接（见 plan.md §1.2 B4 行）。

const (
	// backgroundSyncInterval 是后台同步的周期。补读是命名管道上的两跳小 RPC，
	// 5s × ≤8 会话对板子可忽略；太快只会空转。
	backgroundSyncInterval = 5 * time.Second
	// backgroundSyncTargets 是单轮同步的会话数上界（用户决策：防前端内存无界
	// 扩张；书签表本身也按此量级裁剪）。
	backgroundSyncTargets = 8
	// backgroundSyncBackoff 是一次失败后的退避窗口：宿主不在了就别每 5 秒敲一次门。
	backgroundSyncBackoff = 60 * time.Second
	// bookmarkPruneLimit 是书签表的目标数上界：超出按 lastAttempt 最旧先裁
	// （书签是 uint64 三元组，真正的动机是"离开很久的会话不值得永远记账"）。
	bookmarkPruneLimit = 32
)

// StartBackgroundSync 启动后台同步循环；ctx 取消即退。读面没有 attach 能力时
// 不启动（测试替身/旧装配维持原快照路径，不假装在同步）。
func (v *DriverView) StartBackgroundSync(ctx context.Context) {
	if v == nil {
		return
	}
	v.mu.Lock()
	_, ok := v.reads.(port.Attacher)
	v.mu.Unlock()
	if !ok {
		return
	}
	go func() {
		ticker := time.NewTicker(backgroundSyncInterval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				v.syncBackgroundOnce(ctx)
			}
		}
	}()
}

// syncBackgroundOnce 跑一轮：挑 ≤8 个非当前、非退避期的会话，按各自书签 Attach，
// 用回执推进书签。一次 RPC 的错误只影响它自己的会话（进退避），不影响同轮其它
// 会话——这是"消费者隔离"在本文件的最小体现。
func (v *DriverView) syncBackgroundOnce(ctx context.Context) {
	v.mu.Lock()
	attacher, ok := v.reads.(port.Attacher)
	if !ok || len(v.bookmarks) == 0 {
		v.mu.Unlock()
		return
	}
	current := v.view.SessionID()
	// LRU 挑选：lastAttempt 最旧先走；退避期内的失败会话跳过。
	ids := make([]string, 0, len(v.bookmarks))
	for id := range v.bookmarks {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool {
		return v.bookmarks[ids[i]].lastAttempt.Before(v.bookmarks[ids[j]].lastAttempt)
	})
	type target struct {
		id               string
		watermark, epoch uint64
	}
	targets := make([]target, 0, backgroundSyncTargets)
	for _, id := range ids {
		if len(targets) >= backgroundSyncTargets {
			break
		}
		if id == current || id == "" {
			continue
		}
		bookmark := v.bookmarks[id]
		if bookmark.failed && time.Since(bookmark.lastAttempt) < backgroundSyncBackoff {
			continue
		}
		targets = append(targets, target{id: id, watermark: bookmark.watermark, epoch: bookmark.hostEpoch})
		bookmark.lastAttempt = time.Now()
	}
	v.pruneBookmarksLocked()
	v.mu.Unlock()

	for _, item := range targets {
		if err := ctx.Err(); err != nil {
			return
		}
		// noWake=true（v24）：后台书签轮询不许把宿主不在的会话唤醒复活——被 LRU
		// 淘汰的会话若被本轮询拉起，hub 会出现"唤醒↔淘汰"死循环（epoch 攀升、
		// 进程堆积）。用户回到会话时走前台 attach（noWake=false）照常唤醒。
		attachment, err := attacher.Attach(ctx, item.id, item.watermark, item.epoch, 0, true)
		v.mu.Lock()
		if bookmark := v.bookmarks[item.id]; bookmark != nil {
			if errors.Is(err, port.ErrAttachSessionNotFound) {
				// 会话已删除（删除广播的另一半证据链）：书签随会话退场，
				// 不留下对着不存在会话的永久退避轮询。
				delete(v.bookmarks, item.id)
			} else if err != nil {
				// 书签坐标是 store 的 source_seq：宿主不在了它依然有效，留着
				// （只标失败进退避），宿主回来后从原地续读。
				bookmark.failed = true
			} else {
				bookmark.failed = false
				bookmark.hostEpoch = attachment.HostEpoch
				bookmark.watermark = bookmarkWatermark(attachment)
			}
		}
		v.mu.Unlock()
	}
}

// pruneBookmarksLocked 把书签表裁到目标数上界（lastAttempt 最旧先删）。
// 调用方必须持有 v.mu。
func (v *DriverView) pruneBookmarksLocked() {
	if len(v.bookmarks) <= bookmarkPruneLimit {
		return
	}
	ids := make([]string, 0, len(v.bookmarks))
	for id := range v.bookmarks {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool {
		return v.bookmarks[ids[i]].lastAttempt.Before(v.bookmarks[ids[j]].lastAttempt)
	})
	for _, id := range ids[:len(ids)-bookmarkPruneLimit] {
		delete(v.bookmarks, id)
	}
}
