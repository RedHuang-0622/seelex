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

## 3.1 验收补修：未跟踪文件只能按清单删（2026-11-03 打回项）

**缺陷**：`git.go` 的回退里原来是 `git clean -fdq` —— 删的是"工作树里所有未跟踪
文件"，其中包含**批准之前就已经在那里**的草稿（用户没提交的文件、`_probe/` 之类）。
那些文件不在任何 tree/ref 里，删掉不可恢复；验收判据"不许碰用户既有未提交改动"
拦的正是这一条。

**修法**（验收方给的三个选项里选第 1 个）：

- `Git.Capture` 增读 `git ls-files --others --exclude-standard -z`（`-z` 是为了含空格/
  中文的路径不被引号转义），把**立点那一刻的未跟踪清单**钉进
  `WorktreePoint.Untracked`，并置 `UntrackedKnown=true`；
- `Git.Restore` 在 `reset/checkout` **之前**算出差集「现在有 − 立点时就有」，回退后
  **逐个删**这份差集（`removeAddedPaths`：只接受工作树根内的相对路径、已不存在不算错、
  删空的目录顺手收掉）；不再有整树 `clean`；
- 两个去向都进回执与账本：`RestoreReport.RemovedUntracked` / `PreservedUntracked`；
- 没有清单的旧记录（`UntrackedKnown=false`）**拒绝回退**（`ErrUntrackedUnknown`）：
  猜错的代价是删掉别人的草稿且不可恢复，宁可拒绝。

**现场读数**（`go test ./application/hitl/checkpoint/ -count=1 -v`）：

```text
=== RUN   TestRollbackKeepsPreExistingUntrackedFiles
    恢复点 cp-20261101T184257.398917500Z 的未跟踪清单 = [drafts/note.md pre-existing.txt]
    回退读数：删掉的新增未跟踪=[drafts/agent.md oops.txt] 保住的批准前未跟踪=[drafts/note.md pre-existing.txt]
    回退后 git status = ?? drafts/ | ?? pre-existing.txt（批准前 = ?? drafts/ | ?? pre-existing.txt）
--- PASS: TestRollbackKeepsPreExistingUntrackedFiles (2.54s)
=== RUN   TestRollbackRefusesWithoutUntrackedSnapshot
    拒绝回退的原因：checkpoint: point has no pre-approval untracked snapshot：refs/seelex/checkpoints/cp-…（重立一个恢复点再回退）
--- PASS: TestRollbackRefusesWithoutUntrackedSnapshot (1.62s)
```

另一条取证：`pre-existing.txt` 与 `drafts/note.md` 在"误批"期间被 agent 改过，回退后
内容回到批准前原文（`checkout <ref> -- .` 负责内容、清单负责"不删"），执行期新建的
`oops.txt`/`drafts/agent.md` 被清掉，`git status` 与立点时刻逐行相等。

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
6. **空目录不受保护**：git 不记录空目录，所以"立点时存在、里面什么都没有"的目录
   没法进清单；回退时它若被删掉，丢的是零内容（这也是 `git clean -fd` 原本的语义）。
   有文件的目录一律受保护（清空判据是 `os.Remove` 只在目录空时成功）。

## 5. 验证命令

```text
go test ./application/hitl/... -count=1 -v
go test ./store/ -run TestSessionRewind -count=1 -v
go build ./... && go build -tags gui ./...
```
