// Package decision owns the append-only HITL decision ledger: the fact stream on
// disk, its bounded reads, the fold that turns it into a current view, the
// derived audit export, and the derived board column "待你拍板".
//
// 口径（与 `docs/arch/hitl-control-plane.md` §3.2 Ledger / §5 H3 对齐）：
//
//  1. **它是事实，不是视图**：`<项目根>/.seelex/decisions/ledger.jsonl`
//     只追加，永不改写既有行。改错只能追加 `correction` 条目（形状见
//     `contract/dto/decision.go`）。故本包**没有** Update/Delete 实现，
//     只有两个显式拒绝（Rewrite/Delete），把「改/删被拒」变成可测事实。
//  2. **它同时是 checkpoint / 回滚 / 孤儿处置的落账点**：这三类只需调一次
//     `Append`（最小写入 API），不要求它们在账本里有别的接口。
//  3. **派生件可随时重建**：`audit.md`（审计清单）与
//     `<项目根>/.seelex/board/decisions-pending.md`（看板「待你拍板」列）
//     都由事实流渲染，手改会被下一次 Append 覆盖。
//  4. **不是 `memory`**：memory 是 agent 自己写的记忆；账本记的是**人的裁决**
//     （谁在什么信息下拍了什么板），两者不能合并成一个流。
package decision

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"strings"

	"github.com/RedHuang-0622/seelex/contract/dto"
	storeboard "github.com/RedHuang-0622/seelex/store/board"
	storeroot "github.com/RedHuang-0622/seelex/store/root"
)

// 词表与常量一律从契约层转出：读写两侧只认一份定义。
const (
	Schema      = dto.DecisionSchema
	FileName    = dto.DecisionFileName
	AuditFile   = dto.DecisionAuditFile
	PendingFile = dto.DecisionPendingFile
	MaxBatch    = dto.DecisionMaxBatch
)

// 账本的拒绝理由。每一条都是「不许这么做」的机械表述，不是风格建议。
var (
	// ErrAppendOnly 是 Rewrite / Delete 的唯一返回。
	ErrAppendOnly = errors.New("决策账本: append-only —— 改错请追加 correction 条目；不要改写既有行")
	// ErrDuplicateID 拒绝用重复 ID 覆盖既有条目。
	ErrDuplicateID = errors.New("决策账本: 条目 ID 重复")
	// ErrRefNotFound 拒绝悬空引用（账本只认已追加的事实）。
	ErrRefNotFound = errors.New("决策账本: Ref 指向的条目不在账本里")
	// ErrRefKind 拒绝指错种类（结案只能结提案，回滚只能回 checkpoint）。
	ErrRefKind = errors.New("决策账本: Ref 指向的条目种类不对")
	// ErrAlreadyClosed 拒绝二次结案（一个决策点只能有一个结论）。
	ErrAlreadyClosed = errors.New("决策账本: 该决策点已结案")
	// ErrDigestMismatch 拒绝"在另一份信息状态下"拍的板。
	ErrDigestMismatch = errors.New("决策账本: ProposalDigest 与账本里的提案不一致")
	// ErrChosenNotOffered 拒绝提案里没有的结论。
	ErrChosenNotOffered = errors.New("决策账本: 结论选项不在提案给出的选项里")
)

// Dir 是账本事实流所在目录（`<项目根>/.seelex/decisions`）。
func Dir(projectRoot string) string {
	return filepath.Join(projectRoot, ".seelex", dto.DecisionDirName)
}

// Path 是 append-only 事实流文件。
func Path(projectRoot string) string {
	return filepath.Join(Dir(projectRoot), FileName)
}

// AuditPath 是与事实流同目录的**派生**审计清单。
func AuditPath(projectRoot string) string {
	return filepath.Join(Dir(projectRoot), AuditFile)
}

// PendingPath 是落进看板目录的**派生**「待你拍板」列。
//
// 复用 store/board.Dir 而不是自己拼 `.seelex/board`：看板落点只有一个事实源，
// 落点一改这里必须跟着改，不许出现第二份目录约定。
func PendingPath(projectRoot string) string {
	return filepath.Join(storeboard.Dir(projectRoot), PendingFile)
}

// Append 追加一批条目并重建派生件，返回真正入账的条数。
//
// 整批要么全进、要么全不进：任何一条校验不过都不写盘（写了就是一笔残缺的账）。
//
// 旧账本（`decisions.jsonl`）在盘上时这里**硬失败**：见 `checkLegacy`。唯一的例外
// 是 `MigrateLegacy` 自己——它要搬的源就是那份老文件，守卫若不让路，迁移永远做不成。
func Append(projectRoot string, entries []dto.DecisionEntry) (int, error) {
	return appendEntries(projectRoot, entries, false)
}

func appendEntries(projectRoot string, entries []dto.DecisionEntry, migrating bool) (int, error) {
	if err := storeboard.ValidateProjectRoot(projectRoot); err != nil {
		return 0, err
	}
	if len(entries) == 0 {
		return 0, nil
	}
	if len(entries) > MaxBatch {
		return 0, fmt.Errorf("决策账本: 本次追加 %d 条越界（上限 %d）", len(entries), MaxBatch)
	}
	path := Path(projectRoot)
	if !migrating {
		// 旧账本守卫放在拿锁之前：这是"事实流是否完整"的判断，凑不出答案时不该先排队。
		if err := checkLegacy(projectRoot); err != nil {
			return 0, err
		}
	}
	// 复用看板的按路径分片锁：同一物理文件只能有一把锁，两套锁等于没锁。
	lock := storeboard.Mutex(path)
	lock.Lock()
	defer lock.Unlock()

	if err := os.MkdirAll(Dir(projectRoot), 0o700); err != nil {
		return 0, fmt.Errorf("决策账本: 建目录 %s: %w", Dir(projectRoot), err)
	}
	raw, err := readForAppend(projectRoot, path, migrating)
	if err != nil {
		return 0, err
	}
	state := newFoldState()
	for _, row := range raw {
		state.apply(row)
	}

	prepared := make([]dto.DecisionEntry, 0, len(entries))
	for index, entry := range entries {
		if entry.Schema == 0 {
			entry.Schema = Schema
		}
		if err := entry.Validate(); err != nil {
			return 0, fmt.Errorf("决策账本: 第 %d 条不入账: %w", index+1, err)
		}
		if entry.Kind == dto.DecisionKindProposal {
			// 开点这一刻的信息面指纹就是原件：后来的更正会让「现算值」与它不同，
			// 审计据此指出「这张卡片开点后被改过」。所以它由落盘侧盖章，不信任调用方。
			entry.ProposalDigest = dto.DecisionProposalDigest(entry)
		}
		if entry.Kind == dto.DecisionKindRollback && strings.TrimSpace(entry.RollbackOf) == "" {
			// §3.2 的 `rollbackOf` 由落盘侧从通用链接 `ref` 派生：调用方只写一处，
			// 磁盘上两个键恒等——审计既可以直接 grep `rollbackOf`，也不会出现
			// 「ref 指 cp-1、rollbackOf 指 cp-2」这种自相矛盾的行。
			entry.RollbackOf = entry.Ref
		}
		if _, exists := state.lookup(entry.ID); exists {
			return 0, fmt.Errorf("%w: 条目 %q 已在账本里（改错请追加 correction，不要重写同一条）",
				ErrDuplicateID, entry.ID)
		}
		if err := checkAgainstLedger(entry, state); err != nil {
			return 0, err
		}
		state.apply(entry)
		prepared = append(prepared, entry)
	}
	if err := appendRows(path, prepared); err != nil {
		return 0, err
	}
	if err := writeDerived(projectRoot, migrating); err != nil {
		// 事实已经落盘。派生件写不出来只是视图过期，不回滚事实、也不让调用方
		// 以为没记上：下一次 Append / WriteDerived 会重建。
		log.Printf("决策账本: 派生件重写失败（事实已追加，视图待重建）：%v", err)
	}
	return len(prepared), nil
}

// checkAgainstLedger 做跨行校验：引用必须指得动、结案必须对着提案、结论必须
// 在选项里、指纹必须与「当前折出来的提案」一致。
func checkAgainstLedger(entry dto.DecisionEntry, state *foldState) error {
	switch entry.Kind {
	case dto.DecisionKindProposal, dto.DecisionKindCheckpoint:
		// 提案开点、checkpoint 立点都不指向既有条目（后者捕获的是「现在的现场」）。
		return nil
	}
	target, ok := state.lookup(entry.Ref)
	if !ok {
		return fmt.Errorf("%w: 条目 %q 的 Ref %q 不在账本里（不接受悬空引用）",
			ErrRefNotFound, entry.ID, entry.Ref)
	}
	switch entry.Kind {
	case dto.DecisionKindDecision:
		if target.Entry.Kind != dto.DecisionKindProposal {
			return fmt.Errorf("%w: 结案条目 %q 指向的 %q 是 %s，不是 proposal",
				ErrRefKind, entry.ID, entry.Ref, target.Entry.Kind)
		}
		if target.Closed {
			return fmt.Errorf("%w: 决策点 %q 已由 %q 结案（要改结论请追加 correction）",
				ErrAlreadyClosed, entry.Ref, target.ClosedBy)
		}
		if !offersOption(target.Entry, entry.Chosen) {
			return fmt.Errorf("%w: 条目 %q 的结论 %q 不在决策点给出的选项里（%s）",
				ErrChosenNotOffered, entry.ID, entry.Chosen, optionIDs(target.Entry))
		}
		if want := dto.DecisionProposalDigest(target.Entry); entry.ProposalDigest != want {
			return fmt.Errorf("%w: 条目 %q 记录 %q，提案当前是 %q（信息面在开点后被改过，请重新开卡片再拍）",
				ErrDigestMismatch, entry.ID, entry.ProposalDigest, want)
		}
	case dto.DecisionKindCorrection:
		// 更正可以指向任何条目（含结案条目与 checkpoint）。
	case dto.DecisionKindRollback:
		if target.Entry.Kind != dto.DecisionKindCheckpoint {
			return fmt.Errorf("%w: 回滚条目 %q 指向的 %q 是 %s，不是 checkpoint",
				ErrRefKind, entry.ID, entry.Ref, target.Entry.Kind)
		}
	case dto.DecisionKindOrphanDispose:
		if target.Entry.Kind != dto.DecisionKindProposal {
			return fmt.Errorf("%w: 孤儿处置条目 %q 指向的 %q 是 %s，不是 proposal",
				ErrRefKind, entry.ID, entry.Ref, target.Entry.Kind)
		}
		if target.Closed {
			return fmt.Errorf("%w: 决策点 %q 已由 %q 处置过", ErrAlreadyClosed, entry.Ref, target.ClosedBy)
		}
	}
	return nil
}

func offersOption(entry dto.DecisionEntry, chosen string) bool {
	for _, option := range entry.Options {
		if option.ID == chosen {
			return true
		}
	}
	return false
}

func optionIDs(entry dto.DecisionEntry) string {
	ids := make([]string, 0, len(entry.Options))
	for _, option := range entry.Options {
		ids = append(ids, option.ID)
	}
	return strings.Join(ids, "/")
}

// ReadAll 返回事实流里的**全部行**（文件序、不折叠）。
//
// 这是审计唯一的入口：任何"当前视图"都是它的派生物，不许反过来当事实读。
//
// 进来之前先过 `checkLegacy`：目录里有非空 `decisions.jsonl`（换名前的落点）时
// 硬失败，而不是把"只看得到 ledger.jsonl"当成"账本就这么多"——那正是
// 复核报告判据 6① 查到的静默丢弃（`ReadAll` 曾返回 0 行 + err=nil）。
func ReadAll(projectRoot string) ([]dto.DecisionEntry, error) {
	return readAll(projectRoot, false)
}

// readAll 是 ReadAll 的实体。migrating=true 只由迁移路径传入：那一刻老文件还在，
// 而它的行已经全在 ledger.jsonl 里了（迁移是"先入账、后改名"）。
func readAll(projectRoot string, migrating bool) ([]dto.DecisionEntry, error) {
	if err := storeboard.ValidateProjectRoot(projectRoot); err != nil {
		return nil, err
	}
	if !migrating {
		if err := checkLegacy(projectRoot); err != nil {
			return nil, err
		}
	}
	data, err := os.ReadFile(Path(projectRoot))
	if errors.Is(err, fs.ErrNotExist) {
		var absent []dto.DecisionEntry
		return absent, nil
	}
	if err != nil {
		return nil, err
	}
	return decodeRows(data)
}

// Ledger 是绑到某个项目根的账本句柄。
//
// 为什么要一个句柄：上层适配器（`application/decision.CheckpointRecorder`）要按
// **窄接口**持有账本，而 `application/**` 不许 import `store/**`——句柄让上层只认
// 一个方法集，具体落点在装配处注入。
type Ledger struct {
	ProjectRoot string
}

// NewLedger 构造账本句柄。
func NewLedger(projectRoot string) *Ledger {
	return &Ledger{ProjectRoot: projectRoot}
}

// Append 追加一批条目（语义与包级 Append 完全一致，只是把项目根收进句柄）。
func (ledger *Ledger) Append(entries []dto.DecisionEntry) (int, error) {
	if ledger == nil {
		return 0, errors.New("决策账本: nil ledger（没有落点，不许静默丢事实）")
	}
	return Append(ledger.ProjectRoot, entries)
}

// ReadAll 读事实流全文（文件序）。
func (ledger *Ledger) ReadAll() ([]dto.DecisionEntry, error) {
	if ledger == nil {
		return nil, errors.New("决策账本: nil ledger")
	}
	return ReadAll(ledger.ProjectRoot)
}

// Pending 读「待你拍板」列。
func (ledger *Ledger) Pending() ([]dto.DecisionEntry, error) {
	if ledger == nil {
		return nil, errors.New("决策账本: nil ledger")
	}
	return PendingOf(ledger.ProjectRoot)
}

// Rewrite 是**显式拒绝**：账本不提供"改写既有行"的能力。
//
// 为什么留一个只会返回错误的方法，而不是干脆不写：append-only 若只靠"我们
// 没实现它"来保证，就没有任何测试能钉住它——下一个人加一个 Rewrite 也不会
// 变红。有这个方法，`TestRewriteAndDeleteAreRejected` 才能把拒绝写成事实。
func Rewrite(string, []dto.DecisionEntry) error {
	return ErrAppendOnly
}

// Delete 同上：删条目只能靠追加裁决（correction / orphan_dispose）。
func Delete(string, string) error {
	return ErrAppendOnly
}

// readForAppend 读"追加前"的全量事实（并在打开追加口之前过旧账本守卫）。
//
// 守卫必须在这里而不是只在 ReadAll：Append 是唯一会**写**事实的入口，若它只读
// ledger.jsonl 就往里追加，老文件里的行会永远停在老文件里，而新账本从半截开始
// ——既读不到、也迁不了、更没人被告知。
//
// migrating=true 只由 `MigrateLegacy` 传入：那一刻老文件正是被搬的源。
func readForAppend(projectRoot, path string, migrating bool) ([]dto.DecisionEntry, error) {
	if !migrating {
		if err := checkLegacy(projectRoot); err != nil {
			return nil, err
		}
	}
	handle, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, fmt.Errorf("决策账本: 打开 %s: %w", path, err)
	}
	defer handle.Close()
	if err := storeroot.TruncateCrashTail(handle); err != nil {
		return nil, fmt.Errorf("决策账本: 修残尾 %s: %w", path, err)
	}
	if _, err := handle.Seek(0, io.SeekStart); err != nil {
		return nil, err
	}
	data, err := io.ReadAll(handle)
	if err != nil {
		return nil, err
	}
	return decodeRows(data)
}

func appendRows(path string, rows []dto.DecisionEntry) error {
	buffer := make([]byte, 0, len(rows)*256)
	for _, row := range rows {
		line, err := json.Marshal(row)
		if err != nil {
			return fmt.Errorf("决策账本: 编码条目 %q: %w", row.ID, err)
		}
		buffer = append(buffer, line...)
		buffer = append(buffer, '\n')
	}
	handle, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return fmt.Errorf("决策账本: 打开追加口 %s: %w", path, err)
	}
	if _, err := handle.Write(buffer); err != nil {
		handle.Close()
		return fmt.Errorf("决策账本: 追加写 %s: %w", path, err)
	}
	if err := handle.Sync(); err != nil {
		handle.Close()
		return fmt.Errorf("决策账本: fsync %s: %w", path, err)
	}
	return handle.Close()
}

// decodeRows 解 JSONL：完整行坏了就报错（账本是事实流，不静默跳过脏行），
// 末尾没有换行的半行是崩溃残尾，视为未提交（与 store/root.TruncateCrashTail 同一口径）。
func decodeRows(data []byte) ([]dto.DecisionEntry, error) {
	rows := make([]dto.DecisionEntry, 0, 16)
	start := 0
	line := 0
	for index := 0; index < len(data); index++ {
		if data[index] != '\n' {
			continue
		}
		segment := bytes.TrimSpace(data[start:index])
		start = index + 1
		line++
		if len(segment) == 0 {
			continue
		}
		var row dto.DecisionEntry
		if err := json.Unmarshal(segment, &row); err != nil {
			return nil, fmt.Errorf("决策账本: 第 %d 行不是合法 JSON（不静默跳过脏行）: %w", line, err)
		}
		if err := checkRowOnRead(row, line); err != nil {
			return nil, err
		}
		rows = append(rows, row)
	}
	return rows, nil
}

// checkRowOnRead 是**读面**的门：这个文件里只许有本词表的条目。
//
// 为什么读也要校验：落点只有一个文件（`.seelex/decisions/ledger.jsonl`），而这个
// 路径在 `wi-p5-checkpoint` 阶段被 `application/hitl/checkpoint` 的过渡账本用过，
// 它写的是另一种形状（`{decision_id, kind:"checkpoint.rollback", …}`，没有
// `decisionID`，kind 也不在词表里）。只要有人再把它接上，两种形状就会混进同一条
// 事实流——而混过的账本再也回答不了"谁在什么信息下拍了什么板"。
//
// 所以读面必须在第一行就报错，而不是把外来行悄悄折进「当前视图」。
func checkRowOnRead(row dto.DecisionEntry, line int) error {
	if row.Schema != 0 && row.Schema != dto.DecisionSchema {
		return fmt.Errorf("决策账本: 第 %d 行 schema=%d，本版本只读得动 %d（旧账本不许写进新落点）",
			line, row.Schema, dto.DecisionSchema)
	}
	if strings.TrimSpace(row.ID) == "" {
		return fmt.Errorf("决策账本: 第 %d 行没有 decisionID（这不是决策账本条目：有第二个写入者往同一路径写？）", line)
	}
	if !dto.IsDecisionKind(row.Kind) {
		return fmt.Errorf("决策账本: 第 %d 行 kind=%q 不在词表里（%s）：外来形状不许混进事实流",
			line, row.Kind, strings.Join(dto.DecisionKinds(), "/"))
	}
	return nil
}
