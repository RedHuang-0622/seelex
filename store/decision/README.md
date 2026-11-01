# store/decision

## 定位

HITL **决策账本**的落盘与派生视图：`<项目根>/.seelex/decisions/ledger.jsonl`
只追加的事实流，折叠成的当前视图，以及两份**派生件**（可读审计清单 + 看板
「待你拍板」列）。设计口径见 `docs/arch/hitl-control-plane.md` §3.2 Ledger / §5 H3。

它记的是**人的裁决**（谁在什么信息下拍了什么板），不是 agent 自己写的记忆
（后者是 `store/memory`）。两者不合并：一个可以被自己改写，一个只能追加。

## 职责（不做什么）

- 只做：追加、按文件序读、折叠、派生件渲染、跨行校验（引用必须指得动、结案
  必须对着提案、结论必须在选项里、指纹必须与当前提案一致）。
- 不做：**改/删既有条目**（`Rewrite` / `Delete` 只返回 `ErrAppendOnly`，
  见 `decision.go` 的注释）、不认审批形状（那是 `application/decision` 的事）、
  不做审批等待室（broker 仍是唯一待批事实源）、不做"到期自动作废"（孤儿审批
  只能由人处置，`docs/arch/hitl-control-plane.md` §6 反模式 4）。

## 目录结构

- `decision.go`：落点、追加（整批全进或全不进）、拒写理由、JSONL 编解码，
  以及 `Ledger` 句柄（`NewLedger(root)`：给上层按窄接口注入，省得它们 import 本包）。
- `legacy.go`：换名前的老账本 `decisions.jsonl` 的守卫（`checkLegacy`）与显式迁移口
  `MigrateLegacy`。
- `fold.go`：折叠规则（结案 / 处置 / 更正）、「待你拍板」排序。
- `render.go`：`audit.md` 与 `decisions-pending.md` 的确定性渲染 + 原子重写。
- `decision_test.go` / `fold_test.go` / `render_test.go` / `legacy_test.go`：判据都在里面。

回滚入账的适配器在 `application/decision`（`CheckpointRecorder` 实现
`checkpoint.Recorder`）：本包不认 checkpoint、不认审批，只认条目。

## 落点

| 件 | 路径 | 性质 |
|---|---|---|
| 事实流 | `<项目根>/.seelex/decisions/ledger.jsonl` | append-only，永不改写 |
| 审计清单 | `<项目根>/.seelex/decisions/audit.md` | 派生，可删可重建 |
| 待拍板列 | `<项目根>/.seelex/board/decisions-pending.md` | 派生；与 `BOARD.md` 同目录（它是看板的一列） |

派生件落点复用 `store/board.Dir` 与 `store/board.Mutex`：看板目录只有一个事实源，
同一物理文件只有一把锁。

## 换名前的老账本（`decisions.jsonl`）

`47dceb9b` 把落点从 `decisions.jsonl` 改成 `ledger.jsonl` 时没留兼容口：老文件里的行
既不被读、也不被迁、也不报错（`ReadAll` 曾返回 0 行 + `err=nil`），已拍过的板从审计里
静默消失。现在的口径：

- **不再静默**：`ReadAll` / `PendingOf` / `Append` 进入前都过 `checkLegacy`——目录里有
  **非空** `decisions.jsonl` 就硬失败，错误里带两个路径、行数与迁移指引。空老文件不拦
  （没有事实会消失，否则一次 `New-Item` 就能把账本锁死）。
- **显式迁移**：`MigrateLegacy(projectRoot) (int, error)` 把老行按文件序搬进 `ledger.jsonl`
  （走 `Append`，享受同一套词表/引用/指纹/去重校验，脏行与外来行**整次拒绝**），然后把
  老文件改名为 `decisions.jsonl.migrated` **保留原件**（审计要能追到迁移前的字节）。
  不做隐式自动迁移：迁移是一次有人签字的事实变更。顺序是「先入账、后改名」（见
  `legacy.go` 的注释）——中途失败时事实不会两头都没有。
- 用例：`TestLegacyFileNameIsNotSilentlyIgnored`、`TestMigrateLegacyMovesRowsAndArchivesOldFile`、
  `TestMigrateLegacyRejectsForeignRows`、`TestLegacyPathsShareTheLedgerDirectory`。

## 行的字段（对齐 §3.2，改之前先看这张表）

JSON 键逐字对照 `docs/arch/hitl-control-plane.md` §3.2：
`decisionID` / `at` / `actor` / `proposalDigest` / `option` / `reason` / `outcome` /
`rollbackOf?`（Go 字段分别是 `ID` / `At` / `Actor` / `ProposalDigest` / `Chosen` /
`Reason` / `Effect` / `RollbackOf`）。文档之外**多加**的列：`schema`、`kind`、
`ref`、`session`、`project`、`question`、`options`、`evidence`、`worst`、
`reversibility`（只加不删）。

- `proposalDigest` 由 `Append` 侧盖章（提案行 = 开点时刻的信息面；结案行必须与账本
  当前提案一致，否则 `ErrDigestMismatch`）——它是「当时看到什么」的机械证明。
- `rollbackOf` 只出现在回滚行，值由落盘侧从 `ref` 派生（磁盘上两键恒等）。
- 读面也校验：`kind` 不在词表或没有 `decisionID` 的行按行号报错，且拒绝再追加
  （同一路径被过渡账本用过，混账必须炸出来，不能静默折进视图）。

## 关键事实

- **排序不是按时间**：`dto.DecisionScore` = 最坏影响权重（none 0 / low 1 /
  medium 2 / high 3 / critical 4）× 不可逆系数（reversible 1 / unknown 2 /
  irreversible 3），降序；同分按开启时间早者，再按 ID。未知值按 medium × unknown
  计（**不许静默沉底**）。
- **指纹**：提案在追加时由落盘侧盖 `ProposalDigest`（开点那一刻的信息面），
  结案条目必须带同一指纹且与**当前折出来的提案**一致，否则 `ErrDigestMismatch`
  —— 这就是「人是在另一份信息下拍的板」的机械判据。
- **折叠不覆盖 Actor / Reason**：更正只改内容（问题 / 选项 / 结论 / 影响面 /
  可逆性 / 证据 / 结果），谁拍的板与为什么拍是原件的一部分。审计的「更正」段
  单独列出每次更正由谁发起、为什么改。
- **崩溃残尾**：末尾没有换行的半行视为未提交（复用 `store/root.TruncateCrashTail`）；
  完整行坏了直接报错，不静默跳过脏行（账本是事实流）。
- **派生件确定性**：不含绝对路径、不含当前时间，同一份事实流两次渲染字节相同。

## 允许的依赖

`contract/dto`、`store/board`、`store/root`、`store/internal/textsanitize` + 标准库。

`store/**` 的闭包只许向下（`e2e/store_boundary_test.go` 的 I6）。**不要**在
本包 import `contract` 根包：它自带 `kernel/event` 这条边，会把底座拽向 kernel。

## 怎么验证

```text
go test ./store/decision -count=1
go test ./test -run TestDecisionLedgerReconcilesRealApproval -v
go test ./e2e -run TestStoreDependencyClosureHasNoSeelexUpwardDependency
```

## Review 指引

- 任何"改写既有行"的实现（含压缩、重排、去重落盘）都等于把账本变成可变表，拒。
- 新增条目种类：先改 `contract/dto/decision.go` 的词表与 `Validate`，再改
  `fold.go` / `render.go`；三处不同步会得到"能入账但看不见"的条目。
- 排序权重改动要同时看 `render.go` 的表头说明与 `docs/arch/hitl-control-plane.md` §5 H3。
