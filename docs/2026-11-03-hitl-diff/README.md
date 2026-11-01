# wi-p5b-diff：只读 unified diff 通道（审批卡与 review chip 共用）

> 状态：**已实现并通过本地判据**（2026-11-03）。上游设计：`docs/arch/hitl-control-plane.md`
> §5 H1。工作项：`wi-p5b-diff`（P5b·HITL 证据面）。

## 1. 结论

元数据面（`WorkspaceChanges`）**一个字节都没改**：它仍然只有路径/状态/统计（字段表由
`contract/dto/gitchanges_metadata_test.go` 钉住）。要看 diff 的人走一条**新的按需通道**：

```
前端（两个落点、一个渲染器）
  审批卡内联 #interaction-diff ─┐
  review chip 的 Δ 入口 #diff-modal ─┴→ app.js loadDiffInto → invoke("WorkspaceDiff", repo, query)
       ↓
gui/bridge.go WorkspaceDiff
       ↓
application/workspace.Application.Diff（端口断言 contract.WorkspaceDiffPort，optional）
       ↓
store/workspace.Repo.GitDiff（固定 argv、只读、超时、读端有界）
       ↓
contract/dto.WorkspaceDiffResult（Diffs[] / Filtered / Truncated / Origin）
```

## 2. 落点

| 面 | 落点 | 说明 |
|---|---|---|
| 契约（形状） | `contract/dto/gitdiff.go` | `WorkspaceDiffQuery/Target` + `WorkspaceDiffResult/WorkspaceDiffFile`；预算常量（默认 256 KiB / 2000 行，硬 1 MiB / 20000 行，目标上限 10 条） |
| 契约（端口） | `contract/workspace_diff.go` | `WorkspaceDiffPort`（**optional**：只读宿主没有 diff 面时应用层显式说「不支持」） |
| 实现 | `store/workspace/gitdiff.go` | `GitDiff`：基准三态（`head` / `index` / `untracked`），可见性边界复用 `sanitizeWorkspaceRelPath`，字节+行数双预算，裁剪落行边界，二进制按 `Binary files` 标记认 |
| 应用 | `application/workspace/application.go` `Diff` | repo→root 解析沿用 `workspaceRepoPort`（与 Changes/CommitDetail 同一条） |
| 桥接 | `gui/bridge.go` `WorkspaceBridge.WorkspaceDiff` | 一条转发，不解释、不缓存 |
| 卡片路径来源 | `boot/approval_diffpaths.go` + `contract/approval.go` `DiffPaths` + `contract/protocol/interaction.go` `Interaction.DiffPaths` | 从工具参数 JSON 认出文件路径（只判形状、不去重敏感名——可见性由 diff 通道统一裁决）；最多 10 条 |
| 前端渲染 | `gui/frontend/dist/diff-view.js` | **唯一** diff 渲染实现：`normalizeDiffResult` / `renderDiffHTML` / `diffSummaryText` |
| 前端落点 | `gui/frontend/dist/app.js` | `renderInteractionDiff`（卡片内联，400 行预算）+ `openDiffModal`（弹层），共用 `loadDiffInto`（唯一 `invoke("WorkspaceDiff")` 调用点） |
| chip 入口 | `gui/frontend/dist/file-preview.js` | chip 上 `Δ`（`data-preview-tab-diff`）只转交路径给 `onDiff`，自己不做任何 diff 渲染 |
| 结构守卫 | `contract/protocol/interaction.go` | `Interaction` 从 `state.go` 整块搬出（只为加一个字段就推高超预算文件的行数，是不划算的） |

## 3. 现场判据

后端（`go test ./store/workspace/ -run GitDiff -v -count=1`，真实临时 git 仓库）：

```text
path=a.txt origin=head lines=9 bytes=161 truncated=false binary=false
diff --git a/a.txt b/a.txt
index 2e65efe..21fb1ec 100644
--- a/a.txt
+++ b/a.txt
@@ -1 +1 @@
-a
\ No newline at end of file
+changed
\ No newline at end of file

readout: 请求 2 条 → 展示 1 条（visible.txt），filtered=1（敏感路径 accounts.yaml 被既有边界拦住，面板写「另有 1 条未展示」）
readout: line budget=5 → lines=5 bytes=103 truncated=true；正文末尾仍落在行边界："diff --git a/big.txt ...\n"
```

| 判据 | 实测 |
|---|---|
| 审批卡内直接看 diff | 卡片内联 `#interaction-diff` 由 `renderInteractionDiff` 按 `interaction.diff_paths` 拉取并渲染（`app.js:4649`）；不经过任何"先同意"路径 |
| `WorkspaceChangesResult` 字段一个没改 | 反射字段表断言：`Entries/Branch/Total/Staged/Unstaged/Untracked/Conflicted/Filtered/Truncated/Root/Error`（`contract/dto/gitchanges_metadata_test.go` 通过） |
| 敏感文件被既有过滤拦住 | 请求 `["visible.txt","accounts.yaml"]` → `Diffs` 只有 `visible.txt`、`Filtered=1`，正文里搜不到 `secret-v2` |
| 「另有 N 条未展示」显式告知 | 渲染器对 `filtered>0` 输出「另有 N 条未展示（敏感路径或工作区之外）」（`diff-view.test.mjs` 断言） |
| 超限显式截断 | `LimitLines=5` → `Truncated=true, Lines=5`，正文以换行收尾（不出现半行）；`LimitBytes=200` 同理 |
| 共用同一实现 | `diff-channel-wiring.test.mjs`：`invoke("WorkspaceDiff")` 全仓只有 **1** 处、`renderDiffHTML(` 只有 **1** 处调用点，`file-preview.js` 不引 diff 渲染器 |

测试：

```text
ok  github.com/RedHuang-0622/seelex/store/workspace
ok  github.com/RedHuang-0622/seelex/contract/dto
ok  github.com/RedHuang-0622/seelex/application/workspace
ok  github.com/RedHuang-0622/seelex/gui
ok  github.com/RedHuang-0622/seelex/boot
ok  github.com/RedHuang-0622/seelex/contract/protocol
ok  github.com/RedHuang-0622/seelex/backend/limit/approval

node --test gui/frontend/dist/*.test.mjs → pass 1067+3 = 1070, fail 0
```

## 4. 已知边界（不假装做到）

- **卡片上的 diff 是"盘上现状"**，不是"这次调用将要写成的样子"：待批发生在工具执行**之前**，
  "如果我同意会变成什么"需要提案预览（H0 的 `Impact`/`EvidenceRefs`），不是这条只读通道的事。
  这条通道能回答的是"这个文件现在与上次提交差在哪"，而人不必先同意才能看。
- **审批卡的路径来自参数形状识别**（`path`/`file_path`/`paths[]`…）：认不出就是有卡片没 diff 区，
  不猜、不硬凑；`Arguments` 由上游 Seele 的 `NewApprovalRequest` 原样透传，形状由工具决定。
- **未跟踪文件**用 `git diff --no-index -- /dev/null <path>`（Git for Windows 同样认 `/dev/null`）；
  仓库还没有提交时基准退回 `--cached`，`Origin` 标 `index`——基准说不清就等于没看 diff。
- **不预热、不缓存**：每次打开都重拉（工作区随时在变，"上次看到的 diff"是最容易过期的缓存）。
- **截断是逐条的**（`WorkspaceDiffFile.Truncated`）与批量目标上限（`Result.Truncated`）分开表达：
  一个是"这段补丁没看全"，一个是"这次请求没带全"。

## 5. 复核（`wi-p5-diff` 口径）

本项在 P5b 阶段已按 `wi-p5b-diff` 落地并合入 main（`1a3b9521`，合并 `bcc254c4`）。
本轮按 `wi-p5-diff` 的口径**独立复跑五条判据**，并补了两处「此前没有钉子、以及确实有洞」的地方。

### 5.1 五条判据的现场读数

| 判据 | 读数（本轮复跑） |
|---|---|
| 1 审批卡内直接看 diff，不用先同意 | `TestRepoGitDiffModifiedFile`：`path=a.txt origin=head lines=9 bytes=161`，正文含 `-a` / `+changed`；卡片落点 `gui/frontend/dist/app.js` 的 `renderInteractionDiff` → `loadDiffInto`（`invoke("WorkspaceDiff")` 的唯一调用点），不经过任何审批动作 |
| 2 凭据/密钥类被既有过滤拦住 | `TestRepoGitDiffFiltersSensitivePathAndCountsIt`：请求 `["visible.txt","accounts.yaml"]` → 展示 1 条（`visible.txt`）、`filtered=1`，正文里搜不到 `secret-v2` |
| 3 超限截断且显式标注 | `TestRepoGitDiffClipsAtLineLimitOnLineBoundary`：`line budget=5 → lines=5 bytes=103 truncated=true`，正文末尾落在行边界（`…+++ b/big.txt\n`）；渲染侧断言「已截断」「另有 N 条未展示」两条措辞都在 |
| 4 与 review chip 共用同一实现 | `diff-channel-wiring.test.mjs`：`invoke("WorkspaceDiff")` 全仓 1 处、`renderDiffHTML(` 1 处；`file-preview.js` 不引 `diff-view.js`；本轮新增 `diff-card-payload.test.mjs` 再钉三维形状（`[]string` → `{path}` → `dto.WorkspaceDiffTarget`） |
| 5 构建与测试 | `go build ./...` → 0；`ok` 七包：`store/workspace`、`application/workspace`、`boot`、`contract/dto`、`contract/protocol`、`gui`、`backend/limit/approval`（均 `-count=1`）；`node --test gui/frontend/dist/*.test.mjs` → `tests 1073 / pass 1073 / fail 0` |

### 5.2 本轮补的两处

1. **未跟踪文件 + `OldPath` 会把整张卡变成错误态**（`store/workspace/gitdiff.go`）：
   `git diff --no-index` 只吃两个路径，第三条会被当成 pathspec 限制，git 以 usage 错误退出
   （实测 `exit 129`）→ 升级成 `Result.Error` → 卡片整块渲染成 `diff-error`（把本来能看的
   补丁一起吞掉）。未跟踪文件的基准是空文件，旧路径在这里没有意义：丢掉它、也不回显。
   钉子：`TestRepoGitDiffUntrackedWithOldPathKeepsTheCardAlive`（`error=""`、展示 1 条）。
2. **卡片载荷的形状归一化提成纯函数**（`diff-view.js` 的 `diffTargetsFromInteraction`）：
   原先这段 `map` 内联在 `app.js` 里、没有任何用例；现在只有一处实现（`app.js` 调它），
   并由新增的 `diff-card-payload.test.mjs` 把「后端 `[]string` → targets → 渲染出 `+`/`-`」
   整条接缝连两侧类型声明一起钉住——形状漂移原本是无声的（卡片有 diff 区、里面永远空白）。

> 复核口径未变：`filtered` 与 `truncated` 都是显式读数；不放宽任何上限，不为大 diff 开旁路。
