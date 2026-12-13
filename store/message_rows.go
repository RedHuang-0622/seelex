// message 事件行存储（M1）。
//
// 事实模型（my_design §4）：
//   - message 条目 = 事件行（一行 = 一个事件行键 message_id + 会话内单调
//     seq）；分片按事件行数（默认 100 行/片）；
//   - message 区间 [message_from, message_to] 含端点；
//   - commit_id = 一次持久提交，同提交内多行共享；
//   - 提交语义 = append 数据 → 原子替换 message.json（head 是发布点）；
//     崩溃残尾（未换行收尾的半行）跳过；append 完成但 head 未发布的行
//     视为未提交，下次提交先截断再续写；
//   - 重复同一 commit_id 幂等：行不重复、head 不双跳（T-M1-08）；
//   - 正常运行期 message 只 append；重写只发生在用户确认的 LRU 行删除
//     （I1/I2，见 v8_retention.go）。
package store

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	storeroot "github.com/RedHuang-0622/seelex/store/root"
	storesession "github.com/RedHuang-0622/seelex/store/session"
)

type messageHead = storesession.MessageHead
type Floor = storesession.Floor
type shardInfo = storesession.ShardInfo

func publishMessageHead(store *storeEngine, key Key, commitID string, head messageHead, updatedAt time.Time) (string, error) {
	return storesession.PublishMessageHead(store.layout, layoutScope(key), commitID, head, updatedAt)
}

// fileSize 返回文件字节数（不存在/出错返回 0）。
func fileSize(path string) int64 {
	if path == "" {
		return 0
	}
	info, err := os.Stat(path)
	if err != nil {
		return 0
	}
	return info.Size()
}

// shardTailTrust 报告"索引里的末分片项"是否**无需解码**即可信任：
//   - Bytes 已记账（>0）；
//   - 文件当前字节数与记账一致（草稿行 append、崩溃残尾、外部改写都会让它不等）；
//   - 文件以换行收尾（没有未换行的崩溃残尾半行）。
//
// 三项全真 ⇒ 末分片的行数/区间可直接取自索引，写侧不必"整片读回 + JSON 解码"
// （1500 行 / 8 KB 负载实测：整片解码 ≈16.9 ms／次，而原始字节读 + sha256 ≈1.1 ms）。
// 任一不真 ⇒ 调用方退回慢路径，语义与优化前完全一致——这是本优化唯一的失效模式
// （慢，不会错）。
// shardTailTrustHook 是"末分片索引可信判定"的测试钩子：非 nil 且返回 false 时，
// 强制认定索引不可信（退回整片读回的慢路径）。用于"优化前 / 优化后"在同一次
// 运行内做 A/B（本机存在杀软扫描噪声，跨运行对比不可靠）。生产路径不设置。
var shardTailTrustHook func() bool

func shardTailTrust(path string, info shardInfo) bool {
	if hook := shardTailTrustHook; hook != nil && !hook() {
		return false
	}
	if info.Bytes <= 0 {
		return false
	}
	file, err := storeroot.OpenSharedRead(path)
	if err != nil {
		return false
	}
	defer file.Close()
	stat, err := file.Stat()
	if err != nil || stat.Size() != info.Bytes {
		return false
	}
	last := make([]byte, 1)
	if _, err := file.ReadAt(last, info.Bytes-1); err != nil {
		return false
	}
	return last[0] == '\n'
}

// trustedTailFor 返回提交路径可信任的末分片索引（不可信返回 nil）：
// 索引末分片必须与发布点同坐标（该分片没有"已 append 未登记"的行），且通过
// shardTailTrust 的字节数/收尾检查。任一不满足即返回 nil，调用方整片读回。
func (store *storeEngine) trustedTailFor(key Key, head messageHead) *shardInfo {
	if len(head.Shards) == 0 {
		return nil
	}
	info := head.Shards[len(head.Shards)-1]
	if info.ToSeq != head.LastSeq {
		// 索引末分片的末行不是发布点 ⇒ 存在未登记行（草稿尾/崩溃残留），
		// 行数不可信，必须整片读回。
		return nil
	}
	path := filepath.Join(store.messageDir(key), info.Path)
	if !shardTailTrust(path, info) {
		return nil
	}
	return &info
}

// messageDir 返回 message 数据目录。
func (store *storeEngine) messageDir(key Key) string {
	return filepath.Join(store.sessionRoot(key), "message")
}

// shardPath 返回 message 分片文件路径（显式命名：from_to 含端点）。
func (store *storeEngine) shardPath(key Key, fromSeq, toSeq uint64) string {
	return filepath.Join(store.messageDir(key), storesession.MessageShardName(fromSeq, toSeq))
}

// emptyMessageHead 返回空会话 head。
func emptyMessageHead(key Key) messageHead {
	return storesession.EmptyMessageHead(key.SessionID)
}

// readMessageHead 读取 message head（缺失 = 空会话 head，不报错）。
func (store *storeEngine) readMessageHead(key Key) (messageHead, error) {
	headFile, err := store.readModuleHeadFile(key, moduleMessage)
	if errors.Is(err, fs.ErrNotExist) {
		return emptyMessageHead(key), nil
	}
	if err != nil {
		return messageHead{}, err
	}
	return decodeHeadPayload[messageHead](headFile)
}

// setMessageTitleStored 把首个自动标题写进 message head 的目录枚举面
// （head.Meta.Summary）：标题是会话级展示事实，随 head 一次原子发布落盘，
// 不打开任何分片、不新增 metadata 文件。head 还不存在时补一个空 head
// （与 EnsureIndexed 同口径：让会话可被目录枚举）。已有非空标题时本函数
// 幂等 no-op；用户手动改名走 SessionMeta.alias，不复用这条自动通道。
//
// commit_id 沿用上一次提交凭据：改名/补标题不是一次执行提交，不得让会话
// generation（current_generation = layout:<commit_id>，fork 血缘来源）漂移。
func (store *storeEngine) setMessageTitleStored(key Key, title string) error {
	store.mu(key, moduleMessage).Lock()
	defer store.mu(key, moduleMessage).Unlock()

	// 只在会话已有 会话存储布局（metadata/guide.json）时写标题：标题写穿不得
	// 自己"造"一个会话目录（幽灵会话：侧栏出现一条没有内容的行）。尚未落盘的
	// 会话由首次提交建布局，标题随后经 record 落盘（SaveRecordRaw）写穿。
	if !store.sessionExists(key) {
		return nil
	}
	head, err := store.readMessageHead(key)
	if err != nil {
		return err
	}
	// 自动标题是首写事实：已有非空标题时，后续回合/回填/冷恢复不得覆盖。
	// 用户手动改名走 SessionMeta.alias，不经过 message head 的 Summary。
	if strings.TrimSpace(head.Meta.Summary) != "" {
		return nil
	}
	if head.Meta.Summary == title && head.Meta.SessionID == key.SessionID {
		return nil // 幂等：标题未变不重复发布 head
	}
	now := time.Now().UTC()
	head.Meta.Summary = title
	head.Meta.SessionID = key.SessionID
	head.Meta.UpdatedAt = now
	if head.Meta.CreatedAt.IsZero() {
		head.Meta.CreatedAt = now
	}
	if _, err := publishMessageHead(store, key, head.LastCommitID, head, now); err != nil {
		return err
	}
	store.rememberMessageAnchor(key, head)
	return nil
}

// messageTitleStored 只读 message head 的标题（header-only：只打开
// metadata/message.json 与它同文件的 payload，不读任何消息分片）。
// exists=false 表示会话 head 不存在（未落盘）。
func (store *storeEngine) messageTitleStored(key Key) (string, bool, error) {
	headFile, err := store.readModuleHeadFile(key, moduleMessage)
	if errors.Is(err, fs.ErrNotExist) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	head, err := decodeHeadPayload[messageHead](headFile)
	if err != nil {
		return "", false, err
	}
	if head.Meta.SessionID == "" && head.SessionID == "" {
		return "", false, nil
	}
	return head.Meta.Summary, true, nil
}

// internalUserInputPrefix 是"以 user 身份写盘、但属内部注入"的正文前缀
// （写入端 classifyTranscriptEventKind 用同一条规则把这类行判为 internal：
// 技能/上下文/恢复注入会伪装成 role=user）。标题回填必须跳过它们，否则注入
// 正文会变成会话标题。
const internalUserInputPrefix = "<!-- seelex:"

// FirstUserInputProbeRows 是一次标题回填最多取几条候选用户输入（首个分片内的
// 前若干条 user_input 行；会话首条用户输入通常就是第一行，预算内足够跳过
// 注入行）。
const FirstUserInputProbeRows = 4

// userInputText 返回一条事件行作为"用户输入"的正文；非用户输入返回 ok=false。
// 判据与写入端一致（EventKindOf/classifyTranscriptEventKind）：role=user 且类别为
// user_input；旧行 kind 为空时按"正文非空且不以 <!-- seelex: 开头"判定。
func userInputText(row Event) (string, bool) {
	if row.Role != "user" || EventKindOf(row) != EventKindUserInput {
		return "", false
	}
	text := strings.TrimSpace(row.Content)
	if text == "" || strings.HasPrefix(text, internalUserInputPrefix) {
		return "", false
	}
	return text, true
}

// firstUserInputProbeBytes 是一次标题回填最多扫多少字节：预算够覆盖会话最前
// 几行（首条用户输入通常就是第一行），同时给"前面若干行都不是用户输入"的病
// 态会话一个硬上限——不把一次目录刷新拖成整片读。
const firstUserInputProbeBytes = 256 * 1024

// firstUserInputProbeLineBytes 是单行上限：超过它的行不可能是用户输入（用户输入
// 是短文本，长行是工具输出/大 JSON），直接停止扫描、不做解码。
const firstUserInputProbeLineBytes = 64 * 1024

// scanShardUserInputs 从分片文件**从头按行扫描**，收集前 limit 条用户输入或触到
// 字节预算即停（不再读/解码后面的行）。首个分片里用户输入通常就是第一两行，而
// 首片后段可能是几百 KB 的工具输出——整片读 + 全量解码会让"标题回填"退回旧兜底
// 的读放大（实测：整片解码 100+ ms/会话，早停扫描 ~1 ms）。
//
// 崩溃残尾/坏行按存储既有语义跳过（decodeMessageRows 同口径）。
func scanShardUserInputs(path string, limit int) ([]string, error) {
	// 扫描可能持续到 256 KB：句柄同样要带 FILE_SHARE_DELETE，别把首片（恰好是
	// LRU 淘汰对象）的删除挡住。
	file, err := storeroot.OpenSharedRead(path)
	if errors.Is(err, fs.ErrNotExist) {
		// 分片不存在 = 一条用户输入都没有：显式空切片（`len == 0` 与 nil 同义，
		// 见 listBlobHashes/readMessageRowsFileAt 的同一口径），不写 `nil, nil`
		// ——那是静态门禁禁止的"错误被吞"形态。
		return []string{}, nil
	}
	if err != nil {
		return nil, err
	}
	defer file.Close()
	reader := bufio.NewReaderSize(file, 32*1024)
	inputs := make([]string, 0, limit)
	consumed := 0
	for len(inputs) < limit && consumed < firstUserInputProbeBytes {
		line, readErr := reader.ReadBytes('\n')
		consumed += len(line)
		if len(line) > firstUserInputProbeLineBytes {
			// 巨行（工具输出/大 JSON）：不是用户输入，且已读够预算，停止。
			break
		}
		if segment := bytes.TrimSpace(line); len(segment) > 0 {
			var row Event
			if json.Unmarshal(segment, &row) == nil {
				if text, ok := userInputText(row); ok {
					inputs = append(inputs, text)
				}
			}
		}
		if readErr != nil {
			if errors.Is(readErr, io.EOF) {
				break
			}
			return nil, readErr
		}
	}
	return inputs, nil
}

// firstShardUserInputs 读取会话**首个消息分片**里的前若干条用户输入正文
// （标题回填用；有界读：只打开一个分片文件、只扫描到够数为止，不读尾部窗口、
// 不解码全量历史）。
//
// hasLayout=false 表示会话还没有已发布行（未落盘的新会话/空会话），调用方应视为
// "暂时没有答案"并在稍后的目录刷新重试；hasLayout=true 且返回空 = 当前可读范围
// 内确实没有用户输入——不必再试。首问所在前缀已被 LRU 淘汰（首个分片不从 seq 1
// 起）时也返回空：存储里已没有"用户第一问"，不拿会话中段的提问冒充标题。
func (store *storeEngine) firstShardUserInputs(key Key, limit int) ([]string, bool, error) {
	if limit <= 0 {
		limit = FirstUserInputProbeRows
	}
	head, err := store.readMessageHead(key)
	if err != nil {
		return nil, false, err
	}
	if head.LastSeq == 0 || len(head.Shards) == 0 {
		return nil, false, nil
	}
	first := head.Shards[0]
	if first.FromSeq != 1 {
		return nil, true, nil
	}
	inputs, err := scanShardUserInputs(filepath.Join(store.messageDir(key), first.Path), limit)
	if err != nil {
		return nil, true, err
	}
	return inputs, true, nil
}

// messageCommit 把一提交（可含多行事件行）append 到 message 通道并原子
// 发布 message.json。rows 可为空（空 commit 只确保布局/索引存在）。
//
// seq 规则：行 Seq=0 由引擎按 head 续号；显式 Seq 必须严格递增且 > head
// （≤ head 且 commit_id 相同的重复提交为幂等空操作）。同 commit_id 重试不
// 产生重复行、head 不双跳。
func (store *storeEngine) messageCommit(key Key, commitID string, rows []Event) (messageHead, error) {
	store.mu(key, moduleMessage).Lock()
	defer store.mu(key, moduleMessage).Unlock()
	return store.messageCommitLocked(key, commitID, rows)
}

// messageCommitSync 是 sequencer 的提交入口：在普通 messageCommit 之上携带
// 本次发言权记录。floor 与 message head 同一次原子发布，不额外 rename。
func (store *storeEngine) messageCommitSync(key Key, commitID string, rows []Event, floor *Floor) (messageHead, error) {
	store.mu(key, moduleMessage).Lock()
	defer store.mu(key, moduleMessage).Unlock()
	return store.messageCommitSyncLocked(key, commitID, rows, floor)
}

// messageCommitLocked 是 messageCommit 的锁内实现（其它模块/重放逻辑
// 复用时须自行持 messageMu）。
func (store *storeEngine) messageCommitLocked(key Key, commitID string, rows []Event) (messageHead, error) {
	return store.messageCommitSyncLocked(key, commitID, rows, nil)
}

// messageCommitSyncLocked 是 sequencer 提交的锁内实现。floor 为 nil 时保持
// 上一 head 的 floor 不变（普通提交不破坏发言权），否则随 head 原子更新。
func (store *storeEngine) messageCommitSyncLocked(key Key, commitID string, rows []Event, floor *Floor) (messageHead, error) {
	freshSession := !store.sessionExists(key)
	if _, err := store.ensureLayoutGuide(key); err != nil {
		return messageHead{}, err
	}
	if commitID == "" && len(rows) > 0 {
		// S17/D13：存储层不得现造随机凭据；无显式凭据时按操作内容确定性
		// 推导（重放同一操作得到同一值）。
		commitID = messageRowsCommitID(rows)
	}
	head, err := store.readMessageHeadLocked(key)
	if err != nil {
		return messageHead{}, err
	}
	if floor != nil {
		copy := *floor
		head.Floor = &copy
	}
	// 崩溃恢复：删除 head 之外的分片与 head 尾分片内超过 head 的行
	// （append 完成但 head 未发布 = 未提交，T-M1-03/04）。
	hadPending := head.PendingSeq > 0 || head.PendingSHA256 != ""
	if err := store.reapUnpublishedLocked(key, head); err != nil {
		return messageHead{}, err
	}
	// 提交路径在 reap 之后代表「物理尾只剩发布点前缀」：pending 标记已兑现，
	// 不得跨发布点残留（下一次重启否则会把旧标记当新草稿段）。
	head.PendingSeq = 0
	head.PendingSHA256 = ""
	delta, err := store.deltaRowsLocked(head, rows, commitID)
	if err != nil {
		return messageHead{}, err
	}
	if len(delta) == 0 {
		if freshSession {
			// 空 commit（EnsureIndexed/record-only 首写）：仍发布空 head，
			// 使会话可被 List/枚举发现。
			now := time.Now().UTC()
			head = storesession.ApplyCommittedMessageHead(head, nil, commitID, now)
			if _, err := publishMessageHead(store, key, commitID, head, now); err != nil {
				return messageHead{}, err
			}
			store.rememberMessageAnchor(key, head)
			return head, nil
		}
		if hadPending {
			// 本次 reap 清掉了草稿段：把「标记已清」的 head 落盘，避免旧标记
			// 在下次启动被误判成半截提交。
			now := time.Now().UTC()
			if _, err := publishMessageHead(store, key, head.LastCommitID, head, now); err != nil {
				return messageHead{}, err
			}
		}
		store.rememberMessageAnchor(key, head)
		return head, nil
	}
	if err := store.appendRowsLocked(key, &head, delta); err != nil {
		return messageHead{}, err
	}
	now := time.Now().UTC()
	head = storesession.ApplyCommittedMessageHead(head, delta, commitID, now)
	if _, err := publishMessageHead(store, key, commitID, head, now); err != nil {
		return messageHead{}, err
	}
	// 发布锚坐标：栈通道取锚因此不必打开 metadata/message.json（跨模块
	// 「读者持柄 → rename 发布失败」窗口）。
	store.rememberMessageAnchor(key, head)
	return head, nil
}

// messageRowsCommitID 由事件行身份字段确定性推导一次提交的凭据。
func messageRowsCommitID(rows []Event) string {
	return storesession.MessageRowsCommitID(rows)
}

// messageAnchorPoint 是 message 通道最近一次发布的坐标（内存锚）。
type messageAnchorPoint struct {
	messageID string
	seq       uint64
}

// rememberMessageAnchor 在 message head 发布后盖章内存锚。调用方持 message
// 模块锁（或刚完成发布），读者只做一次 atomic load。
func (store *storeEngine) rememberMessageAnchor(key Key, head messageHead) {
	store.locks(key).anchor.Store(&messageAnchorPoint{
		messageID: head.LastMessageID, seq: head.LastSeq,
	})
}

// messageAnchorCached 返回内存锚；未装载时返回 nil。
func (store *storeEngine) messageAnchorCached(key Key) *messageAnchorPoint {
	return store.locks(key).anchor.Load()
}

// forgetMessageAnchor 作废内存锚（删除会话 / 换后端）。
func (store *storeEngine) forgetMessageAnchor(key Key) {
	store.locks(key).anchor.Store(nil)
}

// readMessageHeadLocked 是 readMessageHead 的锁内版本（调用方持 messageMu）。
func (store *storeEngine) readMessageHeadLocked(key Key) (messageHead, error) {
	headFile, err := store.readModuleHeadFileLocked(key, moduleMessage)
	if errors.Is(err, fs.ErrNotExist) {
		return emptyMessageHead(key), nil
	}
	if err != nil {
		return messageHead{}, err
	}
	return decodeHeadPayload[messageHead](headFile)
}

// reapUnpublishedLocked 清理未发布残迹：
//  1. 删除 head 未索引的分片文件；
//  2. 把 head 最后一个分片截断到 head.LastSeq（超出的完整行也是未提交
//     行——append 后 head 替换前崩溃的恢复语义：head 不前进、行不可见，
//     下次提交前清掉，避免与重试行重复）。
func (store *storeEngine) reapUnpublishedLocked(key Key, head messageHead) error {
	defer dropPendingDraftState(store.locks(key))
	return reapUnpublishedAt(store.messageDir(key), head)
}

// reapUnpublishedAt 是未发布残迹清理的唯一实现（按会话 message 目录寻址）：
// 提交路径与启动扫描共用同一套「删索引外分片 + 截末分片到发布点」语义。
func reapUnpublishedAt(dir string, head messageHead) error {
	entries, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	indexed := make(map[string]bool, len(head.Shards))
	for _, shard := range head.Shards {
		indexed[filepath.Clean(filepath.Join(dir, shard.Path))] = true
	}
	for _, entry := range entries {
		if entry.IsDir() || !isMessageShardFile(entry.Name()) {
			continue
		}
		path := filepath.Join(dir, entry.Name())
		if !indexed[filepath.Clean(path)] {
			if err := os.Remove(path); err != nil {
				return err
			}
		}
	}
	if len(head.Shards) == 0 {
		return nil
	}
	last := head.Shards[len(head.Shards)-1]
	path := filepath.Join(dir, last.Path)
	if err := truncateMessageRowsAfter(path, head.LastSeq, last); err != nil {
		return err
	}
	return nil
}

func isMessageShardFile(name string) bool {
	_, _, ok := storesession.ParseMessageShardName(name)
	return ok
}

// truncateMessageRowsAfter 截断 JSONL 文件，保留 seq <= head 的行（先跳过崩溃
// 残尾半行，再按行内 seq 从文件尾向前删除）。
//
// 快路径（免整片解码）：info 是 head 索引里的末分片项，且它的末行坐标就是发布点
// （reapUnpublishedLocked 的调用前提）——此时只要"文件字节数与索引记账一致 + 以
// 换行收尾"，就既没有崩溃残尾、也没有 seq > 发布点的未发布行，可以直接返回。
// 字节数一旦不等（草稿行 append / 崩溃残尾 / 外部改写）即走慢路径，语义不变。
func truncateMessageRowsAfter(path string, headSeq uint64, info shardInfo) error {
	if info.ToSeq == headSeq && shardTailTrust(path, info) {
		return nil
	}
	file, err := os.OpenFile(path, os.O_RDWR, 0o600)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer file.Close()
	if err := storeroot.TruncateCrashTail(file); err != nil {
		return err
	}
	lines, err := readMessageRowsFile(file)
	if err != nil {
		return err
	}
	if len(lines) == 0 || lines[len(lines)-1].Seq <= headSeq {
		return nil
	}
	keep := 0
	for index, row := range lines {
		if row.Seq > headSeq {
			break
		}
		keep = index + 1
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	segments := bytes.Split(data, []byte{'\n'})
	end := 0
	for index := 0; index < keep && index < len(segments); index++ {
		end += len(segments[index]) + 1
	}
	return file.Truncate(int64(end))
}

// readMessageRowsFile 读取已打开 JSONL 文件中的全部事件行（跳过空行与崩溃残尾）。
func readMessageRowsFile(file *os.File) ([]Event, error) {
	return storesession.ReadMessageRowsFile(file, shardDecodeHook)
}

// decodeMessageRows 解析 JSONL 事件行（崩溃残尾跳过；坏行显式失败由调用方
// 处理前先经 verify；这里返回可解析行）。
func decodeMessageRows(data []byte) []Event {
	return storesession.DecodeMessageRows(data, shardDecodeHook)
}

// deltaRowsLocked 校验应 append 的行（提交路径）：基准 = 发布点。调用方已先
// reap 未发布尾，因此新行必须从 head+1 连续推进。
func (store *storeEngine) deltaRowsLocked(head messageHead, rows []Event, commitID string) ([]Event, error) {
	return assignRowSeqs(rows, head.LastSeq, commitID)
}

// assignRowSeqs 是唯一的持久 seq 校验入口：运行时必须显式提供 seq，Store
// 只做幂等过滤（≤ base）和 head+1 连续性校验，并为本次提交打 commit_id。
func assignRowSeqs(rows []Event, base uint64, commitID string) ([]Event, error) {
	return storesession.AssignRowSeqs(rows, base, commitID)
}

// appendRowsLocked 把 delta append 进当前分片（满片滚动到新文件），并
// 更新 head（分片索引/计数/发布点）。调用方持 messageMu；head 的发布由调用
// 方在返回后执行。
//
// 先决条件：提交路径在调用前已 reap（reapUnpublishedLocked 保证物理末分片
// == head 索引末分片）；草稿路径不满足该先决条件，它用同一个写入器但不登记
// head（appendDraftRowsLocked）。
func (store *storeEngine) appendRowsLocked(key Key, head *messageHead, delta []Event) error {
	if len(delta) == 0 {
		return nil
	}
	// 免整片解码：提交路径的末分片行数/区间取自可信索引（见 trustedTailFor）。
	written, err := store.writeShardRowsLocked(key, delta, store.trustedTailFor(key, *head))
	if err != nil {
		return err
	}
	for index, info := range written {
		if index == 0 && len(head.Shards) > 0 && head.Shards[len(head.Shards)-1].Path == info.Path {
			// 续写既有末分片：就地更新它的区间/计数/摘要。
			head.Shards[len(head.Shards)-1] = info
			continue
		}
		head.Shards = append(head.Shards, info)
	}
	last := delta[len(delta)-1]
	head.TotalRows += uint64(len(delta))
	head.LastSeq = last.Seq
	if last.MessageID != "" {
		head.LastMessageID = last.MessageID
	}
	return nil
}

// shardDecodeHook 是"分片行解码"的测试钩子：每次 decodeMessageRows 被调用一次
// （生产路径不设置为 nil）。写侧"免整片解码"优化（C1/H3）用它做结构性证明：
// 命中快路径时提交一次不该产生任何整片解码。与 publishedReadHook 同族（只读
// 测试面，生产不设置）。
var shardDecodeHook func()

// writeShardRowsLocked 是唯一的分片写入器：把 delta 顺序写进**物理末分片**
// （满片滚动到新文件，新文件按首/末 seq 命名），返回被写入的分片描述（按写入
// 顺序；第一项可能是"继续写"的既有分片）。
//
// 它不读写 head：调用方决定这些分片是登记进 head（发布）还是只留在物理尾
// （草稿，见 appendDraftRowsLocked）。
//
// trusted 是调用方（提交路径）从 head 索引给出的**可信任末分片**（见
// trustedTailFor）。非 nil 时本函数不再"整片读回 + JSON 解码"来确定行数/区间：
// 行数取索引（Bytes 与文件字节数已核对），摘要用"原文件字节 + 本次追加字节"
// 增量算出。nil 时走原路径（草稿路径必须传 nil：草稿行在索引之外，行数不可信）。
func (store *storeEngine) writeShardRowsLocked(key Key, delta []Event, trusted *shardInfo) ([]shardInfo, error) {
	dir := store.messageDir(key)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	last, err := store.physicalLastShardLocked(key)
	if err != nil {
		return nil, err
	}
	path := ""
	if last != "" {
		path = filepath.Join(dir, last)
	}
	written := make([]shardInfo, 0, 1)
	for len(delta) > 0 {
		if path == "" {
			// 新分片名以实际写入的首/末 seq 命名（含端点）。
			planned := store.settings.ShardRows()
			if len(delta) < planned {
				planned = len(delta)
			}
			path = store.shardPath(key, delta[0].Seq, delta[planned-1].Seq)
		}
		// 末分片的行数/区间：优先取可信索引（免解码），否则整片读回。
		count := 0
		var fromSeq uint64
		trustedTail := trusted != nil && path != "" && last != "" && trusted.Path == last && shardTailTrust(path, *trusted)
		if trustedTail {
			count, fromSeq = trusted.Count, trusted.FromSeq
		} else {
			existing, err := readMessageRowsFileAt(path)
			if err != nil {
				return nil, err
			}
			count = len(existing)
			if count > 0 {
				fromSeq = existing[0].Seq
			}
		}
		if count >= store.settings.ShardRows() {
			path = ""
			continue
		}
		batch := delta
		room := store.settings.ShardRows() - count
		if len(batch) > room {
			batch = batch[:room]
		}
		digest, err := appendRowsAndDigest(path, batch, trustedTail)
		if err != nil {
			return nil, err
		}
		if count == 0 {
			fromSeq = batch[0].Seq
		}
		written = append(written, shardInfo{
			Path:    filepath.Base(path),
			FromSeq: fromSeq,
			ToSeq:   batch[len(batch)-1].Seq,
			Count:   count + len(batch),
			SHA256:  digest,
			Bytes:   fileSize(path),
		})
		delta = delta[len(batch):]
	}
	return written, nil
}

// physicalLastShardLocked 返回物理末尾分片文件名（from_seq 最大的分片；无分片
// = ""）。草稿行可能已经在 head 未索引的新分片上，因此存在草稿时"物理末分片"
// 与"索引末分片"不同——写入器必须接在物理末分片之后，否则会覆盖草稿。
func (store *storeEngine) physicalLastShardLocked(key Key) (string, error) {
	names, err := store.messageShardFilesLocked(key)
	if err != nil {
		return "", err
	}
	if len(names) == 0 {
		return "", nil
	}
	return names[len(names)-1], nil
}

func readMessageRowsFileAt(path string) ([]Event, error) {
	return readMessageRowsFileAtOffset(path, 0)
}

// readMessageRowsFileAtOffset 从 JSONL 分片的指定字节偏移读取到文件尾。
// 调用方必须给出完整行边界（head.Bytes 是发布时记录的整片字节数）。偏移
// 等于文件尾时直接返回空集，不触碰前缀内容。
func readMessageRowsFileAtOffset(path string, offset int64) ([]Event, error) {
	return storesession.ReadMessageRowsAt(path, offset, shardDecodeHook)
}

// appendMessageRowsFile 追加完整 JSONL 行（先截崩溃残尾；再 sync）。
func appendMessageRowsFile(path string, rows []Event) error {
	return storesession.AppendMessageRows(path, rows)
}

// appendMessageRowsFileEx 是 appendMessageRowsFile 的"带细节"版本：除追加外还
// 返回本次真正写出的字节（供调用方增量算摘要）与 preSize（写入前、截尾之后的
// 文件字节数）。truncated 为真表示文件带崩溃残尾被截过——此时"写入前的原始
// 字节"已经不是文件当前内容，增量摘要的基底失效，调用方必须整片重算。
func appendMessageRowsFileEx(path string, rows []Event) (appended []byte, preSize int64, truncated bool, err error) {
	return storesession.AppendMessageRowsEx(path, rows)
}

// appendRowsAndDigest 追加 rows 到分片并返回追加后**整文件**的 sha256（head
// 索引里的摘要字段必须覆盖整片，不能只覆盖本次追加）。
//
// trustedTail=true 时走增量路径：摘要 = sha256(写入前原始字节 + 本次追加字节)。
// 前提是"写入前原始字节"确实等于文件写入前的内容——由 base 的读取长度与
// preSize 相等、且没有截过崩溃残尾来保证；任一不成立即退回整片重算（慢路径）。
// 语义恒等：两条路径算出的都是同一份文件内容的 sha256。
func appendRowsAndDigest(path string, rows []Event, trustedTail bool) (string, error) {
	var base []byte
	if trustedTail {
		if data, err := storeroot.ReadSharedFile(path); err == nil {
			base = data
		}
	}
	appended, preSize, truncated, err := appendMessageRowsFileEx(path, rows)
	if err != nil {
		return "", err
	}
	if trustedTail && !truncated && base != nil && int64(len(base)) == preSize {
		hash := sha256.New()
		hash.Write(base)
		hash.Write(appended)
		return hex.EncodeToString(hash.Sum(nil)), nil
	}
	return fileSHA256(path), nil
}

// fileSHA256 返回整片文件的 sha256。
//
// 用 openSharedRead/readSharedFile 打开（带 FILE_SHARE_DELETE）：分片会被 LRU
// 淘汰 / reap / 压缩重写删除，默认句柄（缺 DELETE 共享位）会让这些删除失败或
// 自己撞上发布窗口（见 §5 H10 同族问题）。
func fileSHA256(path string) string {
	data, err := storeroot.ReadSharedFile(path)
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// publishedReadHook 是"已发布 head 快照解码"的测试钩子：读者在锁外解码**之前**
// 被调用（生产路径不设置）。测试用它把读者钉在解码里，断言写者不被读者阻塞
// ——即读者确实不再持 messageMu（C2）。与 readSelfHealHook 同族：只读测试面。
var publishedReadHook func()

// readRows 按 seq 区间读取已发布行（[from, to] 含端点；越界安全）。
// from == 0 表示从首行开始；to == 0 表示到 head 末尾。
//
// 读路径不持 messageMu（C2）：只做一次**无锁 head 快照**（readMessageHead 是
// 自愈读入口——快路径零锁、慢路径 TryLock 不抢锁、且绝不把未发布行提升为已
// 提交），随后在锁外解码分片。写者因此不必排在长全量解码后面（锁热点从
// "读者独占"变回"只有写者排队"）。
//
// 代价与边界（读者侧可见性）：读者看到的是"快照那一刻的发布点"——与写者并发
// 时可能读到稍旧的坐标（MVCC 式陈旧读，不会读到草稿尾：解码一律以快照的
// last_seq 为上限）。并发清理（LRU 淘汰 / 压缩重写 / reap 未索引分片）可能删掉
// 快照引用的分片，此时以新快照重试一次（有界，见 withPublishedHead）。
func (store *storeEngine) readRows(key Key, fromSeq, toSeq uint64) ([]Event, error) {
	return store.withPublishedHead(key, func(head messageHead) ([]Event, error) {
		return store.decodePublishedRows(key, head, fromSeq, toSeq)
	})
}

// withPublishedHead 以"已发布 head 快照"为基准做锁外解码。
//
// 重试口径：解码失败且 head 已漂移（分片索引/发布点变了）时用新快照重试**一次**
// ——这正是"读到一半分片被并发清理删掉"的情形；坐标没变还失败就是真错误（损坏/
// 缺片），原样上抛，不掩盖。重试有界，不构成无限循环。
func (store *storeEngine) withPublishedHead(key Key, decode func(head messageHead) ([]Event, error)) ([]Event, error) {
	head, err := store.readMessageHead(key)
	if err != nil {
		return nil, err
	}
	if hook := publishedReadHook; hook != nil {
		hook()
	}
	rows, err := decode(head)
	if err == nil {
		return rows, nil
	}
	fresh, headErr := store.readMessageHead(key)
	if headErr != nil || samePublishedHead(head, fresh) {
		return nil, err
	}
	return decode(fresh)
}

// samePublishedHead 报告两次快照的**已发布坐标**是否同一（发布点 + 分片索引）。
// 只用于判定"要不要重试一次"：相同即说明没有并发清理在动这批分片。
func samePublishedHead(a, b messageHead) bool {
	if a.LastSeq != b.LastSeq || len(a.Shards) != len(b.Shards) {
		return false
	}
	for index := range a.Shards {
		if a.Shards[index] != b.Shards[index] {
			return false
		}
	}
	return true
}

// readRowsLocked 是 readRows 的锁内版本（调用方持 messageMu）：写路径（LRU 行
// 删除、压缩、fork 前置读等）用它保证"head 快照 + 解码"与自己的写临界区同锁，
// 读者路径不要用（那正是 C2 要拆开的耦合）。
func (store *storeEngine) readRowsLocked(key Key, fromSeq, toSeq uint64) ([]Event, error) {
	head, err := store.readMessageHeadLocked(key)
	if err != nil {
		return nil, err
	}
	return store.decodePublishedRows(key, head, fromSeq, toSeq)
}

// shardFilePath joins dir and a plain shard filename without filepath.Join's
// slice allocation and Clean pass on the hot shard-cache lookup path.
func shardFilePath(dir, name string) string {
	if dir != "" && name != "" && !strings.ContainsAny(name, `/\`) && name != "." && name != ".." {
		if dir[len(dir)-1] == os.PathSeparator {
			return dir + name
		}
		return dir + string(os.PathSeparator) + name
	}
	return filepath.Join(dir, name)
}

// orderedShardSeqBounds returns the [lo, hi) slice bounds of rows whose Seq is
// within [fromSeq, toSeq], assuming rows is non-decreasing by Seq.
func orderedShardSeqBounds(rows []Event, fromSeq, toSeq uint64) (int, int) {
	n := len(rows)
	if n == 0 || rows[n-1].Seq < fromSeq || rows[0].Seq > toSeq {
		return 0, 0
	}
	lo := 0
	if rows[0].Seq < fromSeq {
		lo = sort.Search(n, func(i int) bool { return rows[i].Seq >= fromSeq })
	}
	hi := n
	if rows[n-1].Seq > toSeq {
		hi = lo + sort.Search(n-lo, func(i int) bool { return rows[lo+i].Seq > toSeq })
	}
	return lo, hi
}

// readPublishedShardRows 读取已发布分片行：优先命中内容寻址缓存（path+bytes+sha256），
// 未命中时回落磁盘解码并回填缓存。返回的切片只读，调用方不得就地修改底层数组。
func readPublishedShardRows(cache *storesession.ShardCache, dir string, shard shardInfo) ([]Event, error) {
	rows, _, err := readPublishedShardWithSummary(cache, dir, shard)
	return rows, err
}

// readPublishedShardWithSummary 读取已发布分片行及其预计算的 provider 消息摘要。
// 返回的切片只读，调用方不得就地修改底层数组。
func readPublishedShardWithSummary(cache *storesession.ShardCache, dir string, shard shardInfo) ([]Event, storesession.ShardProviderSummary, error) {
	path := shardFilePath(dir, shard.Path)
	if cached, summary, ok := cache.GetWithSummary(path, shard.Bytes, shard.SHA256); ok {
		return cached, summary, nil
	}
	rows, err := readMessageRowsFileAt(path)
	if err != nil {
		return nil, storesession.ShardProviderSummary{}, err
	}
	cache.Put(path, shard.Bytes, shard.SHA256, rows)
	if _, summary, ok := cache.GetWithSummary(path, shard.Bytes, shard.SHA256); ok {
		return rows, summary, nil
	}
	return rows, storesession.SummarizeShardProviderRows(rows), nil
}

// visitPublishedRows streams published rows in [fromSeq, toSeq] directly from
// shardCache without copying []Event into a flattened slice. Each Event is
// passed by value so callers cannot mutate shardCache's backing array.
// Returning false from visit stops iteration early.
func visitPublishedRows(store *storeEngine, key Key, head messageHead, fromSeq, toSeq uint64, visit func(Event) bool) error {
	if toSeq != 0 && fromSeq > toSeq {
		return errors.New("session storage: invalid event range")
	}
	if toSeq == 0 || toSeq > head.LastSeq {
		toSeq = head.LastSeq
	}
	if fromSeq == 0 {
		fromSeq = 1
	}
	if toSeq == 0 || fromSeq > toSeq || visit == nil {
		return nil
	}
	dir := store.messageDir(key)
	var lastSeq uint64
	hasLast := false
	for _, shard := range head.Shards {
		if shard.ToSeq < fromSeq || shard.FromSeq > toSeq {
			continue
		}
		rows, summary, err := readPublishedShardWithSummary(store.shardCache, dir, shard)
		if err != nil {
			return err
		}
		if len(rows) == 0 {
			continue
		}
		if !summary.Ordered {
			// Rare unordered shard: fall back to sorted decode.
			sortedRows, err := store.decodePublishedRows(key, head, fromSeq, toSeq)
			if err != nil {
				return err
			}
			for _, row := range sortedRows {
				if hasLast && row.Seq < lastSeq {
					continue
				}
				if !visit(row) {
					return nil
				}
			}
			return nil
		}
		lo, hi := orderedShardSeqBounds(rows, fromSeq, toSeq)
		if lo >= hi {
			continue
		}
		if hasLast && rows[lo].Seq < lastSeq {
			sortedRows, err := store.decodePublishedRows(key, head, fromSeq, toSeq)
			if err != nil {
				return err
			}
			for _, row := range sortedRows {
				if !visit(row) {
					return nil
				}
			}
			return nil
		}
		for i := lo; i < hi; i++ {
			if !visit(rows[i]) {
				return nil
			}
		}
		lastSeq = rows[hi-1].Seq
		hasLast = true
	}
	return nil
}

// decodePublishedRows 按给定 head 快照解码 [from, to] 区间（不取任何锁）：只读
// 快照索引里的分片，并以 head.LastSeq 为上限——草稿尾（seq > last_seq）因此对
// 读者天然不可见（D2 红线：读侧不得提升/不得看见未发布行）。
func (store *storeEngine) decodePublishedRows(key Key, head messageHead, fromSeq, toSeq uint64) ([]Event, error) {
	if toSeq != 0 && fromSeq > toSeq {
		return nil, errors.New("session storage: invalid event range")
	}
	if toSeq == 0 || toSeq > head.LastSeq {
		toSeq = head.LastSeq
	}
	if fromSeq == 0 {
		fromSeq = 1
	}
	if toSeq == 0 || fromSeq > toSeq {
		return []Event{}, nil
	}
	dir := store.messageDir(key)
	capHint := 0
	for _, shard := range head.Shards {
		if shard.ToSeq < fromSeq || shard.FromSeq > toSeq {
			continue
		}
		loSeq := max(shard.FromSeq, fromSeq)
		hiSeq := min(shard.ToSeq, toSeq)
		span := int(hiSeq - loSeq + 1)
		if shard.Count > 0 && shard.Count < span {
			span = shard.Count
		}
		if span > 0 {
			capHint += span
		}
	}
	if capHint == 0 {
		return []Event{}, nil
	}
	out := make([]Event, 0, capHint)
	sorted := true
	var lastSeq uint64
	hasLast := false
	for _, shard := range head.Shards {
		if shard.ToSeq < fromSeq || shard.FromSeq > toSeq {
			continue
		}
		rows, summary, err := readPublishedShardWithSummary(store.shardCache, dir, shard)
		if err != nil {
			return nil, err
		}
		if len(rows) == 0 {
			continue
		}
		if summary.Ordered {
			lo, hi := orderedShardSeqBounds(rows, fromSeq, toSeq)
			if lo >= hi {
				continue
			}
			if hasLast && rows[lo].Seq < lastSeq {
				sorted = false
			}
			out = append(out, rows[lo:hi]...)
			lastSeq = rows[hi-1].Seq
			hasLast = true
			continue
		}
		for _, row := range rows {
			if row.Seq >= fromSeq && row.Seq <= toSeq {
				if hasLast && row.Seq < lastSeq {
					sorted = false
				}
				out = append(out, row)
				lastSeq = row.Seq
				hasLast = true
			}
		}
	}
	if !sorted {
		sort.Slice(out, func(i, j int) bool { return out[i].Seq < out[j].Seq })
	}
	return out, nil
}

// readAllRows 读取全部已发布行（含 LRU 空洞；已淘汰前缀自然缺失）。
func (store *storeEngine) readAllRows(key Key) ([]Event, error) {
	return store.readRows(key, 0, 0)
}

// readTailRowsForSelection 只读“尾部选择可能需要的”分片，避免每轮
// 读/恢复都全量解码 message 文件：
//   - tokenBudget/maxUnits 为正常窗口（maxUnits < 1<<20）时，从最后一个
//     分片向前累积，直到行数覆盖 maxUnits 边界或 token 预算（含前一
//     分片作单元边界余量）即停止；
//   - 全量语义（MaxInt/MaxInt）保持旧行为读全量。
//
// 返回的行按 seq 升序，供调用方再做 selectEventTail/完整单元裁剪。
// 与 readRows 同口径：无锁 head 快照 + 锁外解码（C2），不在 messageMu 内做 IO。
func (store *storeEngine) readTailRowsForSelection(key Key, tokenBudget, maxUnits int) ([]Event, error) {
	if tokenBudget <= 0 || maxUnits <= 0 {
		return []Event{}, nil
	}
	if maxUnits >= 1<<20 {
		return store.readRows(key, 1, 0)
	}
	return store.withPublishedHead(key, func(head messageHead) ([]Event, error) {
		if head.LastSeq == 0 {
			return []Event{}, nil
		}
		return store.decodeTailRows(key, head, tokenBudget, maxUnits)
	})
}

// decodeTailRows 按 head 快照从末分片向前累积解码（不取任何锁）。
func (store *storeEngine) decodeTailRows(key Key, head messageHead, tokenBudget, maxUnits int) ([]Event, error) {
	// 128 行/单元上限的保守估算：覆盖普通轮次 + 边界余量，同时避免把
	// 整个历史读进来；超长单单元（极端工具链）会退化为读更多分片。
	rowCap := (maxUnits + 1) * 128
	dir := store.messageDir(key)
	var stackChunks [8][]Event
	chunks := stackChunks[:0]
	totalRows := 0
	collectedTokens := 0
	userUnits := 0
	for index := len(head.Shards) - 1; index >= 0; index-- {
		shard := head.Shards[index]
		shardRows, summary, readErr := readPublishedShardWithSummary(store.shardCache, dir, shard)
		if readErr != nil {
			return nil, readErr
		}
		if summary.Ordered && len(shardRows) > 0 {
			// Every role=="user" row starts an independent unit in
			// protocol.CompleteEventUnits (never merges with earlier rows).
			// Once we see maxUnits user rows scanning backward, slicing from
			// that user row guarantees >= maxUnits complete units on a clean
			// unit boundary without copying earlier rows or reading prior shards.
			cutIdx := -1
			for i := len(shardRows) - 1; i >= 0; i-- {
				collectedTokens += shardRows[i].TokenCount
				if shardRows[i].Role == "user" {
					userUnits++
					if userUnits >= maxUnits {
						cutIdx = i
						break
					}
				}
			}
			if cutIdx >= 0 {
				trimmed := shardRows[cutIdx:]
				chunks = append(chunks, trimmed)
				totalRows += len(trimmed)
				break
			}
		} else {
			for _, row := range shardRows {
				collectedTokens += row.TokenCount
			}
		}
		chunks = append(chunks, shardRows)
		totalRows += len(shardRows)
		if totalRows >= rowCap {
			break
		}
		if tokenBudget < math.MaxInt && collectedTokens >= tokenBudget && index < len(head.Shards)-1 {
			break
		}
	}
	rows := make([]Event, 0, totalRows)
	for index := len(chunks) - 1; index >= 0; index-- {
		rows = append(rows, chunks[index]...)
	}
	return rows, nil
}

// verifyMessage 校验 message 通道：head 可读、分片存在、文件行数与 head
// 一致、head 末行 = 最后已发布行；LRU 空洞（锚 ≤ watermark）不算损坏。
//
// 这里**保留独占 messageMu**（读者路径里唯一的例外）：它是完整性检查器，判据
// 就是"head 引用的分片必须存在且行数列数吻合"——若与并发写者/清理者共用无锁
// 快照，正常清理会被报成损坏（假警报），坏文件也可能被漏报。诊断面不参与热
// 路径，独占锁的代价可接受。
func (store *storeEngine) verifyMessage(key Key) error {
	store.mu(key, moduleMessage).Lock()
	defer store.mu(key, moduleMessage).Unlock()
	head, err := store.readMessageHeadLocked(key)
	if err != nil {
		return err
	}
	total := uint64(0)
	for _, shard := range head.Shards {
		rows, err := readMessageRowsFileAt(filepath.Join(store.messageDir(key), shard.Path))
		if err != nil {
			return fmt.Errorf("session storage: verify shard %s: %w", shard.Path, err)
		}
		if len(rows) != shard.Count {
			return fmt.Errorf("session storage: verify shard %s rows=%d want %d", shard.Path, len(rows), shard.Count)
		}
		if len(rows) > 0 {
			if rows[0].Seq != shard.FromSeq || rows[len(rows)-1].Seq != shard.ToSeq {
				return fmt.Errorf("session storage: verify shard %s seq range [%d,%d] != [%d,%d]",
					shard.Path, rows[0].Seq, rows[len(rows)-1].Seq, shard.FromSeq, shard.ToSeq)
			}
			if rows[len(rows)-1].Seq > head.LastSeq {
				return fmt.Errorf("session storage: verify shard %s beyond head last_seq=%d", shard.Path, head.LastSeq)
			}
		}
		total += uint64(len(rows))
	}
	if total != head.TotalRows {
		return fmt.Errorf("session storage: verify message total=%d want %d", total, head.TotalRows)
	}
	return nil
}

// messageCount 返回当前物理行数（淘汰后不包含前缀空洞）。
// 只读 head 快照，不需锁（C2：不参与写者排队）。
func (store *storeEngine) messageCount(key Key) (uint64, error) {
	head, err := store.readMessageHead(key)
	if err != nil {
		return 0, err
	}
	return head.TotalRows, nil
}
