// Package memory 是 Seelex 的**长期记忆落点**：项目记忆与全局记忆同构的一份
// 追加式账本（append-only ledger）+ 一份确定性渲染件。
//
// 生态位（2026-10-30）：
//
//	项目记忆 = <项目根>/.seelex/memory/      （跟着项目走，随仓库提交与否由人决定）
//	全局记忆 = <agent 数据根>/memory/         （数据根本身就是 agent 自己的 .seelex）
//
// 两个 scope 的**存储形状完全相同**：同一个包、同一套折叠规则、同一份渲染。
// 差别只在调用方给的 baseDir（那已经是 `.seelex` 这一层），本包只往下再拼一个
// `memory/`。这样"项目"与"全局"不是一个 if 分支，而是同一实现的两次实例化。
//
// 为什么是账本而不是"一块可改写的文本"：
//
//  1. **不改写历史**：每次改动追加一行（add / update / remove），旧行永远留着。
//     记忆是用户数据，手滑写坏一条不该让旧内容无从追溯；
//  2. **前缀缓存友好**：`MEMORY.md` 是账本的**确定性渲染**——不写时间戳、不写
//     绝对路径、不写环境相关的东西，条目按 ID 升序，同一个折叠状态必得逐字节
//     相同的输出。将来若把这份渲染并入模型请求前缀，状态不变即字节不变，
//     缓存不会因为"同一份记忆每次渲染都长得不一样"而失效；
//  3. **与既有纪元法共存**：上下文里的「相关记忆」另有一套纪元表
//     （`memory_update`，见 docs/arch/context-prefix-stability-l1.md §5，
//     代码在 kernel/task/context_epochs.go）。那份纪元表管的是**压缩帧选取结果**
//     的逐字节重放，本包管的是**人/模型显式记下来的长期记忆**；两者不共用存储，
//     本包不改纪元表的任何一行、也不参与它的 fold。渲染件的确定性只是让"以后要
//     并进前缀"这件事有据可依，不是现在就替纪元法做主。
//
// 边界（不做的事）：不做向量检索（词法 top-K，与 seelectx/memory 同一套口径）；
// 不注入 prompt（读面是工具，按需读）；不做跨进程锁（与 store/board 一致：
// 进程内按路径串行，跨进程写者由数据根独占锁负责——项目目录那一侧不属于数据根，
// 由人的使用纪律约束）。
package memory

import (
	"errors"
	"fmt"
	"path/filepath"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/RedHuang-0622/seelex/contract/dto"
)

// 记忆作用域（工具参数 scope 的取值）。
const (
	// ScopeProject 是项目作用域：落点 `<项目根>/.seelex/memory/project/`。
	ScopeProject = "project"
	// ScopeGlobal 是全局作用域：落点 `<agent 数据根>/memory/global/`
	// （数据根本身就是 agent 自己的 `.seelex`）。
	ScopeGlobal = "global"
	// ScopeDot 是 Dot 专属作用域：落点 `<agent 数据根>/dots/<dot_id>/dots_memory/`
	// （只在对应 Dot 的对话里可见，与 project/global 严格隔离）。
	ScopeDot = "dot"
)

// 文件名与目录名。
const (
	// DirName 是项目/全局记忆目录名（拼在 `.seelex` 这一层之下）。
	DirName = "memory"
	// DotDirName 是 Dot 专属记忆目录名（拼在 `dots/<dot_id>` 之下）。
	DotDirName = "dots_memory"
	// LedgerFile 是追加式账本（一行一条改动，JSONL）。
	LedgerFile = "memory.jsonl"
	// MarkdownFile 是账本的人读渲染件（确定性；别的 agent 也直接读它）。
	MarkdownFile = "MEMORY.md"
)

// 账本行的动作词表。
const (
	// ActionAdd 新增一条记忆（同 ID 已存在 → 显式报错，要求用 update）。
	ActionAdd = "add"
	// ActionUpdate 覆盖同 ID 记忆的正文/标题/标签（旧行保留）。
	ActionUpdate = "update"
	// ActionRemove 标记一条记忆失效（旧行保留，折叠时跳过）。
	ActionRemove = "remove"
)

// 记忆来源、置信度与分类词表（全部可选，空值 = 传统会话手工写入，向后 100% 兼容）。
const (
	OriginSession = "session"
	OriginDream   = "dream"

	ConfidenceObserved = "observed" // 原文可引用，直接生效
	ConfidenceInferred = "inferred" // 推断项，进 MEMORY.md 待确认区（Inbox）

	KindFact       = "fact"
	KindDecision   = "decision"
	KindPreference = "preference"
	KindGotcha     = "gotcha"
	KindPointer    = "pointer"
)

// InboxSectionHeader 是 MEMORY.md 末尾待确认分区的固定标题。
const InboxSectionHeader = "## 待确认（Dream 推断，未生效）"

// MaxEvidenceQuoteRunes 是 Evidence.Quote 的最大 rune 数。
const MaxEvidenceQuoteRunes = 200

// Evidence 钉住每条 Dream 记忆的原始出处（无 Evidence 的 Dream 候选禁止入库）。
type Evidence struct {
	SessionID string `json:"session_id"`
	FromTurn  int    `json:"from_turn"`
	ToTurn    int    `json:"to_turn"`
	Quote     string `json:"quote"` // ≤200 rune，写入前由 Validate 校验
}

// 上限。全部是**显式报错**的边界，不做静默截断（截断的记忆比没有记忆更坏：
// 模型会把半句话当成完整事实）。
const (
	// MaxIDLen 是记忆 ID 的最大字节数（ID 是折叠键，也是文件名之外的稳定锚）。
	MaxIDLen = 64
	// MaxTitleBytes 是标题上限。
	MaxTitleBytes = 200
	// MaxBodyBytes 是单条正文上限（8 KiB：够写一段决定 + 理由 + 影响面）。
	MaxBodyBytes = 8 << 10
	// MaxTags 是标签个数上限。
	MaxTags = 8
	// MaxTagBytes 是单个标签的字节上限。
	MaxTagBytes = 32
	// MaxSourceBytes 是来源说明（为什么记、从哪来）的字节上限。
	MaxSourceBytes = 200
	// MaxEntries 是折叠后条目数上限（超限拒绝新增，要求先 remove 旧条目）。
	MaxEntries = 200
	// MaxFoldRows 是单次折叠最多回看的账本行数（再多说明该整理了）。
	MaxFoldRows = 4000
	// MaxQueryBytes 是检索词上限。
	MaxQueryBytes = 200
	// DefaultSearchHits 是检索默认返回条数。
	DefaultSearchHits = 5
	// MaxSearchHits 是检索返回条数上限。
	MaxSearchHits = 20
	// MaxRefsPerEntry 是单条记忆保留跨层溯源引用 refs 的上限，防止高频 AppendRefOnly 导致二次方膨胀。
	MaxRefsPerEntry = 32
)

// ErrNotFound 表示账本里没有这条记忆（update / remove 的目标不存在）。
var ErrNotFound = errors.New("memory: 记忆条目不存在")

// Row 是账本里的一行（一次改动）。行只追加，不修改、不删除。
type Row struct {
	// Seq 是账本内单调序号（从 1 起）。折叠按文件顺序进行，Seq 只作审计与回执。
	Seq uint64 `json:"seq"`
	// ID 是被改动条目的稳定标识。
	ID string `json:"id"`
	// Action 是改动类型（add / update / remove）。
	Action string `json:"action"`
	// Title 是条目标题（remove 行为空）。
	Title string `json:"title,omitempty"`
	// Body 是条目正文（逐字节保存，折叠时不再重写/重渲染）。
	Body string `json:"body,omitempty"`
	// Tags 是检索用的标签（排序后落盘，保证同一份输入产出同一行）。
	Tags []string `json:"tags,omitempty"`
	// Source 是来源说明（为什么记、从哪来；自由文本，空表示未写）。
	Source string `json:"source,omitempty"`
	// CreatedAt 是这一行写入的时间（只进账本，不进渲染件）。
	CreatedAt time.Time `json:"created_at"`
	// Origin 是记忆来源（"" | "session" | "dream"）。
	Origin string `json:"origin,omitempty"`
	// DreamID 归属哪一次 Dream（用于整批回滚；M5 移除前与 ConsolidationID 共存）。
	DreamID string `json:"dream_id,omitempty"`
	// ConsolidationID 归属哪一次异步记忆收敛（用于整批回滚与审计）。
	ConsolidationID string `json:"consolidation_id,omitempty"`
	// Kind 是记忆分类（fact | decision | preference | gotcha | pointer）。
	Kind string `json:"kind,omitempty"`
	// Confidence 是置信度（"" | "observed" | "inferred"）。
	Confidence string `json:"confidence,omitempty"`
	// Evidence 钉住原始出处。
	Evidence []Evidence `json:"evidence,omitempty"`
	// Time 是首次观测/收敛时间（只进账本与索引，不进确定性 MEMORY.md）。
	Time time.Time `json:"time,omitempty"`
	// LineFrom / LineTo 是域内逻辑闭区间 [line_from, line_to]（非重叠、修订不漂移）。
	LineFrom uint64 `json:"line_from,omitempty"`
	LineTo   uint64 `json:"line_to,omitempty"`
	// SourceRef 钉死原文溯源坐标 (session_id, [event_from, event_to])。
	SourceRef dto.MemorySourceRef `json:"source_ref,omitempty"`
	// Revision / RevisedBy / RevisionReason 记录局部冲突修订元数据。
	Revision       int    `json:"revision,omitempty"`
	RevisedBy      string `json:"revised_by,omitempty"`
	RevisionReason string `json:"revision_reason,omitempty"`
	// SourceKind 是收敛来源类型（session / l1_promotion / dot_chat / managed_worker）。
	SourceKind dto.MemorySourceKind `json:"source_kind,omitempty"`
	// OrderKey 是 Stern-Brocot 既约正有理序键 p/q。
	OrderKey dto.RationalKey `json:"order_key,omitempty"`
	// TermMask 是梅森素数双哈希 64-bit 词项位图。
	TermMask uint64 `json:"term_mask,omitempty"`
	// MinHash 是 32 字节 MinHash 签名。
	MinHash [8]uint32 `json:"minhash,omitempty"`
	// Activation 是 ACT-R 幂律激活统计。
	Activation dto.MemoryActivation `json:"activation,omitempty"`
	// Refs 是跨层溯源指针列表（如 project:<ws_hash>:<entry_id>）。
	Refs []string `json:"refs,omitempty"`
	// NeedsRecheck 标记该条目引用的底层条目已被修订，需在所属队列内复核。
	NeedsRecheck bool `json:"needs_recheck,omitempty"`
}

// Entry 是折叠后的一条记忆（账本里同 ID 的最后一条有效改动）。
type Entry struct {
	// ID 是稳定标识。
	ID string
	// Title 是标题。
	Title string
	// Body 是正文。
	Body string
	// Tags 是标签（排序后）。
	Tags []string
	// Source 是来源说明。
	Source string
	// Seq 是最后一次改动所在行的序号。
	Seq uint64
	// CreatedAt 是首次写入时间。
	CreatedAt time.Time
	// UpdatedAt 是最后一次改动时间。
	UpdatedAt time.Time
	// Origin 是记忆来源（"" | "session" | "dream"）。
	Origin string `json:"origin,omitempty"`
	// DreamID 归属哪一次 Dream。
	DreamID string `json:"dream_id,omitempty"`
	// ConsolidationID 归属哪一次异步记忆收敛。
	ConsolidationID string `json:"consolidation_id,omitempty"`
	// Kind 是记忆分类。
	Kind string `json:"kind,omitempty"`
	// Confidence 是置信度（"" | "observed" | "inferred"）。
	Confidence string `json:"confidence,omitempty"`
	// Evidence 钉住原始出处。
	Evidence []Evidence `json:"evidence,omitempty"`
	// Time 是首次观测/收敛时间。
	Time time.Time `json:"time,omitempty"`
	// LineFrom / LineTo 是域内逻辑闭区间 [line_from, line_to]。
	LineFrom uint64 `json:"line_from,omitempty"`
	LineTo   uint64 `json:"line_to,omitempty"`
	// SourceRef 钉死原文溯源坐标。
	SourceRef dto.MemorySourceRef `json:"source_ref,omitempty"`
	// Revision / RevisedBy / RevisionReason 记录修订元数据。
	Revision       int    `json:"revision,omitempty"`
	RevisedBy      string `json:"revised_by,omitempty"`
	RevisionReason string `json:"revision_reason,omitempty"`
	// SourceKind 是收敛来源类型。
	SourceKind dto.MemorySourceKind `json:"source_kind,omitempty"`
	// OrderKey 是 Stern-Brocot 既约正有理序键。
	OrderKey dto.RationalKey `json:"order_key,omitempty"`
	// TermMask 是梅森素数双哈希 64-bit 词项位图。
	TermMask uint64 `json:"term_mask,omitempty"`
	// MinHash 是 32 字节 MinHash 签名。
	MinHash [8]uint32 `json:"minhash,omitempty"`
	// Activation 是 ACT-R 幂律激活统计。
	Activation dto.MemoryActivation `json:"activation,omitempty"`
	// Refs 是跨层溯源指针列表。
	Refs []string `json:"refs,omitempty"`
	// NeedsRecheck 标记待复核。
	NeedsRecheck bool `json:"needs_recheck,omitempty"`
}

// State 是一个作用域账本的折叠结果。
type State struct {
	// Scope 是作用域（project / global / dot）。
	Scope string
	// Entries 按 OrderKey（若已分配）或 ID 升序（确定性，供渲染与列表复用）。
	Entries []Entry
	// Rows 是参与折叠的账本行数。
	Rows int
}

// Change 是一次要落到账本上的改动。零值不可用：Scope / ID / Action 必须给。
type Change struct {
	Scope           string
	ID              string
	Action          string
	Title           string
	Body            string
	Tags            []string
	Source          string
	Origin          string               `json:"origin,omitempty"`
	DreamID         string               `json:"dream_id,omitempty"`
	ConsolidationID string               `json:"consolidation_id,omitempty"`
	Kind            string               `json:"kind,omitempty"`
	Confidence      string               `json:"confidence,omitempty"`
	Evidence        []Evidence           `json:"evidence,omitempty"`
	Time            time.Time            `json:"time,omitempty"`
	LineFrom        uint64               `json:"line_from,omitempty"`
	LineTo          uint64               `json:"line_to,omitempty"`
	SourceRef       dto.MemorySourceRef  `json:"source_ref,omitempty"`
	Revision        int                  `json:"revision,omitempty"`
	RevisedBy       string               `json:"revised_by,omitempty"`
	RevisionReason  string               `json:"revision_reason,omitempty"`
	SourceKind      dto.MemorySourceKind `json:"source_kind,omitempty"`
	OrderKey        dto.RationalKey      `json:"order_key,omitempty"`
	TermMask        uint64               `json:"term_mask,omitempty"`
	MinHash         [8]uint32            `json:"minhash,omitempty"`
	Activation      dto.MemoryActivation `json:"activation,omitempty"`
	Refs            []string             `json:"refs,omitempty"`
	NeedsRecheck    bool                 `json:"needs_recheck,omitempty"`
}

// Receipt 是一次改动的回执（模型面工具结果的正文来源）。
type Receipt struct {
	// Scope / ID / Action 回显这次改动。
	Scope  string
	ID     string
	Action string
	// Seq 是本次追加的行号。
	Seq uint64
	// Entries 是改动后的条目数。
	Entries int
	// Bytes 是改动后渲染件的字节数。
	Bytes int
	// Ledger 是账本路径（给人看"改到哪了"）。
	Ledger string
	// Markdown 是渲染件路径。
	Markdown string
}

// Hit 是一条检索命中。
type Hit struct {
	Entry
	// Score 是词法相关分数（只用于排序，不作为事实）。
	Score float64
}

// NormalizeScope 校验并归一作用域。
func NormalizeScope(value string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case ScopeProject:
		return ScopeProject, nil
	case ScopeGlobal:
		return ScopeGlobal, nil
	case ScopeDot:
		return ScopeDot, nil
	case "":
		return "", fmt.Errorf("memory: scope 不能为空（%s / %s / %s）", ScopeProject, ScopeGlobal, ScopeDot)
	default:
		return "", fmt.Errorf("memory: 未知 scope %q（只接受 %s / %s / %s）",
			value, ScopeProject, ScopeGlobal, ScopeDot)
	}
}

// NormalizeID 校验并归一记忆 ID：小写字母、数字与 `-` `_` `.`，
// 首字符必须是字母或数字，最长 MaxIDLen。
//
// 限制形状的理由：ID 会出现在工具参数、渲染件标题与检索结果里，
// 保持"能当锚点用"的窄字符集，就不必为它再引一套转义规则。
func NormalizeID(value string) (string, error) {
	id := strings.ToLower(strings.TrimSpace(value))
	if id == "" {
		return "", errors.New("memory: id 不能为空")
	}
	if len(id) > MaxIDLen {
		return "", fmt.Errorf("memory: id 太长（%d > %d 字节）；请用短而稳定的锚点", len(id), MaxIDLen)
	}
	for index, r := range id {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
		case r == '-' || r == '_' || r == '.':
			if index == 0 {
				return "", fmt.Errorf("memory: id %q 不能以 %q 开头（首字符须为字母或数字）", value, r)
			}
		default:
			return "", fmt.Errorf("memory: id %q 含非法字符 %q（只接受字母、数字与 - _ .）", value, r)
		}
	}
	return id, nil
}

// DotBaseDir 返回 Dot 专属记忆的基目录：`<dataRoot>/dots/<dotID>`。
func DotBaseDir(dataRoot, dotID string) string {
	return filepath.Join(strings.TrimSpace(dataRoot), "dots", strings.TrimSpace(dotID))
}

// Dir 返回作用域账本目录：
//   - project/global：`<baseDir>/memory/<scope>`
//   - dot：`<baseDir>/dots_memory`（baseDir = `<dataRoot>/dots/<dotID>`）
func Dir(baseDir, scope string) string {
	if scope == ScopeDot {
		return filepath.Join(strings.TrimSpace(baseDir), DotDirName)
	}
	return filepath.Join(strings.TrimSpace(baseDir), DirName, scope)
}

// LedgerPath 返回作用域账本文件路径。
func LedgerPath(baseDir, scope string) string {
	return filepath.Join(Dir(baseDir, scope), LedgerFile)
}

// MarkdownPath 返回作用域渲染件路径。
func MarkdownPath(baseDir, scope string) string {
	return filepath.Join(Dir(baseDir, scope), MarkdownFile)
}

// Validate 校验一次改动并归一它的字段（不碰磁盘）。
func (c *Change) Validate() error {
	scope, err := NormalizeScope(c.Scope)
	if err != nil {
		return err
	}
	c.Scope = scope
	id, err := NormalizeID(c.ID)
	if err != nil {
		return err
	}
	c.ID = id
	switch c.Action {
	case ActionAdd, ActionUpdate:
	case ActionRemove:
		// remove 只认 ID：正文/标题不带也无所谓，带了也不写进账本。
		c.Title, c.Body, c.Tags = "", "", nil
		c.Kind, c.Confidence, c.Evidence = "", "", nil
		c.Origin = strings.TrimSpace(c.Origin)
		c.DreamID = strings.TrimSpace(c.DreamID)
		c.ConsolidationID = strings.TrimSpace(c.ConsolidationID)
		c.Source = strings.TrimSpace(c.Source)
		return nil
	default:
		return fmt.Errorf("memory: 未知 action %q（只接受 %s / %s / %s）",
			c.Action, ActionAdd, ActionUpdate, ActionRemove)
	}
	c.Title = strings.TrimSpace(c.Title)
	if c.Title == "" {
		return errors.New("memory: title 不能为空")
	}
	if len(c.Title) > MaxTitleBytes {
		return fmt.Errorf("memory: title 太长（%d > %d 字节）", len(c.Title), MaxTitleBytes)
	}
	if strings.TrimSpace(c.Body) == "" {
		return errors.New("memory: body 不能为空")
	}
	if len(c.Body) > MaxBodyBytes {
		return fmt.Errorf("memory: body 太长（%d > %d 字节）；请拆成多条记忆，不要靠截断", len(c.Body), MaxBodyBytes)
	}
	if len(c.Source) > MaxSourceBytes {
		return fmt.Errorf("memory: source 太长（%d > %d 字节）", len(c.Source), MaxSourceBytes)
	}
	if len(c.Tags) > MaxTags {
		return fmt.Errorf("memory: tags 最多 %d 个（本次 %d 个）", MaxTags, len(c.Tags))
	}
	tags := make([]string, 0, len(c.Tags))
	for _, tag := range c.Tags {
		trimmed := strings.TrimSpace(tag)
		if trimmed == "" {
			continue
		}
		if len(trimmed) > MaxTagBytes {
			return fmt.Errorf("memory: tag %q 太长（%d > %d 字节）", trimmed, len(trimmed), MaxTagBytes)
		}
		tags = append(tags, trimmed)
	}
	sort.Strings(tags)
	c.Tags = tags
	c.Source = strings.TrimSpace(c.Source)
	c.Origin = strings.TrimSpace(c.Origin)
	if c.Origin != "" && c.Origin != OriginSession && c.Origin != OriginDream {
		return fmt.Errorf("memory: 未知 origin %q", c.Origin)
	}
	c.DreamID = strings.TrimSpace(c.DreamID)
	c.ConsolidationID = strings.TrimSpace(c.ConsolidationID)
	c.RevisedBy = strings.TrimSpace(c.RevisedBy)
	c.RevisionReason = strings.TrimSpace(c.RevisionReason)
	c.Kind = strings.TrimSpace(c.Kind)
	if c.Kind != "" {
		switch c.Kind {
		case KindFact, KindDecision, KindPreference, KindGotcha, KindPointer:
		default:
			return fmt.Errorf("memory: 未知 kind %q", c.Kind)
		}
	}
	c.Confidence = strings.TrimSpace(c.Confidence)
	if c.Confidence != "" && c.Confidence != ConfidenceObserved && c.Confidence != ConfidenceInferred {
		return fmt.Errorf("memory: 未知 confidence %q", c.Confidence)
	}
	for index, ev := range c.Evidence {
		if utf8.RuneCountInString(ev.Quote) > MaxEvidenceQuoteRunes {
			return fmt.Errorf("memory: evidence[%d].quote 太长（>%d rune）", index, MaxEvidenceQuoteRunes)
		}
	}
	if c.LineTo > 0 && c.LineFrom > c.LineTo {
		return fmt.Errorf("memory: line_from (%d) > line_to (%d)", c.LineFrom, c.LineTo)
	}
	if err := c.SourceRef.Validate(); err != nil {
		return err
	}
	if c.SourceKind != "" && !dto.IsKnownMemorySourceKind(string(c.SourceKind)) {
		return fmt.Errorf("memory: 未知 source_kind %q", c.SourceKind)
	}
	if !c.OrderKey.IsZero() && !c.OrderKey.Valid() {
		return fmt.Errorf("memory: 非法 order_key (%d/%d)", c.OrderKey.P, c.OrderKey.Q)
	}
	if len(c.Refs) > 0 {
		c.Refs = normalizeEntryRefs(c.Refs)
	}
	return nil
}

// Fold 把账本行折叠成条目表（按文件顺序，同 ID 最后一条有效改动胜出）。
//
// 校验比"读到什么算什么"严格：行里有未知 action 或空 ID 时**报错**而不是跳过——
// 账本被手改坏时，静默跳过会让模型读到一份"看起来完整"的错记忆。
func Fold(rows []Row) ([]Entry, error) {
	if len(rows) > MaxFoldRows {
		return nil, fmt.Errorf("memory: 账本行数 %d 超过上限 %d；请整理（remove 掉过时条目）后再读",
			len(rows), MaxFoldRows)
	}
	byID := make(map[string]Entry, len(rows))
	for index, row := range rows {
		id := strings.TrimSpace(row.ID)
		if id == "" {
			return nil, fmt.Errorf("memory: 账本第 %d 行缺 id（账本被改坏，拒绝折叠）", index+1)
		}
		switch row.Action {
		case ActionAdd, ActionUpdate:
		case ActionRemove:
			delete(byID, id)
			continue
		default:
			return nil, fmt.Errorf("memory: 账本第 %d 行 action %q 不在词表（add/update/remove）",
				index+1, row.Action)
		}
		existing, seen := byID[id]
		var evidence []Evidence
		if len(row.Evidence) > 0 {
			evidence = append([]Evidence(nil), row.Evidence...)
		}
		refs := normalizeEntryRefs(row.Refs)
		entry := Entry{
			ID:              id,
			Title:           row.Title,
			Body:            row.Body,
			Tags:            append([]string(nil), row.Tags...),
			Source:          row.Source,
			Seq:             row.Seq,
			CreatedAt:       row.CreatedAt,
			UpdatedAt:       row.CreatedAt,
			Origin:          row.Origin,
			DreamID:         row.DreamID,
			ConsolidationID: row.ConsolidationID,
			Kind:            row.Kind,
			Confidence:      row.Confidence,
			Evidence:        evidence,
			Time:            row.Time,
			LineFrom:        row.LineFrom,
			LineTo:          row.LineTo,
			SourceRef:       row.SourceRef,
			Revision:        row.Revision,
			RevisedBy:       row.RevisedBy,
			RevisionReason:  row.RevisionReason,
			SourceKind:      row.SourceKind,
			OrderKey:        row.OrderKey,
			TermMask:        row.TermMask,
			MinHash:         row.MinHash,
			Activation:      row.Activation,
			Refs:            refs,
			NeedsRecheck:    row.NeedsRecheck,
		}
		if entry.Time.IsZero() {
			entry.Time = row.CreatedAt
		}
		if seen {
			entry.CreatedAt = existing.CreatedAt
			entry.Seq = row.Seq
			if row.Time.IsZero() && !existing.Time.IsZero() {
				entry.Time = existing.Time
			}
			if row.LineFrom == 0 && row.LineTo == 0 {
				entry.LineFrom = existing.LineFrom
				entry.LineTo = existing.LineTo
			}
			if row.OrderKey.IsZero() {
				entry.OrderKey = existing.OrderKey
			}
			if row.SourceRef.IsZero() {
				entry.SourceRef = existing.SourceRef
			}
			if row.SourceKind == "" {
				entry.SourceKind = existing.SourceKind
			}
			if row.Revision == 0 {
				entry.Revision = existing.Revision
			}
			if row.Activation.Hits == 0 && row.Activation.LastUsedTS == 0 {
				entry.Activation = existing.Activation
			}
			if len(row.Refs) == 0 && len(existing.Refs) > 0 {
				entry.Refs = append([]string(nil), existing.Refs...)
			}
		}
		if entry.TermMask == 0 {
			entry.TermMask = ComputeEntryTermMask(entry.Title, entry.Body, entry.ID, entry.Tags)
		}
		if isZeroMinHash(entry.MinHash) {
			entry.MinHash = ComputeEntryMinHash(entry.Title, entry.Body)
		}
		byID[id] = entry
	}
	entries := make([]Entry, 0, len(byID))
	for _, entry := range byID {
		entries = append(entries, entry)
	}
	sort.Slice(entries, func(left, right int) bool { return compareEntries(entries[left], entries[right]) })
	return entries, nil
}

// compareEntries 定义折叠与渲染的确定性全序：
// 若条目已分配合法 Stern-Brocot OrderKey，则按 OrderKey 升序（同值按 ID）；
// 未分配 OrderKey 的条目排在之后并按 ID 升序，100% 兼容旧账本。
func compareEntries(a, b Entry) bool {
	aValid := a.OrderKey.Valid()
	bValid := b.OrderKey.Valid()
	if aValid != bValid {
		return aValid
	}
	if aValid && bValid {
		if cmp := CompareRationalKey(a.OrderKey, b.OrderKey); cmp != 0 {
			return cmp < 0
		}
	}
	return a.ID < b.ID
}

// normalizeRefs 对跨层引用去空、去重并升序排列。
func normalizeRefs(refs []string) []string {
	if len(refs) == 0 {
		return nil
	}
	seen := make(map[string]struct{}, len(refs))
	out := make([]string, 0, len(refs))
	for _, r := range refs {
		trimmed := strings.TrimSpace(r)
		if trimmed == "" {
			continue
		}
		if _, ok := seen[trimmed]; ok {
			continue
		}
		seen[trimmed] = struct{}{}
		out = append(out, trimmed)
	}
	if len(out) == 0 {
		return nil
	}
	sort.Strings(out)
	return out
}

// normalizeEntryRefs 对单条记忆的跨层引用去空、去重、升序排列并截断至 MaxRefsPerEntry。
func normalizeEntryRefs(refs []string) []string {
	out := normalizeRefs(refs)
	if len(out) > MaxRefsPerEntry {
		out = out[:MaxRefsPerEntry]
	}
	return out
}

// Render 把折叠结果渲染成人读件（确定性：同状态 → 逐字节相同）。
//
// 刻意不写的东西：时间戳、绝对路径、条目数之外的统计、环境信息。这份文件是
// "记忆正文本身"，任何随渲染时刻变化的字段都会让它每次都长得不一样——那正是
// 前缀缓存最怕的形态（见包注释第 2 条）。
//
// 分区规则：
//   - 有效条目（Confidence != ConfidenceInferred）按 ID 升序渲染在主区块；
//   - 推断条目（Confidence == ConfidenceInferred）按 ID 升序渲染在末尾 Inbox 分区。
func Render(scope string, entries []Entry) string {
	var builder strings.Builder
	switch scope {
	case ScopeGlobal:
		builder.WriteString("# 全局记忆 (Global Memory)\n")
	default:
		builder.WriteString("# 项目记忆 (Project Memory)\n")
	}
	builder.WriteString("> 由 memory_write / memory_delete 工具维护的确定性渲染件；正文与标题按 ID 升序，不含时间戳。\n")
	if len(entries) == 0 {
		builder.WriteString("\n（暂无条目）\n")
		return builder.String()
	}

	active := make([]Entry, 0, len(entries))
	inferred := make([]Entry, 0)
	for _, entry := range entries {
		if entry.Confidence == ConfidenceInferred {
			inferred = append(inferred, entry)
			continue
		}
		active = append(active, entry)
	}
	sort.Slice(active, func(i, j int) bool { return compareEntries(active[i], active[j]) })
	sort.Slice(inferred, func(i, j int) bool { return compareEntries(inferred[i], inferred[j]) })

	if len(active) == 0 {
		builder.WriteString("\n（暂无条目）\n")
	} else {
		for _, entry := range active {
			writeRenderedEntry(&builder, entry, "## ")
		}
	}
	if len(inferred) > 0 {
		builder.WriteString("\n")
		builder.WriteString(InboxSectionHeader)
		builder.WriteByte('\n')
		for _, entry := range inferred {
			writeRenderedEntry(&builder, entry, "### ")
		}
	}
	return builder.String()
}

func writeRenderedEntry(builder *strings.Builder, entry Entry, headingPrefix string) {
	builder.WriteString("\n")
	builder.WriteString(headingPrefix)
	builder.WriteString(entry.ID)
	if entry.Title != "" {
		builder.WriteString(" — ")
		builder.WriteString(entry.Title)
	}
	builder.WriteByte('\n')
	if len(entry.Tags) > 0 {
		builder.WriteString("标签: ")
		builder.WriteString(strings.Join(entry.Tags, ", "))
		builder.WriteByte('\n')
	}
	builder.WriteString("\n")
	builder.WriteString(strings.TrimRight(entry.Body, "\n"))
	builder.WriteByte('\n')
}
