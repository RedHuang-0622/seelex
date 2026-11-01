# 决策账本（append-only）+ 看板「待你拍板」列（wi-p5b-ledger）

> 里程碑 `p5b-hitl-rest` ｜ 设计口径 `docs/arch/hitl-control-plane.md` §3.2 Ledger / §5 H3
> 一句话：**人拍的每一次板都变成一行只能追加的事实**，并且看板能把「最坏最不可逆
> 的那件」排在最前面，而不是把最早进来的排在最前面。

## 1. 落点（新增 5 个生产文件 + 2 个 README + 1 条端到端用例）

| 文件 | 作用 |
|---|---|
| `contract/dto/decision.go` | 账本条目形状 + 词表 + `Validate` + 排序权重 + `DecisionProposalDigest` |
| `store/decision/decision.go` | 事实流落点、追加（整批全进或全不进）、拒写理由、JSONL 编解码 |
| `store/decision/fold.go` | 折叠（结案 / 处置 / 更正）与「待你拍板」排序 |
| `store/decision/render.go` | `audit.md`（审计清单）与 `decisions-pending.md`（看板那一列）的确定性渲染 |
| `application/decision/approval.go` | 真实审批记录 → 账本条目的映射（纯函数，不碰盘） |
| `store/decision/README.md`、`application/decision/README.md` | 包口径（`e2e/layout_test.go` 有 README 门禁） |
| `test/decision_ledger_approval_test.go` | 真审批 + 真账本的逐字段对账 |

落点：事实流 `<项目>/.seelex/decisions/ledger.jsonl`（只追加）；派生件
`<项目>/.seelex/decisions/audit.md` 与 `<项目>/.seelex/board/decisions-pending.md`
（后者复用 `store/board.Dir`，与 `BOARD.md` 同目录——它是看板的一列）。

### 1.1 字段口径：逐字对齐 §3.2（本轮按文档修正过一次）

文档 `docs/arch/hitl-control-plane.md` §3.2 给的行形状是
`{decisionID, at, actor, proposalDigest, option, reason, outcome, rollbackOf?}`。
落盘侧曾经用过另一套键名（`id` / `chosen` / `effect` / `proposal_digest`）和另一个
文件名（`decisions.jsonl`）——那是照 `checkpoint/ledger.go` 的过渡形状抄的，属偏差，
本轮改回来了：

| §3.2 字段 | JSON 键 | 由谁产生 / 含义 |
|---|---|---|
| `decisionID` | `decisionID` | 落盘侧锚点；重复 ID 直接拒收（`ErrDuplicateID`） |
| `at` | `at` | 入账时刻（Unix 毫秒）；渲染时转 RFC3339 |
| `actor` | `actor` | 谁拍的板 / 谁立的事（user/agent/driver/system + surface） |
| `proposalDigest` | `proposalDigest` | **开点时刻**的信息面指纹，由 `Append` 侧用 `dto.DecisionProposalDigest` 盖章（不信任调用方）；结案行必须与账本当前提案一致，否则 `ErrDigestMismatch` |
| `option` | `option` | 选了哪个选项（必须在提案给出的选项里） |
| `reason` | `reason` | 为什么这么拍 |
| `outcome` | `outcome` | 结果：回滚后现场 / 处置后现场 / 立点捕获了什么 |
| `rollbackOf?` | `rollbackOf` | 仅回滚行；**由落盘侧从 `ref` 派生**，磁盘上两键恒等（`ref` 是五种条目共用的通用链接） |

文档之外**多加**的列（只加不删）：`schema`、`kind`（分类列，与 `proposalDigest`
并存而非替代）、`ref`、`session`、`project`、`question`、`options`、`evidence`
（带 fog/fact/proof 三档）、`worst`（最坏影响面）、`reversibility`（可逆性）。

读面同时收紧了一道门（`store/decision.checkRowOnRead`）：文件里每一行必须是本词表
的条目，`kind` 不在词表或没有 `decisionID` 就在**报出行号**的前提下拒绝——这条
路径在 checkpoint 阶段被过渡账本用过，混进来的外来行不许悄悄折进「当前视图」，
也不许再往上追加，得先由人处置干净。

## 2. 判据 1：能导出可读审计清单（真实渲染，8 条事实的账本）

```markdown
# 决策账本（可读审计清单）

> 事实流 `.seelex/decisions/ledger.jsonl`：共 **8** 条（append-only）。本文件是**派生视图**，由账本重写，手改会被覆盖。
> 「待你拍板」按 **最坏影响 × 不可逆** 降序；已结案按入账时间序。

## 待你拍板（3 条）

### 1. `dec-rebase`｜分数 12（critical × irreversible）

- 问 题：允许在主工作区执行 git rebase -i origin/main
- 会话：`sess-split`｜开启：2025-11-01T12:27:40Z
- 最坏影响：critical —— 改动落在主工作区，无恢复点｜路径：`backend/tool/registry/async_exec.go`
- 可逆性：irreversible
- 选项：`accept` 接受 ｜ `shrink` 缩小范围后接受 ｜ `stop` 停止
- 证据（2）：
  - [proof] `go build ./... 退出码 0`
  - [fact] `async_exec.go 958 行 / 预算 1069`
- 当时信息摘要：`sha256:87e3d78f…7546775a46`

### 2. `dec-host`｜分数 6（high × unknown）

- 问 题：允许重启会话宿主（会中断在跑的三件作业）
- 最坏影响：high —— 全部在跑会话一起断，含未落盘的工具输出
- 可逆性：unknown
- 当时信息摘要：`sha256:91e4bd92…36e9b69d9`（⚠ 开点后被更正，当前 `sha256:3c61d98d…ea6f78b`——结案会按当前信息重新对账）

### 3. `dec-reply`｜分数 3（low × irreversible）

- 问 题：允许以团队身份对外发一条答复

## 已结案（1 条）

### `dec-comment`（2025-11-01T12:30:40Z）

- 谁拍的：user/主理人（面 gui，会话 `sess-split`）
- 问 题：改一行注释
- 当时信息：`sha256:062e8d2a…389fdbaa`（与账本当前提案一致）
- 结 论：`accept` —— 注释改动可逆，不必等我
- 最坏影响：low × reversible = 1

## 可逆点（checkpoint）（1 条）

- 2025-11-01T12:30:00Z `cp-1`：system，worktree ref refs/seelex/cp-1 + 会话 revision 42

## 回滚（rollback）（1 条）

- 2025-11-01T12:31:40Z `rb-1` → `cp-1`：user/主理人（面 gui），工作树已回到 refs/seelex/cp-1，git status 干净

## 更正（1 条，改错只走这里）

- 2025-11-01T12:32:40Z `dec-host-fix` 更正 `dec-host`：影响面写轻了：不是在跑的三件，是全部在跑会话（user/主理人（面 gui））
```

（指纹在本文件里为可读性做了缩略；实际渲染是完整 64 位十六进制。）

## 3. 判据 2：谁在什么信息下拍了什么板（一条**真实**审批记录逐字段对账）

来源不是注入的假端口：`test/decision_ledger_approval_test.go` 用真 `ApprovalBroker`
开卡片（`Request` → 待批交互 → `SetObserver` 收到 open 回调）、真 `Resolve` 结案、
真 `store/decision.Append` 落盘，再把**磁盘上读回来的行**与审批记录逐字段对账：

```text
=== RUN   TestDecisionLedgerReconcilesRealApproval
    ✔ 决策点 ID       账本="approval-77"                        ← 审批记录
    ✔ Question        账本="把 async_exec.go 拆包这件事落到主工作区 —— 允许执行 bash：git rebase -i origin/main？"
    ✔ Options[0].ID   账本="allow"                              ← 审批记录
    ✔ Options[1].ID   账本="deny"                               ← 审批记录
    ✔ Session         账本="sess-decision"                      ← 审批记录
    ✔ Worst.Level     账本="high"                               ← 审批记录
    ✔ Reversibility   账本="irreversible"                       ← 审批记录
    ✔ Evidence 条数   账本="3"                                  ← 审批记录（proof 证据 + tool:bash + approval-preview）
    ✔ Evidence[1].Ref 账本="tool:bash"                          ← 审批记录
    ✔ At(毫秒)        账本="1762000000000"                      ← 审批记录
    ✔ 谁拍的          账本="user/主理人"                        ← 审批记录
    ✔ 结 论           账本="deny"                               ← 审批记录
    ✔ 当时的指纹      账本="sha256:5c825228…7a917a8583"          ← 由提案现算
    ✔ 结案时间(毫秒)  账本="1762000180000"                      ← 审批记录
--- PASS: TestDecisionLedgerReconcilesRealApproval (0.06s)
```

「当时看到什么」不是靠事后追述，而是**机械对账**：

- 提案落盘时由落盘侧盖 `ProposalDigest`（问题 / 选项 / 证据 / 影响面 / 可逆性 / 会话）；
- 结案条目必须带同一指纹，且与**当前折出来的提案**一致，否则 `ErrDigestMismatch`
  （用例 `TestDecisionMustMatchProposal/指纹不一致（在另一份信息下拍板）`）；
- 提案在开点后被更正 → 审计清单直接写出漂移（用例 `TestAuditFlagsDigestDrift`）。

## 4. 判据 3：待拍板列按「最坏影响 × 不可逆」排序（排序前后对比）

排序键 = `最坏影响权重（none 0 / low 1 / medium 2 / high 3 / critical 4） × 不可逆系数（reversible 1 / unknown 2 / irreversible 3）`，
降序；同分按开启时间早者，再按 ID。**时间不是主序。**

入账顺序（= 时间序） vs 看板那一列：

| 入账顺序（时间序） | 最坏影响 | 可逆性 | 分数 | 待你拍板列排第几 |
|---|---|---|---|---|
| `dec-comment` 改一行注释 | low | reversible | 1 | 已结案（不在列里） |
| `dec-reply` 允许以团队身份对外发一条答复 | low | irreversible | 3 | 第 3 位 |
| `dec-host` 允许重启会话宿主（会中断在跑的三件作业） | medium→**high** | unknown | 4→**6** | 第 **2** 位 |
| `dec-rebase` 允许在主工作区执行 git rebase -i … | critical | irreversible | 12 | **第 1 位** |

排序后的那一列（派生件原文）：

```markdown
| # | 分数 | 最坏影响 | 可逆性 | 决策点 | 要人拍什么 | 会话 | 开启时间 |
|---|---|---|---|---|---|---|---|
| 1 | **12** | critical | irreversible | `dec-rebase` | 允许在主工作区执行 git rebase -i origin/main | `sess-split` | 2025-11-01T12:27:40Z |
| 2 | **6** | high | unknown | `dec-host` | 允许重启会话宿主（会中断在跑的三件作业） | `sess-split` | 2025-11-01T12:28:40Z |
| 3 | **3** | low | irreversible | `dec-reply` | 允许以团队身份对外发一条答复 | `sess-split` | 2025-11-01T12:29:40Z |
```

`dec-host` 那一行同时演示了「更正是追加的」：原始入账 `medium × unknown = 4`，
追加一条 `correction` 把影响面提到 `high` 后列里变 `6`、从第 3 位升到第 2 位，
而账本里的原件一个字节没动（`TestAppendOnlyPreservesExistingBytes` /
`TestCorrectionAppendsInsteadOfRewriting`）。

## 5. 判据 4：append-only 有测试保证（改/删被拒）

| 用例 | 钉住什么 |
|---|---|
| `TestAppendOnlyPreservesExistingBytes` | 第二次追加后，旧文件字节是**前缀**（逐字节相同） |
| `TestRewriteAndDeleteAreRejected` | `Rewrite` / `Delete` 一律 `ErrAppendOnly`，磁盘零变化 |
| `TestDuplicateIDAppendRejected` | 用同 ID 重发一条 = 偷偷改，拒（`ErrDuplicateID`） |
| `TestCorrectionAppendsInsteadOfRewriting` | 改错只能追加 `correction`；更正后旧指纹结案被拒（`ErrDigestMismatch`） |
| `TestDecisionMustMatchProposal` | 悬空引用 / 结论不在选项里 / 指纹不一致 / 二次结案 全部被拒 |
| `TestReadAllKeepsFileOrderAndToleratesCrashTail` | 读面保留文件序；崩溃残尾视为未提交，下次追加前截掉 |

```text
--- PASS: TestAppendOnlyPreservesExistingBytes (0.05s)
--- PASS: TestRewriteAndDeleteAreRejected (0.01s)
--- PASS: TestDuplicateIDAppendRejected (0.01s)
--- PASS: TestDecisionMustMatchProposal (0.04s)
--- PASS: TestCorrectionAppendsInsteadOfRewriting (0.05s)
--- PASS: TestReadAllKeepsFileOrderAndToleratesCrashTail (0.08s)
PASS
ok  	github.com/RedHuang-0622/seelex/store/decision	2.796s
```

为什么留两个只会返回错误的方法：append-only 若只靠"我们没实现它"来保证，就没有
任何测试能钉住它——下一个人加一个 `Rewrite` 也不会变红。

## 6. 判据 5：构建与测试

```text
go build ./...                         → 退出码 0
go vet ./...                           → 退出码 0
go test ./store/decision -count=1      → ok   2.796s（18 条用例全绿）
go test ./contract/dto -count=1        → ok
go test ./test -run TestDecisionLedgerReconcilesRealApproval → ok
go test ./e2e -run TestStoreDependencyClosureHasNoSeelexUpwardDependency → ok（8.5s）
```

**既有红灯（未动，基线一致）**：`go test ./contract/...` 的
`TestBM001FileSizeBudget`（`runtime.go` 1036>1024、`runtime_role_turn.go` 800>783、
`policy.go` 564>545、`worktree_manager.go` 1438>1153、`contract/ports.go` 633>629、
`protocol/state.go` 1352>1233）与 `TestBM005`（`runtime_tool_epoch.go` 未登记迁移归属）
都是本轮之前就红的条目；本轮新增文件最大 387 行（`contract/dto/decision.go`），
无一项触及预算。另：`TestStoreTestFilesImportNothingUpward` 报 `./store` 的
`store/lease_epoch_test.go` import `application/hub`——该文件由 `72b079a8` 引入，
本轮未触碰（`git status` 干净），同属既有红灯。`e2e` 的
`TestEveryGoPackageDirectoryHasReadme` 也仍红，缺 README 的是
`application/assembly/continuation`、`driver/hubclient`、`driver/port`、
`infra/{hub,legacy-launcher,sessiond}`、`kernel/context/prefixprobe`（P4 各件留下的，
本轮新增的 `store/decision`、`application/decision` **不在缺件名单里**）。

## 7. 与 P5 其余件的关系（它是 checkpoint / 孤儿处置的落账点）

### 7.1 checkpoint 回滚直接落这个账本（已接好，不是承诺）

`wi-p5-checkpoint` 合入时先落了一个**过渡**账本 `.seelex/decisions/ledger.jsonl`，
并在它自己的头注里写明「等 wi-p5-ledger 落地后转成同一个账本（一次只写一处，不许
两个账本）」。本轮把这一步接上了，且**没有改 checkpoint 的代码**（它已经定义了
`Recorder` 端口，正好用）：

- `application/decision/checkpoint.go`：`FromCheckpoint(checkpoint.LedgerEntry)`
  把一次回退映射成**两行**——恢复点坐标（`checkpoint`）+ 回退裁决（`rollback`，
  `Ref` 指向那个点）。回退的「当时看到什么」就是恢复点坐标（worktree ref + 会话
  revision），单独留一行审计才回答得出「退回的是哪个点、那个点捕获了什么」。
- `CheckpointRecorder` 实现 `checkpoint.Recorder`：同一个点被回退两次时不重复
  开点（否则会撞 `ErrDuplicateID`），但每次回退各留一行。
- 装配只剩一行（下一件接）：
  `checkpoint.Service{Recorder: decision.CheckpointRecorder{Ledger: storedecision.NewLedger(root)}}`。
  接上之后 `checkpoint.LedgerFile`（过渡件）就可以删掉；在那之前两个文件并存是
  **显式**的，不是"又写了个账本"。

```text
--- PASS: TestCheckpointRecorderWritesBothRows (0.00s)
--- PASS: TestCheckpointRecorderIsIdempotentOnThePoint (0.01s)
--- PASS: TestCheckpointRecorderNeedsALedger (0.00s)
```

### 7.2 最小写入 API（孤儿处置等直接调它）

写入面就是 `store/decision.Append(projectRoot, []dto.DecisionEntry)`（或句柄
`storedecision.NewLedger(root).Append(...)`），三类条目共用，不需要别的接口：

```go
// 批准前立点（checkpoint 可以不指向任何条目：它捕获的是「现在的现场」）
decision.Append(root, []dto.DecisionEntry{{
    Schema: dto.DecisionSchema, ID: "cp-1", At: at, Kind: dto.DecisionKindCheckpoint,
    Actor:  dto.DecisionActor{Kind: dto.DecisionActorSystem},
    Effect: "worktree ref refs/seelex/cp-1 + 会话 revision 42",
}})

// 回滚入账（Ref 必须是 checkpoint；指错种类会被 ErrRefKind 拒）
decision.Append(root, []dto.DecisionEntry{{
    Schema: dto.DecisionSchema, ID: "rb-1", At: at, Kind: dto.DecisionKindRollback,
    Ref: "cp-1", Actor: dto.DecisionActor{Kind: dto.DecisionActorUser, Surface: "gui"},
    Effect: "工作树已回到 refs/seelex/cp-1，git status 干净",
}})

// 孤儿审批处置（作废 / 重新挂上；一个决策点只能处置一次，ErrAlreadyClosed 兜住）
decision.Append(root, []dto.DecisionEntry{{
    Schema: dto.DecisionSchema, ID: "od-1", At: at, Kind: dto.DecisionKindOrphanDispose,
    Ref: "approval-77", Actor: dto.DecisionActor{Kind: dto.DecisionActorUser, Surface: "tui"},
    Chosen: "invalidate", Effect: "孤儿审批已作废，awaiting_approval 清空",
}})
```

三类条目都能落、能在审计清单里各占一段（`TestCheckpointRollbackAndOrphanDisposeShareOneLedger`）。

## 8. 本轮**没做**的（留给后续件，别把它当成已完成）

1. **审批侧装配接线**：`ApprovalBroker.SetObserver` 还没有调 `application/decision` +
   `store/decision.Append`（那是 `wi-p5-approval-truth` 的单一真相接线）。checkpoint
   侧的适配器已就绪（§7.1），但装配那一行同样还没插进生产路径。所以今天账本只在
   用例与调用方手里被写，用户跑 GUI 不会自动产生条目。
2. **过渡账本退役**：`checkpoint.LedgerFile`（`.seelex/decisions/ledger.jsonl`）还在。
   它不该活过接线——接上 §7.1 的那一行后必须删掉，否则同一件事有两个流。本轮把它
   的**危害**关在门外：事实流文件名已按 §3.2/§8 定为 `ledger.jsonl`（与过渡件同一个
   路径），所以读面加了 `checkRowOnRead`（`kind` 不在词表 / 没有 `decisionID` 的行按
   行号报错，且拒绝再追加）——真接错了会在第一次读就炸，不会静默混账。
3. **`BOARD.md` 尚未并入「待你拍板」段**：那一列目前是看板目录下的独立文件
   `decisions-pending.md`（零新存储，纯派生）。要不要并进 `BOARD.md` 主体，属
   `store/board` 的渲染 owner 决定，本轮不擅自改它的渲染契约。
4. **提案持久化**（宿主重启后仍能看到"上次等我拍板的那件事"）依赖 P5 的
   approval-truth 与 proposal 契约扩字段；本轮只保证「已入账的事实不丢、可对账」。
5. **契约扩字段后要删退化分支**：`application/decision.approvalImpact` 现在是
   「`Risk` 档位当影响面上界」，扩字段（H0）后必须换成显式影响面。
6. **`application/hitl/checkpoint` 已有的红灯未动**：`./application` 三条红
   （`TestApplicationWideConcreteDependencyBudget` 的 `store` 漂移、
   `TestApplicationArchitectureBudget` 6583>6467、`TestApplicationProductionDoesNotImportStore`
   指向 `hitl/checkpoint/checkpoint.go`）都由 `81745042` 引入，本轮未触碰该包，
   也不改预算表。
