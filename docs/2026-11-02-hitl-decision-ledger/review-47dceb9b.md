# 决策账本独立复核（在 `47dceb9b` 干净工作树上）

复核对象：`eb2758fc`（决策账本 append-only + 看板「待你拍板」列）+ `47dceb9b`（字段名/落点对齐
`docs/arch/hitl-control-plane.md` §3.2，读面拒绝外来行）。
复核者：driver（本 worktree `seelex/driver-wi-p5-ledger`），**零代码改动**，只跑判据 + 读码 + 落这份报告。

环境：`$env:GOWORK='off'`，Windows PowerShell 5.x / 本机 Go。

## 1) 判据复跑（全部在 `47dceb9b` 干净树上，`git status` 空）

```
build exit=0                     (go build ./...)
buildgui exit=0                  (go build -tags gui ./...)
ok  github.com/RedHuang-0622/seelex/store/decision        2.112s
ok  github.com/RedHuang-0622/seelex/application/decision  2.097s
ok  github.com/RedHuang-0622/seelex/test                  0.730s   (go test ./test/ -run Decision)
```

## 2) 审计清单导出（真账本目录，7 行事实：4 提案 + 1 结案 + 1 立点 + 1 回滚）

事实流落点 `<项目根>/.seelex/decisions/ledger.jsonl`，派生 `audit.md` 前 15 行（节选，原文可复现）：

```
 1| # 决策账本（可读审计清单）
 3| > 事实流 `.seelex/decisions/ledger.jsonl`：共 **6** 条（append-only）。本文件是**派生视图**…
 6| ## 待你拍板（2 条）
 8| ### 1. `p-high-irrev`｜分数 9（high × irreversible）
10| - 问 题：把 store/sessionstore.go 的读面切到 session_reads.go（旧读路径删除）？
11| - 会话：`sess-42`｜开启：2025-10-09T08:53:20Z
12| - 最坏影响：high —— 最坏情况摘要 p-high-irrev｜路径：`store/sessionstore.go`
13| - 可逆性：irreversible
14| - 选项：`approve` 批准 ｜ `reject` 拒绝
15| - 证据（2）：
16|   - [proof] `git diff --stat HEAD`（改动面）
17|   - [fact] `go test ./store/... -count=1`（测试读数）
18| - 当时信息摘要：`sha256:7fac6c7c…183f`
```

看板那一列 `.seelex/board/decisions-pending.md` 是同口径的表格（含「分数/最坏影响/可逆性/决策点/
要人拍什么/会话/开启时间」），落点复用 `store/board.Dir`（`store/decision/decision.go:83`）。

## 3) 「谁在什么信息下拍了什么板」——真审批逐字段对账

`go test ./test/ -run Decision -v` 跑的是**真 `ApprovalBroker` + 真账本落盘**
（`test/decision_ledger_approval_test.go`），14 列全部 `✔`，例如：

```
✔ 决策点 ID     账本="approval-77"
✔ Worst.Level   账本="high"
✔ Reversibility 账本="irreversible"
✔ Evidence[1].Ref 账本="tool:bash"
✔ At(毫秒)      账本="1762000000000"
✔ 谁拍的        账本="user/主理人"
✔ 结 论         账本="deny"
✔ 当时的指纹    账本="sha256:5c825228296a…8583"
✔ 结案时间(毫秒) 账本="1762000180000"
```

审计清单对应行：`- 当时信息：`sha256:5c8252…`（与账本当前提案一致）`、`- 最坏影响：high × irreversible = 9`。
落盘行的 JSON 键实测为 `decisionID/at/kind/ref/actor/option/reason/proposalDigest/rollbackOf/outcome`，
回滚行实测 `"rollbackOf":"cp-1"` 与 `"ref":"cp-1"` 恒等（落盘侧派生，见 `store/decision/decision.go:130`）。

## 4) 排序（`DecisionScore` = 最坏影响权重 × 不可逆系数）

同一份事实流，入账序 vs「待你拍板」列：

```
BEFORE (file order = append order): p-low-rev(1) p-medium-unknown(4) p-high-irrev(9) p-none-rev(0)
AFTER  (pending column):           1.p-high-irrev(9) 2.p-medium-unknown(4) 3.p-none-rev(0)
```

已结案的 `p-low-rev` 从「待拍板」消失但事实行仍在（`fold.go:141` 只筛未结案提案）。
未知档不沉底：`DecisionScore` 对未标影响/可逆性按 `2×2=4` 计（`contract/dto/decision.go:DecisionScore`）。

## 5) append-only

```
--- PASS: TestAppendOnlyPreservesExistingBytes (0.03s)
--- PASS: TestRewriteAndDeleteAreRejected (0.01s)      ← Rewrite/Delete 只返回 ErrAppendOnly
--- PASS: TestDuplicateIDAppendRejected
--- PASS: TestCorrectionAppendsInsteadOfRewriting
ok  github.com/RedHuang-0622/seelex/store/decision  1.232s
```

`Rewrite`/`Delete` 故意保留并只返回 `ErrAppendOnly`（`store/decision/decision.go:286`），使「改/删被拒」
成为可测事实而不是靠「没实现」担保。

## 6) `47dceb9b` 的兼容性风险（重点）

### ① 老账本文件 `decisions.jsonl` —— **静默忽略，判为缺口**

实测（临时项目根，先放一个**形状合法**的行到 `decisions.jsonl`，再正常追加）：

```
ReadAll(legacy file present) -> rows=0 err=<nil>
PendingOf(legacy file present) -> pending=0 err=<nil>
Append -> <nil>
ReadAll after append -> rows=1
  file: audit.md (908 bytes)
  file: decisions.jsonl (563 bytes)     ← 旧账本原文件还在，但没有任何代码读它
  file: ledger.jsonl (636 bytes)
```

全仓 `decisions.jsonl` 只剩 `docs/2026-11-02-hitl-decision-ledger/README.md:28` 一句说明，**零代码引用**：
即不改名、不迁移、不报警、也不在 `audit.md` 里留痕。`eb2758fc` 曾随 main 存在过（`git branch --contains`
显示 `eb2758fc` 在 `main` 上），凡在 `eb2758fc..47dceb9b` 之间跑过宿主的目录都可能留下这种文件，
其审计事实会**凭空消失**。这与「账本是审计的唯一事实流」直接冲突。

修法建议（小改、可测）：

1. `store/decision` 加 `const legacyFileName = "decisions.jsonl"`，在 `ReadAll` 与 `readForAppend`
   的最前面调 `checkLegacy(projectRoot) error`：目录里有非空 `decisions.jsonl` → **硬报错**，错误信息
   同时给出两个路径与「请先 `MigrateLegacy`」。
2. 提供显式 `MigrateLegacy(projectRoot) (int, error)`：逐行用现有 `checkRowOnRead` 校验 →
   `Append` 进 `ledger.jsonl`（天然带上现词表校验）→ 旧文件重命名为 `decisions.jsonl.migrated`
   （保留原件，不删事实）。不许自动静默迁移：迁移是一次有人签字的事实变更。
3. 新增用例 `TestLegacyFileNameIsNotSilentlyIgnored`（有旧文件 → 报错且不写盘）+ `TestMigrateLegacy…`
   （迁移后行数守恒、旧文件改名、`ReadAll` 可读）。

### ② 外来行（字段对不上）—— **拒绝，不静默**；判为通过，附两条风险

实测（把 `application/hitl/checkpoint` 过渡账本的真实行灌进 `ledger.jsonl`）：

```
ReadAll(1 foreign row) -> rows=0 err=决策账本: 第 1 行不是合法 JSON（不静默跳过脏行）:
                                   json: cannot unmarshal string into Go struct field DecisionEntry.at of type int64
Append(foreign present) -> 同一错误（拒绝再追加）
bytes on disk unchanged -> rows=1
```

结论：**拒绝 + 带行号 + 不动盘**，不会读成半截账本。用例
`TestReadFaceRejectsForeignRows` 三个子例全 PASS（过渡账本真实形状 / 类型合法但 `kind` 不在词表 /
缺 `decisionID`），且断言「被拒的追加不动一个字节」。
末尾无换行的半行按崩溃残尾视为未提交：`ReadAll(trailing half line) -> rows=1 err=<nil>`（与
`store/root.TruncateCrashTail` 同口径，已在 `TestReadAllKeepsFileOrderAndToleratesCrashTail` 钉住）。

两条附注（不阻塞，但建议 P5 收口前处理）：

- **兜底顺序**：过渡账本形状实际先被 `json.Unmarshal` 挡在解码层（`at` 是 RFC3339 字符串），
  `checkRowOnRead` 的 `kind` 词表门只对「能解码」的外来行生效。两者都是硬错、都有行号，符合要求；
  只是错误文案对读的人不够指路（建议在解码错误里补一句「`.seelex/decisions/` 曾被 checkpoint
  过渡账本用过，请先迁移/清场」）。
- **同路径的第二个写入者仍在树里**：`application/hitl/checkpoint.NewLedgerFile` 仍会往
  `.seelex/decisions/ledger.jsonl` 写**外来形状**（`kind:"checkpoint.rollback"`，`at` 为 RFC3339），
  目前只被 `application/hitl/checkpoint/service_test.go:86` 使用、未进生产装配。一旦有人把它接进装配，
  第一行就会把整条账本读/写全锁死（fail-closed 是正确的，但没有恢复口）。
  建议：删掉 `NewLedgerFile`/`LedgerFile`（或改成委托 `application/decision.CheckpointRecorder`），
  让 `checkpoint.Recorder` 只有一个实现；同时补一个 `.seelex/decisions/` 的「只许一个写入者」守卫用例。

## 复核结论

- 判据 1–5：**通过**，读数如上一节。
- 判据 6：① **缺口**（旧文件名静默忽略，事实会消失）；② **通过**（拒绝、带行号、不动盘），附两条加固建议。
- 代码未改；本报告是本轮唯一新增文件。
