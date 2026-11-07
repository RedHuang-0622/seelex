package assembly

import (
	"context"
	"log"
	"sync"
	"time"

	"github.com/RedHuang-0622/seelex/contract/dto"
	"github.com/RedHuang-0622/seelex/contract/protocol"
)

// draftSnapshotInterval 是长任务把内存 transcript 后缀写成可恢复草稿的最小
// 周期。短回合不会产生任何 draft 文件 I/O。
var draftSnapshotInterval = 5 * time.Second

// startDraftSnapshotLoop 为一次运行中的回合维护 draft 双指针：
// left = 已写入草稿尾的 seq，right = 当前最新内存 transcript seq。
// 高频消息/工具动作只推进内存 right；定时器才尝试把 (left,right] 写盘。
func (service *Service) startDraftSnapshotLoop(ctx context.Context, sessionID, requestID string) func() {
	if service == nil || service.components.sessions == nil || requestID == "" {
		return func() {}
	}
	left, found := service.draftSnapshotBaseSeq(sessionID, requestID)
	if !found {
		return func() {}
	}
	turn := service.components.draftSnapshots.Begin(sessionID, requestID, left)
	if turn == nil {
		return func() {}
	}
	loopCtx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		ticker := time.NewTicker(draftSnapshotInterval)
		defer ticker.Stop()
		for {
			select {
			case <-loopCtx.Done():
				return
			case <-ticker.C:
				_, supported, err := service.persistDraftSnapshotTurn(sessionID)
				if err != nil {
					log.Printf("[draft-snapshot] session=%s request=%s: %v", sessionID, requestID, err)
					continue
				}
				if !supported {
					return
				}
			}
		}
	}()

	var once sync.Once
	return func() {
		once.Do(func() {
			cancel()
			<-done
			service.components.draftSnapshots.End(sessionID, requestID)
		})
	}
}

// draftSnapshotBaseSeq 找到本回合首条 transcript 事件，返回其前一个 seq。
// 这样第一份快照只包含本轮内容，不会把冷加载已有的尾部事件重复写盘。
func (service *Service) draftSnapshotBaseSeq(sessionID, requestID string) (uint64, bool) {
	for _, event := range service.transcriptSnapshot(sessionID) {
		if event.TaskID == requestID && event.Seq > 0 {
			return event.Seq - 1, true
		}
	}
	return 0, false
}

// persistDraftSnapshotSuffix 把当前 transcript 中 seq > left 的稳定后缀追加
// 到草稿尾。返回推进后的左指针；没有新事件时原样返回。
func (service *Service) persistDraftSnapshotSuffix(sessionID string, left uint64) (uint64, bool, error) {
	right, _, supported, err := service.persistDraftSnapshotSuffixFact(sessionID, left)
	return right, supported, err
}

// persistDraftSnapshotSuffixFact is the single suffix implementation that also
// returns the store-assigned durable watermark.
func (service *Service) persistDraftSnapshotSuffixFact(sessionID string, left uint64) (uint64, dto.PersistedFact, bool, error) {
	events := service.transcriptSnapshot(sessionID)
	suffix := make([]model.TranscriptEvent, 0)
	right := left
	for _, event := range events {
		if event.Seq <= left {
			continue
		}
		suffix = append(suffix, event)
		if event.Seq > right {
			right = event.Seq
		}
	}
	if len(suffix) == 0 {
		return left, dto.PersistedFact{}, true, nil
	}
	location := service.components.sessions.LocateSession(sessionID)
	fact, supported, err := service.components.sessions.AppendDraftSnapshot(location, sessionID, suffix)
	if err != nil || !supported {
		return left, fact, supported, err
	}
	// appended=0 也推进左指针：这些 seq 已经由一次中途提交或同一份草稿
	// 覆盖，重写只会制造重复检查。
	return right, fact, true, nil
}

// persistDraftSnapshotTurn persists through the active per-session cursor.
func (service *Service) persistDraftSnapshotTurn(sessionID string) (dto.PersistedFact, bool, error) {
	if service == nil || service.components.draftSnapshots == nil {
		return dto.PersistedFact{}, false, nil
	}
	turn := service.components.draftSnapshots.Current(sessionID)
	if turn == nil {
		return dto.PersistedFact{}, false, nil
	}
	fact, supported, err := turn.Persist(sessionID, service.persistDraftSnapshotSuffixFact)
	if err == nil && supported && service.components.workTableRuntime != nil {
		if persistErr := service.components.workTableRuntime.NotePersistedFact(sessionID, fact); persistErr != nil {
			err = persistErr
		}
	}
	return fact, supported, err
}

// persistDraftSnapshotBoundary is the synchronous tool-boundary write. The
// returned watermark is the store-assigned durable tail for this boundary.
func (service *Service) persistDraftSnapshotBoundary(
	ctx context.Context,
	sessionID, _ string,
) (dto.PersistedFact, error) {
	if err := ctx.Err(); err != nil {
		return dto.PersistedFact{}, err
	}
	if err := service.livePublishError(sessionID); err != nil {
		return dto.PersistedFact{}, err
	}
	fact, supported, err := service.persistDraftSnapshotTurn(sessionID)
	if err != nil {
		return fact, err
	}
	if !supported {
		return dto.PersistedFact{}, nil
	}
	return fact, nil
}

// draftSnapshotBoundaryError reports the tool-boundary persistence barrier
// failure for a host turn.
func (service *Service) draftSnapshotBoundaryError(sessionID string) error {
	if service == nil || service.components.conversationTurn == nil {
		return nil
	}
	return service.components.conversationTurn.projection.BoundaryError(sessionID)
}

func (service *Service) transcriptSnapshot(sessionID string) []model.TranscriptEvent {
	events := service.components.tasks.TranscriptFor(sessionID)
	return append([]model.TranscriptEvent(nil), events...)
}
