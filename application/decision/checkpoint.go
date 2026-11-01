package decision

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/RedHuang-0622/seelex/application/hitl/checkpoint"
	"github.com/RedHuang-0622/seelex/contract/dto"
)

// 本文件是 **checkpoint 回滚入账** 的适配器（`wi-p5-checkpoint` → `wi-p5b-ledger`）。
//
// 背景：`application/hitl/checkpoint` 先用 `LedgerFile` 落了一个**过渡**账本
// （`.seelex/decisions/ledger.jsonl`），并在它自己的头注里写明"等 wi-p5-ledger
// 落地后转成同一个账本（一次只写一处，不许两个账本）"。这里就是那一步：
// `CheckpointRecorder` 实现 `checkpoint.Recorder`，把一次回退写成**决策账本里的
// 两行**（恢复点坐标 + 回退裁决），于是审计、看板、回滚读数都在同一个流里。
//
// 为什么分两行：回退的"当时看到什么"就是**恢复点坐标**（worktree ref + 会话
// revision）。把它单独留一行，审计才能回答"退回的是哪个点、那个点捕获了什么"，
// 而不是只有一句"回滚了"。
//
// 装配（下一件/装配侧一行）：`checkpoint.Service{Recorder: decision.CheckpointRecorder{
// Ledger: storedecision.NewLedger(projectRoot)}}`。本文件不碰盘，落点由注入方决定。

// Ledger 是账本的窄读写面（`*store/decision.Ledger` 满足它）。
type Ledger interface {
	ReadAll() ([]dto.DecisionEntry, error)
	Append(entries []dto.DecisionEntry) (int, error)
}

// CheckpointRecorder 把 `checkpoint.Recorder` 接到决策账本上。
type CheckpointRecorder struct {
	Ledger Ledger
}

// Append 落一次回退的账，返回**回退裁决行**的 ID（checkpoint 用它回执给人看）。
func (recorder CheckpointRecorder) Append(entry checkpoint.LedgerEntry) (string, error) {
	if recorder.Ledger == nil {
		return "", fmt.Errorf("决策账本: 回退入账没有落点（Recorder 没配 Ledger）")
	}
	entries, err := FromCheckpoint(entry)
	if err != nil {
		return "", err
	}
	if len(entries) == 0 {
		return "", fmt.Errorf("决策账本: 回退条目 %q 映射出 0 行", entry.DecisionID)
	}
	batch := entries
	// 恢复点那行是幂等的（同一个点被回退两次时不该重复开点，也不该因此报重复 ID）。
	if len(entries) > 1 {
		existing, err := recorder.Ledger.ReadAll()
		if err != nil {
			return "", err
		}
		for _, row := range existing {
			if row.ID == entries[0].ID {
				batch = entries[1:]
				break
			}
		}
	}
	if _, err := recorder.Ledger.Append(batch); err != nil {
		return "", err
	}
	return entries[len(entries)-1].ID, nil
}

// FromCheckpoint 把一行 checkpoint 账本映射成决策账本条目：
// 先开恢复点（`checkpoint`），再记回退裁决（`rollback`，Ref 指向刚开的点）。
//
// 纯函数：不读盘、不取当前时间（时间取 checkpoint 行自己的 At / 点创建时间）。
func FromCheckpoint(entry checkpoint.LedgerEntry) ([]dto.DecisionEntry, error) {
	point := entry.Checkpoint
	pointID := sanitizeID(point.ID)
	if strings.TrimSpace(point.ID) == "" {
		return nil, fmt.Errorf("决策账本: 回退条目缺恢复点 ID（没有点就没有'退回哪儿'）")
	}
	rollbackID := strings.TrimSpace(entry.DecisionID)
	if rollbackID == "" {
		return nil, fmt.Errorf("决策账本: 回退条目缺 DecisionID（账本行必须有身份）")
	}
	at := entry.At
	pointAt := point.CreatedAt
	if pointAt.IsZero() {
		pointAt = at
	}
	if at.IsZero() {
		at = pointAt
	}
	if at.IsZero() {
		return nil, fmt.Errorf("决策账本: 回退条目缺时间")
	}

	opener := dto.DecisionEntry{
		Schema: dto.DecisionSchema,
		ID:     pointID,
		At:     pointAt.UnixMilli(),
		Kind:   dto.DecisionKindCheckpoint,
		// 立点是系统动作（批准前自动发生），不是人的裁决。
		Actor:  dto.DecisionActor{Kind: dto.DecisionActorSystem, Session: point.Session.SessionID},
		Effect: checkpointEffect(point),
		Evidence: []dto.DecisionEvidence{
			{Grade: dto.DecisionEvidenceProof, Ref: statusRef(point.Worktree.Status), Note: "立点时的 git status"},
		},
	}
	if point.Session.SessionID != "" {
		opener.Project = point.Session.ProjectID
	}

	rollback := dto.DecisionEntry{
		Schema:  dto.DecisionSchema,
		ID:      sanitizeID(rollbackID),
		At:      at.UnixMilli(),
		Kind:    dto.DecisionKindRollback,
		Ref:     pointID,
		Session: entry.Session.After.SessionID,
		Project: entry.Session.After.ProjectID,
		// checkpoint 的 Actor 是发起回退的人/面：这里记成 user + Name（不是 agent 自决）。
		Actor:  dto.DecisionActor{Kind: dto.DecisionActorUser, Name: strings.TrimSpace(entry.Actor), Session: entry.Session.After.SessionID},
		Chosen: firstNonEmpty(entry.Option, "rollback"),
		Reason: entry.Reason,
		Effect: rollbackEffect(entry),
		Evidence: []dto.DecisionEvidence{
			{Grade: dto.DecisionEvidenceProof, Ref: "git head " + shortSha(entry.Worktree.HeadBefore) + " → " + shortSha(entry.Worktree.HeadAfter), Note: "回退前后 HEAD"},
			{Grade: dto.DecisionEvidenceProof, Ref: statusRef(entry.Worktree.StatusAfter), Note: "回退后的 git status"},
			{Grade: dto.DecisionEvidenceFact, Ref: "session last_seq " + strconv.FormatUint(entry.Session.Before.LastSeq, 10) + " → " + strconv.FormatUint(entry.Session.After.LastSeq, 10), Note: "回退前后的会话坐标"},
		},
	}
	if err := opener.Validate(); err != nil {
		return nil, err
	}
	if err := rollback.Validate(); err != nil {
		return nil, err
	}
	return []dto.DecisionEntry{opener, rollback}, nil
}

func checkpointEffect(point checkpoint.Point) string {
	parts := []string{
		"worktree ref " + point.Worktree.Ref,
		"base " + shortSha(point.Worktree.Base),
	}
	if point.Session.SessionID != "" {
		parts = append(parts, "会话 "+point.Session.SessionID+" last_seq="+strconv.FormatUint(point.Session.LastSeq, 10)+
			"/total_rows="+strconv.FormatUint(point.Session.TotalRows, 10))
	}
	return strings.Join(parts, " + ")
}

func rollbackEffect(entry checkpoint.LedgerEntry) string {
	parts := []string{firstNonEmpty(entry.Outcome, "restored")}
	if entry.DurationNS > 0 {
		parts = append(parts, "耗时 "+time.Duration(entry.DurationNS).String())
	}
	if entry.Worktree.DiscardedCommits > 0 {
		parts = append(parts, "丢弃提交 "+strconv.Itoa(entry.Worktree.DiscardedCommits)+" 个")
	}
	if len(entry.Worktree.RemovedUntracked) > 0 {
		parts = append(parts, "删除立点后新增的未跟踪文件 "+strconv.Itoa(len(entry.Worktree.RemovedUntracked))+" 个")
	}
	if len(entry.Worktree.PreservedUntracked) > 0 {
		parts = append(parts, "保留批准前已有的未跟踪文件 "+strconv.Itoa(len(entry.Worktree.PreservedUntracked))+" 个")
	}
	if entry.Session.After.SessionID != "" {
		parts = append(parts, "会话回到 last_seq="+strconv.FormatUint(entry.Session.After.LastSeq, 10))
	}
	return strings.Join(parts, "；")
}

func statusRef(lines []string) string {
	if len(lines) == 0 {
		return "git status: (clean)"
	}
	return "git status: " + strings.Join(lines, " | ")
}

func shortSha(value string) string {
	trimmed := strings.TrimSpace(value)
	if len(trimmed) > 7 {
		return trimmed[:7]
	}
	if trimmed == "" {
		return "(none)"
	}
	return trimmed
}
