# wi-p5-checkpoint：worktree ref + 会话 revision，一键回退（一次性工作包记录）

> 状态：**已实现并通过现场判据**（2026-11-03）。上游设计：`docs/arch/hitl-control-plane.md`
> §3.2/§5 H2。工作项：`wi-p5-checkpoint`（P5·HITL）。

## 1. 结论

恢复点 = **git ref（工作树全部内容）+ 会话 message 行发布坐标（`last_seq/total_rows`）**，
两者绑成一条记录落 `<git-dir>/seelex/checkpoints/<id>.json`；回退 = 工作树 → 会话 →
账本三步，判据是"回退后状态**等于**批准前状态"、"会话坐标回到恢复点"、"回滚进账本"。

不用文件副本、不用 stash、不改 HEAD：立点动作对工作区**零副作用**（临时索引 +
`write-tree` + `commit-tree` + `update-ref`）。

## 2. 落点

| 面 | 落点 | 说明 |
|---|---|---|
| 工作树侧 | `application/hitl/checkpoint/git.go` | 临时 `GIT_INDEX_FILE` + `add -A` → `write-tree` → `commit-tree -p HEAD` → `update-ref refs/seelex/checkpoints/<id>` |
| 恢复点记录 | `application/hitl/checkpoint/points.go` | `<git-dir>/seelex/checkpoints/<id>.json`（临时文件 + rename），不进工作树、`git status` 不受影响 |
| 会话侧 | `store/session_rewind.go`（新增单职责类型 `SessionRewinder`） | `Capture` 读 head 坐标；`Rewind` 按保留行重建分片 → 发布 head → 既有 `reapUnpublishedLocked` 做物理删除 |
| 编排 | `application/hitl/checkpoint/service.go` | `Create` / `Rollback`；缺账本直接拒绝 |
| 账本 | `application/hitl/checkpoint/ledger.go` | append-only JSONL，默认 `<项目根>/.seelex/decisions/ledger.jsonl`（与 `wi-p5-ledger` 同口径，本包只写不读） |
| 文档 | `application/hitl/checkpoint/README.md` | 生态位/职责/非职责/文件结构/核心实现/数据流/依赖/并发/扩展/Review/验证 |

为什么 `SessionRewinder` 是独立类型而不是新的 `Router` 方法：`Router`/`jsonRepository`/
`storeEngine` 的公开方法数按 `AGENTS.md` §10 只许收缩；消费方只需要两个动作（读坐标、
回退到坐标），所以给窄 owner，由装配层注入。

## 3. 现场判据（`go test ./application/hitl/... -count=1 -v`，真实 git 仓库 + 真实 store + 真实账本）

一次运行的读数（临时仓库，ID 每次不同）：

```text
恢复点 id=cp-20261101T183243.367569500Z ref=refs/seelex/checkpoints/cp-20261101T183243.367569500Z
        commit=2238509d066be513ea43e87af7238cfdabd0d43d base=627595e17b5ce178da3bfffca7a102bce336e7f3
        会话 revision last_seq=6 total_rows=6
误批后：HEAD=8209b9446d18bc3c64128d958aa7921632c2794c 会话 last_seq=8 total_rows=8
回退耗时 894.7073ms（判据上限 10s）
回退后 HEAD=627595e17b5ce178da3bfffca7a102bce336e7f3（批准前 HEAD=627595e1…）git status=(clean)
回退后会话 revision last_seq=6 total_rows=6（回退前 8/8，丢弃 2 行）
账本行：kind=checkpoint.rollback rollback_of=cp-20261101T183243.367569500Z
        outcome=restored decision_id=decision-20261101T183245.366685600Z duration_ns=8.947e+08
        worktree.head_before=8209b944… head_after=627595e1… discarded_commits=1
        session.before.last_seq=8 session.after.last_seq=6
```

判据逐条对照：

| 判据 | 实测 |
|---|---|
| 误批后 10s 内退回批准前 | 894.7ms（含 6 次 git 进程 + 会话回退 + 账本 fsync） |
| 回退后 `git status` 干净 | `(clean)`（`Status` 读数为空；误批新增的 `oops.txt` 被删、`app.txt` 回到批准前内容） |
| ref/HEAD 读数 | ref `refs/seelex/checkpoints/cp-…` → commit `2238509d…`；回退后 HEAD `= 627595e1…` = 批准前 |
| 会话 revision 与盘上内容对得上 | 回退后重读 `Capture` = 恢复点坐标（6/6）；续写用例证明回退后 seq 无空洞、`verifyMessage` 通过 |
| 回滚本身被记录 | 账本行 `kind=checkpoint.rollback`、`rollback_of=<恢复点>`、`outcome=restored` |
| `go build ./...=0` | 0 |
| `go build -tags gui ./...=0` | 0 |

## 4. 刻意不做 / 已知边界

1. **未接进审批路径**：`Service.Create` 已可用，但 broker 尚未调用它——那属于
   `wi-p5-approval-truth` 的观察面（它负责把审批事实做成单一真相）。本包只提供用例。
2. **未清理历史恢复点**：ref 与 JSON 记录会累积；保留/清理属于 ledger 与运维策略。
3. **回退不跨 LRU 淘汰**：目标低于 `WatermarkSeq` 时显式报错
   （`ErrRewindBelowWatermark`），不"恢复"一段更短的历史。
4. **压缩记录不随回退改写**：压缩帧按 message 区间派生，回退后旧帧可能指向已丢弃的
   行；本项只回退 message 行，压缩帧的失效回收留给 P6。
5. **账本落点必须在忽略面上**：默认 `.seelex/decisions/ledger.jsonl` 依赖项目
   `.gitignore` 里的 `.seelex/`（本仓库已配）；否则"回退后 git status 干净"会被账本
   自己弄脏。

## 5. 验证命令

```text
go test ./application/hitl/... -count=1 -v
go test ./store/ -run TestSessionRewind -count=1 -v
go build ./... && go build -tags gui ./...
```
