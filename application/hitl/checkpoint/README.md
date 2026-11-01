# application/hitl/checkpoint

## 生态位

HITL 控制面的**可逆点**（checkpoint）用例层：批准高风险写操作**之前**把「工作树 +
会话 revision」钉成一个恢复点，误批之后一键退回批准前。设计上游是
`docs/arch/hitl-control-plane.md` §3.2（五件套）与 §5 H2（先能撤，再放权）；
工作项是 `wi-p5-checkpoint`。

主要调用方（规划接线，本包已可用但**尚未**接进审批路径）：审批 broker 在放行
写类工具前调 `Service.Create`，驱动侧"回滚"按钮调 `Service.Rollback`；账本流的
读取者 / 导出者是 `wi-p5-ledger`（见下"与 ledger 的接口"）。

## 职责

- 立恢复点：工作树侧取 git ref（`refs/seelex/checkpoints/<id>`），会话侧取
  message 事件行的发布坐标（`last_seq`），并把两者落成一条可读记录。
- 一键回退：工作树 → 会话 → 账本，三步顺序固定，每步都给出读数；任一步与
  判据不符即报错，不返回"大概回滚成功了"。
- 回退必留账：`Rollback` 在没有 `Recorder` 时直接拒绝（`ErrLedgerRequired`）。

## 非职责

- 不做审批决策、不判断"该不该批准"（那是 broker 与策略层的事）。
- 不实现会话存储与 git：会话侧只持 `SessionStore` 窄面（`*store.SessionRewinder`
  结构满足），工作树侧只持 `Workspace`（`*Git` 结构满足）。
- 不读回账本、不做索引/轮转/导出：账本是 append-only 事实，消费方是 ledger。
- 不清理历史恢复点（ref 与记录会累积；清理属于 ledger/运维的保留策略）。

## 文件结构

- `checkpoint.go`：类型（`Point`/`Revision`/`WorktreePoint`/`RestoreReport`/
  `RollbackResult`/`LedgerEntry`）、错误、窄端口（`SessionStore`/`Workspace`/
  `PointStore`/`Recorder`）、状态比较工具。
- `git.go`：git 实现（`Head`/`Status`/`Root`/`GitDir`/`Capture`/`Restore`）。
- `points.go`：恢复点记录落 `<git-dir>/seelex/checkpoints/<id>.json`（`PointFiles`）。
- `ledger.go`：账本写入面（`LedgerFile`，append-only JSONL + fsync）。
- `service.go`：用例编排（`Create`/`Rollback`/`LoadPoint`/`LatestPoint`）。
- `service_test.go`：误批 → 执行 → 回退现场（真实 git 仓库 + 真实 store + 真实账本）。

## 核心实现

**立点零副作用**。`Git.Capture` 把 `GIT_INDEX_FILE` 指向临时索引，再 `git add -A`、
`write-tree`、`commit-tree -p <HEAD>`、`update-ref`。真实索引、HEAD、工作区都不动，
所以"批准前立点"不会把用户 `git add` 了一半的改动冲掉，也不会出现在 `git status` 里。

**回退的顺序不能换**：`reset --hard <base>`（HEAD 与索引回批准前）→
`checkout <ref> -- .`（把批准前的工作树内容放回来，含当时未跟踪的文件）→
`clean -fdq`（删掉批准之后新冒出来的文件；`clean` 必须在 `reset` 之前，否则恢复点里
的未跟踪文件会被当成"批准后新增"删掉）→ `reset`（索引退回 base，工作树保持批准前
内容）。判据是"回退后状态 **等于** 批准前状态"，不是"一定干净"——批准前本来就脏时
回退也应该一样脏，`sameStatus` 就是这个判据。

**会话回退只回退到行仍在盘上的坐标**：`store.SessionRewinder` 在目标低于 LRU
水位时显式报错（`ErrRewindBelowWatermark`），回退后按保留行重建分片并发布 head，
物理删除仍只走既有的 `reapUnpublishedLocked`。

**与 ledger 的接口**：回退写一行 `LedgerEntry`（`kind="checkpoint.rollback"`、
`rollback_of=<恢复点 id>`、`option/reason/outcome`、`checkpoint`/`worktree`/`session`
三段读数），默认落点是 `<项目根>/.seelex/decisions/ledger.jsonl`（与
`hitl-control-plane.md` §3.2/§8 的账本落点一致）。本包**只写不读**：导出、审计、
「待你拍板」列都由 ledger 从这行派生。

## 数据流

```text
审批前：Service.Create → Git.Capture(临时索引 → ref) ┐
                       → SessionStore.Capture(last_seq) ├→ Points.Save(<git-dir>/seelex/checkpoints/<id>.json)
误批后：Service.Rollback
  ① Workspace.Restore  → 状态必须等于批准前（否则 ErrRollbackLeftDirty）
  ② SessionStore.Rewind → last_seq/total_rows 必须等于恢复点（否则 ErrSessionRevisionMismatch）
  ③ Recorder.Append    → 一行 append-only 账本（失败即报错，事已发生也要说清）
```

## 依赖方向

允许依赖 `store`（会话侧窄面）与 `git` 可执行文件。禁止依赖 `gui/`、`tui/`、
`application/assembly`（不得把装配根拉进来），也禁止反向：`store` 不 import 本包。

## 并发与错误语义

- 恢复点 `id` 由时间生成；`Points.Save` 先写 `.tmp` 再 `rename`，同 id 覆盖幂等。
- `LedgerFile` 单文件写入持包内互斥锁并 `fsync`：账本行必须活过进程崩溃。
- 错误全部是"具体事实 + 期望值"（例如回退后残留的 `git status` 行会原样拼进
  `ErrRollbackLeftDirty`），不用布尔返回值表达失败。
- 账本写失败时 `Rollback` **同时返回结果与错误**：调用方必须知道"事已发生、账没
  记上"，而不是以为回滚没发生。

## 扩展方式

- 换工作树实现（例如容器内/远程仓库）：实现 `Workspace` 四个方法即可，`Service`
  不改。
- 换账本落点/格式：实现 `Recorder`；但字段口径保持 `LedgerEntry`（ledger 的唯一
  读取口径），不要另造一套账本。
- 接进审批路径：在 broker 放行前调 `Create`，并把 `Point.ID` 记进该次裁决的
  `rollback_of`，这样回退行能指回被推翻的批准。

## Review 指南

- `Restore` 的四步 git 顺序与 `clean`/`reset` 的先后是最容易改错的地方。
- 回退判据必须是"等于批准前状态"，不要改成"必须干净"。
- 新代码里若出现"回退后又补一段清理/再删一次文件"，先问：是不是把 `reap`/`clean`
  的职责搬到了第二处。
- 账本字段若新增，必须同步 `wi-p5-ledger` 的读取口径，否则两处判据会漂。

## 测试与验证

```text
go test ./application/hitl/... -count=1 -v     # 误批 → 执行 → 回退现场（含 10s 判据、git status、会话坐标、账本行）
go test ./store/ -run TestSessionRewind -count=1 -v
go build ./... && go build -tags gui ./...
```
