# M8 退场与 ratchet —— 实施记录

创建：2026-11-24 · 状态：**部分交付（破坏性删除已按设计门禁撤回）**
上游设计：[`plan.md`](plan.md) §4 M8 · [`execution-prompt.md`](execution-prompt.md) P8

## 1. 结论

M8 的删除门禁是 **“新路径接线 → 用例绿 → 删旧路径”**（plan.md §0.2）。实测该门禁未满足：

- `goal_*` 计划面在真实装配中**不可达**：`goal_begin` 之后 `goal_plan` 仍报
  `tool "goal_plan" unavailable in toolset epoch 0`。工具目录按会话冻结
  （`kernel/context/prefix_key.go:95` 只在目录为空时重建），`GoalActive` 投影在
  `goal_begin` 之后没有触发目录刷新。
- 若此时删除 `team_*` alias，生产将**没有任何可用的计划入口**；若删除 fork 的 node
  回退，25 条装配级用例（worktree / merge-back / 任务投递）会失去被测语义。

因此本轮**撤回** alias 退场与 fork 回退删除，只保留可验证的净改进，并把删除条件写成
下一批的前置项。没有“删了再补”的实现被留在工作树里。

## 2. 已交付（净变更）

1. **补齐缺失的 Goal 工具装配**（前置缺陷，已修复）
   - `boot/sessiondapp/sessiond_assembly.go`：`RegisterGoalTools` 在 Application 装配后
     登记 `goal_begin/goal_update/goal_status/goal_done`，并**再跑一次**
     `ValidateToolDeclarations`（启动门禁此前只覆盖到 `ConfigureTeamwork` 的静态面）。
   - `test/tool_full_chain_test.go`：测试基座与组合根同序登记（缺它时 headless 冒烟
     只能看到 `goal_plan` 永远不可见）。
2. **陈旧用例翻新**
   - `backend/engine/assemble/agent_node_test.go`、`fork_smoke_test.go`：charter 期望从
     “工作强度评估”改为当前的“单层派发边界”（子代理不得再派）。
   - `boot/sessiondapp/sessiond_teamwork_assembly_test.go`：按 M3 可见性门禁改写为
     “subagent_* + jobs_manage 可见；goal_plan 等在未开 Goal 时不可见”。
3. **文档词表同步**：`README.md`、`README_EN.md`、`backend/multiagent/teamwork/README.md`、
   `backend/limit/policy/README.md`、`boot/sessiondapp/README.md`、
   `backend/tool/registry/README.md` 的现行工具名改为 `goal_*` / `subagent_*`。
4. **删除清单**：无生产实现被删除（破坏性两项已撤回）。

## 3. 红 → 绿证据（本轮实际执行过的门禁）

| 门禁 | 首次结果 | 处置 |
|---|---|---|
| `test/TestNoTeamToolAliases`（临时新增） | 红：44 处 `team_*` 字面量 | 随 alias 撤回一并删除，待前置修复后重新启用 |
| `test/TestRemovedForkPlanDispatchZeroRefs`（临时新增） | 红：`NewAgentNode` 仍在 `runForkSubagent` | 同上 |
| `assemble/TestRunForkSubagentRequiresSpawner`（临时新增） | 红：回退到 agent node（`agent factory is not configured`） | 同上 |
| charter 用例（`TestNodeCharterBlock` / `TestSubagentTaskDeliveryCallbackInput`） | 红：缺“工作强度评估” | **绿**（改为“单层派发边界”） |
| `TestRunSessionAssemblyRegistersTeamworkToolsInSplitHost` | 红：仍断言旧名 | **绿**（按 M3 门禁改写） |
| `TestTeamworkHeadlessSmoke` 等 4 条冒烟 | 撤别名时红：`goal_plan` 不可见 | **绿**（alias 已恢复） |

## 4. 阻塞项与证据（下一批的前置）

| # | 阻塞 | 证据 |
|---|---|---|
| B1 | `goal_*` 计划面不可达 | headless 冒烟：`goal_begin` 成功后下一轮仍 `goal_plan ... toolset epoch 0`；`kernel/context/prefix_key.go:95` 仅在目录为空时重建 |
| B2 | fork node 回退不可删 | 删除后 `backend/engine/assemble` 25 条用例红（worktree / merge-back / task delivery / node charter 语义） |
| B3 | `jobs_manage` 未统一 | 句柄仍分 `bteam-`（jobs.Manager）与 `bs-`/`bt-`（本地作业表），设计条件“若已统一”不成立 |
| B4 | `teammate` 仍是语义标识符 | `KindTeammate` 参与 sessiond kind / 恢复 / 进度判定；`teammate.tool.*` 仍是事件 wire，非“只留解码” |

## 5. 下一批顺序（不可颠倒）

1. **修 B1**：`goal_begin/update/done` 后 bump 工具目录 epoch 并发布 tools-update sentinel，
   或把 goal 可见性判据改为读同步的 goal store；用 headless 冒烟证明 `goal_plan` 可达。
2. **补 B2 的测试面**：fork 用例迁到 fake/真实子进程；node 专属语义用例直接测 node owner。
3. **重新启用 M8 门禁**：`TestNoTeamToolAliases`、`TestRemovedForkPlanDispatchZeroRefs`、
   `TestRunForkSubagentRequiresSpawner`，先红后绿。
4. **B4/B3**：teammate 标识符收敛到解码/迁移表；句柄命名统一后再删 `jobs_manage`。

## 6. 验证命令与结果（本轮）

```text
go build ./backend/... ./kernel/... ./test/...        # 通过
go vet ./test ./backend/... ./kernel/...              # 通过
go test ./backend/limit/policy ./backend/tool/registry ./kernel/board -count=1
go test ./backend/engine/assemble -count=1            # 仅剩 M5 curated preset 既有红
go test ./boot/sessiondapp -count=1                   # ok
go test ./test -run 'TestTeamworkHeadlessSmoke|TestTeamworkPluginAssemblyHeadlessSmoke|TestTeamworkWorktreeLifecycleChain|TestNestedTeammateToolCallDoesNotBlockHistorySwitch' -count=1   # ok
go test ./contract/hub -run TestVersionHistoryIsSingleTruth -count=1   # ok
go test ./boot/sessiondapp/integration -run TestHandedTaskBudgetExceededChildSelfFails -count=1   # ok
```

仍红且**不属于本批**：`plugins/curated.yaml` 的 7 个领域插件无 preset（M5 缺口，需要
“dispatch-only 插件”口径裁决）；`kernel/limit/tier`、`boot/hostspec` 缺 README、
facade ratchet、`store/role` owner 标记等来自 permission-v2 / dots 并发批次。
