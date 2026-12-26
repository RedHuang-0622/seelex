package goal

// sessionstore_store.go — goal 域第五栈的 store 适配。
//
// goal 栈（LIFO）随会话聊天记录同域持久化到 store 的
// SessionContextRecord.GoalStack（context 通道，按 (project, session) 隔离）。
// 语义边界（docs/2026-09-08-govern-loop/design.md §2.1 + 澄清）：
//
//  1. goal 栈只用于会话恢复与后续 goal 治理（对齐 plan/task 的会话级使用栈）；
//  2. goal 栈**不入模型上下文**：seelexctx 只渲染 Plan/Task/Skill/Compact 四栈，
//     本适配不向任何 prompt 装配器暴露 GoalStack；
//  3. 栈内 goal 不做前缀与记忆匹配；
//  4. 聊天记录中的 #goal 文本是普通转录内容，随上下文窗口/压缩一起被压缩，
//     与本栈无关。
//
// Controller 每次状态机变更经 Store.Save 全量写当前栈投影（收口弹栈后终态
// 帧从栈消失，History 审计仍是进程内态）；Restore 经 Controller.Reload 从
// GoalStackSnapshot 重建。

import (
	"context"
	"fmt"
	"time"

	"github.com/RedHuang-0622/seelex/contract/dto"
	storeboard "github.com/RedHuang-0622/seelex/store/board"
	storecontext "github.com/RedHuang-0622/seelex/store/context"
)

// SessionContextPort is the consumer-owned goal-stack persistence surface.
type SessionContextPort interface {
	Load(ctx context.Context) error
	GoalStackSnapshot() []storecontext.GoalFrame
	ReplaceGoalStack(frames []storecontext.GoalFrame) error
	AppendGoalAudit(entry storecontext.GoalAuditEntry) error
	GoalAuditSnapshot() []storecontext.GoalAuditEntry
}

// ContextStateStore 实现 Store：把 goal.Controller 栈投影到会话级
// SessionContextStore 的 GoalStack（第五栈）。
//
// 它同时是**goal 看板存档的写侧**（board_archive.go）：栈保存成功后刷新
// metadata/board_goal.json（active = 当前栈顶帧；history = 只追加的收口账本）。
// 看板存档是**派生快照**：它不参与栈的保存语义（§7 的"close 写不进去就不能当
// 关闭"由 reportBoardWriteFailure 承接），未装配存档面（BoardsFor 返回 false）
// 时全部降级为"没有存档"，不报错、不阻断。
type ContextStateStore struct {
	session SessionContextPort
	// boards 是看板存档取用面（可选装配，**绑定会话**）；nil = 该域没有存档面。
	boards storeboard.SessionBoardStore
}

// NewContextStateStore 构造适配器。session 为 nil 时 Load/Save 返回
// ErrStoreUnavailable（未装配会话上下文存储的降级路径）；boards 可选（缺省 =
// 没有看板存档面，写侧全部降级），也可事后用 BindBoards 注入。
func NewContextStateStore(session SessionContextPort, boards ...storeboard.SessionBoardStore) *ContextStateStore {
	st := &ContextStateStore{session: session}
	if len(boards) > 0 {
		st.boards = boards[0]
	}
	return st
}

// BindBoards 注入会话看板存档取用面（store.Router.BoardsForSession 的产物）。
// 未注入 → 写侧不写存档、读侧按"没有存档"降级。
func (s *ContextStateStore) BindBoards(boards storeboard.SessionBoardStore) {
	if s == nil {
		return
	}
	s.boards = boards
}

// boardRepository 返回看板存档取用面（**绑定会话**的面）；未装配返回 false。
func (s *ContextStateStore) boardRepository() (storeboard.SessionBoardStore, bool) {
	if s == nil || s.boards == nil {
		return nil, false
	}
	return s.boards, true
}

// ReadGoalBoard reads the bound session's persisted goal-board projection.
func (s *ContextStateStore) ReadGoalBoard(ctx context.Context) (dto.GoalBoardMeta, error) {
	boards, ok := s.boardRepository()
	if !ok {
		return dto.GoalBoardMeta{}, ErrStoreUnavailable
	}
	return boards.ReadGoalBoard(ctx)
}

// Load 实现 Store：从会话 GoalStack 读取当前栈（空栈返回空切片）。
func (s *ContextStateStore) Load(ctx context.Context) ([]*GoalRecord, error) {
	if s == nil || s.session == nil {
		return nil, ErrStoreUnavailable
	}
	if err := s.session.Load(ctx); err != nil {
		return nil, fmt.Errorf("%w: 加载会话 goal 栈: %v", ErrStoreUnavailable, err)
	}
	return recordsFromGoalFrames(s.session.GoalStackSnapshot()), nil
}

// Save 实现 Store：全量替换会话 GoalStack 并持久化。写入前先确保会话
// context 已 Load（避免未加载即覆盖磁盘上的既有 goal 栈）。
//
// 栈落盘成功后刷新 goal 看板存档（board_archive.go）：存档是派生快照，**不改变
// 这里栈的保存语义**——栈写失败时直接返回（存档不动）；存档写失败按 §7 分方向
// 处理（close 上报、active 尽力而为）。
func (s *ContextStateStore) Save(ctx context.Context, records []*GoalRecord) error {
	if s == nil || s.session == nil {
		return ErrStoreUnavailable
	}
	if err := s.session.Load(ctx); err != nil {
		return fmt.Errorf("%w: 保存前加载会话 goal 栈: %v", ErrStoreUnavailable, err)
	}
	if err := s.session.ReplaceGoalStack(goalFramesFromRecords(records)); err != nil {
		return fmt.Errorf("%w: 保存会话 goal 栈: %v", ErrStoreUnavailable, err)
	}
	return s.refreshGoalBoard(ctx, records)
}

// goalFramesFromRecords 把 goal 域记录投影为 store 第五栈帧
// （深拷贝切片/映射；EnteredAt 由 CreatedAt 推导，fork 时间截断可用）。
func goalFramesFromRecords(records []*GoalRecord) []storecontext.GoalFrame {
	if len(records) == 0 {
		return nil
	}
	out := make([]storecontext.GoalFrame, 0, len(records))
	for _, record := range records {
		if record == nil {
			continue
		}
		frame := storecontext.GoalFrame{
			GoalID:     record.ID,
			Title:      record.Title,
			Statement:  record.Statement,
			Acceptance: append([]string(nil), record.Acceptance...),
			OutOfScope: append([]string(nil), record.OutOfScope...),
			Status:     record.Status.String(),
			Directives: append([]string(nil), record.Directives...),
			CreatedAt:  record.CreatedAt,
			UpdatedAt:  record.UpdatedAt,
			FinishedAt: record.FinishedAt,
			Budget: storecontext.GoalBudget{
				MaxLoops:  record.Budget.MaxLoops,
				MaxTokens: record.Budget.MaxTokens,
			},
		}
		for _, item := range record.Progress {
			frame.Progress = append(frame.Progress, storecontext.GoalProgress{
				At: item.At, Kind: string(item.Kind), Content: item.Content,
			})
		}
		if record.Continuation != nil {
			policy := &storecontext.GoalContinuationPolicy{}
			if record.Continuation.Enabled != nil {
				enabled := *record.Continuation.Enabled
				policy.Enabled = &enabled
			}
			if record.Continuation.MaxAttempts != nil {
				maxAttempts := *record.Continuation.MaxAttempts
				policy.MaxAttempts = &maxAttempts
			}
			frame.Continuation = policy
		}
		if record.Meta != nil {
			frame.Meta = make(map[string]string, len(record.Meta))
			for key, value := range record.Meta {
				frame.Meta[key] = value
			}
		}
		if record.CreatedAt > 0 {
			frame.EnteredAt = time.Unix(record.CreatedAt, 0)
		}
		out = append(out, frame)
	}
	return out
}

// recordsFromGoalFrames 把 store 第五栈帧还原为 goal 域记录
// （Reload 输入；Status 非法时保留原字符串，由 Controller.Reload 的
// 位置语义修正 active/paused）。
func recordsFromGoalFrames(frames []storecontext.GoalFrame) []*GoalRecord {
	if len(frames) == 0 {
		return nil
	}
	out := make([]*GoalRecord, 0, len(frames))
	for _, frame := range frames {
		record := &GoalRecord{
			ID:         frame.GoalID,
			Title:      frame.Title,
			Statement:  frame.Statement,
			Acceptance: append([]string(nil), frame.Acceptance...),
			OutOfScope: append([]string(nil), frame.OutOfScope...),
			Status:     StatusOfRecord(frame.Status),
			Directives: append([]string(nil), frame.Directives...),
			CreatedAt:  frame.CreatedAt,
			UpdatedAt:  frame.UpdatedAt,
			FinishedAt: frame.FinishedAt,
			Budget: Budget{
				MaxLoops:  frame.Budget.MaxLoops,
				MaxTokens: frame.Budget.MaxTokens,
			},
		}
		for _, item := range frame.Progress {
			record.Progress = append(record.Progress, Progress{
				At: item.At, Kind: ProgressKind(item.Kind), Content: item.Content,
			})
		}
		if frame.Continuation != nil {
			policy := &dto.GoalContinuationPolicy{}
			if frame.Continuation.Enabled != nil {
				enabled := *frame.Continuation.Enabled
				policy.Enabled = &enabled
			}
			if frame.Continuation.MaxAttempts != nil {
				maxAttempts := *frame.Continuation.MaxAttempts
				policy.MaxAttempts = &maxAttempts
			}
			record.Continuation = policy
		}
		if len(frame.Meta) > 0 {
			record.Meta = make(map[string]string, len(frame.Meta))
			for key, value := range frame.Meta {
				record.Meta[key] = value
			}
		}
		out = append(out, record)
	}
	return out
}
