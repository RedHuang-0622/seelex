package decision

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/RedHuang-0622/seelex/contract/dto"
)

// writeLegacyFile 按"老账本"的形状造文件：JSONL、一行一条、UTF-8。
//
// 老文件必须是**形状合法**的（能过 `checkRowOnRead`），否则用例证明的就不是
// "合法历史被静默丢弃"，而是"脏文件被拒"——那是另一件事。
func writeLegacyFile(t *testing.T, root string, entries ...dto.DecisionEntry) []byte {
	t.Helper()
	if err := os.MkdirAll(Dir(root), 0o700); err != nil {
		t.Fatalf("建账本目录: %v", err)
	}
	data := make([]byte, 0, len(entries)*256)
	for _, entry := range entries {
		line, err := json.Marshal(entry)
		if err != nil {
			t.Fatalf("编码老账本条目 %q: %v", entry.ID, err)
		}
		data = append(data, line...)
		data = append(data, '\n')
	}
	if err := os.WriteFile(LegacyPath(root), data, 0o600); err != nil {
		t.Fatalf("写老账本: %v", err)
	}
	return data
}

// ── 用例 11：旧文件名账本不再被静默忽略 ───────────────────────────────────────

// TestLegacyFileNameIsNotSilentlyIgnored 钉住复核报告判据 6① 的修法：
// `47dceb9b` 把落点从 `decisions.jsonl` 换到 `ledger.jsonl`，但老文件既没人读、
// 也没人迁、也没人报错——`ReadAll` 在老文件存在时返回 **0 行 + err=nil**，
// 已拍过的板从审计里凭空消失。
//
// 现在：非空老文件存在时，读面（ReadAll / PendingOf）与写面（Append）一律**硬失败**，
// 错误里带两个路径 + 行数 + 迁移口；空老文件不拦（没有事实会消失）。
func TestLegacyFileNameIsNotSilentlyIgnored(t *testing.T) {
	t.Run("只有老文件时读面不再撒谎", func(t *testing.T) {
		root := t.TempDir()
		legacy := proposal("dec-old", baseAt, dto.DecisionImpactHigh, dto.DecisionIrreversible, "老账本里的决策点")
		writeLegacyFile(t, root, legacy)

		rows, err := ReadAll(root)
		if err == nil {
			t.Fatalf("旧账本存在时 ReadAll 必须报错，实际返回 rows=%d err=nil（这就是静默丢弃）", len(rows))
		}
		if !errors.Is(err, ErrLegacyLedgerPresent) {
			t.Fatalf("ReadAll 应返回 ErrLegacyLedgerPresent，实际 %v", err)
		}
		if rows != nil {
			t.Fatalf("报错时不许再返回行（会诱导调用方当成空账本）：%+v", rows)
		}
		for _, want := range []string{LegacyPath(root), Path(root), MigratedLegacyPath(root), "MigrateLegacy"} {
			if !strings.Contains(err.Error(), want) {
				t.Fatalf("错误信息应指路 %q，实际 %q", want, err.Error())
			}
		}

		pending, err := PendingOf(root)
		if err == nil {
			t.Fatalf("旧账本存在时 PendingOf 必须报错，实际 pending=%d err=nil", len(pending))
		}
		if !errors.Is(err, ErrLegacyLedgerPresent) {
			t.Fatalf("PendingOf 应返回 ErrLegacyLedgerPresent，实际 %v", err)
		}

		if _, err := Append(root, []dto.DecisionEntry{
			proposal("dec-new", baseAt+1, dto.DecisionImpactLow, dto.DecisionReversible, "新决策点"),
		}); !errors.Is(err, ErrLegacyLedgerPresent) {
			t.Fatalf("旧账本存在时 Append 应被拒（否则新账本从半截开始），实际 %v", err)
		}
		if _, err := os.Stat(Path(root)); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("被拒的追加不该创建 ledger.jsonl（stat err=%v）", err)
		}
		if rows := mustNonBlankLines(t, LegacyPath(root)); rows != 1 {
			t.Fatalf("老账本原件应原封不动（1 行），实际 %d 行", rows)
		}
	})

	t.Run("老文件与新账本并存也不许只读一半", func(t *testing.T) {
		root := t.TempDir()
		mustAppend(t, root, proposal("dec-new", baseAt, dto.DecisionImpactLow, dto.DecisionReversible, "新账本里的决策点"))
		writeLegacyFile(t, root,
			proposal("dec-old", baseAt-1000, dto.DecisionImpactHigh, dto.DecisionIrreversible, "老账本里的决策点"))

		if rows, err := ReadAll(root); err == nil {
			t.Fatalf("老文件还在时必须报错，实际读成 %d 行（会把 2 条事实的账报成 1 条）", len(rows))
		}
		before, err := os.ReadFile(Path(root))
		if err != nil {
			t.Fatalf("读事实流: %v", err)
		}
		if _, err := Append(root, []dto.DecisionEntry{
			proposal("dec-newer", baseAt+1, dto.DecisionImpactLow, dto.DecisionReversible, "又一张卡片"),
		}); !errors.Is(err, ErrLegacyLedgerPresent) {
			t.Fatalf("老文件还在时 Append 应被拒，实际 %v", err)
		}
		after, err := os.ReadFile(Path(root))
		if err != nil {
			t.Fatalf("读事实流: %v", err)
		}
		if !bytes.Equal(before, after) {
			t.Fatal("被拒的追加不该动 ledger.jsonl 的一个字节")
		}
	})

	t.Run("空的老文件不拦路（没有事实会消失）", func(t *testing.T) {
		root := t.TempDir()
		if err := os.MkdirAll(Dir(root), 0o700); err != nil {
			t.Fatalf("建账本目录: %v", err)
		}
		if err := os.WriteFile(LegacyPath(root), nil, 0o600); err != nil {
			t.Fatalf("写空老账本: %v", err)
		}
		rows, err := ReadAll(root)
		if err != nil {
			t.Fatalf("空老文件不该拦路（否则一次 touch 就能锁死账本）：%v", err)
		}
		if len(rows) != 0 {
			t.Fatalf("空账本应读成 0 行，实际 %d 行", len(rows))
		}
		mustAppend(t, root, proposal("dec-1", baseAt, dto.DecisionImpactLow, dto.DecisionReversible, "第一张卡片"))
	})
}

// ── 用例 12：显式迁移口 ─────────────────────────────────────────────────────

// TestMigrateLegacyMovesRowsAndArchivesOldFile 钉住迁移的三条守恒：
// 行数守恒（迁移前 2 行 → 迁移后 2 行）、内容守恒（ID 与文件序不变）、
// 原件守恒（`decisions.jsonl` → `decisions.jsonl.migrated`，一个字节不改）。
//
// 还钉住"迁移是一次显式决断"：迁移**前后都要有人调用**，绝不隐式发生
// （用例里先证明迁移前读面是红的，再证明迁移后是绿的）。
func TestMigrateLegacyMovesRowsAndArchivesOldFile(t *testing.T) {
	root := t.TempDir()
	oldProposal := proposal("dec-old", baseAt, dto.DecisionImpactHigh, dto.DecisionIrreversible, "老账本里的决策点")
	oldDecision := decisionRow("dec-old-done", baseAt+1000, "dec-old", "stop", dto.DecisionProposalDigest(oldProposal))
	original := writeLegacyFile(t, root, oldProposal, oldDecision)

	if _, err := ReadAll(root); !errors.Is(err, ErrLegacyLedgerPresent) {
		t.Fatalf("迁移前读面必须是红的，实际 %v", err)
	}

	moved, err := MigrateLegacy(root)
	if err != nil {
		t.Fatalf("迁移失败: %v", err)
	}
	if moved != 2 {
		t.Fatalf("迁移应入账 2 行，实际 %d", moved)
	}

	rows, err := ReadAll(root)
	if err != nil {
		t.Fatalf("迁移后读面应转绿，实际 %v", err)
	}
	if len(rows) != len([]dto.DecisionEntry{oldProposal, oldDecision}) {
		t.Fatalf("行数不守恒：老账本 2 行，迁移后读到 %d 行", len(rows))
	}
	if rows[0].ID != "dec-old" || rows[1].ID != "dec-old-done" {
		t.Fatalf("迁移应保留文件序与 ID：%q, %q", rows[0].ID, rows[1].ID)
	}
	if rows[1].Chosen != "stop" || rows[1].Ref != "dec-old" {
		t.Fatalf("迁移后结案行字段走样：%+v", rows[1])
	}

	if _, err := os.Stat(LegacyPath(root)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("老文件应已改名，实际仍在（stat err=%v）", err)
	}
	archived, err := os.ReadFile(MigratedLegacyPath(root))
	if err != nil {
		t.Fatalf("归档件 decisions.jsonl.migrated 应存在: %v", err)
	}
	if !bytes.Equal(archived, original) {
		t.Fatal("归档件必须与迁移前的老文件逐字节相同（审计要能追到迁移现场）")
	}
	if _, err := os.Stat(AuditPath(root)); err != nil {
		t.Fatalf("迁移走 Append，派生审计清单应已重建：%v", err)
	}

	// 幂等：没有老文件可迁时直说，不假装成功。
	if _, err := MigrateLegacy(root); !errors.Is(err, ErrNoLegacyLedger) {
		t.Fatalf("第二次迁移应返回 ErrNoLegacyLedger，实际 %v", err)
	}
	// 归档件已存在时不许覆盖（那是上一次迁移的审计现场）。
	writeLegacyFile(t, root, proposal("dec-older", baseAt-2000, dto.DecisionImpactLow, dto.DecisionReversible, "更老的卡片"))
	if _, err := MigrateLegacy(root); !errors.Is(err, ErrLegacyArchiveExists) {
		t.Fatalf("归档件已存在时应拒绝覆盖，实际 %v", err)
	}
}

// TestMigrateLegacyRejectsForeignRows 钉住迁移面与读面同一套口径：
// 老文件里混进外来形状（checkpoint 过渡账本行 / 缺 decisionID / kind 不在词表）
// 时整次迁移被**显式拒绝**——不跳过、不改名、不在 ledger.jsonl 里留半笔账。
func TestMigrateLegacyRejectsForeignRows(t *testing.T) {
	cases := []struct {
		name string
		line string
		want []string
	}{
		{
			name: "过渡账本的真实形状（at 是 RFC3339 字符串）",
			line: `{"decision_id":"cp-1","at":"2026-11-02T02:00:00Z","actor":"driver",` +
				`"kind":"checkpoint.rollback","option":"rollback","outcome":"restored"}`,
		},
		{
			name: "字段类型合法但 kind 不在词表里",
			line: `{"decisionID":"cp-1","at":1700000000000,"actor":{"kind":"system"},` +
				`"kind":"checkpoint.rollback","outcome":"restored"}`,
			want: []string{"checkpoint.rollback"},
		},
		{
			name: "缺 decisionID",
			line: `{"at":1700000000000,"actor":{"kind":"system"},"kind":"rollback","outcome":"restored"}`,
			want: []string{"decisionID"},
		},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			root := t.TempDir()
			if err := os.MkdirAll(Dir(root), 0o700); err != nil {
				t.Fatalf("建账本目录: %v", err)
			}
			content := mustJSONLine(t, proposal("dec-old", baseAt, dto.DecisionImpactLow, dto.DecisionReversible, "老卡片")) +
				test.line + "\n"
			if err := os.WriteFile(LegacyPath(root), []byte(content), 0o600); err != nil {
				t.Fatalf("写老账本: %v", err)
			}

			moved, err := MigrateLegacy(root)
			if err == nil {
				t.Fatalf("外来行必须被显式拒绝，实际迁移成功 %d 行", moved)
			}
			if !strings.Contains(err.Error(), "第 2 行") {
				t.Fatalf("拒绝理由应带行号，实际 %q", err.Error())
			}
			for _, want := range test.want {
				if !strings.Contains(err.Error(), want) {
					t.Fatalf("拒绝理由应包含 %q，实际 %q", want, err.Error())
				}
			}
			if moved != 0 {
				t.Fatalf("被拒的迁移不该入账任何一行，实际 %d 行", moved)
			}
			if _, err := os.Stat(LegacyPath(root)); err != nil {
				t.Fatalf("被拒的迁移不该动老文件: %v", err)
			}
			if _, err := os.Stat(MigratedLegacyPath(root)); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("被拒的迁移不该产生归档件（stat err=%v）", err)
			}
			if _, err := os.Stat(Path(root)); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("被拒的迁移不该创建 ledger.jsonl（stat err=%v）", err)
			}
		})
	}
}

// TestLegacyPathsShareTheLedgerDirectory 钉住落点：归档件与事实流同目录，
// 且文件名逐字是 `decisions.jsonl` / `decisions.jsonl.migrated`（手改会破坏迁移指引）。
func TestLegacyPathsShareTheLedgerDirectory(t *testing.T) {
	root := t.TempDir()
	if got := filepath.Base(LegacyPath(root)); got != "decisions.jsonl" {
		t.Fatalf("旧文件名应是 decisions.jsonl，实际 %q", got)
	}
	if got := filepath.Base(MigratedLegacyPath(root)); got != "decisions.jsonl.migrated" {
		t.Fatalf("归档名应是 decisions.jsonl.migrated，实际 %q", got)
	}
	if filepath.Dir(LegacyPath(root)) != filepath.Dir(Path(root)) {
		t.Fatalf("旧账本必须与事实流同目录：%s vs %s", LegacyPath(root), Path(root))
	}
}

func mustJSONLine(t *testing.T, entry dto.DecisionEntry) string {
	t.Helper()
	line, err := json.Marshal(entry)
	if err != nil {
		t.Fatalf("编码条目 %q: %v", entry.ID, err)
	}
	return string(line) + "\n"
}

func mustNonBlankLines(t *testing.T, path string) int {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("读 %s: %v", path, err)
	}
	return countNonBlankLines(data)
}
