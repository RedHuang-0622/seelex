package decision

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/RedHuang-0622/seelex/contract/dto"
)

const baseAt int64 = 1_700_000_000_000 // 2023-11-14T22:13:20Z

func proposal(id string, at int64, level, reversibility, question string) dto.DecisionEntry {
	return dto.DecisionEntry{
		Schema:   dto.DecisionSchema,
		ID:       id,
		At:       at,
		Kind:     dto.DecisionKindProposal,
		Session:  "sess-a",
		Actor:    dto.DecisionActor{Kind: dto.DecisionActorAgent, Name: "driver", Session: "sess-a"},
		Question: question,
		Options: []dto.DecisionOption{
			{ID: "accept", Label: "接受"},
			{ID: "stop", Label: "停止"},
		},
		Worst: dto.DecisionImpact{
			Level:    level,
			Summary:  "改动落在主工作区，无法一键回退",
			Paths:    []string{"backend/tool/registry/async_exec.go"},
			Commands: []string{"git rebase"},
		},
		Reversibility: reversibility,
		Evidence: []dto.DecisionEvidence{
			{Grade: dto.DecisionEvidenceProof, Ref: "docs/arch/hitl-control-plane.md#L120"},
			{Grade: dto.DecisionEvidenceFact, Ref: "go build ./... 退出码 0"},
		},
	}
}

func decisionRow(id string, at int64, ref, chosen, digest string) dto.DecisionEntry {
	return dto.DecisionEntry{
		Schema:         dto.DecisionSchema,
		ID:             id,
		At:             at,
		Kind:           dto.DecisionKindDecision,
		Ref:            ref,
		Session:        "sess-a",
		Actor:          dto.DecisionActor{Kind: dto.DecisionActorUser, Name: "主理人", Session: "sess-a", Surface: "gui"},
		Chosen:         chosen,
		Reason:         "先在 worktree 上试，别在主工作区动",
		ProposalDigest: digest,
	}
}

func mustAppend(t *testing.T, root string, entries ...dto.DecisionEntry) {
	t.Helper()
	if _, err := Append(root, entries); err != nil {
		t.Fatalf("追加账本失败: %v", err)
	}
}

// ── 用例 1：append-only 的字节级证明 ───────────────────────────────────────────

// TestAppendOnlyPreservesExistingBytes 钉住"只追加"：第二次追加后，文件的前缀
// 字节与第一次**逐字节相同**（改写会破坏这个前缀）。
func TestAppendOnlyPreservesExistingBytes(t *testing.T) {
	root := t.TempDir()
	mustAppend(t, root, proposal("dec-1", baseAt, dto.DecisionImpactHigh, dto.DecisionReversible, "允许写主工作区？"))

	first, err := os.ReadFile(Path(root))
	if err != nil {
		t.Fatalf("第一次追加后读不到事实流: %v", err)
	}
	mustAppend(t, root, decisionRow("dec-1-done", baseAt+1000, "dec-1", "stop",
		dto.DecisionProposalDigest(proposal("dec-1", baseAt, dto.DecisionImpactHigh, dto.DecisionReversible, "允许写主工作区？"))))

	second, err := os.ReadFile(Path(root))
	if err != nil {
		t.Fatalf("第二次追加后读不到事实流: %v", err)
	}
	if len(second) <= len(first) {
		t.Fatalf("第二次追加没有增长文件（前 %d 字节 / 后 %d 字节）", len(first), len(second))
	}
	if !bytes.HasPrefix(second, first) {
		t.Fatalf("既有行被改写了：前 %d 字节不再是新文件的前缀", len(first))
	}
	if lines := strings.Count(string(second), "\n"); lines != 2 {
		t.Fatalf("事实流应有 2 行（一行追加一行），实际 %d 行", lines)
	}
}

// ── 用例 2：改/删被拒（这就是 append-only 的可测保证） ─────────────────────────

// TestRewriteAndDeleteAreRejected 钉住"改/删被拒"：账本没有任何改写/删除入口，
// 两个显式入口一律返回 ErrAppendOnly，且拒绝对磁盘没有任何副作用。
func TestRewriteAndDeleteAreRejected(t *testing.T) {
	root := t.TempDir()
	entry := proposal("dec-1", baseAt, dto.DecisionImpactHigh, dto.DecisionReversible, "允许写主工作区？")
	mustAppend(t, root, entry)
	before, err := os.ReadFile(Path(root))
	if err != nil {
		t.Fatalf("读事实流: %v", err)
	}

	if err := Rewrite(root, []dto.DecisionEntry{entry}); !errors.Is(err, ErrAppendOnly) {
		t.Fatalf("Rewrite 应返回 ErrAppendOnly，实际 %v", err)
	}
	if err := Delete(root, "dec-1"); !errors.Is(err, ErrAppendOnly) {
		t.Fatalf("Delete 应返回 ErrAppendOnly，实际 %v", err)
	}

	after, err := os.ReadFile(Path(root))
	if err != nil {
		t.Fatalf("读事实流: %v", err)
	}
	if !bytes.Equal(before, after) {
		t.Fatal("被拒的改/删不该动磁盘上的一个字节")
	}
	if rows, err := ReadAll(root); err != nil || len(rows) != 1 {
		t.Fatalf("账本应仍有 1 条事实（rows=%d, err=%v）", len(rows), err)
	}
}

// ── 用例 3：覆盖既有 ID 等于"偷偷改"，必须拒 ──────────────────────────────────

func TestDuplicateIDAppendRejected(t *testing.T) {
	root := t.TempDir()
	entry := proposal("dec-1", baseAt, dto.DecisionImpactHigh, dto.DecisionReversible, "允许写主工作区？")
	mustAppend(t, root, entry)

	rewritten := entry
	rewritten.Question = "改个问法糊过去"
	if _, err := Append(root, []dto.DecisionEntry{rewritten}); !errors.Is(err, ErrDuplicateID) {
		t.Fatalf("重复 ID 追加应被拒（ErrDuplicateID），实际 %v", err)
	}
	rows, err := ReadAll(root)
	if err != nil {
		t.Fatalf("读事实流: %v", err)
	}
	if len(rows) != 1 || rows[0].Question != entry.Question {
		t.Fatalf("账本被改写了：%+v", rows)
	}
}

// ── 用例 4：结案必须对着提案、结论必须在选项里、指纹必须一致 ────────────────────

func TestDecisionMustMatchProposal(t *testing.T) {
	root := t.TempDir()
	entry := proposal("dec-1", baseAt, dto.DecisionImpactHigh, dto.DecisionReversible, "允许写主工作区？")
	mustAppend(t, root, entry)
	digest := dto.DecisionProposalDigest(entry)

	cases := []struct {
		name string
		row  dto.DecisionEntry
		want error
	}{
		{
			name: "悬空引用",
			row: func() dto.DecisionEntry {
				row := decisionRow("x-1", baseAt+1, "dec-404", "stop", digest)
				return row
			}(),
			want: ErrRefNotFound,
		},
		{
			name: "结论不在选项里",
			row:  decisionRow("x-2", baseAt+2, "dec-1", "later", digest),
			want: ErrChosenNotOffered,
		},
		{
			name: "指纹不一致（在另一份信息下拍板）",
			row:  decisionRow("x-3", baseAt+3, "dec-1", "stop", "sha256:deadbeef"),
			want: ErrDigestMismatch,
		},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			if _, err := Append(root, []dto.DecisionEntry{test.row}); !errors.Is(err, test.want) {
				t.Fatalf("应返回 %v，实际 %v", test.want, err)
			}
		})
	}

	mustAppend(t, root, decisionRow("dec-1-done", baseAt+10, "dec-1", "stop", digest))
	if _, err := Append(root, []dto.DecisionEntry{
		decisionRow("dec-1-again", baseAt+11, "dec-1", "accept", digest),
	}); !errors.Is(err, ErrAlreadyClosed) {
		t.Fatalf("二次结案应被拒（ErrAlreadyClosed），实际 %v", err)
	}
}

// ── 用例 5：改错走追加更正，既有行字节不变 ──────────────────────────────────────

func TestCorrectionAppendsInsteadOfRewriting(t *testing.T) {
	root := t.TempDir()
	entry := proposal("dec-1", baseAt, dto.DecisionImpactHigh, dto.DecisionReversible, "允许写主工作区？")
	mustAppend(t, root, entry)
	staleDigest := dto.DecisionProposalDigest(entry)
	before, err := os.ReadFile(Path(root))
	if err != nil {
		t.Fatalf("读事实流: %v", err)
	}

	correction := dto.DecisionEntry{
		Schema: dto.DecisionSchema,
		ID:     "dec-1-fix",
		At:     baseAt + 500,
		Kind:   dto.DecisionKindCorrection,
		Ref:    "dec-1",
		Actor:  dto.DecisionActor{Kind: dto.DecisionActorUser, Name: "主理人", Surface: "gui"},
		Reason: "影响面写轻了：其实会动 dist/bin",
		Worst: dto.DecisionImpact{
			Level:   dto.DecisionImpactCritical,
			Summary: "会覆盖 dist/bin 里已装好的四产物",
		},
	}
	mustAppend(t, root, correction)

	after, err := os.ReadFile(Path(root))
	if err != nil {
		t.Fatalf("读事实流: %v", err)
	}
	if !bytes.HasPrefix(after, before) {
		t.Fatal("更正改写了既有行：append-only 被破坏")
	}
	if rows, err := ReadAll(root); err != nil || len(rows) != 2 {
		t.Fatalf("事实流应有 2 行（原件 + 更正），实际 %d（err=%v）", len(rows), err)
	}

	live, err := ReadLive(root)
	if err != nil {
		t.Fatalf("折账本: %v", err)
	}
	if len(live) != 2 || live[0].CorrectedBy != "dec-1-fix" {
		t.Fatalf("折叠没标出更正来源：%+v", live)
	}
	if live[0].Entry.Worst.Level != dto.DecisionImpactCritical {
		t.Fatalf("更正没覆盖影响面：%+v", live[0].Entry.Worst)
	}
	if got := dto.DecisionProposalDigest(live[0].Entry); got == staleDigest {
		t.Fatal("更正后提案指纹没变：那 decision 的『当时看到什么』就对不上了")
	}

	// 拿更正前的指纹去结案必须被拒：人看到的是旧信息，这张卡片已经过期。
	if _, err := Append(root, []dto.DecisionEntry{
		decisionRow("dec-1-done", baseAt+1000, "dec-1", "stop", staleDigest),
	}); !errors.Is(err, ErrDigestMismatch) {
		t.Fatalf("用过期指纹结案应被拒（ErrDigestMismatch），实际 %v", err)
	}
}

// ── 用例 6：非提案条目的形状校验（缺字段直接拒绝） ─────────────────────────────

func TestEntryValidationRejectsBareRequests(t *testing.T) {
	cases := []struct {
		name string
		row  dto.DecisionEntry
		want string
	}{
		{
			name: "提案没有证据（I2）",
			row: func() dto.DecisionEntry {
				row := proposal("dec-1", baseAt, dto.DecisionImpactLow, dto.DecisionReversible, "要不要？")
				row.Evidence = nil
				return row
			}(),
			want: "没有任何证据",
		},
		{
			name: "提案缺可逆性",
			row: func() dto.DecisionEntry {
				row := proposal("dec-1", baseAt, dto.DecisionImpactLow, "", "要不要？")
				return row
			}(),
			want: "缺可逆性",
		},
		{
			name: "提案自带结论",
			row: func() dto.DecisionEntry {
				row := proposal("dec-1", baseAt, dto.DecisionImpactLow, dto.DecisionReversible, "要不要？")
				row.Chosen = "accept"
				return row
			}(),
			want: "刚开出来就带结论",
		},
		{
			name: "结案缺指纹",
			row:  decisionRow("x-1", baseAt+1, "dec-1", "stop", ""),
			want: "缺 ProposalDigest",
		},
		{
			name: "更正没写理由",
			row: dto.DecisionEntry{
				Schema: dto.DecisionSchema,
				ID:     "x-2",
				At:     baseAt,
				Kind:   dto.DecisionKindCorrection,
				Ref:    "dec-1",
				Actor:  dto.DecisionActor{Kind: dto.DecisionActorUser},
			},
			want: "必须写 Reason",
		},
		{
			name: "未知影响档位",
			row:  proposal("dec-9", baseAt, "catastrophic", dto.DecisionReversible, "要不要？"),
			want: "影响档位",
		},
		{
			name: "rollbackOf 与 ref 指的不是同一个目标",
			row: dto.DecisionEntry{
				Schema:     dto.DecisionSchema,
				ID:         "rb-x",
				At:         baseAt,
				Kind:       dto.DecisionKindRollback,
				Ref:        "cp-1",
				RollbackOf: "cp-2",
				Actor:      dto.DecisionActor{Kind: dto.DecisionActorUser},
				Effect:     "指了两个点",
			},
			want: "rollbackOf",
		},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			err := test.row.Validate()
			if err == nil {
				t.Fatalf("应拒绝，实际放行：%+v", test.row)
			}
			if !strings.Contains(err.Error(), test.want) {
				t.Fatalf("拒绝理由应包含 %q，实际 %q", test.want, err.Error())
			}
		})
	}
}

// ── 用例 7：checkpoint / 回滚 / 孤儿处置都能落到同一个账本 ──────────────────────

func TestCheckpointRollbackAndOrphanDisposeShareOneLedger(t *testing.T) {
	root := t.TempDir()
	mustAppend(t, root,
		dto.DecisionEntry{
			Schema: dto.DecisionSchema,
			ID:     "cp-1",
			At:     baseAt,
			Kind:   dto.DecisionKindCheckpoint,
			Actor:  dto.DecisionActor{Kind: dto.DecisionActorSystem},
			Effect: "worktree ref refs/seelex/cp-1 + 会话 revision 42",
		},
		proposal("dec-1", baseAt, dto.DecisionImpactHigh, dto.DecisionReversible, "允许改 async_exec.go？"),
	)
	mustAppend(t, root,
		dto.DecisionEntry{
			Schema: dto.DecisionSchema,
			ID:     "rb-1",
			At:     baseAt + 10,
			Kind:   dto.DecisionKindRollback,
			Ref:    "cp-1",
			Actor:  dto.DecisionActor{Kind: dto.DecisionActorUser, Surface: "gui"},
			Reason: "误批",
			Effect: "工作树已回到 refs/seelex/cp-1，git status 干净",
		},
		dto.DecisionEntry{
			Schema: dto.DecisionSchema,
			ID:     "od-1",
			At:     baseAt + 20,
			Kind:   dto.DecisionKindOrphanDispose,
			Ref:    "dec-1",
			Actor:  dto.DecisionActor{Kind: dto.DecisionActorUser, Surface: "tui"},
			Chosen: dto.DecisionDisposeVoid,
			Effect: "孤儿审批已作废，awaiting_approval 清空",
		},
	)

	if _, err := Append(root, []dto.DecisionEntry{
		dto.DecisionEntry{
			Schema: dto.DecisionSchema,
			ID:     "rb-2",
			At:     baseAt + 30,
			Kind:   dto.DecisionKindRollback,
			Ref:    "dec-1",
			Actor:  dto.DecisionActor{Kind: dto.DecisionActorUser},
			Effect: "指错种类",
		},
	}); !errors.Is(err, ErrRefKind) {
		t.Fatalf("回滚指向非 checkpoint 应被拒（ErrRefKind），实际 %v", err)
	}

	audit := string(AuditMarkdown(mustRows(t, root)))
	for _, want := range []string{"可逆点（checkpoint）（1 条）", "回滚（rollback）（1 条）", "孤儿处置（orphan_dispose）（1 条）"} {
		if !strings.Contains(audit, want) {
			t.Fatalf("审计清单缺 %q：\n%s", want, audit)
		}
	}
}

// ── 用例 8：事实流读面保序，其它入口都是它的派生 ───────────────────────────────

func TestReadAllKeepsFileOrderAndToleratesCrashTail(t *testing.T) {
	root := t.TempDir()
	mustAppend(t, root,
		proposal("dec-2", baseAt+2, dto.DecisionImpactLow, dto.DecisionReversible, "第二件"),
		proposal("dec-1", baseAt+1, dto.DecisionImpactLow, dto.DecisionReversible, "第一件"),
	)
	rows, err := ReadAll(root)
	if err != nil {
		t.Fatalf("读事实流: %v", err)
	}
	if len(rows) != 2 || rows[0].ID != "dec-2" || rows[1].ID != "dec-1" {
		t.Fatalf("读面应返回文件序（不排序）：%+v", rows)
	}

	// 崩溃残尾：追加半行 JSON（没有换行），读面视为未提交，下一次 Append 会截掉。
	handle, err := os.OpenFile(Path(root), os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		t.Fatalf("打开事实流: %v", err)
	}
	if _, err := handle.WriteString(`{"id":"half`); err != nil {
		t.Fatalf("写残尾: %v", err)
	}
	handle.Close()
	rows, err = ReadAll(root)
	if err != nil || len(rows) != 2 {
		t.Fatalf("残尾应被忽略（rows=%d, err=%v）", len(rows), err)
	}
	mustAppend(t, root, proposal("dec-3", baseAt+3, dto.DecisionImpactLow, dto.DecisionReversible, "第三件"))
	data, err := os.ReadFile(Path(root))
	if err != nil {
		t.Fatalf("读事实流: %v", err)
	}
	for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
		var row dto.DecisionEntry
		if err := json.Unmarshal([]byte(line), &row); err != nil {
			t.Fatalf("残尾没被修掉，行不合法：%q（%v）", line, err)
		}
	}
}

func mustRows(t *testing.T, root string) []dto.DecisionEntry {
	t.Helper()
	rows, err := ReadAll(root)
	if err != nil {
		t.Fatalf("读事实流: %v", err)
	}
	return rows
}

// ── 用例 9：落点与字段名以 §3.2 为准 ──────────────────────────────────────────

// TestLedgerLandsAtTheSpecPathWithSpecFieldNames 钉住"文档口径"这件事本身：
// 落点必须是 `<项目根>/.seelex/decisions/ledger.jsonl`，行的 JSON 键必须逐字
// 对得上 `docs/arch/hitl-control-plane.md` §3.2 的
// `{decisionID, at, actor, proposalDigest, option, reason, outcome, rollbackOf?}`。
//
// 为什么值钱：审计的人拿文档核账本时，字段名不一致就得靠猜；改个名字只要一条
// 注释就能"看着合理"，所以把它写成断言。
func TestLedgerLandsAtTheSpecPathWithSpecFieldNames(t *testing.T) {
	root := t.TempDir()
	if got := filepath.ToSlash(Path(root)); !strings.HasSuffix(got, "/.seelex/decisions/ledger.jsonl") {
		t.Fatalf("事实流落点应是 <项目根>/.seelex/decisions/ledger.jsonl，实际 %s", got)
	}
	entry := proposal("dec-1", baseAt, dto.DecisionImpactHigh, dto.DecisionIrreversible, "允许写主工作区？")
	mustAppend(t, root, entry, dto.DecisionEntry{
		Schema: dto.DecisionSchema,
		ID:     "cp-1",
		At:     baseAt,
		Kind:   dto.DecisionKindCheckpoint,
		Actor:  dto.DecisionActor{Kind: dto.DecisionActorSystem},
		Effect: "worktree ref refs/seelex/cp-1 + 会话 revision 42",
	})
	mustAppend(t, root,
		decisionRow("dec-1-done", baseAt+10, "dec-1", "stop", dto.DecisionProposalDigest(entry)),
		dto.DecisionEntry{
			Schema: dto.DecisionSchema,
			ID:     "rb-1",
			At:     baseAt + 20,
			Kind:   dto.DecisionKindRollback,
			Ref:    "cp-1",
			Actor:  dto.DecisionActor{Kind: dto.DecisionActorUser, Surface: "gui"},
			Effect: "工作树已回到 refs/seelex/cp-1，git status 干净",
		},
	)

	rows := rawLedgerRows(t, root)
	if len(rows) != 4 {
		t.Fatalf("应有 4 行事实（提案 / 立点 / 结案 / 回滚），实际 %d", len(rows))
	}
	for index, row := range rows {
		for _, key := range []string{"decisionID", "at", "actor", "kind"} {
			if _, ok := row[key]; !ok {
				t.Fatalf("第 %d 行缺 §3.2 要求的键 %q：%v", index+1, key, rowKeys(row))
			}
		}
		// 旧键名不许复活：它们是另一个口径的痕迹，一旦并存就没人知道哪份算数。
		for _, legacy := range []string{"id", "chosen", "proposal_digest", "effect"} {
			if _, ok := row[legacy]; ok {
				t.Fatalf("第 %d 行用了文档之外的旧键 %q：%v", index+1, legacy, rowKeys(row))
			}
		}
	}

	if _, ok := rows[0]["proposalDigest"]; !ok {
		t.Fatalf("提案行缺 proposalDigest（开点时刻的信息面）：%v", rowKeys(rows[0]))
	}
	if _, ok := rows[2]["option"]; !ok {
		t.Fatalf("结案行缺 option（选了哪个）：%v", rowKeys(rows[2]))
	}
	if _, ok := rows[3]["outcome"]; !ok {
		t.Fatalf("回滚行缺 outcome（回滚后现场）：%v", rowKeys(rows[3]))
	}
	if _, ok := rows[2]["rollbackOf"]; ok {
		t.Fatalf("非回滚行不该带 rollbackOf：%v", rowKeys(rows[2]))
	}
	if got, want := string(rows[3]["rollbackOf"]), string(rows[3]["ref"]); got != want {
		t.Fatalf("回滚行的 rollbackOf 应等于 ref（落盘侧派生），实际 rollbackOf=%s ref=%s", got, want)
	}
}

// ── 用例 10：读面拒绝外来形状（同一路径被过渡账本用过） ─────────────────────────

// TestReadFaceRejectsForeignRows 钉住"混过的账本不算账本"：`.seelex/decisions/`
// 这个目录在 checkpoint 阶段被另一种形状的 JSONL 用过（没有 decisionID、kind 是
// `checkpoint.rollback`、at 是 RFC3339 字符串）。只要那种行混进来，读面必须在
// 报出**行号**的前提下拒绝，而不是把它折进「当前视图」，也**不许**再往里追加
// （先把事实流处置干净）。
func TestReadFaceRejectsForeignRows(t *testing.T) {
	cases := []struct {
		name string
		line string
		want []string
	}{
		{
			name: "过渡账本的真实形状（at 是 RFC3339 字符串）",
			line: `{"decision_id":"cp-1","at":"2026-11-02T02:00:00Z","actor":"driver",` +
				`"kind":"checkpoint.rollback","option":"rollback","outcome":"restored"}`,
			want: []string{"第 2 行", "JSON"},
		},
		{
			name: "字段类型都合法但 kind 不在词表里",
			line: `{"decisionID":"cp-1","at":1700000000000,"actor":{"kind":"system"},` +
				`"kind":"checkpoint.rollback","outcome":"restored"}`,
			want: []string{"第 2 行", "checkpoint.rollback"},
		},
		{
			name: "缺 decisionID",
			line: `{"at":1700000000000,"actor":{"kind":"system"},"kind":"rollback","outcome":"restored"}`,
			want: []string{"第 2 行", "decisionID"},
		},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			root := t.TempDir()
			mustAppend(t, root, proposal("dec-1", baseAt, dto.DecisionImpactLow, dto.DecisionReversible, "要不要？"))
			handle, err := os.OpenFile(Path(root), os.O_WRONLY|os.O_APPEND, 0o600)
			if err != nil {
				t.Fatalf("打开事实流: %v", err)
			}
			if _, err := handle.WriteString(test.line + "\n"); err != nil {
				t.Fatalf("写外来行: %v", err)
			}
			handle.Close()

			_, err = ReadAll(root)
			if err == nil {
				t.Fatal("读面应拒绝外来形状的行，实际读成功了")
			}
			for _, want := range test.want {
				if !strings.Contains(err.Error(), want) {
					t.Fatalf("拒绝理由应包含 %q，实际 %q", want, err.Error())
				}
			}

			before, err := os.ReadFile(Path(root))
			if err != nil {
				t.Fatalf("读事实流: %v", err)
			}
			if _, err := Append(root, []dto.DecisionEntry{
				proposal("dec-2", baseAt+1, dto.DecisionImpactLow, dto.DecisionReversible, "第二件？"),
			}); err == nil {
				t.Fatal("混过外来行的账本不该再接受追加（事实已不可信，先由人处置）")
			}
			after, err := os.ReadFile(Path(root))
			if err != nil {
				t.Fatalf("读事实流: %v", err)
			}
			if !bytes.Equal(before, after) {
				t.Fatal("被拒的追加不该动磁盘上的一个字节")
			}
		})
	}
}

func rawLedgerRows(t *testing.T, root string) []map[string]json.RawMessage {
	t.Helper()
	data, err := os.ReadFile(Path(root))
	if err != nil {
		t.Fatalf("读事实流: %v", err)
	}
	rows := make([]map[string]json.RawMessage, 0, 8)
	for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		var row map[string]json.RawMessage
		if err := json.Unmarshal([]byte(line), &row); err != nil {
			t.Fatalf("行不是合法 JSON：%q（%v）", line, err)
		}
		rows = append(rows, row)
	}
	return rows
}

func rowKeys(row map[string]json.RawMessage) []string {
	keys := make([]string, 0, len(row))
	for key := range row {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}
