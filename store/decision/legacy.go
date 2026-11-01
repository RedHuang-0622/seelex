package decision

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	storeboard "github.com/RedHuang-0622/seelex/store/board"
)

// legacyFileName 是 `47dceb9b` 之前的账本文件名。
//
// 为什么这个常量必须存在：`47dceb9b` 把落点从 `decisions.jsonl` 改成
// `ledger.jsonl` 时没留兼容口——凡是在 `eb2758fc..47dceb9b` 之间跑过宿主的项目根，
// 都会留下一个**非空**的 `decisions.jsonl`，而新代码只读 `ledger.jsonl`。后果是
// 已有裁决历史「读 0 行 + err=nil」地凭空消失（复核报告
// `docs/2026-11-02-hitl-decision-ledger/review-47dceb9b.md` 判据 6①）。
// 账本是审计的唯一事实流，所以这里从"静默忽略"改成"硬失败 + 显式迁移口"。
const legacyFileName = "decisions.jsonl"

// migratedLegacySuffix 是迁移后的归档后缀：**保留原件**（审计要能追到迁移前的
// 字节），只改名不删除。
const migratedLegacySuffix = ".migrated"

var (
	// ErrLegacyLedgerPresent 是读/写面撞见旧文件名账本时的唯一返回。
	ErrLegacyLedgerPresent = errors.New(
		"决策账本: 目录里有旧文件名账本 decisions.jsonl，而本版本只读 ledger.jsonl —— 这些行不会被读，也不许被静默丢弃")
	// ErrNoLegacyLedger 表示没有需要迁移的旧账本（迁移是幂等的：没东西可搬就直说）。
	ErrNoLegacyLedger = errors.New("决策账本: 没有需要迁移的旧账本 decisions.jsonl")
	// ErrLegacyArchiveExists 拒绝覆盖上一次迁移留下的归档件（那是审计现场）。
	ErrLegacyArchiveExists = errors.New("决策账本: 上一次迁移的归档件 decisions.jsonl.migrated 已存在")
)

// LegacyPath 是旧文件名账本的落点（`<项目根>/.seelex/decisions/decisions.jsonl`）。
func LegacyPath(projectRoot string) string {
	return filepath.Join(Dir(projectRoot), legacyFileName)
}

// MigratedLegacyPath 是旧账本迁移后的归档名（`decisions.jsonl.migrated`）。
func MigratedLegacyPath(projectRoot string) string {
	return LegacyPath(projectRoot) + migratedLegacySuffix
}

// checkLegacy 是读面/写面进入前的守卫：目录里有**非空**旧账本 → 硬失败。
//
// 为什么"非空"才拦：空文件里没有事实会消失，拦它只会让一次 `New-Item` 把账本锁死；
// 而非空旧文件被忽略 = 已拍过的板从审计里消失，这是不可接受的静默。
//
// 为什么错误信息要写路径和迁移办法：这份错误是给"半年后接手的人"看的，他需要
// 一眼看出「哪份文件、多少行、怎么搬」，而不是去翻本文件。
func checkLegacy(projectRoot string) error {
	path := LegacyPath(projectRoot)
	info, err := os.Stat(path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		return fmt.Errorf("决策账本: 检查旧账本 %s: %w", path, err)
	}
	if info.IsDir() {
		return fmt.Errorf("%w: %s 是个目录（这里应该是一个 JSONL 文件）", ErrLegacyLedgerPresent, path)
	}
	if info.Size() == 0 {
		return nil
	}
	return fmt.Errorf("%w：%s（%d 字节 / 约 %d 行）。请显式迁移 —— decision.MigrateLegacy(项目根) "+
		"会把行搬进 %s 并把旧文件改名为 %s（保留原件）；确认里面没有事实时才可手工删除该文件",
		ErrLegacyLedgerPresent, path, info.Size(), countLinesBestEffort(path),
		Path(projectRoot), MigratedLegacyPath(projectRoot))
}

// MigrateLegacy 把旧文件名账本的行显式搬进 `ledger.jsonl`，返回真正入账的条数。
//
// 为什么必须是**显式调用**而不是在 ReadAll 里顺手迁：迁移是一次有人签字的事实
// 变更（落点换了、归档件多了一份）。替用户默认做掉，等于替他改审计现场。
//
// 顺序刻意是「先入账、后改名」：
//   - 先改名再入账的风险是——入账中途失败时事实既不在 `ledger.jsonl` 也不在原名
//     文件上，一笔账被弄丢；
//   - 先入账后改名的风险只是——入账成功而改名失败时，再调一次会因 ID 重复被拒
//     （ErrDuplicateID），但**事实已经在账本里**，人只需按错误提示手工改名。
//
// 逐行过 `decodeRows`（与读面同一口径）：脏行、外来形状的行一律拒绝**整次**迁移，
// 不跳过——跳过就是又一次静默丢弃。
func MigrateLegacy(projectRoot string) (int, error) {
	if err := storeboard.ValidateProjectRoot(projectRoot); err != nil {
		return 0, err
	}
	legacy := LegacyPath(projectRoot)
	archive := MigratedLegacyPath(projectRoot)
	data, err := os.ReadFile(legacy)
	if errors.Is(err, fs.ErrNotExist) {
		return 0, fmt.Errorf("%w: %s", ErrNoLegacyLedger, legacy)
	}
	if err != nil {
		return 0, fmt.Errorf("决策账本: 读旧账本 %s: %w", legacy, err)
	}
	if _, err := os.Stat(archive); err == nil {
		return 0, fmt.Errorf("%w: %s（请先人工处置这份归档，迁移不覆盖审计现场）",
			ErrLegacyArchiveExists, archive)
	} else if !errors.Is(err, fs.ErrNotExist) {
		return 0, fmt.Errorf("决策账本: 检查归档 %s: %w", archive, err)
	}

	rows, err := decodeRows(data)
	if err != nil {
		return 0, fmt.Errorf("决策账本: 旧账本 %s 不可迁移（整次拒绝，不跳过任何一行；旧文件未动）: %w", legacy, err)
	}

	moved := 0
	for start := 0; start < len(rows); start += MaxBatch {
		end := start + MaxBatch
		if end > len(rows) {
			end = len(rows)
		}
		// 走 Append 的实体（migrating=true）而不是自己写盘：现词表的校验
		// （schema/kind/引用/结论/指纹/去重）与派生件重建都只有一份实现，
		// 迁移没有第二条写入路径；让路只让"老文件还在"这一条守卫。
		count, appendErr := appendEntries(projectRoot, rows[start:end], true)
		if appendErr != nil {
			return moved, fmt.Errorf("决策账本: 旧账本第 %d..%d 行搬进 %s 失败（已入账 %d 行；旧文件**未改名**，别手工删）: %w",
				start+1, end, Path(projectRoot), moved, appendErr)
		}
		moved += count
	}

	if err := os.Rename(legacy, archive); err != nil {
		return moved, fmt.Errorf("决策账本: 事实已入账 %s（%d 行），但旧文件改名为 %s 失败（请手工改名）: %w",
			Path(projectRoot), moved, archive, err)
	}
	// 老文件已经不在了，这个时候重建派生件不会再被守卫挡（事实全在，视图必须跟上）。
	if err := WriteDerived(projectRoot); err != nil {
		return moved, fmt.Errorf("决策账本: 迁移已入账 %d 行、老文件已改名为 %s，但派生件重建失败（下次 Append/WriteDerived 会重建）: %w",
			moved, archive, err)
	}
	return moved, nil
}

// countLinesBestEffort 只为错误信息里的"约 N 行"服务：读不出来就退化成字节数。
func countLinesBestEffort(path string) int {
	data, err := os.ReadFile(path)
	if err != nil {
		return 0
	}
	return countNonBlankLines(data)
}

// countNonBlankLines 按 JSONL 口径数事实行（空行不算事实）。
func countNonBlankLines(data []byte) int {
	count := 0
	for _, line := range strings.Split(string(data), "\n") {
		if strings.TrimSpace(line) != "" {
			count++
		}
	}
	return count
}
