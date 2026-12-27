package hubapp

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"sort"
	"strings"

	applicationconversation "github.com/RedHuang-0622/seelex/application/conversation"
	apphub "github.com/RedHuang-0622/seelex/application/hub"
	"github.com/RedHuang-0622/seelex/contract"
	"github.com/RedHuang-0622/seelex/contract/dto"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
	protocol "github.com/RedHuang-0622/seelex/contract/protocol"
	"github.com/RedHuang-0622/seelex/store"
	storeroot "github.com/RedHuang-0622/seelex/store/root"
	storeworkspace "github.com/RedHuang-0622/seelex/store/workspace"
)

// This file owns the hub's read-only view of legacy host events. New session
// facts are written by sessiond; hub only reads old rows for migration, busy
// restoration, and orphan-approval compatibility.
type legacyEventReader struct {
	router *store.Router
	// projectFor resolves a session to its owning project before touching the
	// shared session event log. Empty remains the legacy/default project.
	projectFor func(string) string
}

func newLegacyEventReader(router *store.Router, projectFor func(string) string) *legacyEventReader {
	return &legacyEventReader{router: router, projectFor: projectFor}
}

// Tail 实现 apphub.EventJournal：从盘上读回该会话的回合时间线（按 seq 升序）。
//
// 过滤纪律（判据是"时间线无空洞"，不是"文件里每一行都算"）：
//   - 同一份 `framework-events.json` 里也有**运行时执行事实**（宿主进程自己写的），
//     它们解不成 HostEvent；解不出或 kind 不在词表内的一律跳过，不冒充回合事件；
//   - 读失败要如实返回错误：空切片会被接管方读成"这个会话没有事件，不用标
//     interrupted"，而真相可能是盘读不出来。
func (j *legacyEventReader) Tail(ctx context.Context, sessionID string) ([]contracthub.JournalEvent, error) {
	projectID := ""
	if j.projectFor != nil {
		projectID = j.projectFor(sessionID)
	}
	entries, err := j.readEntries(ctx, projectID, sessionID)
	if err != nil {
		return nil, fmt.Errorf("boot: 读会话 %q 事件时间线失败: %w", sessionID, err)
	}
	events := make([]contracthub.JournalEvent, 0, len(entries))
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
	}
	sort.SliceStable(events, func(i, k int) bool { return events[i].Seq < events[k].Seq })
	return events, nil
}

// readEntries merges the project-owned event log with the legacy default
// project log. Older split builds wrote host events under project "" while
// message/guide files lived in the session's real project. Reading both keeps
// the cold-start seq baseline monotonic until the legacy log naturally ages
// out; new appends always go to the bound project.
func (j *legacyEventReader) readEntries(ctx context.Context, projectID, sessionID string) ([]store.EventLogEntry, error) {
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

// buildLegacyEventReader opens the shared store and resolves each session to
// its project scope before reading legacy host events.
func buildLegacyEventReader(storePath string) (apphub.EventLogReader, *store.Stores, error) {
	if strings.TrimSpace(storePath) == "" {
		return nil, nil, fmt.Errorf("boot: legacy event history needs store-path")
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
	return newLegacyEventReader(stores.Router, func(sessionID string) string {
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
		var unwired *hubEditFork // 未开 store 时不装配 edit/fork
		return unwired, nil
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

// resolveLegacyEvents selects the read-only compatibility source.
func resolveLegacyEvents(opts HubOptions) (apphub.EventLogReader, *store.Stores, error) {
	if opts.EventHistory != nil {
		return opts.EventHistory, nil, nil
	}
	if strings.TrimSpace(opts.StorePath) == "" {
		return nil, nil, nil
	}
	return buildLegacyEventReader(opts.StorePath)
}

type hubEventRangeBackend struct {
	router *store.Router
}

func newHubEventRangeBackend(eventStores *store.Stores) apphub.EventRangeBackend {
	if eventStores == nil || eventStores.Router == nil {
		return nil
	}
	return &hubEventRangeBackend{router: eventStores.Router}
}

func (b *hubEventRangeBackend) ReadEventRange(ctx context.Context, sessionID string, seqFrom, seqTo uint64) ([]dto.TopologyLogLine, uint64, error) {
	if b.router == nil {
		return []dto.TopologyLogLine{}, 0, nil
	}
	events, err := b.router.LoadEventTail(sessionID, 1<<20, 4096)
	if err != nil {
		return nil, 0, err
	}
	var watermark uint64
	if len(events) > 0 {
		watermark = events[0].Seq
	}
	lines := make([]dto.TopologyLogLine, 0)
	for _, ev := range events {
		if ev.Seq < seqFrom {
			continue
		}
		if seqTo > 0 && ev.Seq > seqTo {
			continue
		}
		lines = append(lines, dto.TopologyLogLine{
			Seq:       ev.Seq,
			CommitID:  ev.CommitID,
			Role:      ev.Role,
			Kind:      string(ev.Kind),
			Content:   ev.Content,
			CreatedAt: ev.CreatedAt,
		})
	}
	return lines, watermark, nil
}
