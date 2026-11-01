// 恢复点的编排：立法（Create）→ 回退（Rollback）。
//
// 顺序是设计的一部分：**先工作树，再会话，最后账本**。工作树回退失败时不许继续
// 动会话（否则会出现"文件回去了、对话没回去"的半截状态）；账本写失败时回退已经
// 发生，因此**返回错误但把结果一并交回**（调用方必须知道"事已发生、账没记上"，
// 这比谎报"没回滚"更安全）。
package checkpoint

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
)

// Service 是 checkpoint 的应用用例：它只编排，不自己实现 git/存储/账本。
type Service struct {
	// Worktree 是工作树侧实现（生产：*Git）。
	Worktree Workspace
	// Sessions 是会话侧实现（生产：*store.SessionRewinder）。
	Sessions SessionStore
	// Points 是恢复点记录（生产：PointFiles）。
	Points PointStore
	// Recorder 是决策账本（生产：*LedgerFile）。回退时**必需**。
	Recorder Recorder
	// GitDir 回答工作树对应的 git 目录（生产：由 *Git 提供）。
	GitDir func(root string) (string, error)
	// Now 可注入时钟（测试用）。
	Now func() time.Time
	// Actor 是这次动作的发起者（写进账本）。
	Actor string
}

// CreateRequest 是"立一个恢复点"的输入。
//
// ProjectID/SessionID 可以为空：没有绑定会话时只回退工作树（会话坐标留空）。
type CreateRequest struct {
	ProjectID string
	SessionID string
	Root      string
	Reason    string
}

// Create 立恢复点：工作树 ref + 会话 revision（+ 落盘记录）。
func (service *Service) Create(_ context.Context, request CreateRequest) (Point, error) {
	if err := service.ready(); err != nil {
		return Point{}, err
	}
	root := strings.TrimSpace(request.Root)
	if root == "" {
		return Point{}, errors.New("checkpoint: worktree root is required")
	}
	now := service.now()
	point := Point{
		ID:        pointID(now),
		CreatedAt: now,
		Actor:     service.Actor,
		Reason:    strings.TrimSpace(request.Reason),
	}
	worktree, err := service.Worktree.Capture(root, point.ID)
	if err != nil {
		return Point{}, err
	}
	point.Worktree = worktree
	if strings.TrimSpace(request.SessionID) != "" {
		revision, err := service.Sessions.Capture(request.ProjectID, request.SessionID)
		if err != nil {
			return Point{}, fmt.Errorf("checkpoint: capture session revision: %w", err)
		}
		point.Session = revisionOf(revision)
	}
	if err := service.Points.Save(point); err != nil {
		return Point{}, err
	}
	return point, nil
}

// Rollback 一键回退到恢复点：工作树 → 会话 → 账本，三步都给出读数。
//
// 恢复点里的会话坐标为空时只回退工作树（没绑定会话的场景，例如纯文件作业）。
func (service *Service) Rollback(ctx context.Context, point Point, reason string) (RollbackResult, error) {
	if err := service.ready(); err != nil {
		return RollbackResult{}, err
	}
	if err := point.validate(); err != nil {
		return RollbackResult{}, err
	}
	if service.Recorder == nil {
		return RollbackResult{}, ErrLedgerRequired
	}
	started := service.now()
	result := RollbackResult{Point: point}
	worktree, err := service.Worktree.Restore(point.Worktree)
	if err != nil {
		return result, err
	}
	result.Worktree = worktree
	if !sameStatus(worktree.StatusBefore, worktree.StatusAfter) {
		return result, fmt.Errorf("%w：批准前 %s；回退后 %s",
			ErrRollbackLeftDirty, describeStatus(worktree.StatusBefore), describeStatus(worktree.StatusAfter))
	}
	if !emptyRevision(point.Session) {
		before, err := service.Sessions.Capture(point.Session.ProjectID, point.Session.SessionID)
		if err != nil {
			return result, fmt.Errorf("checkpoint: read session revision before rewind: %w", err)
		}
		result.SessionBefore = revisionOf(before)
		report, err := service.Sessions.Rewind(point.Session.ProjectID, point.Session.SessionID, point.Session.LastSeq)
		if err != nil {
			return result, err
		}
		result.SessionAgainst = report
		result.DiscardedRows = report.DiscardedRows
		result.DroppedShards = report.DroppedShards
		result.SessionAfter = revisionOf(report.After)
		if result.SessionAfter.LastSeq != point.Session.LastSeq || result.SessionAfter.TotalRows != point.Session.TotalRows {
			return result, fmt.Errorf("%w：期望 last_seq=%d total_rows=%d，实际 last_seq=%d total_rows=%d",
				ErrSessionRevisionMismatch, point.Session.LastSeq, point.Session.TotalRows,
				result.SessionAfter.LastSeq, result.SessionAfter.TotalRows)
		}
	}
	result.At = service.now()
	result.Duration = result.At.Sub(started)
	entry := LedgerEntry{
		At:         result.At,
		Actor:      service.Actor,
		Kind:       "checkpoint.rollback",
		Option:     "rollback",
		Reason:     strings.TrimSpace(reason),
		Outcome:    "restored",
		RollbackOf: point.ID,
		DurationNS: result.Duration.Nanoseconds(),
		Checkpoint: point,
		Worktree:   result.Worktree,
	}
	entry.Session.Before = result.SessionBefore
	entry.Session.After = result.SessionAfter
	decisionID, err := service.Recorder.Append(entry)
	result.LedgerID = decisionID
	if err != nil {
		return result, fmt.Errorf("checkpoint: rollback happened but ledger append failed: %w", err)
	}
	return result, nil
}

// ready 检查装配（缺项必须显式报错，不许"半套能力"默默跑）。
func (service *Service) ready() error {
	switch {
	case service == nil:
		return errors.New("checkpoint: service is nil")
	case service.Worktree == nil:
		return errors.New("checkpoint: worktree workspace is not assembled")
	case service.Sessions == nil:
		return errors.New("checkpoint: session store is not assembled")
	case service.Points == nil:
		return errors.New("checkpoint: point store is not assembled")
	case service.GitDir == nil:
		return errors.New("checkpoint: git dir resolver is not assembled")
	}
	return nil
}

// LoadPoint 读一条恢复点记录。
func (service *Service) LoadPoint(root, id string) (Point, error) {
	if err := service.ready(); err != nil {
		return Point{}, err
	}
	gitDir, err := service.GitDir(root)
	if err != nil {
		return Point{}, err
	}
	return service.Points.Load(gitDir, id)
}

// LatestPoint 读最近一个恢复点（"一键回滚"的默认目标）。
func (service *Service) LatestPoint(root string) (Point, error) {
	if err := service.ready(); err != nil {
		return Point{}, err
	}
	gitDir, err := service.GitDir(root)
	if err != nil {
		return Point{}, err
	}
	return service.Points.Latest(gitDir)
}

func (service *Service) now() time.Time {
	if service.Now != nil {
		return service.Now().UTC()
	}
	return time.Now().UTC()
}

// pointID 由时间生成确定性可读 ID（同一毫秒内重复时靠纳秒位区分）。
func pointID(now time.Time) string {
	return "cp-" + now.Format("20060102T150405.000000000Z")
}
