// Package store provides atomic, project-scoped persistence for chat
// sessions. jsonl + json（v8 布局）是**唯一形态**：没有后端枚举、没有运行期
// 重配置入口，装配只有一条路径（默认值 ← limits ← 显式传入的覆盖）。
package store

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	frameworkStorage "github.com/RedHuang-0622/Seele/seelectx/storage"
	"github.com/RedHuang-0622/Seele/types"
	"github.com/RedHuang-0622/seelex/contract"
	"github.com/RedHuang-0622/seelex/contract/dto"
	protocol "github.com/RedHuang-0622/seelex/contract/protocol"
	storeproject "github.com/RedHuang-0622/seelex/store/project"
	storeroot "github.com/RedHuang-0622/seelex/store/root"
	storesession "github.com/RedHuang-0622/seelex/store/session"
)

const (
	// storageLayoutName 是存储布局的自我标识（stats / 日志标记用）。它**不是**
	// 「可选后端」的枚举：全仓库只有 jsonl + json 这一种形态。
	storageLayoutName = "json"
	// CompressedTurnRefPrefix 是压缩轮次原文在 tool-results 通道中的 ref
	// 前缀（ref = "compressed:"+segment_id）。前缀属于存储通道命名空间，
	// 压缩/检索与 fork 血缘共用同一常量，避免字符串漂移。
	CompressedTurnRefPrefix = contract.CompressedTurnRefPrefix
	// defaultMessageShardSize 是 JSON 存储分片条数的默认值
	// （seele.yaml limits 段 message_shard_size 可调，0 = 默认）。
	defaultMessageShardSize = 100
	// frameworkEventLogFile 是执行事实事件库的独立 append-only 文件
	// （v2 模块布局：不随 generation rollover 失效；见 plan.md §阶段1 P0）。
	// 形态是**逐行日志**：一条事实 = 一行 compact JSON，追加只写尾部、
	// 不读旧内容、不重写整份文件（锁面审计 §2.9）。升级前落盘的「整份 JSON
	// 数组」仍可读，并在首次追加时就地迁移成逐行日志。
	frameworkEventLogFile = "framework-events.json"
	// frameworkEventLegacyFile 是 v1 布局下 generation 内的事件库文件名，
	// 首次写入 v2 模块时迁移合并，之后只读回退。
	frameworkEventLegacyFile = "events.json"
	// eventLogTailChunk 是事件库自愈扫描分块（从尾部向前找最后一条完整记录），
	// 保证自愈代价与事件库体积无关。
	eventLogTailChunk = 64 * 1024
)

// Config 与 Config.Normalize 已归位会话域包 `store/session`（P6
// `wi-p6-store-root-shrink`）：打开输入是会话域的形状（落点 + 参数覆盖 + 写权边界），
// 引擎内部一个字段都没有，所以由领域包拥有，根包只在自己的打开路径上消费它。

type Key = dto.SessionKey

type EventToolCall = protocol.TranscriptToolCall

// EventKind 是 transcript 事件的显式类别，供轨迹多线谱与有序日志直接区分
// 工具调用/LLM/用户输入等，避免仅按 role 启发式判定。词表事实源在
// `contract/protocol`，唯一判据在 `store/session`；本包只留旧面。
const (
	EventKindUserInput  = protocol.TranscriptEventKindUserInput
	EventKindInternal   = protocol.TranscriptEventKindInternal
	EventKindLLM        = protocol.TranscriptEventKindLLM
	EventKindToolCall   = protocol.TranscriptEventKindToolCall
	EventKindToolOutput = protocol.TranscriptEventKindToolOutput
	EventKindSystem     = protocol.TranscriptEventKindSystem
	EventKindError      = protocol.TranscriptEventKindError
	EventKindNotice     = protocol.TranscriptEventKindNotice
)

// EventKindOf 转发到 store/session（唯一实现在那里；根包只留旧面）。
func EventKindOf(event Event) string { return storesession.EventKindOf(event) }

// Event is the append-only transcript representation shared by every backend.
type Event = protocol.TranscriptEvent

type ToolResult = protocol.ToolResultRecord

// Commit is the session-owned atomic write payload; the root name remains an
// identity alias for compatibility.
type Commit = storesession.Commit

// validateProjectID 校验项目级记录（WriteProjectRecord/ReadProjectRecord）的
// 项目作用域；项目记录不挂会话，只按 projectID 独立存储。
func validateProjectID(projectID string) error {
	if strings.TrimSpace(projectID) == "" {
		return errors.New("session storage: project ID is required")
	}
	return nil
}

// Repository is the single persistence contract used by session.Manager.
// WriteAtomic replaces one complete logical history. Reads therefore observe
// either the preceding committed history or the next committed history, never
// a mix of shards from both.
type Repository interface {
	WriteCommit(context.Context, Key, Commit) error
	WriteAtomic(context.Context, Key, []types.Message) error
	Read(context.Context, Key) ([]types.Message, error)
	ReadRange(context.Context, Key, int, int) ([]types.Message, int, error)
	ReadEventTail(context.Context, Key, int, int) ([]Event, error)
	// ReadEventRange 按 EventSeq 范围（含端点）读取事件流，保持 Seq 连续性。
	ReadEventRange(context.Context, Key, uint64, uint64) ([]Event, error)
	ReadToolResult(context.Context, Key, string) (ToolResult, error)
	// ListToolResults 返回会话 tool-results 通道的全部不可变结果（含
	// compressed:<segment_id> 压缩原文归档）。fork 深拷贝需要物理复制整个
	// 通道：先枚举，再随子会话快照逐条写入。
	ListToolResults(context.Context, Key) ([]ToolResult, error)
	// CurrentGeneration 返回会话当前已发布 generation（不可变快照版本；
	// fork 血缘的 forked_from_generation 来源）。会话不存在时返回
	// fs.ErrNotExist（唯一判据见 IsSessionNotFound；SQL 后端已退役，
	// 不再有 sql.ErrNoRows 路径）。
	CurrentGeneration(context.Context, Key) (string, error)
	WriteState(context.Context, Key, []byte) error
	ReadState(context.Context, Key) ([]byte, error)
	// WriteContextState/ReadContextState 是会话 context 模块的独立存储通道
	// （system prompt + Plan/Task/Skill/Compact 四栈；模块化方案 architecture.md
	// §4）。与 state.json（SessionRecord）物理隔离，避免不同 schema 互相覆盖。
	WriteContextState(context.Context, Key, []byte) error
	ReadContextState(context.Context, Key) ([]byte, error)
	// WriteProjectRecord/ReadProjectRecord 是项目级模块语义记录（plan.md §3.7.1）。
	// 与会话记录不同，它按 projectID 独立存储、跨会话共享；会话只读（read-only
	// contract），只有 project_refresh 工具调用写入。
	WriteProjectRecord(context.Context, string, storeproject.ProjectRecord) error
	ReadProjectRecord(context.Context, string) (storeproject.ProjectRecord, error)
	// AppendFrameworkEvent/ReadFrameworkEvents 是会话级执行事实事件库
	// （双轨事件的事实轨，slice 8；event.Sink → store 事件库）。
	// 追加顺序 = 落库顺序；读取按 Seq 排序。
	AppendFrameworkEvent(context.Context, Key, EventLogEntry) error
	ReadFrameworkEvents(context.Context, Key) ([]EventLogEntry, error)
	// stackJournal 返回 plan/task/goal 栈通道（my_design §2.4）的后端实现。
	// 接口方法不可在包外实现：每个后端必须显式给出栈通道，不存在「某个后端
	// 没有栈通道」的运行期分支。
	stackJournal() stackJournal
	List(context.Context, string) ([]frameworkStorage.SessionMeta, error)
	Delete(context.Context, Key) error
	Ping(context.Context) error
	Close() error
}

// Router serializes access to the single session repository (jsonl + json)
// and supplies the active project scope. 存储不可在运行期替换：没有
// Configure/Config 之类入口，落点与参数在装配期一次定死。
type Router struct {
	mu         sync.RWMutex
	repository Repository
	projectID  string
	// workspaceResolver 按 sessionID 解析唯一持久归属（M5，I4）：
	// 非空返回值覆盖进程级 projectID（Router.Workspace()），防止视图切换造成写作用域漂移。
	workspaceResolver func(sessionID string) string
	// projectBoardReclaim 是会话删除后回收项目看板投影的装配期回调。
	// 项目看板的落点是项目目录，而存储层不认识工作区——只有会话删除时的投影回收需要
	// 它（见 project_board.go 的 SetProjectBoardRootFor / ReclaimProjectBoard）。
	projectBoardReclaim func(sessionID string) error
	// opsMu/activeOps/opsCond 统计在途 repository 操作：Repository 切换与
	// Close 只在活跃操作归零后关闭旧后端；数据操作本身不再持有 router.mu，
	// 不同会话的读写可并行（跨会话锁竞争消除）。
	opsMu     sync.Mutex
	activeOps int
	opsCond   *sync.Cond
	opsOnce   sync.Once
}

func NewRouter(defaultPath string, limits ...storeroot.Settings) (*Router, error) {
	stores, err := OpenStores(defaultPath, limits...)
	if err != nil {
		return nil, err
	}
	return stores.Router, nil
}

func (router *Router) SetWorkspace(projectID string) {
	router.mu.Lock()
	router.projectID = strings.TrimSpace(projectID)
	router.mu.Unlock()
}

func (router *Router) Workspace() string {
	router.mu.RLock()
	defer router.mu.RUnlock()
	return router.projectID
}

// AttachSessionWorkspaceResolver 为 Router 注入会话归属解析器（M5，I4）：
// 包级函数不增加 Router 公开方法，遵守 god-type ratchet。
func AttachSessionWorkspaceResolver(router *Router, resolver func(sessionID string) string) {
	if router == nil {
		return
	}
	router.mu.Lock()
	router.workspaceResolver = resolver
	router.mu.Unlock()
}

func workspaceForSession(router *Router, sessionID string) string {
	if sid := strings.TrimSpace(sessionID); sid != "" {
		router.mu.RLock()
		resolver := router.workspaceResolver
		router.mu.RUnlock()
		if resolver != nil {
			if resolved := strings.TrimSpace(resolver(sid)); resolved != "" {
				return resolved
			}
		}
	}
	return router.Workspace()
}

func (router *Router) Save(sessionID string, messages []types.Message) error {
	return router.SaveWorkspace(workspaceForSession(router, sessionID), sessionID, messages)
}

// SaveWorkspace 在显式项目作用域下原子写 provider 历史（framework
// DurableHistory 按会话 workspace 落盘用；不改变 active write scope）。
func (router *Router) SaveWorkspace(projectID, sessionID string, messages []types.Message) error {
	return router.withRepositoryAt(projectID, func(repository Repository, projectID string) error {
		return repository.WriteAtomic(context.Background(), Key{ProjectID: projectID, SessionID: sessionID}, messages)
	})
}

func (router *Router) SaveCommit(sessionID string, commit Commit) error {
	return router.SaveCommitWorkspace(workspaceForSession(router, sessionID), sessionID, commit)
}

func (router *Router) SaveCommitWorkspace(projectID, sessionID string, commit Commit) error {
	return router.withRepositoryAt(projectID, func(repository Repository, projectID string) error {
		return repository.WriteCommit(context.Background(), Key{ProjectID: projectID, SessionID: sessionID}, commit)
	})
}

func (router *Router) Load(sessionID string) ([]types.Message, error) {
	return router.LoadWorkspace(workspaceForSession(router, sessionID), sessionID)
}

// LoadWorkspace reads a session from an explicit project scope without
// changing the router's active write scope.
func (router *Router) LoadWorkspace(projectID, sessionID string) ([]types.Message, error) {
	var messages []types.Message
	err := router.withRepositoryAt(projectID, func(repository Repository, projectID string) error {
		var err error
		messages, err = repository.Read(context.Background(), Key{ProjectID: projectID, SessionID: sessionID})
		return err
	})
	return messages, err
}

func (router *Router) LoadRange(sessionID string, offset, limit int) ([]types.Message, int, error) {
	return router.LoadRangeWorkspace(workspaceForSession(router, sessionID), sessionID, offset, limit)
}

// LoadRangeWorkspace reads a history window from an explicit project scope
// without changing the router's active write scope.
func (router *Router) LoadRangeWorkspace(projectID, sessionID string, offset, limit int) ([]types.Message, int, error) {
	var messages []types.Message
	var total int
	err := router.withRepositoryAt(projectID, func(repository Repository, projectID string) error {
		var err error
		messages, total, err = repository.ReadRange(context.Background(), Key{ProjectID: projectID, SessionID: sessionID}, offset, limit)
		return err
	})
	return messages, total, err
}

// LoadEventTail reads newest complete protocol units within a token budget.
func (router *Router) LoadEventTail(sessionID string, tokenBudget, maxUnits int) ([]Event, error) {
	return router.LoadEventTailWorkspace(workspaceForSession(router, sessionID), sessionID, tokenBudget, maxUnits)
}

func (router *Router) LoadEventTailWorkspace(projectID, sessionID string, tokenBudget, maxUnits int) ([]Event, error) {
	var events []Event
	err := router.withRepositoryAt(projectID, func(repository Repository, projectID string) error {
		var err error
		events, err = repository.ReadEventTail(context.Background(), Key{ProjectID: projectID, SessionID: sessionID}, tokenBudget, maxUnits)
		return err
	})
	return events, err
}

// LoadEventRangeWorkspace 按 EventSeq 范围（含端点）读取事件流
// （诊断/流式重放的有界范围读取）。
func (router *Router) LoadEventRangeWorkspace(projectID, sessionID string, fromSeq, toSeq uint64) ([]Event, error) {
	var events []Event
	err := router.withRepositoryAt(projectID, func(repository Repository, projectID string) error {
		var err error
		events, err = repository.ReadEventRange(context.Background(), Key{ProjectID: projectID, SessionID: sessionID}, fromSeq, toSeq)
		return err
	})
	return events, err
}

// AppendMessageDraftWorkspace 把尚未快照的 transcript 后缀写入 message
// 草稿尾；不推进发布点，冷加载由既有 pending-tail 协议恢复。
func (router *Router) AppendMessageDraftWorkspace(projectID, sessionID string, rows []Event) ([]Event, bool, error) {
	var assigned []Event
	handled := false
	err := router.withRepositoryAt(projectID, func(repository Repository, projectID string) error {
		jsonRepository, ok := repository.(*jsonRepository)
		if !ok {
			return nil
		}
		handled = true
		var inner error
		assigned, _, inner = jsonRepository.appendDraftRowsWorkspace(
			Key{ProjectID: projectID, SessionID: sessionID}, rows,
		)
		return inner
	})
	return assigned, handled, err
}

func (router *Router) LoadToolResult(sessionID, resultRef string) (ToolResult, error) {
	return router.LoadToolResultWorkspace(workspaceForSession(router, sessionID), sessionID, resultRef)
}

func (router *Router) LoadToolResultWorkspace(projectID, sessionID, resultRef string) (ToolResult, error) {
	var result ToolResult
	err := router.withRepositoryAt(projectID, func(repository Repository, projectID string) error {
		var err error
		result, err = repository.ReadToolResult(context.Background(), Key{ProjectID: projectID, SessionID: sessionID}, resultRef)
		return err
	})
	return result, err
}

// ListToolResultsWorkspace 读取会话 tool-results 通道全部结果（显式项目
// 作用域；fork 深拷贝物理复制的枚举来源）。
func (router *Router) ListToolResultsWorkspace(projectID, sessionID string) ([]ToolResult, error) {
	var results []ToolResult
	err := router.withRepositoryAt(projectID, func(repository Repository, projectID string) error {
		var err error
		results, err = repository.ListToolResults(context.Background(), Key{ProjectID: projectID, SessionID: sessionID})
		return err
	})
	return results, err
}

// CurrentGenerationWorkspace 读取会话当前已发布 generation（显式项目
// 作用域；fork 血缘快照版本绑定）。
func (router *Router) CurrentGenerationWorkspace(projectID, sessionID string) (string, error) {
	var generation string
	err := router.withRepositoryAt(projectID, func(repository Repository, projectID string) error {
		var err error
		generation, err = repository.CurrentGeneration(context.Background(), Key{ProjectID: projectID, SessionID: sessionID})
		return err
	})
	return generation, err
}

// SaveState stores application-owned session state next to the engine history.
// The blob is opaque to store so JSON, SQLite, and PostgreSQL share the
// same persistence contract without importing application packages.
func (router *Router) SaveState(sessionID string, state []byte) error {
	return router.SaveStateWorkspace(workspaceForSession(router, sessionID), sessionID, state)
}

func (router *Router) SaveStateWorkspace(projectID, sessionID string, state []byte) error {
	return router.withRepositoryAt(projectID, func(repository Repository, projectID string) error {
		return repository.WriteState(context.Background(), Key{ProjectID: projectID, SessionID: sessionID}, state)
	})
}

// SaveContextState 保存会话 context 模块（system prompt + 四栈）到独立
// 存储通道，与 SessionRecord 的 state blob 物理隔离。
func (router *Router) SaveContextState(sessionID string, state []byte) error {
	return router.SaveContextStateWorkspace(workspaceForSession(router, sessionID), sessionID, state)
}

func (router *Router) SaveContextStateWorkspace(projectID, sessionID string, state []byte) error {
	return router.withRepositoryAt(projectID, func(repository Repository, projectID string) error {
		return repository.WriteContextState(context.Background(), Key{ProjectID: projectID, SessionID: sessionID}, state)
	})
}

// LoadContextState 读取会话 context 模块；不存在时返回 fs.ErrNotExist。
func (router *Router) LoadContextState(sessionID string) ([]byte, error) {
	return router.LoadContextStateWorkspace(workspaceForSession(router, sessionID), sessionID)
}

func (router *Router) LoadContextStateWorkspace(projectID, sessionID string) ([]byte, error) {
	var state []byte
	err := router.withRepositoryAt(projectID, func(repository Repository, projectID string) error {
		var err error
		state, err = repository.ReadContextState(context.Background(), Key{ProjectID: projectID, SessionID: sessionID})
		return err
	})
	return state, err
}

func (router *Router) LoadState(sessionID string) ([]byte, error) {
	return router.LoadStateWorkspace(workspaceForSession(router, sessionID), sessionID)
}

func (router *Router) LoadStateWorkspace(projectID, sessionID string) ([]byte, error) {
	var state []byte
	err := router.withRepositoryAt(projectID, func(repository Repository, projectID string) error {
		var err error
		state, err = repository.ReadState(context.Background(), Key{ProjectID: projectID, SessionID: sessionID})
		return err
	})
	return state, err
}

// SaveCheckpointWorkspace 写入引擎续跑快照（S24：JSON v8 布局落
// metadata/checkpoint.json；SQL/Redis 在 v8 化搁置前沿用 state 通道）。
func (router *Router) SaveCheckpointWorkspace(projectID, sessionID string, payload []byte) error {
	return router.withRepositoryAt(projectID, func(repository Repository, projectID string) error {
		if jsonRepository, ok := repository.(*jsonRepository); ok {
			return jsonRepository.writeCheckpointLayout(Key{ProjectID: projectID, SessionID: sessionID}, payload)
		}
		return repository.WriteState(context.Background(), Key{ProjectID: projectID, SessionID: sessionID}, payload)
	})
}

// LoadCheckpointWorkspace 读取引擎续跑快照；不存在返回 fs.ErrNotExist。
func (router *Router) LoadCheckpointWorkspace(projectID, sessionID string) ([]byte, error) {
	var payload []byte
	err := router.withRepositoryAt(projectID, func(repository Repository, projectID string) error {
		if jsonRepository, ok := repository.(*jsonRepository); ok {
			loaded, err := jsonRepository.readCheckpointLayout(Key{ProjectID: projectID, SessionID: sessionID})
			payload = loaded
			return err
		}
		loaded, err := repository.ReadState(context.Background(), Key{ProjectID: projectID, SessionID: sessionID})
		payload = loaded
		return err
	})
	return payload, err
}

// SaveSystemPromptWorkspace 把会话 system prompt 快照写进 metadata/system.json
// （S19）。返回 handled=false 表示当前后端未 v8 化（调用方保留 context blob
// 承载字段）。
func (router *Router) SaveSystemPromptWorkspace(projectID, sessionID, prompt, version string) (bool, error) {
	handled := false
	err := router.withRepositoryAt(projectID, func(repository Repository, projectID string) error {
		jsonRepository, ok := repository.(*jsonRepository)
		if !ok {
			return nil
		}
		handled = true
		return jsonRepository.writeSystemPromptLayout(Key{ProjectID: projectID, SessionID: sessionID},
			systemPromptSnapshot{
				SessionID: sessionID, Prompt: prompt, Version: version, UpdatedAt: time.Now().UTC(),
			})
	})
	return handled, err
}

// LoadSystemPromptWorkspace 读取会话 system prompt 快照；handled=false 表示
// 当前后端未 v8 化（调用方回退 context blob）。
func (router *Router) LoadSystemPromptWorkspace(projectID, sessionID string) (systemPromptSnapshot, bool, error) {
	var snapshot systemPromptSnapshot
	handled := false
	err := router.withRepositoryAt(projectID, func(repository Repository, projectID string) error {
		jsonRepository, ok := repository.(*jsonRepository)
		if !ok {
			return nil
		}
		handled = true
		loaded, err := jsonRepository.readSystemPromptLayout(Key{ProjectID: projectID, SessionID: sessionID})
		if err != nil {
			return err
		}
		snapshot = loaded
		return nil
	})
	return snapshot, handled, err
}

// CompactFramesWorkspace 读取 compact 通道已发布帧（S19：CompactStack 权威
// 在 session/compact.jsonl，不再依赖 context blob 双写）。handled=false 表示
// 当前后端未 v8 化（调用方保留 blob 承载）。
func (router *Router) CompactFramesWorkspace(projectID, sessionID string) ([]CompactFrame, bool, error) {
	var frames []CompactFrame
	handled := false
	err := router.withRepositoryAt(projectID, func(repository Repository, projectID string) error {
		jsonRepository, ok := repository.(*jsonRepository)
		if !ok {
			return nil
		}
		handled = true
		key := Key{ProjectID: projectID, SessionID: sessionID}
		rows, err := readCompactFrameRows(jsonRepository.layout.compactFilePath(key))
		if err != nil {
			return err
		}
		for _, row := range rows {
			frames = append(frames, CompactFrame{
				SegmentID: row.FrameID, PrevSegmentID: row.PrevID,
				MessageFrom: row.MessageFrom, MessageTo: row.MessageTo, MessageToSeq: row.MessageToSeq,
				Summary: row.Summary, CompressedAt: row.CompressedAt,
			})
		}
		return nil
	})
	return frames, handled, err
}

// LoadCompactionRecordsWorkspace 读取该会话的压缩记录通道（应用侧压缩记录的
// 序列化原文，按 Seq 升序）。handled=false 表示当前后端未 v8 化（调用方保留
// record 通道承载）。
//
// 这是「重启后压缩栈还在吗」的唯一读回面：压缩帧（compact 通道）一直能跨重启，
// 而记录过去只活在 record.Execution.Task 里——那条通道在 v8/S20 已退役，因此
// 重启后右栏压缩栈与保留窗口起点会一起消失。把记录搬到本通道后，帧与记录同属
// 会话自己的持久事实，重启只是重新读一遍盘。
func (router *Router) LoadCompactionRecordsWorkspace(projectID, sessionID string) ([]json.RawMessage, bool, error) {
	var records []json.RawMessage
	handled := false
	err := router.withRepositoryAt(projectID, func(repository Repository, projectID string) error {
		jsonRepository, ok := repository.(*jsonRepository)
		if !ok {
			return nil
		}
		handled = true
		rows, err := jsonRepository.layout.readCompactionRecords(Key{ProjectID: projectID, SessionID: sessionID})
		if err != nil {
			return err
		}
		records = make([]json.RawMessage, 0, len(rows))
		for _, row := range rows {
			records = append(records, row.Payload)
		}
		return nil
	})
	if !handled {
		return nil, false, err
	}
	return records, true, err
}

// LayoutV8 报告当前后端是否 v8 JSON 布局（S19 消费面迁移判据）。
func (router *Router) LayoutV8() bool {
	handled := false
	_ = router.withRepositoryAt("", func(repository Repository, _ string) error {
		_, handled = repository.(*jsonRepository)
		return nil
	})
	return handled
}

// SessionMetaWorkspace 返回会话枚举 meta（message head.Meta）；handled=false
// 表示后端未 v8 化（调用方回退 record 通道）。
func (router *Router) SessionMetaWorkspace(projectID, sessionID string) (frameworkStorage.SessionMeta, bool, error) {
	var meta frameworkStorage.SessionMeta
	handled := false
	err := router.withRepositoryAt(projectID, func(repository Repository, projectID string) error {
		jsonRepository, ok := repository.(*jsonRepository)
		if !ok {
			return nil
		}
		handled = true
		loaded, ok := jsonRepository.sessionMeta(Key{ProjectID: projectID, SessionID: sessionID})
		if ok {
			meta = loaded
		}
		return nil
	})
	return meta, handled, err
}

// SetSessionTitleWorkspace 写会话标题（v8：message head 的目录枚举面
// head.Meta.Summary）。handled=false 表示后端未 v8 化（标题沿用 record
// 通道，调用方无需降级处理）。
func (router *Router) SetSessionTitleWorkspace(projectID, sessionID, title string) (bool, error) {
	handled := false
	err := router.withRepositoryAt(projectID, func(repository Repository, projectID string) error {
		jsonRepository, ok := repository.(*jsonRepository)
		if !ok {
			return nil
		}
		handled = true
		return jsonRepository.layout.setMessageTitleStored(Key{ProjectID: projectID, SessionID: sessionID}, title)
	})
	return handled, err
}

// SessionTitleWorkspace 只读会话标题（header-only：只打开 metadata/message.json
// 与它同文件的 payload，不读任何消息分片）。exists=false 表示后端未 v8 化或
// 会话头不存在（调用方按"无标题"处理，不得退化为读正文）。
func (router *Router) SessionTitleWorkspace(projectID, sessionID string) (string, bool, error) {
	handled := false
	title := ""
	exists := false
	err := router.withRepositoryAt(projectID, func(repository Repository, projectID string) error {
		jsonRepository, ok := repository.(*jsonRepository)
		if !ok {
			return nil
		}
		handled = true
		value, ok, err := jsonRepository.layout.messageTitleStored(Key{ProjectID: projectID, SessionID: sessionID})
		if err != nil {
			return err
		}
		title, exists = value, ok
		return nil
	})
	if err != nil {
		return "", false, err
	}
	return title, handled && exists, nil
}

// FirstUserInputsWorkspace 读取会话最早的若干条用户输入正文（标题回填用；
// 有界读：只打开首个消息分片，不读尾部窗口、不解码全量历史）。
//
// hasLayout=false 表示会话尚无已发布行（未落盘的新会话/空会话）：调用方按
// "暂时没有答案"处理并稍后重试；true + 空 = 当前可读范围内确实没有用户输入。
func (router *Router) FirstUserInputsWorkspace(projectID, sessionID string, limit int) ([]string, bool, error) {
	var inputs []string
	hasLayout := false
	err := router.withRepositoryAt(projectID, func(repository Repository, projectID string) error {
		jsonRepository, ok := repository.(*jsonRepository)
		if !ok {
			return nil
		}
		value, found, readErr := jsonRepository.layout.firstShardUserInputs(
			Key{ProjectID: projectID, SessionID: sessionID}, limit)
		if readErr != nil {
			return readErr
		}
		inputs, hasLayout = value, found
		return nil
	})
	if err != nil {
		return nil, false, err
	}
	return inputs, hasLayout, nil
}

// SetSessionArchivedWorkspace 写/清 lifecycle archived_at（S20：已归档判据）。
func (router *Router) SetSessionArchivedWorkspace(projectID, sessionID string, archived bool) (bool, error) {
	handled := false
	err := router.withRepositoryAt(projectID, func(repository Repository, projectID string) error {
		jsonRepository, ok := repository.(*jsonRepository)
		if !ok {
			return nil
		}
		handled = true
		return jsonRepository.layout.setLifecycleArchived(Key{ProjectID: projectID, SessionID: sessionID}, archived)
	})
	return handled, err
}

// SessionArchivedWorkspace 返回会话归档时间（零值 = 未归档）。
func (router *Router) SessionArchivedWorkspace(projectID, sessionID string) (time.Time, bool, error) {
	var archivedAt time.Time
	handled := false
	err := router.withRepositoryAt(projectID, func(repository Repository, projectID string) error {
		jsonRepository, ok := repository.(*jsonRepository)
		if !ok {
			return nil
		}
		handled = true
		at, err := jsonRepository.layout.lifecycleArchivedAt(Key{ProjectID: projectID, SessionID: sessionID})
		archivedAt = at
		return err
	})
	return archivedAt, handled, err
}

// SaveSessionDisplayMetaWorkspace / LoadSessionDisplayMetaWorkspace：项目级
// 展示元数据（S20：JSON v8 落 project-*/session-meta.json；其余后端沿用
// state 通道）。
func (router *Router) SaveSessionDisplayMetaWorkspace(projectID string, payload []byte) error {
	return router.withRepositoryAt(projectID, func(repository Repository, projectID string) error {
		if jsonRepository, ok := repository.(*jsonRepository); ok {
			return jsonRepository.writeSessionDisplayMetaLayout(projectID, payload)
		}
		return repository.WriteState(context.Background(), Key{ProjectID: projectID, SessionID: sessionMetaKey}, payload)
	})
}

func (router *Router) LoadSessionDisplayMetaWorkspace(projectID string) ([]byte, error) {
	var payload []byte
	err := router.withRepositoryAt(projectID, func(repository Repository, projectID string) error {
		if jsonRepository, ok := repository.(*jsonRepository); ok {
			loaded, err := jsonRepository.readSessionDisplayMetaLayout(projectID)
			payload = loaded
			return err
		}
		loaded, err := repository.ReadState(context.Background(), Key{ProjectID: projectID, SessionID: sessionMetaKey})
		payload = loaded
		return err
	})
	return payload, err
}

// AppendGoalAuditEvent 把 goal 审计条目写进 EVENT 通道（S19：GoalAudit 的
// 权威从 context blob 迁到 EVENT goal.*）。handled=false 表示后端未 v8 化。
func (router *Router) AppendGoalAuditEvent(projectID, sessionID string, entry GoalAuditEntry) (bool, error) {
	handled := false
	err := router.withRepositoryAt(projectID, func(repository Repository, projectID string) error {
		jsonRepository, ok := repository.(*jsonRepository)
		if !ok {
			return nil
		}
		handled = true
		return jsonRepository.appendGoalAuditLayout(Key{ProjectID: projectID, SessionID: sessionID}, entry)
	})
	return handled, err
}

// GoalAuditEvents 读取 EVENT 通道里的 goal 审计条目（按事件序，Seq 顺序编号）。
func (router *Router) GoalAuditEvents(projectID, sessionID string) ([]GoalAuditEntry, bool, error) {
	var entries []GoalAuditEntry
	handled := false
	err := router.withRepositoryAt(projectID, func(repository Repository, projectID string) error {
		jsonRepository, ok := repository.(*jsonRepository)
		if !ok {
			return nil
		}
		handled = true
		loaded, err := jsonRepository.readGoalAuditLayout(Key{ProjectID: projectID, SessionID: sessionID})
		entries = loaded
		return err
	})
	return entries, handled, err
}

// SaveProjectRecord 写入项目级模块语义记录（project_refresh 工具的落盘路径）。
// 只读契约：会话不写项目记录；本方法只被 project_refresh 工具调用（plan.md §3.7.1）。
func (router *Router) SaveProjectRecord(projectID string, record storeproject.ProjectRecord) error {
	return router.withRepositoryAt(projectID, func(repository Repository, projectID string) error {
		return repository.WriteProjectRecord(context.Background(), projectID, record)
	})
}

// AppendFrameworkEvent 追加执行事实事件到会话级事件库
// （双轨事件的事实轨：event.Sink → store 事件库；slice 8）。
func (router *Router) AppendFrameworkEvent(ctx context.Context, sessionID string, entry EventLogEntry) error {
	return router.AppendFrameworkEventWorkspace(ctx, workspaceForSession(router, sessionID), sessionID, entry)
}

// AppendFrameworkEventWorkspace 在显式项目作用域下追加执行事实事件。
func (router *Router) AppendFrameworkEventWorkspace(ctx context.Context, projectID, sessionID string, entry EventLogEntry) error {
	return router.withRepositoryAt(projectID, func(repository Repository, projectID string) error {
		return repository.AppendFrameworkEvent(ctx, Key{ProjectID: projectID, SessionID: sessionID}, entry)
	})
}

// ReadFrameworkEvents 读取会话级执行事实事件库（按 Seq 排序）。
func (router *Router) ReadFrameworkEvents(ctx context.Context, sessionID string) ([]EventLogEntry, error) {
	return router.ReadFrameworkEventsWorkspace(ctx, workspaceForSession(router, sessionID), sessionID)
}

// ReadFrameworkEventsWorkspace 在显式项目作用域下读取执行事实事件库。
func (router *Router) ReadFrameworkEventsWorkspace(ctx context.Context, projectID, sessionID string) ([]EventLogEntry, error) {
	var entries []EventLogEntry
	err := router.withRepositoryAt(projectID, func(repository Repository, projectID string) error {
		var err error
		entries, err = repository.ReadFrameworkEvents(ctx, Key{ProjectID: projectID, SessionID: sessionID})
		return err
	})
	return entries, err
}

// LoadProjectRecord 读取项目级模块语义记录（会话开始前即可读）。
// 记录尚未构建时返回 fs.ErrNotExist，由调用方按「未构建」处理
// （判定统一走 IsSessionNotFound；SQL 后端已退役，不再有 sql.ErrNoRows 路径）。
func (router *Router) LoadProjectRecord(projectID string) (storeproject.ProjectRecord, error) {
	var record storeproject.ProjectRecord
	err := router.withRepositoryAt(projectID, func(repository Repository, projectID string) error {
		var err error
		record, err = repository.ReadProjectRecord(context.Background(), projectID)
		return err
	})
	return record, err
}

func (router *Router) List() []frameworkStorage.SessionMeta {
	return router.ListWorkspace(router.Workspace())
}

// ListWorkspace lists sessions from an explicit project scope without
// changing the router's active write scope.
func (router *Router) ListWorkspace(projectID string) []frameworkStorage.SessionMeta {
	var result []frameworkStorage.SessionMeta
	_ = router.withRepositoryAt(projectID, func(repository Repository, projectID string) error {
		var err error
		result, err = repository.List(context.Background(), projectID)
		return err
	})
	return result
}

func (router *Router) Delete(sessionID string) error {
	return router.DeleteWorkspace(workspaceForSession(router, sessionID), sessionID)
}

// DeleteWorkspace deletes a session from an explicit project scope without
// changing the router's active write scope.
func (router *Router) DeleteWorkspace(projectID, sessionID string) error {
	if err := router.withRepositoryAt(projectID, func(repository Repository, projectID string) error {
		return repository.Delete(context.Background(), Key{ProjectID: projectID, SessionID: sessionID})
	}); err != nil {
		return err
	}
	// 派生投影与会话同批回收：项目看板是"按会话派生"的投影（可删可重建），会话没了
	// 它的行就该退场（否则会在项目看板里留成"幽灵活"）。回收实现只有一处
	// （由组合根注入的回调）——这里只做绑定，且**只在真正删成
	// 之后**才做（失败不掩盖删除错误）。
	if router.projectBoardReclaim == nil {
		return nil
	}
	return router.projectBoardReclaim(sessionID)
}

// ConfigureProjectBoardReclaimer 在组合根注入会话删除后的投影回收回调。
func ConfigureProjectBoardReclaimer(router *Router, reclaim func(sessionID string) error) {
	if router == nil {
		return
	}
	router.mu.Lock()
	defer router.mu.Unlock()
	router.projectBoardReclaim = reclaim
}

func (router *Router) MessageCount(sessionID string) (int, error) {
	messages, err := router.Load(sessionID)
	return len(messages), err
}

func (router *Router) Close() error {
	router.mu.Lock()
	router.waitOpsIdleLocked()
	repository := router.repository
	router.repository = nil
	router.mu.Unlock()
	if repository == nil {
		return nil
	}
	// 正常关闭：先 flush 本进程写过的完整草稿段，再交还数据根（崩溃路径不走
	// 这里，由下次启动扫描接管）。失败只记日志，不阻断关闭。
	if jsonRepository, ok := repository.(*jsonRepository); ok && jsonRepository.layout != nil {
		flushPendingTails(jsonRepository.layout)
	}
	return repository.Close()
}

func (router *Router) withRepository(fn func(Repository, string) error) error {
	// projectID 是可变写作用域（SetWorkspace 在会话切换/回合重绑时改它），
	// 必须在锁内取快照：此前直接读字段与 SetWorkspace 的写构成数据竞争
	// （-race 在 headless teammate 冒烟里命中的正是这一格）。
	router.mu.RLock()
	projectID := router.projectID
	router.mu.RUnlock()
	repository, projectID, ok := router.acquireRepository(projectID)
	if !ok {
		return errors.New("session storage: repository is closed")
	}
	defer router.releaseRepository()
	return fn(repository, projectID)
}

func (router *Router) withRepositoryAt(projectID string, fn func(Repository, string) error) error {
	repository, resolvedProjectID, ok := router.acquireRepository(projectID)
	if !ok {
		return errors.New("session storage: repository is closed")
	}
	defer router.releaseRepository()
	return fn(repository, strings.TrimSpace(resolvedProjectID))
}

// withJSONRepositoryAt 是"仅 JSON 会话存储布局"运行期入口的统一包装（§2.13）：
// 在锁外执行对 jsonRepository 的操作，同时登记在途操作（activeOps），使
// Configure/Close 会等到该操作结束再关闭旧后端——此前这些入口只取锁快照
// repository 指针就放锁，可与存储切换/Close 在旧后端上重叠。
//
// 与 withRepositoryAt 的差异是**口径**，不能顺带改变：
//   - withRepositoryAt 只在 Router 已关闭时返回 error；
//   - 本函数对"非 JSON 布局"与"Router 已关闭"都返回 (false, nil)，调用方按
//     "该能力不可用 → 回退旧链路/降级"处理。
//
// 调用方确实依赖后一种口径（例：session_history.go 的 wire 装配把 err 当硬
// 失败、直接中断会话恢复，而 ok=false 才回退到旧装配），所以这里保留
// (false, nil)，而不是改走 withRepositoryAt 把关闭变成 error。
func (router *Router) withJSONRepositoryAt(projectID string, fn func(*jsonRepository, string) error) (bool, error) {
	repository, resolvedProjectID, ok := router.acquireRepository(projectID)
	if !ok {
		return false, nil
	}
	defer router.releaseRepository()
	jsonRepo, ok := repository.(*jsonRepository)
	if !ok {
		return false, nil
	}
	return true, fn(jsonRepo, resolvedProjectID)
}

// acquireRepository 短暂取锁获取当前 repository 并登记在途操作；数据操作在
// 锁外执行（跨会话并行），Configure/Close 会在活跃归零后再关闭旧后端。
func (router *Router) acquireRepository(projectID string) (Repository, string, bool) {
	router.mu.RLock()
	repository := router.repository
	projectID = strings.TrimSpace(projectID)
	if repository != nil {
		router.ensureOpsCond()
		router.opsMu.Lock()
		router.activeOps++
		router.opsMu.Unlock()
	}
	router.mu.RUnlock()
	return repository, projectID, repository != nil
}

func (router *Router) releaseRepository() {
	router.opsMu.Lock()
	router.activeOps--
	if router.activeOps == 0 {
		router.opsCond.Broadcast()
	}
	router.opsMu.Unlock()
}

func (router *Router) ensureOpsCond() {
	router.opsOnce.Do(func() {
		router.opsCond = sync.NewCond(&router.opsMu)
	})
}

// waitOpsIdleLocked 等待在途操作归零（调用方持 router.mu）。
func (router *Router) waitOpsIdleLocked() {
	router.ensureOpsCond()
	router.opsMu.Lock()
	for router.activeOps > 0 {
		router.opsCond.Wait()
	}
	router.opsMu.Unlock()
}

// Open 在给定的打开输入上装配唯一的存储形态（jsonl + json）。
// config 的类型住在会话域包（`storesession.Config`）：落点与参数口径只有一份。
func Open(_ context.Context, config storesession.Config) (Repository, error) {
	// 唯一形态：jsonl + json。没有后端分派，也没有退役枚举的错误分支。
	return newJSONRepositoryWithScope(config.Path, config.SessionStorage, config.WriteScope)
}

type jsonRepository struct {
	root     string
	settings storeroot.Settings
	mu       sync.RWMutex
	// v8 是 会话存储布局引擎（新建会话消息/模块 head；见 对应模块文件）。
	layout *storeEngine
	// attempts 是 会话共享的运行期尝试缓存（wire 最近 K 条装配）。
	attempts *attemptCache
}

func newJSONRepository(root string, settings storeroot.Settings) (*jsonRepository, error) {
	return newJSONRepositoryWithLayout(root, settings)
}

func (repository *jsonRepository) WriteAtomic(_ context.Context, key Key, messages []types.Message) error {
	return repository.WriteCommit(context.Background(), key, Commit{ProviderHistory: messages})
}

func (repository *jsonRepository) WriteCommit(_ context.Context, key Key, commit Commit) error {
	if err := key.Validate(); err != nil {
		return err
	}
	for _, result := range commit.ToolResults {
		if strings.TrimSpace(result.Ref) == "" {
			return errors.New("session storage: result ref is required")
		}
	}
	return repository.writeCommitLayout(key, commit)
}

// Read 只服务 v8 布局会话（D2/S12：旧 manifest 布局会话不再打开，读接口
// 一律返回 fs.ErrNotExist，由目录枚举在 List 层跳过并告警）。
func (repository *jsonRepository) Read(_ context.Context, key Key) ([]types.Message, error) {
	if err := key.Validate(); err != nil {
		return nil, err
	}
	if !repository.active(key) {
		return nil, fs.ErrNotExist
	}
	return repository.readAllLayoutMessages(key)
}

func (repository *jsonRepository) ReadRange(ctx context.Context, key Key, offset, limit int) ([]types.Message, int, error) {
	// limit <= 0 是"只取总数"语义（会话切换先探 total 再尾部窗口读）。
	if offset < 0 {
		return nil, 0, errors.New("session storage: invalid range")
	}
	if !repository.active(key) {
		return nil, 0, fs.ErrNotExist
	}
	return repository.readRangeLayout(key, offset, limit)
}

func (repository *jsonRepository) ReadEventTail(_ context.Context, key Key, tokenBudget, maxUnits int) ([]Event, error) {
	if err := key.Validate(); err != nil {
		return nil, err
	}
	if repository.active(key) {
		return repository.readEventTailLayout(key, tokenBudget, maxUnits)
	}
	// D2/S12：旧 manifest 布局会话不再打开。
	return nil, fs.ErrNotExist
}

func (repository *jsonRepository) ReadToolResult(_ context.Context, key Key, resultRef string) (ToolResult, error) {
	if err := key.Validate(); err != nil {
		return ToolResult{}, err
	}
	if strings.TrimSpace(resultRef) == "" {
		return ToolResult{}, errors.New("session storage: result ref is required")
	}
	if !repository.active(key) {
		return ToolResult{}, fs.ErrNotExist
	}
	if repository.active(key) {
		if refs, refsErr := repository.layout.readToolResultRefs(key); refsErr == nil && !containsValue(refs, resultRef) {
			return ToolResult{}, fs.ErrNotExist
		}
		data, err := repository.layout.artifacts.ReadToolResult(layoutScope(key), resultRef)
		if err != nil {
			return ToolResult{}, err
		}
		var result ToolResult
		if err := json.Unmarshal(data, &result); err != nil {
			return ToolResult{}, err
		}
		if result.Ref != resultRef {
			return ToolResult{}, errors.New("session storage: tool result reference mismatch")
		}
		return result, nil
	}
	return ToolResult{}, fs.ErrNotExist
}

func (repository *jsonRepository) ListToolResults(_ context.Context, key Key) ([]ToolResult, error) {
	if err := key.Validate(); err != nil {
		return nil, err
	}
	if !repository.active(key) {
		return nil, fs.ErrNotExist
	}
	if repository.active(key) {
		refs, refsErr := repository.layout.readToolResultRefs(key)
		var results []ToolResult
		if refsErr == nil {
			results = make([]ToolResult, 0, len(refs))
			for _, ref := range refs {
				data, readErr := repository.layout.artifacts.ReadToolResult(layoutScope(key), ref)
				if readErr != nil {
					return nil, readErr
				}
				var result ToolResult
				if err := json.Unmarshal(data, &result); err != nil {
					return nil, err
				}
				if result.Ref != ref {
					return nil, errors.New("session storage: tool result reference mismatch")
				}
				results = append(results, result)
			}
			return results, nil
		}
		if !errors.Is(refsErr, fs.ErrNotExist) {
			return nil, refsErr
		}
		// head 缺失 = 尚无已发布 refs（含首次提交的「文件已写、head 未发布」
		// 过渡现场）。禁止回退目录扫描：blob 文件先于 refs head 落盘，扫描
		// 会把一次 commit 的半对 ref 暴露成撕裂快照（T-FK torn）。发布点是
		// refs head 的原子替换，head 缺失时按空返回。
		return []ToolResult{}, nil
	}
	return nil, fs.ErrNotExist
}

func (repository *jsonRepository) CurrentGeneration(_ context.Context, key Key) (string, error) {
	if err := key.Validate(); err != nil {
		return "", err
	}
	if repository.active(key) {
		return repository.currentGenerationLayout(key)
	}
	// D2/S12：旧 manifest 布局会话不再打开。
	return "", fs.ErrNotExist
}

func (repository *jsonRepository) WriteState(_ context.Context, key Key, state []byte) error {
	if err := key.Validate(); err != nil {
		return err
	}
	// D9/S20：state.json 停写（dev 阶段丢字段已接受）。
	return nil
}

func (repository *jsonRepository) ReadState(_ context.Context, key Key) ([]byte, error) {
	if err := key.Validate(); err != nil {
		return nil, err
	}
	// D9/S20：state.json 停读。
	return nil, fs.ErrNotExist
}

func (repository *jsonRepository) WriteProjectRecord(_ context.Context, projectID string, record storeproject.ProjectRecord) error {
	if err := validateProjectID(projectID); err != nil {
		return err
	}
	repository.mu.Lock()
	defer repository.mu.Unlock()
	directory := repository.projectDir(projectID)
	if err := os.MkdirAll(directory, 0o700); err != nil {
		return err
	}
	data, err := json.Marshal(record)
	if err != nil {
		return fmt.Errorf("session storage: marshal project record: %w", err)
	}
	return storeroot.WriteAtomic(filepath.Join(directory, "project-record.json"), data, 0o600)
}

func (repository *jsonRepository) AppendFrameworkEvent(_ context.Context, key Key, entry EventLogEntry) error {
	if err := key.Validate(); err != nil {
		return err
	}
	repository.mu.Lock()
	defer repository.mu.Unlock()
	directory := repository.sessionDir(key)
	// 刻意**不写 guide.json 身份栏**：只有执行事实、没有 message 提交的目录
	// 不是"会话"——扫描器按 fail-closed 拒绝索引缺身份栏的目录（session_scan.go
	// 三条硬纪律），旧版迁移现场（宿主事件落在默认 project 分片、身份在绑定
	// project）也依赖这一口径（TestSessionScannerFallsBackToLegacyDefaultProjectEventLog）。
	// 这类目录的消费面是删除：hub 删除身份读法会回退到事件内容核身份
	// （boot/hubapp/hub_session_delete.go readStoredSessionID），孤儿可删、别家不碰。
	if err := os.MkdirAll(directory, 0o700); err != nil {
		return err
	}
	path := filepath.Join(directory, frameworkEventLogFile)
	if err := repository.prepareEventLogForAppendLocked(path, directory); err != nil {
		return err
	}
	line, err := json.Marshal(entry)
	if err != nil {
		return fmt.Errorf("session storage: marshal event log entry: %w", err)
	}
	return appendEventLogLine(path, line)
}

// prepareEventLogForAppendLocked 让事件库文件处于「可逐行追加」状态，是追加
// 路径上唯一可能读写全量内容的地方（且每个会话只发生一次）：
//
//   - 文件不存在：按旧口径迁移 v1 布局遗留的 events.json（含已 rollover 的
//     generation），旧执行事实不随布局升级丢失；
//   - 文件是升级前形态（整份 JSON 数组）：原子重写成逐行日志；
//   - 文件已是逐行日志：只截掉崩溃截断的半条尾记录（自愈），随后交给调用方
//     O(1) 追加。
//
// 判形态只看首字节、自愈只看尾部，**不读整份日志** —— 否则「追加也要读一遍
// 全库」会把 §2.9 要消掉的线性代价原样带回来。调用方必须持有
// jsonRepository.mu 写锁。
func (repository *jsonRepository) prepareEventLogForAppendLocked(path, directory string) error {
	first, size, tornCut, err := inspectEventLog(path)
	if err != nil {
		return err
	}
	if size < 0 { // 文件不存在：一次性迁移 v1 遗留的 events.json
		legacy, legacyErr := repository.legacyFrameworkEventEntriesLocked(directory)
		if legacyErr != nil {
			return legacyErr
		}
		if len(legacy) == 0 {
			return nil // 空库：留给追加路径的 O_CREATE 建文件
		}
		return writeEventLogLines(path, legacy)
	}
	if size == 0 {
		return nil
	}
	switch first {
	case '[': // 升级前形态（整份 JSON 数组）：一次性重写成逐行日志
		data, readErr := os.ReadFile(path)
		if readErr != nil {
			return readErr
		}
		entries, decodeErr := decodeLegacyEventLogArray(data)
		if decodeErr != nil {
			return decodeErr
		}
		return writeEventLogLines(path, entries)
	case '{': // 逐行日志
		if tornCut < 0 {
			return nil
		}
		return os.Truncate(path, tornCut)
	default:
		// 首字节既不是 '{' 也不是 '['（前导空白等手工文件）：退回整份判定，
		// 属罕见路径，不进入热路径代价。
		data, readErr := os.ReadFile(path)
		if readErr != nil {
			return readErr
		}
		if isLegacyEventLogArray(data) {
			entries, decodeErr := decodeLegacyEventLogArray(data)
			if decodeErr != nil {
				return decodeErr
			}
			return writeEventLogLines(path, entries)
		}
		if tornCut < 0 {
			return nil
		}
		return os.Truncate(path, tornCut)
	}
}

// writeEventLogLines 原子发布逐行日志（迁移路径专用：每会话只发生一次）。
func writeEventLogLines(path string, entries []EventLogEntry) error {
	lines, err := encodeEventLogLines(entries)
	if err != nil {
		return err
	}
	return storeroot.WriteAtomic(path, lines, 0o600)
}

// appendEventLogLine 以 O_APPEND 追加一行（一条事实 = 一行）：不读旧内容、
// 不重写整份文件，临界区长度与事件库体积解耦（锁面审计 §2.9）。写侧不做
// fsync，与 writeAtomic 同口径（进程崩溃不丢已写页，掉电丢未落盘页）。
func appendEventLogLine(path string, line []byte) error {
	file, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer file.Close()
	_, err = file.Write(append(line, '\n'))
	return err
}

// inspectEventLog 一次打开就拿到追加前要判断的三件事：形态（首字节）、体积、
// 崩溃截断位置（tornCut ≥ 0 表示需要截断；-1 表示完好）。
// size < 0 表示文件不存在。只读首字节与尾部分块，不读整份日志。
func inspectEventLog(path string) (first byte, size int64, tornCut int64, err error) {
	tornCut = -1
	file, err := os.Open(path)
	if errors.Is(err, fs.ErrNotExist) {
		return 0, -1, tornCut, nil
	}
	if err != nil {
		return 0, 0, tornCut, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return 0, 0, tornCut, err
	}
	size = info.Size()
	if size == 0 {
		return 0, size, tornCut, nil
	}
	head := make([]byte, 1)
	if _, err := file.ReadAt(head, 0); err != nil && !errors.Is(err, io.EOF) {
		return 0, size, tornCut, err
	}
	first = head[0]
	last := make([]byte, 1)
	if _, err := file.ReadAt(last, size-1); err != nil && !errors.Is(err, io.EOF) {
		return first, size, tornCut, err
	}
	if last[0] == '\n' {
		return first, size, tornCut, nil
	}
	tornCut, err = scanEventLogTailCut(file, size)
	return first, size, tornCut, err
}

// scanEventLogTailCut 从尾部向前按块找最后一条完整记录的末尾
// （0 = 整份文件都是半条记录）。
func scanEventLogTailCut(file *os.File, size int64) (int64, error) {
	buffer := make([]byte, eventLogTailChunk)
	for end := size; end > 0; {
		start := end - int64(len(buffer))
		if start < 0 {
			start = 0
		}
		chunk := buffer[:end-start]
		if _, err := file.ReadAt(chunk, start); err != nil && !errors.Is(err, io.EOF) {
			return -1, err
		}
		if index := bytes.LastIndexByte(chunk, '\n'); index >= 0 {
			return start + int64(index) + 1, nil
		}
		end = start
	}
	return 0, nil
}

// encodeEventLogLines 把事件序列编成逐行日志（每行一条 compact JSON + 换行）。
func encodeEventLogLines(entries []EventLogEntry) ([]byte, error) {
	var buffer bytes.Buffer
	for _, entry := range entries {
		line, err := json.Marshal(entry)
		if err != nil {
			return nil, fmt.Errorf("session storage: marshal event log: %w", err)
		}
		buffer.Write(line)
		buffer.WriteByte('\n')
	}
	return buffer.Bytes(), nil
}

// isLegacyEventLogArray 判定事件库是不是升级前的「整份 JSON 数组」形态。
func isLegacyEventLogArray(data []byte) bool {
	trimmed := bytes.TrimSpace(data)
	return len(trimmed) > 0 && trimmed[0] == '['
}

func decodeLegacyEventLogArray(data []byte) ([]EventLogEntry, error) {
	var entries []EventLogEntry
	if err := json.Unmarshal(data, &entries); err != nil {
		return nil, fmt.Errorf("session storage: decode event log: %w", err)
	}
	return entries, nil
}

// decodeEventLog 解事件库：逐行日志（现形态）与整份 JSON 数组（升级前形态）都认。
// 不以换行结束的尾行 = 崩溃截断的半条记录，读时丢弃（下一次追加会把它截掉），
// 已结束的行损坏仍显式报错。
func decodeEventLog(data []byte) ([]EventLogEntry, error) {
	if isLegacyEventLogArray(data) {
		return decodeLegacyEventLogArray(data)
	}
	lines := bytes.Split(data, []byte{'\n'})
	entries := make([]EventLogEntry, 0, len(lines))
	for index, raw := range lines {
		line := bytes.TrimSpace(raw)
		if len(line) == 0 {
			continue
		}
		var entry EventLogEntry
		if err := json.Unmarshal(line, &entry); err != nil {
			if index == len(lines)-1 && !bytes.HasSuffix(data, []byte{'\n'}) {
				break // 崩溃截断的半条尾记录
			}
			return nil, fmt.Errorf("session storage: decode event log: %w", err)
		}
		entries = append(entries, entry)
	}
	return entries, nil
}

// dedupeEventLogEntries 同 Seq 只留最后追加的那条（后写者胜），与旧「读整份 →
// mergeEventLogEntries」的幂等口径一致：调用方已按 Seq 升序排好，这里保持顺序。
func dedupeEventLogEntries(entries []EventLogEntry) []EventLogEntry {
	if len(entries) < 2 {
		return entries
	}
	kept := make([]EventLogEntry, 0, len(entries))
	seen := make(map[uint64]struct{}, len(entries))
	for index := len(entries) - 1; index >= 0; index-- {
		if _, ok := seen[entries[index].Seq]; ok {
			continue
		}
		seen[entries[index].Seq] = struct{}{}
		kept = append(kept, entries[index])
	}
	for left, right := 0, len(kept)-1; left < right; left, right = left+1, right-1 {
		kept[left], kept[right] = kept[right], kept[left]
	}
	return kept
}

func (repository *jsonRepository) ReadFrameworkEvents(_ context.Context, key Key) ([]EventLogEntry, error) {
	if err := key.Validate(); err != nil {
		return nil, err
	}
	repository.mu.RLock()
	defer repository.mu.RUnlock()
	directory := repository.sessionDir(key)
	path := filepath.Join(directory, frameworkEventLogFile)
	if _, err := os.Stat(path); err == nil {
		return repository.readEventLogLocked(path)
	} else if !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	// v1 回退：旧布局未迁移的会话按 generation 扫描读取。
	return repository.legacyFrameworkEventEntriesLocked(directory)
}

// legacyFrameworkEventEntriesLocked 扫描 v1 布局遗留的 events.json（所有
// generation 目录及 session 根目录），按 Seq 去重合并。调用方必须持有
// jsonRepository.mu（读锁或写锁）。
func (repository *jsonRepository) legacyFrameworkEventEntriesLocked(directory string) ([]EventLogEntry, error) {
	var merged []EventLogEntry
	entries, err := os.ReadDir(directory)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return []EventLogEntry{}, nil
		}
		return nil, err
	}
	for _, entry := range entries {
		if !entry.IsDir() || !strings.HasPrefix(entry.Name(), "generation-") {
			continue
		}
		legacy, readErr := repository.readEventLogLocked(filepath.Join(directory, entry.Name(), frameworkEventLegacyFile))
		if readErr != nil {
			return nil, readErr
		}
		merged = mergeEventLogEntries(merged, legacy)
	}
	legacy, err := repository.readEventLogLocked(filepath.Join(directory, frameworkEventLegacyFile))
	if err != nil {
		return nil, err
	}
	return mergeEventLogEntries(merged, legacy), nil
}

// mergeEventLogEntries 合并两个按 Seq 升序的事件库切片，同 Seq 保留先出现的
// 条目（幂等：迁移与追加的重复落库不会产生重复事实）。
func mergeEventLogEntries(primary, extra []EventLogEntry) []EventLogEntry {
	if len(extra) == 0 {
		return primary
	}
	if len(primary) == 0 {
		return append([]EventLogEntry(nil), extra...)
	}
	merged := make([]EventLogEntry, 0, len(primary)+len(extra))
	seen := make(map[uint64]struct{}, len(primary)+len(extra))
	appendUnique := func(entry EventLogEntry) {
		if _, ok := seen[entry.Seq]; ok {
			return
		}
		seen[entry.Seq] = struct{}{}
		merged = append(merged, entry)
	}
	index := 0
	for _, entry := range extra {
		for index < len(primary) && primary[index].Seq < entry.Seq {
			appendUnique(primary[index])
			index++
		}
		appendUnique(entry)
	}
	for ; index < len(primary); index++ {
		appendUnique(primary[index])
	}
	return merged
}

// readEventLogLocked 读取事件库（不存在 → 空库；损坏 → 显式错误），按 Seq
// 升序返回，同 Seq 只留最后追加的那条（幂等，与旧「读整份 → merge」口径一致）。
// 调用方必须持有 jsonRepository.mu（读锁或写锁）。
func (repository *jsonRepository) readEventLogLocked(path string) ([]EventLogEntry, error) {
	return readEventLogFile(path)
}

// readEventLogFile 是事件库读法的**唯一实现**（无锁、无 repository 依赖）：
// 供持锁读（readEventLogLocked）与冷启动扫描（store/session_scan.go）共用，
// 避免两处各写一份"什么算损坏"的判据而漂移。
func readEventLogFile(path string) ([]EventLogEntry, error) {
	entries, _, err := readEventLogFilePresent(path)
	return entries, err
}

// readEventLogFilePresent 与 readEventLogFile 同语义，额外回答"文件在不在"。
//
// 第三项存在的理由只有一个：冷启动扫描要按 `ReadFrameworkEvents` 的同一口径
// 决定是否回退到 v1 遗留 events.json —— 现布局文件存在时**不碰遗留文件**，
// 否则每个会话都多一次目录枚举（100 会话的启动代价里它占得出来）。
func readEventLogFilePresent(path string) ([]EventLogEntry, bool, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return []EventLogEntry{}, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	entries, err := decodeEventLog(data)
	if err != nil {
		return nil, true, err
	}
	sort.SliceStable(entries, func(i, j int) bool { return entries[i].Seq < entries[j].Seq })
	return dedupeEventLogEntries(entries), true, nil
}

func (repository *jsonRepository) ReadProjectRecord(_ context.Context, projectID string) (storeproject.ProjectRecord, error) {
	if err := validateProjectID(projectID); err != nil {
		return storeproject.ProjectRecord{}, err
	}
	repository.mu.RLock()
	defer repository.mu.RUnlock()
	data, err := os.ReadFile(filepath.Join(repository.projectDir(projectID), "project-record.json"))
	if err != nil {
		return storeproject.ProjectRecord{}, err
	}
	var record storeproject.ProjectRecord
	if err := json.Unmarshal(data, &record); err != nil {
		return storeproject.ProjectRecord{}, err
	}
	return record, nil
}

func (repository *jsonRepository) List(_ context.Context, projectID string) ([]frameworkStorage.SessionMeta, error) {
	entries, err := os.ReadDir(repository.projectDir(projectID))
	if os.IsNotExist(err) {
		return []frameworkStorage.SessionMeta{}, nil
	}
	if err != nil {
		return nil, err
	}
	result := make([]frameworkStorage.SessionMeta, 0, len(entries))
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		directory := filepath.Join(repository.projectDir(projectID), entry.Name())
		if meta, ok := readMetaFromDir(directory); ok {
			result = append(result, meta)
			continue
		}
		// D2/S12：只有 manifest.json 的旧布局目录不再打开——跳过（内容保留
		// 在磁盘上，由用户/运维处置），避免把旧会话当成 v8 会话载入。
	}
	sort.Slice(result, func(i, j int) bool { return result[i].UpdatedAt.After(result[j].UpdatedAt) })
	return result, nil
}

func (repository *jsonRepository) Delete(_ context.Context, key Key) error {
	if err := key.Validate(); err != nil {
		return err
	}
	// 会话删除是跨会话破坏性操作（D11）：只有 hub 能做。sessiond 删别人的会话
	// 必须在这里显式拒绝——静默成功比失败更坏。
	if err := guardWriteScope(repository.layout, key, "删除"); err != nil {
		return err
	}
	repository.mu.Lock()
	defer repository.mu.Unlock()
	if err := storeroot.RemoveAllWithBackoff(repository.sessionDir(key)); err != nil {
		return err
	}
	// 派生投影的回收**不在这里**：项目看板的落点是项目目录（`<项目根>/.seelex/board`），
	// 而存储层不认识"工作区 → 项目根"这条外部事实。回收挂在 Router.DeleteWorkspace
	// （见 project_board.go 的 ReclaimProjectBoard + SetProjectBoardRootFor）。
	return nil
}

func (repository *jsonRepository) Ping(context.Context) error { return nil }
func (repository *jsonRepository) Close() error {
	storeroot.ReleaseDataRootLock(repository.root)
	return nil
}

func (repository *jsonRepository) writeToolResultLocked(key Key, result ToolResult) error {
	if strings.TrimSpace(result.Ref) == "" {
		return errors.New("session storage: result ref is required")
	}
	data, err := json.Marshal(result)
	if err != nil {
		return err
	}
	return repository.layout.artifacts.WriteToolResult(layoutScope(key), result.Ref, data)
}

func (repository *jsonRepository) projectDir(projectID string) string {
	return filepath.Join(repository.root, "project-"+storeroot.Hash(projectID))
}

// sessionDir 是会话目录的唯一解析点：委托 layout.SessionRoot（含 Dot 对话保留 ProjectID
// 的 dots_message 分支），不在这里再写第二份路径公式。
func (repository *jsonRepository) sessionDir(key Key) string {
	return repository.layout.sessionRoot(key)
}
func (repository *jsonRepository) toolResultPath(key Key, resultRef string) string {
	// S13：结果记录与超大输出同走 big_tool_result 单通道（独立后缀，避开
	// blob GC 的 .jsonl 枚举；旧 tool-results/ 目录不再产生）。
	return repository.layout.artifacts.ToolResultPath(layoutScope(key), resultRef)
}

func eventTokenCount(events []Event) int {
	total := 0
	for _, event := range events {
		total += event.TokenCount
	}
	return total
}

// selectEventTailWindow 选取尾窗，并回报尾窗的起始单元下标。
//
// startUnit 是返回事件所属第一个单元在 CompleteEventUnits(events) 中的下标；
// 未选中任何单元时等于单元总数（即尾窗为空，全部单元都在窗口之前）。调用方
// 据此就能在**同一个计数空间**里确定"窗口之前"的区间，不必再把两个事件列表
// 各自切单元后相减——那会因切分边界不一致而轻微错位。
func selectEventTailWindow(events []Event, tokenBudget, maxUnits int) (tail []Event, startUnit int) {
	units := CompleteEventUnits(events)
	if tokenBudget <= 0 || maxUnits <= 0 {
		return []Event{}, len(units)
	}
	capacity := maxUnits
	if capacity > len(units) {
		capacity = len(units) // MaxInt 全量读等大上限不得触发 makeslice panic
	}
	selected := make([][]Event, 0, capacity)
	tokens := 0
	for index := len(units) - 1; index >= 0 && len(selected) < maxUnits; index-- {
		unitTokens := eventTokenCount(units[index])
		if tokens+unitTokens > tokenBudget {
			break
		}
		selected = append(selected, units[index])
		tokens += unitTokens
	}
	result := make([]Event, 0)
	for index := len(selected) - 1; index >= 0; index-- {
		result = append(result, selected[index]...)
	}
	return result, len(units) - len(selected)
}

func selectEventTail(events []Event, tokenBudget, maxUnits int) []Event {
	tail, _ := selectEventTailWindow(events, tokenBudget, maxUnits)
	return tail
}

// CompleteEventUnits is the store compatibility entry backed by the single
// protocol implementation.
func CompleteEventUnits(events []Event) [][]Event {
	return protocol.CompleteEventUnits(events)
}

func appendUnique(values []string, value string) []string {
	if containsValue(values, value) {
		return values
	}
	return append(values, value)
}
func containsValue(values []string, value string) bool {
	for _, candidate := range values {
		if candidate == value {
			return true
		}
	}
	return false
}
