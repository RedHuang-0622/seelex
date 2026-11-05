package hubapp

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"sort"
	"strings"
	"sync"

	applicationconversation "github.com/RedHuang-0622/seelex/application/conversation"
	apphub "github.com/RedHuang-0622/seelex/application/hub"
	"github.com/RedHuang-0622/seelex/contract"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
	protocol "github.com/RedHuang-0622/seelex/contract/protocol"
	"github.com/RedHuang-0622/seelex/store"
	storeroot "github.com/RedHuang-0622/seelex/store/root"
	storeworkspace "github.com/RedHuang-0622/seelex/store/workspace"
)

// 本文件是 hub 侧的事件库装配（host.append 的落点）。
//
// 为什么落点选**会话级执行事实事件库**（`<sessionDir>/events.jsonl`）：它是仓内
// 已有的 append-only 行日志（O(1) 追加、崩溃尾自愈、并发追加有锁），
// P2 不需要第二套存储；"宿主 append 的事实"与"运行时执行事实"同源，
// 后续 replay / interrupted 标记都从同一份数据读。

// hostEventJournal 把宿主 append 的事件写进 store 的会话事件库。
//
// 落盘序号（seq）由本类型分配：同一会话内单调递增，启动时从盘上最后一行续上
// （不靠内存计数——内存计数重启就归零，会把旧行覆盖成一个"看起来更新"的号）。
type hostEventJournal struct {
	router *store.Router
	// projectFor resolves a session to its owning project before touching the
	// shared session event log. Empty remains the legacy/default project.
	projectFor func(string) string

	mu   sync.Mutex
	last map[string]uint64
}

// newHostEventJournal 装配一个基于 store 路由的事件库。
func newHostEventJournal(router *store.Router, projectFor func(string) string) *hostEventJournal {
	return &hostEventJournal{router: router, projectFor: projectFor, last: make(map[string]uint64)}
}

// Append 实现 apphub.EventJournal：**先写盘，成功后才返回序号**。
//
// 失败时一条都不返回（也不做部分成功）：判据 4 要求"落盘失败则一条都不推"，
// 部分成功会让"哪几条落了"变成只有调用方猜得到的事。
func (j *hostEventJournal) Append(ctx context.Context, entries []apphub.JournalEntry) ([]uint64, error) {
	if len(entries) == 0 {
		return nil, nil
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	projectID := ""
	if len(entries) > 0 && j.projectFor != nil {
		projectID = j.projectFor(entries[0].SessionID)
	}
	assigned := make([]uint64, 0, len(entries))
	for _, entry := range entries {
		if err := entry.Validate(); err != nil {
			return nil, err
		}
		last, err := j.lastLocked(ctx, projectID, entry.SessionID)
		if err != nil {
			return nil, err
		}
		payload, err := json.Marshal(contracthub.HostEvent{
			Kind: entry.Kind, At: entry.At.UTC(), Payload: entry.Payload,
		})
		if err != nil {
			return nil, fmt.Errorf("boot: 编码宿主事件失败: %w", err)
		}
		seq := last + 1
		if err := j.router.AppendFrameworkEventWorkspace(ctx, projectID, entry.SessionID,
			store.EventLogEntry{Seq: seq, Payload: payload}); err != nil {
			return nil, fmt.Errorf("boot: 会话 %q 事件落盘失败（seq=%d）: %w", entry.SessionID, seq, err)
		}
		j.last[entry.SessionID] = seq
		assigned = append(assigned, seq)
	}
	return assigned, nil
}

// LastSeq 实现 apphub.EventJournal。
func (j *hostEventJournal) LastSeq(ctx context.Context, sessionID string) (uint64, error) {
	j.mu.Lock()
	defer j.mu.Unlock()
	projectID := ""
	if j.projectFor != nil {
		projectID = j.projectFor(sessionID)
	}
	return j.lastLocked(ctx, projectID, sessionID)
}

// Tail 实现 apphub.EventJournal：从盘上读回该会话的回合时间线（按 seq 升序）。
//
// 过滤纪律（判据是"时间线无空洞"，不是"文件里每一行都算"）：
//   - 同一份 `framework-events.json` 里也有**运行时执行事实**（宿主进程自己写的），
//     它们解不成 HostEvent；解不出或 kind 不在词表内的一律跳过，不冒充回合事件；
//   - 读失败要如实返回错误：空切片会被接管方读成"这个会话没有事件，不用标
//     interrupted"，而真相可能是盘读不出来。
func (j *hostEventJournal) Tail(ctx context.Context, sessionID string) ([]contracthub.JournalEvent, error) {
	projectID := ""
	if j.projectFor != nil {
		projectID = j.projectFor(sessionID)
	}
	entries, err := j.readEntries(ctx, projectID, sessionID)
	if err != nil {
		return nil, fmt.Errorf("boot: 读会话 %q 事件时间线失败: %w", sessionID, err)
	}
	events := make([]contracthub.JournalEvent, 0, len(entries))
	var last uint64
	for _, entry := range entries {
		var event contracthub.HostEvent
		if err := json.Unmarshal(entry.Payload, &event); err != nil {
			continue // 不是宿主事件（运行时执行事实），不属于回合时间线
		}
		if !contracthub.IsHostEventKind(event.Kind) {
			continue
		}
		events = append(events, contracthub.JournalEvent{
			Seq: entry.Seq, Kind: event.Kind, At: event.At, Payload: event.Payload,
		})
		if entry.Seq > last {
			last = entry.Seq
		}
	}
	sort.SliceStable(events, func(i, k int) bool { return events[i].Seq < events[k].Seq })
	// 顺手把 seq 尾对齐到盘上事实：`last` 是缓存，盘是真相，这里只允许往上抬。
	j.mu.Lock()
	if last > j.last[sessionID] {
		j.last[sessionID] = last
	}
	j.mu.Unlock()
	return events, nil
}

// lastLocked 取（并缓存）某会话最后一条落盘序号。调用方必须持有 j.mu。
func (j *hostEventJournal) lastLocked(ctx context.Context, projectID, sessionID string) (uint64, error) {
	if seq, ok := j.last[sessionID]; ok {
		return seq, nil
	}
	entries, err := j.readEntries(ctx, projectID, sessionID)
	if err != nil {
		// 读不出来就 fail-closed：宁可追加失败，也不能把 seq 从头开始编（会写出重复序号）。
		return 0, fmt.Errorf("boot: 读会话 %q 的事件尾失败: %w", sessionID, err)
	}
	var last uint64
	for _, entry := range entries {
		if entry.Seq > last {
			last = entry.Seq
		}
	}
	j.last[sessionID] = last
	return last, nil
}

// readEntries merges the project-owned event log with the legacy default
// project log. Older split builds wrote host events under project "" while
// message/guide files lived in the session's real project. Reading both keeps
// the cold-start seq baseline monotonic until the legacy log naturally ages
// out; new appends always go to the bound project.
func (j *hostEventJournal) readEntries(ctx context.Context, projectID, sessionID string) ([]store.EventLogEntry, error) {
	entries, err := j.router.ReadFrameworkEventsWorkspace(ctx, projectID, sessionID)
	if err != nil {
		return nil, err
	}
	if projectID == "" {
		return entries, nil
	}
	legacy, err := j.router.ReadFrameworkEventsWorkspace(ctx, "", sessionID)
	if err != nil {
		return nil, err
	}
	if len(legacy) == 0 {
		return entries, nil
	}
	merged := make([]store.EventLogEntry, 0, len(entries)+len(legacy))
	seen := make(map[uint64]struct{}, len(entries)+len(legacy))
	for _, entry := range append(legacy, entries...) {
		if _, exists := seen[entry.Seq]; exists {
			continue
		}
		seen[entry.Seq] = struct{}{}
		merged = append(merged, entry)
	}
	sort.SliceStable(merged, func(i, k int) bool { return merged[i].Seq < merged[k].Seq })
	return merged, nil
}

// buildHostEventJournal 按 hub 的数据根装配事件库。
//
// allowMultiProcess 强制打开（D11）：hub 与 sessiond 共用同一个数据根，
// 数据根锁在这里只作诊断、不持锁——否则第二个进程一起就被锁在门外，
// 而"档 B"的前提正是多进程共写（一致性由 per-session lease + epoch 补上）。
func buildHostEventJournal(storePath string) (apphub.EventJournal, *store.Stores, error) {
	if strings.TrimSpace(storePath) == "" {
		return nil, nil, fmt.Errorf("boot: hub 事件库缺少 store-path")
	}
	allowMultiProcess := true
	stores, err := store.OpenStores(filepath.Dir(storePath), storeroot.Settings{AllowMultiProcess: &allowMultiProcess})
	if err != nil {
		return nil, nil, fmt.Errorf("boot: 打开 hub 事件库失败: %w", err)
	}
	workspaces, err := storeworkspace.NewRepoWithStore(filepath.Dir(storePath))
	if err != nil {
		_ = stores.Close()
		return nil, nil, fmt.Errorf("boot: 打开 hub 工作区绑定: %w", err)
	}
	return newHostEventJournal(stores.Router, func(sessionID string) string {
		if err := workspaces.Refresh(); err != nil {
			return ""
		}
		if item, ok := workspaces.SessionWorkspace(sessionID); ok {
			return item.ID
		}
		return ""
	}), stores, nil
}

func newHubEditForkFromStores(stores *store.Stores, storePath string) (*hubEditFork, error) {
	if stores == nil || stores.Router == nil {
		return nil, nil
	}
	repo, err := storeworkspace.NewRepoWithStore(filepath.Dir(storePath))
	if err != nil {
		return nil, fmt.Errorf("hub: open workspace bindings for edit/fork: %w", err)
	}
	return newHubEditFork(hubForkStore{
		loadEvents:        stores.Router.LoadEventRangeWorkspace,
		loadToolResults:   stores.Router.ListToolResultsWorkspace,
		loadContext:       stores.Router.LoadContextStateWorkspace,
		saveContext:       stores.Router.SaveContextStateWorkspace,
		currentGeneration: stores.Router.CurrentGenerationWorkspace,
		saveSnapshot: func(
			projectID, sessionID string,
			_ []contract.EngineMessage,
			record protocol.SessionRecord,
			events []protocol.TranscriptEvent,
			results []protocol.StoredToolResult,
		) error {
			state, err := json.Marshal(record)
			if err != nil {
				return err
			}
			if err := stores.Router.SaveCommitWorkspace(projectID, sessionID, store.Commit{
				State:             state,
				Events:            events,
				ToolResults:       applicationconversation.ToolResultRecordsFromStored(results),
				CompactionRecords: applicationconversation.CompactionRecordPayloads(record),
			}); err != nil {
				return err
			}
			if ref := record.ForkedFrom; ref != nil {
				if err := store.NewStackStore(stores.Router).ForkStacks(
					ref.ParentWorkspaceID, ref.ParentSessionID,
					projectID, sessionID, ref.ForkPoint.EventSeq,
				); err != nil {
					return err
				}
			}
			return nil
		},
		deleteSession: func(sessionID string) error {
			projectID := ""
			if item, ok := repo.SessionWorkspace(sessionID); ok {
				projectID = item.ID
			}
			return stores.Router.DeleteWorkspace(projectID, sessionID)
		},
	}, repo), nil
}

// resolveJournal 选事件库实现：显式注入 > StorePath 指向的 store 事件库 > 未装配。
//
// 未装配不是降级而是**显式拒绝**（host.append 回 METHOD_NOT_IMPLEMENTED）：
// 一块"能推但盘上没有"的板子等于把事实做成一次性的——重连/重启后无法补。
func resolveJournal(opts HubOptions) (apphub.EventJournal, *store.Stores, error) {
	if opts.Journal != nil {
		return opts.Journal, nil, nil
	}
	if strings.TrimSpace(opts.StorePath) == "" {
		return nil, nil, nil
	}
	return buildHostEventJournal(opts.StorePath)
}
