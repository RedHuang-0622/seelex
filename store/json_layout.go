// jsonRepository 的 会话存储布局分派与适配（json_layout.go）。
//
// 布局判定（my_design §7）：
//   - 目录内存在 metadata/guide.json = 新布局；
//   - 只含 manifest.json 的旧布局目录（rollout/manifest/generation/
//     transcript）**彻底退役（D2/S12）**：读路径不再判定、不再打开，
//     目录枚举跳过（内容保留在磁盘）；都不存在 → 首次写按 v8 创建。
//
// 公开 Repository/Router 方法签名不变：会话在方法内部转接到 storeEngine
// 引擎（message 事件行 + 模块 head）。
package store

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	frameworkStorage "github.com/RedHuang-0622/Seele/seelectx/storage"
	"github.com/RedHuang-0622/Seele/types"
	storecontext "github.com/RedHuang-0622/seelex/store/context"
	storeroot "github.com/RedHuang-0622/seelex/store/root"
	storesession "github.com/RedHuang-0622/seelex/store/session"
)

func newJSONRepositoryWithLayout(root string, settings storeroot.Settings) (*jsonRepository, error) {
	return newJSONRepositoryWithScope(root, settings, nil)
}

// newJSONRepositoryWithScope 是带写权边界（D11）的打开路径：scope 非 nil 时，
// 这次打开出来的引擎只许写 scope.SessionID 那一个会话（见 writescope.go）。
func newJSONRepositoryWithScope(root string, settings storeroot.Settings, scope *storesession.WriteScope) (*jsonRepository, error) {
	if err := os.MkdirAll(root, 0o700); err != nil {
		return nil, fmt.Errorf("session storage: create JSON root: %w", err)
	}
	resolved := storeroot.ResolveSettings(settings)
	// §9 数据根独占锁：单数据根 = 单进程写者（同一进程内按引用计数共享；
	// 跨进程被占用/陈旧按 D11 立即报错，不等待、不接管）。
	if err := storeroot.AcquireDataRootLock(root, resolved); err != nil {
		return nil, err
	}
	repository := &jsonRepository{
		root: filepath.Clean(root), settings: resolved,
	}
	repository.layout = newStoreEngine(root, resolved)
	repository.layout.scope = scope
	repository.attempts = NewAttemptCache(resolved.RetryCacheMaxItems, resolved.RetryCacheMaxChars)
	// 启动扫描（单实例点）：上一个写者若崩在「草稿已 append、head 未发布」，
	// 完整段在此发布、半截段显式丢弃（见 store/pending_tail_startup.go）。
	// 活租约会话跳过；旧 head（无 pending 标记）不碰。
	reconcilePendingTails(repository.layout)
	return repository, nil
}

func (repository *jsonRepository) active(key Key) bool {
	return isLayoutSessionDir(repository.sessionDir(key))
}

// ---------- 写路径 ----------

// writeCommitLayout 是 WriteCommit 的 分支：
//   - commit.ToolResults → big_tool_result 单通道（S13/D9：旧 tool-results/
//     metadata/toolresult.json 链路退役）。写序 = 结果文件 → 可重建 refs
//     索引（metadata-index/toolresult.json）→ message 事件行，保证任何可见
//     行引用的结果与索引都已落盘；
//   - commit.Events → message 事件行（append-only 正文事实源，增量去重）；
//   - commit.ProviderHistory 随 history.json 一起退役（D9/S11）：v8 布局里
//     message 事件行是唯一正文事实源，整段替换式 provider 历史不再落盘
//     （append-only 行不允许整段替换；dev 阶段丢字段已接受，生产写路径
//     以 Events 为准）；
//   - state 沿用原通道文件（同会话目录）。
func (repository *jsonRepository) writeCommitLayout(key Key, commit Commit) error {
	if err := writeArtifactPhase(repository, key, commit.ToolResults); err != nil {
		return err
	}
	if err := writeMessagePhase(repository, key, commit.Events); err != nil {
		return err
	}
	return writeCompactionPhase(repository, key, commit.CompactionRecords)
}

// toolResultHead 是 metadata-index/toolresult.json payload（可重建派生索引，
// §2.0 规则 5：refs 清单可从 big_tool_result 目录重扫重建；不属 metadata
// 白名单，也不是 blob 内容的发布点）。
type toolResultHead struct {
	SessionID string   `json:"session_id"`
	Refs      []string `json:"refs,omitempty"`
}

// publishToolResultRefs 在全部结果文件写完后原子发布 refs 索引（S13：不再
// 写 metadata/toolresult.json 模块 head，也不再使用随机 commit_id）。
func (store *storeEngine) publishToolResultRefs(key Key, refs []string) error {
	toolRefsLock := store.layout.Lock(layoutScope(key), moduleToolRefs)
	toolRefsLock.Lock()
	defer toolRefsLock.Unlock()
	head := toolResultHead{SessionID: key.SessionID, Refs: refs}
	data, err := json.MarshalIndent(head, "", "  ")
	if err != nil {
		return err
	}
	path := filepath.Join(store.sessionRoot(key), "metadata-index", "toolresult.json")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	return storeroot.WriteAtomic(path, data, 0o600)
}

// readToolResultRefs 读取 refs 索引（缺失 = nil + fs.ErrNotExist；索引丢失时
// 由下一次带结果的提交重建，读侧不目录扫描以免撕裂）。
func (store *storeEngine) readToolResultRefs(key Key) ([]string, error) {
	data, err := os.ReadFile(filepath.Join(store.sessionRoot(key), "metadata-index", "toolresult.json"))
	if err != nil {
		return nil, err
	}
	var head toolResultHead
	if err := json.Unmarshal(data, &head); err != nil {
		return nil, err
	}
	return head.Refs, nil
}

// checkpointContent 是 metadata/checkpoint.json 的 payload（§2.5.5/S24：
// 引擎续跑快照整份替换，latest-wins）。
type checkpointContent = storecontext.CheckpointContent

// systemPromptSnapshot 是 metadata/system.json 的 payload（§2.1/S19：会话
// 初始化时写入当次生效 prompt + 来源版本，之后只读；fork 子会话自包含）。
type systemPromptSnapshot = storecontext.SystemPromptSnapshot

func (repository *jsonRepository) writeCheckpointLayout(key Key, payload []byte) error {
	return repository.layout.commitContentModule(key, moduleCheckpoint,
		checkpointContent{SessionID: key.SessionID, Payload: payload})
}

func (repository *jsonRepository) readCheckpointLayout(key Key) ([]byte, error) {
	content, err := readModuleHeadPayload[checkpointContent](repository.layout, key, moduleCheckpoint)
	if err != nil {
		return nil, err
	}
	if len(content.Payload) == 0 {
		return nil, fs.ErrNotExist
	}
	return content.Payload, nil
}

func (repository *jsonRepository) writeSystemPromptLayout(key Key, snapshot systemPromptSnapshot) error {
	return repository.layout.commitContentModule(key, moduleSystem, snapshot)
}

func (repository *jsonRepository) readSystemPromptLayout(key Key) (systemPromptSnapshot, error) {
	return readModuleHeadPayload[systemPromptSnapshot](repository.layout, key, moduleSystem)
}

// appendGoalAuditLayout 把 goal 审计条目写进 EVENT 通道（S19：GoalAudit 权威
// 在 EVENT goal.*，payload = 条目本体；Seq 由读取顺序派生）。
func (repository *jsonRepository) appendGoalAuditLayout(key Key, entry GoalAuditEntry) error {
	entry.Seq = 0
	payload, err := json.Marshal(entry)
	if err != nil {
		return err
	}
	commitID := "goal-audit-" + storeroot.Hash(string(payload))
	_, err = repository.layout.structuralEventCommit(key, commitID, []structuralEvent{{
		Kind:     structuralEventKind(entry.Kind),
		CommitID: commitID,
		Payload:  payload,
	}})
	return err
}

// readGoalAuditLayout 读取 EVENT 通道中的 goal.* 审计条目。
func (repository *jsonRepository) readGoalAuditLayout(key Key) ([]GoalAuditEntry, error) {
	events, err := repository.layout.readEvents(key, 0, 0)
	if err != nil {
		return nil, err
	}
	out := make([]GoalAuditEntry, 0, len(events))
	for _, event := range events {
		if !strings.HasPrefix(string(event.Kind), "goal.") {
			continue
		}
		var entry GoalAuditEntry
		if len(event.Payload) > 0 {
			if err := json.Unmarshal(event.Payload, &entry); err != nil {
				return nil, err
			}
		}
		if entry.Kind == "" {
			entry.Kind = string(event.Kind)
		}
		entry.Seq = uint64(len(out) + 1)
		out = append(out, entry)
	}
	return out, nil
}

// sessionMeta 返回该会话的枚举 meta（message head.Meta；S20 会话枚举面）。
func (repository *jsonRepository) sessionMeta(key Key) (frameworkStorage.SessionMeta, bool) {
	return readMetaFromDir(repository.sessionDir(key))
}

// hasDraft 报告会话是否存在未发送草稿（§2.5.4 草稿行判据，S20）。
func (repository *jsonRepository) hasDraft(key Key) bool {
	_, err := os.Stat(repository.layout.lifecycleDraftPath(key))
	return err == nil
}

// writeSessionDisplayMetaLayout / readSessionDisplayMetaLayout 是项目级会话
// 展示元数据（置顶/别名/排序位，S20：不再借用 state 通道）。
func (repository *jsonRepository) writeSessionDisplayMetaLayout(projectID string, payload []byte) error {
	directory := repository.projectDir(projectID)
	if err := os.MkdirAll(directory, 0o700); err != nil {
		return err
	}
	return storeroot.WriteAtomic(filepath.Join(directory, "session-meta.json"), payload, 0o600)
}

func (repository *jsonRepository) readSessionDisplayMetaLayout(projectID string) ([]byte, error) {
	return os.ReadFile(filepath.Join(repository.projectDir(projectID), "session-meta.json"))
}

// ---------- 运行期装配 API（R2 / compact / retention / lifecycle） ----------

// assembleWireWorkspace 对 会话执行 wire 装配（frame 摘要 + tail + 最近 K
// 条尝试）；非 会话存储布局返回 ok=false（上层回退旧装配）。装配阈值由 §5.2
// 配置解析为软阈值（applyWireBudget），不再硬编码单一预算。
func (repository *jsonRepository) assembleWireWorkspace(key Key, budget, k int) ([]types.Message, bool, error) {
	if err := key.Validate(); err != nil {
		return nil, false, err
	}
	params := applyWireBudget(repository.settings, wireParams{Budget: budget, K: k})
	if repository.active(key) {
		result, err := repository.layout.assembleWire(key, repository.attempts, params)
		if err != nil {
			return nil, false, err
		}
		return wireToTypesMessages(result.Messages), true, nil
	}
	// D2/S12：旧 manifest 布局会话不再打开。
	return nil, false, fs.ErrNotExist
}

// wireToTypesMessages 把 R2 wire 消息映射为 provider types.Message。
func wireToTypesMessages(wire []wireMessage) []types.Message {
	messages := make([]types.Message, 0, len(wire))
	for _, message := range wire {
		out := types.Message{Role: message.Role, Content: strPtrOrNil(message.Content)}
		for _, call := range message.ToolCalls {
			out.ToolCalls = append(out.ToolCalls, types.ToolCall{
				ID: call.ID, Type: "function", Function: types.ToolCallFunction{Name: call.Name, Arguments: call.Arguments},
			})
		}
		out.ToolCallID = message.ToolCallID
		out.Name = message.Name
		messages = append(messages, out)
	}
	return messages
}

// commitCompactFrameWorkspace 把运行期 compact 帧桥接进 compact 通道
// （frame 摘要进入 wire 装配；非 v8 或无法解析 seq 坐标时返回 ok=false）。
func (repository *jsonRepository) commitCompactFrameWorkspace(key Key, frame CompactFrame) (bool, error) {
	if err := key.Validate(); err != nil {
		return false, err
	}
	if !repository.active(key) {
		return false, nil
	}
	fromSeq, toSeq, ok := repository.resolveCompactRange(key, frame)
	if !ok {
		return false, nil
	}
	record := compactFrameRecord{
		FrameID:        frame.SegmentID,
		PrevID:         frame.PrevSegmentID,
		MessageFrom:    frame.MessageFrom,
		MessageTo:      frame.MessageTo,
		MessageFromSeq: fromSeq,
		MessageToSeq:   toSeq,
		Summary:        frame.Summary,
		BoundaryStatus: CompactBoundaryComplete,
		CompressedAt:   frame.CompressedAt,
	}
	if record.CompressedAt.IsZero() {
		record.CompressedAt = time.Now().UTC()
	}
	if _, err := repository.layout.compactCommit(key, record); err != nil {
		return false, err
	}
	return true, nil
}

// resolveCompactRange 把 ChatQueue 单元索引 [frame.From, frame.To] 映射为
// message 事件行 seq（EventFrom/EventTo 已给定时直接使用）。
func (repository *jsonRepository) resolveCompactRange(key Key, frame CompactFrame) (uint64, uint64, bool) {
	if frame.EventFrom > 0 && frame.EventTo > 0 && frame.EventFrom <= frame.EventTo {
		return frame.EventFrom, frame.EventTo, true
	}
	rows, err := repository.layout.readAllRows(key)
	if err != nil {
		return 0, 0, false
	}
	// provider 可见消息顺序（完整协议单元行序）与 ChatQueue 单元索引对齐。
	units := CompleteEventUnits(rows)
	var visible []Event
	for _, unit := range units {
		visible = append(visible, unit...)
	}
	if frame.From < 0 || frame.To < frame.From || frame.To >= len(visible) {
		return 0, 0, false
	}
	return visible[frame.From].Seq, visible[frame.To].Seq, true
}

// retentionAdvisoryWorkspace 返回 会话 retention 水位建议（compact 帧数
// vs 阈值、原始字节 vs 告警线；mode=manual 默认不自动删）。
func (repository *jsonRepository) retentionAdvisoryWorkspace(key Key) (RetentionAdvisory, error) {
	advisory := RetentionAdvisory{Layout: "legacy"}
	if !repository.active(key) {
		return advisory, nil
	}
	advisory.Layout = "session"
	compactHead, err := repository.layout.readCompactHead(key)
	if err != nil {
		return advisory, err
	}
	retention, err := repository.layout.readRetentionHead(key)
	if err != nil {
		return advisory, err
	}
	// 必须走**无锁入口**：本路径不持任何模块锁（唯一持有的是调用方的 router.mu，
	// 与存储模块锁无关）。readMessageHeadLocked 的先决条件是"调用方持 messageMu"，
	// 在这里调用即锁前提违例——head 损坏时会走 repairModuleHeadLocked，在零模块锁
	// 下发布 metadata/message.json（module_heads.go 的 D2 反例：无锁发布可与并发
	// writer 交错，把 head 回退到更早的 LastSeq，下一次提交的 reapUnpublishedLocked
	// 会按 head 截断尾分片 → 已提交行被物理删除）。
	// 无锁入口的语义是 TryLock + 有界失败：拿不到锁（正有 writer 在提交）就原样上报，
	// 绝不抢锁、绝不发布；锁释放后下一次读自愈。2026-09-29 锁面审计 §2.1。
	messageHead, err := repository.layout.readMessageHead(key)
	if err != nil {
		return advisory, err
	}
	advisory.FrameCount = compactHead.FrameCount
	advisory.Threshold = retention.CompactThreshold
	advisory.RawBytes = rawBytesEstimate(messageHead, retention.RawBytesAlert)
	advisory.AlertBytes = retention.RawBytesAlert
	advisory.Mode = retention.Mode
	advisory.Eligible = compactHead.FrameCount >= retention.CompactThreshold || advisory.RawBytes >= retention.RawBytesAlert
	return advisory, nil
}

func rawBytesEstimate(head messageHead, alert uint64) uint64 {
	if alert == 0 {
		return 0
	}
	// 以行数 * 平均 1KB 粗估；精确字节由 verify/巡检提供（M5）。
	return head.TotalRows * 1024
}

// lruDeleteWorkspace 用户确认后的 LRU 前缀删除（会话）。
func (repository *jsonRepository) lruDeleteWorkspace(key Key, upToSeq uint64, confirmed bool) (bool, error) {
	if !repository.active(key) {
		return false, nil
	}
	if _, err := repository.layout.lRUDelete(key, upToSeq, confirmed); err != nil {
		return false, err
	}
	return true, nil
}

// lifecycleRecoverWorkspace 重启恢复 lifecycle 队列（发送未确认项回
// queued；message 已发布项出队）。返回恢复条数。
func (repository *jsonRepository) lifecycleRecoverWorkspace(key Key) (int, bool, error) {
	if !repository.active(key) {
		return 0, false, nil
	}
	resent, err := repository.layout.queueRecover(key)
	if err != nil {
		return 0, true, err
	}
	return len(resent), true, nil
}

// messagesToEventRows 把 provider history（无事件通道的兼容写）转成事件行。
func messagesToEventRows(messages []types.Message) []Event {
	rows := make([]Event, 0, len(messages))
	for _, message := range messages {
		row := Event{
			Role:             message.Role,
			ReasoningContent: message.ReasoningContent,
			Content:          strOrEmpty(message.Content),
			ToolCallID:       message.ToolCallID,
			Name:             message.Name,
			CreatedAt:        time.Now().UTC(),
		}
		for _, call := range message.ToolCalls {
			row.ToolCalls = append(row.ToolCalls, EventToolCall{
				ID: call.ID, Name: call.Function.Name, Arguments: call.Function.Arguments,
			})
		}
		row.Kind = EventKindOf(row)
		rows = append(rows, row)
	}
	return rows
}

func strOrEmpty(value *string) string {
	if value == nil {
		return ""
	}
	return *value
}

// ---------- 读路径 ----------

// rowsToProviderMessages 只把完整协议单元行映射为 provider messages
// （孤儿 tool/internal/context 等不构成单元的行不进 provider 上下文，
// 与 legacy ReadEventTail 语义一致）。
func rowsToProviderMessages(rows []Event) []types.Message {
	units := CompleteEventUnits(rows)
	flat := make([]Event, 0, len(rows))
	for _, unit := range units {
		flat = append(flat, unit...)
	}
	return eventsToMessages(flat)
}

// readAllLayoutMessages 全量读由 message 事件行派生（S11：history.json
// provider 缓存已退役；Read 的 layout 分支不再"缓存优先"）。
func (repository *jsonRepository) readAllLayoutMessages(key Key) ([]types.Message, error) {
	if !repository.layout.sessionExists(key) {
		return nil, fs.ErrNotExist
	}
	rows, err := repository.layout.readAllRows(key)
	if err != nil {
		return nil, err
	}
	return rowsToProviderMessages(rows), nil
}

func (repository *jsonRepository) readRangeLayout(key Key, offset, limit int) ([]types.Message, int, error) {
	return readLayoutMessageRange(repository.layout, key, offset, limit)
}

// readLayoutMessageRange 按 [offset, offset+limit) 直接从分片摘要与目标分片
// 投影 provider 消息，避免 total-only 与尾部窗口读复制并转换整条历史。
// 跨分片未闭合工具链或非常规分片序时退回全量解码，保证与 rowsToProviderMessages
// 逐条等价。
func readLayoutMessageRange(store *storeEngine, key Key, offset, limit int) ([]types.Message, int, error) {
	if offset < 0 {
		return nil, 0, errors.New("session storage: invalid range")
	}
	headFile, err := store.readModuleHeadFile(key, moduleMessage)
	if errors.Is(err, fs.ErrNotExist) {
		if !store.sessionExists(key) {
			return nil, 0, fs.ErrNotExist
		}
		if offset > 0 {
			return nil, 0, errors.New("session storage: range offset exceeds history")
		}
		return nil, 0, nil
	}
	if err != nil {
		return nil, 0, err
	}
	head, err := decodeHeadPayload[messageHead](headFile)
	if err != nil {
		return nil, 0, err
	}
	if hook := publishedReadHook; hook != nil {
		hook()
	}
	messages, total, err := decodePublishedMessageRange(store, key, head, offset, limit)
	if err == nil {
		return messages, total, nil
	}
	fresh, headErr := store.readMessageHead(key)
	if headErr != nil || samePublishedHead(head, fresh) {
		return nil, total, err
	}
	return decodePublishedMessageRange(store, key, fresh, offset, limit)
}

func decodePublishedMessageRange(store *storeEngine, key Key, head messageHead, offset, limit int) ([]types.Message, int, error) {
	if head.LastSeq == 0 || len(head.Shards) == 0 {
		if offset > 0 {
			return nil, 0, errors.New("session storage: range offset exceeds history")
		}
		return nil, 0, nil
	}
	// 检查分片是否严格有序且完全落入 head.LastSeq 内；否则走全量保底。
	orderedShards := true
	for i, shard := range head.Shards {
		if shard.FromSeq > shard.ToSeq || shard.ToSeq > head.LastSeq {
			orderedShards = false
			break
		}
		if i > 0 && shard.FromSeq <= head.Shards[i-1].ToSeq {
			orderedShards = false
			break
		}
	}
	if !orderedShards {
		return decodePublishedMessageRangeFallback(store, key, head, offset, limit)
	}

	dir := store.messageDir(key)
	n := len(head.Shards)
	var stackStarts [32]int
	var stackCounts [32]int
	var stackRows [32][]Event
	var stackSummaries [32]storesession.ShardProviderSummary
	shardStarts := stackStarts[:0]
	shardCounts := stackCounts[:0]
	shardRows := stackRows[:0]
	shardSummaries := stackSummaries[:0]
	if n > len(stackStarts) {
		shardStarts = make([]int, 0, n)
		shardCounts = make([]int, 0, n)
		shardRows = make([][]Event, 0, n)
		shardSummaries = make([]storesession.ShardProviderSummary, 0, n)
	}

	total := 0
	prevEndsWithOpenTool := false
	for _, shard := range head.Shards {
		rows, summary, err := readPublishedShardWithSummary(store.shardCache, dir, shard)
		if err != nil {
			return nil, 0, err
		}
		if !summary.Ordered || (len(rows) > 0 && rows[len(rows)-1].Seq > head.LastSeq) {
			return decodePublishedMessageRangeFallback(store, key, head, offset, limit)
		}
		if prevEndsWithOpenTool && summary.StartsWithTool {
			return decodePublishedMessageRangeFallback(store, key, head, offset, limit)
		}
		shardStarts = append(shardStarts, total)
		shardCounts = append(shardCounts, summary.ProviderCount)
		shardRows = append(shardRows, rows)
		shardSummaries = append(shardSummaries, summary)
		total += summary.ProviderCount
		prevEndsWithOpenTool = summary.EndsWithOpenTool
	}

	if offset > total {
		return nil, total, errors.New("session storage: range offset exceeds history")
	}
	if limit <= 0 {
		return nil, total, nil
	}
	end := offset + limit
	if end > total {
		end = total
	}
	if offset == end {
		return nil, total, nil
	}

	want := end - offset
	messages := make([]types.Message, 0, want)
	contents := make([]string, want)
	contentIdx := 0
	for i := 0; i < n; i++ {
		shardStart := shardStarts[i]
		shardCount := shardCounts[i]
		shardEnd := shardStart + shardCount
		if shardEnd <= offset {
			continue
		}
		if shardStart >= end {
			break
		}
		localFrom := offset - shardStart
		if localFrom < 0 {
			localFrom = 0
		}
		localTo := end - shardStart
		if localTo > shardCount {
			localTo = shardCount
		}
		rows := shardRows[i]
		if shardSummaries[i].AllIncluded {
			for j := localFrom; j < localTo; j++ {
				messages = append(messages, eventToMessage(rows[j], &contents[contentIdx]))
				contentIdx++
			}
			continue
		}
		seen := 0
		storesession.VisitShardProviderRows(rows, func(event Event) bool {
			if seen >= localTo {
				return false
			}
			if seen >= localFrom {
				messages = append(messages, eventToMessage(event, &contents[contentIdx]))
				contentIdx++
			}
			seen++
			return true
		})
	}
	return messages, total, nil
}

func decodePublishedMessageRangeFallback(store *storeEngine, key Key, head messageHead, offset, limit int) ([]types.Message, int, error) {
	rows, err := store.decodePublishedRows(key, head, 0, 0)
	if err != nil {
		return nil, 0, err
	}
	messages := rowsToProviderMessages(rows)
	total := len(messages)
	if offset > total {
		return nil, total, errors.New("session storage: range offset exceeds history")
	}
	if limit <= 0 {
		return nil, total, nil
	}
	end := offset + limit
	if end > total {
		end = total
	}
	return append([]types.Message(nil), messages[offset:end]...), total, nil
}

func (repository *jsonRepository) readEventTailLayout(key Key, tokenBudget, maxUnits int) ([]Event, error) {
	rows, err := repository.layout.readTailRowsForSelection(key, tokenBudget, maxUnits)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return []Event{}, nil
		}
		return nil, err
	}
	// §5.1 / D13 / S17b：公开读接口原样回传行（commit_id /
	// wire_material / in_out_json 是幂等与装配凭据，不得擦除）。
	return selectEventTail(rows, tokenBudget, maxUnits), nil
}

func (repository *jsonRepository) currentGenerationLayout(key Key) (string, error) {
	headFile, err := repository.layout.readModuleHeadFile(key, moduleMessage)
	if errors.Is(err, fs.ErrNotExist) {
		return "", fs.ErrNotExist
	}
	if err != nil {
		return "", err
	}
	if headFile.CommitID == "" {
		return "layout-0", nil
	}
	return "layout-" + headFile.CommitID, nil
}

// readMetaFromDir 读取 会话目录枚举 meta（message head.Meta；显式目录
// 路径，不经过 hash 回算）。
func readMetaFromDir(sessionRoot string) (frameworkStorage.SessionMeta, bool) {
	headPath := filepath.Join(sessionRoot, "metadata", "message.json")
	// 目录枚举天然无锁：并发发布（rename）期间必须仍能读到头，否则会话在列表里
	// 静默消失（readSharedFile 带 FILE_SHARE_DELETE）。
	data, err := storeroot.ReadSharedFile(headPath)
	if err != nil {
		return frameworkStorage.SessionMeta{}, false
	}
	var envelope moduleHeadFile
	if json.Unmarshal(data, &envelope) != nil {
		return frameworkStorage.SessionMeta{}, false
	}
	head, err := decodeHeadPayload[messageHead](envelope)
	if err != nil {
		return frameworkStorage.SessionMeta{}, false
	}
	meta := head.Meta
	if meta.SessionID == "" {
		meta.SessionID = head.SessionID
	}
	if meta.UpdatedAt.IsZero() {
		meta.UpdatedAt = envelope.UpdatedAt
	}
	return meta, true
}

// listMeta 返回项目内 会话的枚举 meta。
func (repository *jsonRepository) listMeta(projectID string) []frameworkStorage.SessionMeta {
	entries, err := os.ReadDir(repository.projectDir(projectID))
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return nil
	}
	var result []frameworkStorage.SessionMeta
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		if meta, ok := readMetaFromDir(filepath.Join(repository.projectDir(projectID), entry.Name())); ok {
			result = append(result, meta)
		}
	}
	sort.Slice(result, func(i, j int) bool { return result[i].UpdatedAt.After(result[j].UpdatedAt) })
	return result
}
