# WP-6：teammate subsession 现场与作用域修复（split 拓扑）

> 来源：WP-4 第三轮冒烟 + 用户追加验证（2026-11-08）暴露的三个真实缺陷。
> 证据链全文见 [WP-4-report.md](WP-4-report.md) "用户追加验证"一节。
> 纪律：先红测后修复（MEMORY.md Bugfix 铁律）；同一判据只许一份（AGENTS.md §8）。

## 一、缺陷清单与根因

| # | 现象 | 根因（文件:行） |
|---|---|---|
| F1 | worktree 模式 spawn 必败 exit=2：`spec 的 site.worktree="seelex/runner" 必须是绝对路径` | 委派路径把**指派名**当**绝对路径**传：`workerSubsessionSpawnRequest`（runtime_subsession_spawner.go:333）原样搬运 `WorkerRequest.Worktree`（teamwork 域填的是指派名），进程内路径却有现成解析——`bindWorkerProjectRoot`→`workItemScenePath`（runtime_worker_scene_binding.go:33/56，查 worktree 注册表取 `Info(nodeID).Path` 绝对值，回落主会话根）。委派路径漏了同一步。契约原文 `SubsessionSpawnRequest.Worktree`："现场**绝对路径**（空 = 无现场，落主会话项目根）"——是实现违约，不是契约缺口 |
| F2 | 子 teammate 工具面无项目作用域：子自己的 bash/glob 被 `project scope: no project is bound to this session` 拒 | 子进程装配从不绑工具根：`TeammateSite.Worktree` 注释说"空 = 与宿主同一个产地"，但子进程没有任何渠道知道宿主根；`applyTeammateWiring`（sessiond_teammate.go:205）只装提示词/插件，不绑 `ProjectScope` |
| F3 | workspace=main 模式：子跑完 `status=done exit=0`，父回读判"子未写记录"补 `failed` | 回读坐标系两侧不同源：父读 `project-<hash(父 ws id)>/session-<hash(main)>/subagents/<main>-<node>.json`（`readbackPlanFor`：`ledger.ProjectID()`=Router.Workspace()=父 ws id）；子写时 `CurrentProjectID()`=**子的** Router.Workspace()=""（子会话无绑定）→ 落 `project-e3b0c442…`。同名文件两个 project 格（实机盘证：`project-e3b0c442…/session-374c2af0…/subagents/…-runner-echo-main-1.json` vs `project-c569c67a…/session-374c2af0…/subagents/…-runner-echo-main-1.json`） |
| F4 | 补终态报文自相矛盾：`子进程在写出结果前退出(exit=0)`（exit=0 且记录已写） | `subsession_readback.go:249` 的补写文案把"退出"一律说成"写出结果前退出"，不看退出码与实际现场 |

**共同根**：teammate 从"进程内工具作业"改"真进程委派"（`SEELEX_SUBSESSION_PROCESS=1`）后，**父的现场路径与项目作用域没有随 spec 传播**。进程内时代两者天然共享 Runtime， Split 之后断了两条线。

## 二、领域归属

- **现场路径解析**归 `backend/engine/assemble`（执行装配域）——`bindWorkerProjectRoot`/`workItemScenePath` 已在此；F1 只是把委派路径接到**同一份判据**上，不新增第二处判定。
- **spec 形状与子侧装配**归 `boot/sessiondapp`（subsession 装配域）——`TeammateSpec`/`TeammateWiring`/`applyTeammateWiring` 已在此；F2/F3 在既有段上补格。
- **回读坐标系**归 `boot/sessiondapp`（`subsession_readback.go` 的 plan 注释已声明"两边同函数同输入必指同一目录"——F3 恢复这一不变式）。
- 刻意不属于：`backend/multiagent/teamwork`（域层不认识绝对路径与进程；`binding.Worktree` 的指派名语义不动）、`store/**`（布局与原子写不变）、hub。

## 三、契约变更

| 契约 | 变更 | 兼容性 |
|---|---|---|
| `TeammateSite.Worktree`（boot/sessiondapp/sessiond_spec.go） | 语义收严为**始终绝对**：worktree 模式=worktree 路径；main 模式=主会话项目根。注释同步（删"空=与宿主同一产地"这一子进程无法兑现的承诺） | 旧 spec 空=无现场：子进程行为不变（不绑根） |
| `TeammateExecution` 新增 `ParentWorkspaceID string` | 父写 spec 时注入 `ledger.ProjectID()`（=父 Router.Workspace()=ws id）；子侧 `Router.SetWorkspace` 对齐回读/转录网格 | 旧 spec 无此格=空：子进程维持现状（落无项目格），不做猜测 |
| `SubsessionSpawnRequest.Worktree` | **不改形状**，只恢复"绝对路径"契约；F1 在 engine 侧兑现 | 无 |

wire（JSON spec 文件）新增一个可选字段，读写两端同版本发布，无跨版本兼容问题（spec 读完即删、单次派发生效）。

## 四、修复方案

### F1 + F2 的 engine 侧（一处判据）

`runtime_subsession_spawner.go` `delegateWorkerSubsession`：构建 spawnRequest 后解析现场（新私有方法 `workerSiteWorktree(request, mainSessionID) string`）：

```
workItemScenePath(role, workItemID, request.Worktree) 非空 → 用它（worktree 注册表 Info(nodeID).Path，绝对）
否则 → projectScope.RootFor(mainSessionID)（主会话项目根；与 bindWorkerProjectRoot 的回落同一格）
```

判据只有一份：进程内路径 `bindWorkerProjectRoot` 已在用这两个函数；委派路径复用，不另写映射。

### F2 的子侧

`applyTeammateWiring`：`wiring.Site.Worktree` 非空 → `assembly` 的 Runtime `BindProjectRoot(wiring.Site.Worktree)`（DefaultScopeKey=子进程唯一会话的默认根；与 `rootsFor` 的回落判据对齐）。

### F3

1. spec：`TeammateExecution.ParentWorkspaceID`；
2. 父侧：spawner 写 spec 前注入 `s.opts.WorkUnits.ProjectID()`（`teammateSpecFor` 增参或写前回填，取实现最小者）；
3. 子侧：`Router` 创建后、**任何 store 写之前** `SetWorkspace(wiring.Execution.ParentWorkspaceID)`（时序约束：子进程首个 spec_hash 事件就落盘，晚了会劈成两格）。效果：子转录、workunit 记录全部落到父的 project 格，`readbackPlanFor` 的"必然指同一个目录"不变式恢复。

### F4

`subsession_readback.go:249` 补写文案改为如实陈述：`子进程退出(exit=%d)但未留下结果记录`（保留现场分类语义，不猜测"写出结果前"）。

## 五、下游影响矩阵

| 消费方 | 影响 |
|---|---|
| 父宿主委派路径（engine） | spawnRequest.Worktree 从指派名变绝对路径——spec 校验（sessiond_teammate.go:399）从此通过 |
| 子 teammate 进程 | 工具面有根（worktree 模式=worktree，main 模式=主根）；转录与 workunit 记录落父 project 格 |
| 父侧回读（sessiondapp） | 读到子写的真实终态（done），不再补 failed |
| 看板/账本（teamwork 域） | 零变化：`binding.Worktree`（指派名）语义不动，board/merge/回收全走原名 |
| 进程内 worker 路径 | 零变化（其现场解析本就正确） |
| hub / 前端 / store | 零变化 |
| 旧 spec（无新字段） | 子侧行为不变（不 SetWorkspace、不绑根） |

## 六、红测计划（先红后绿）

1. **T-F1**（assemble 包）：worktree 注册表里有 node 的现场时，`workerSiteWorktree` 返回注册表绝对路径；teammate 级/main 模式回落主会话根。红=函数不存在/返回指派名。
2. **T-F3a**（sessiondapp 包）：spawner 写出的 spec 含 `execution.parent_workspace_id`=`ledger.ProjectID()`。红=字段缺失。
3. **T-F3b**（sessiondapp 包）：`wiringFromSpec` 把该格折进 wiring；装配后 Router.Workspace()==父 ws id。红=字段缺失/未对齐。
4. **T-F4**（sessiondapp 包）：无记录现场 + exit=0 的补写错误文案不含"写出结果前"。红=现文案。
5. 跨实现一致性用例（§8-6）：同一 WorkerRequest 分别走进程内绑根（`bindWorkerProjectRoot` 的落点）与委派 spec（F1 产物），两现场路径必须逐字相同。

## 七、验证

```text
go test ./backend/engine/assemble/ -count=1 -run 'WorkerSite|SceneBinding|Subsession'
go test ./boot/sessiondapp/ -count=1 -run 'Teammate|Readback|Spec'
go build ./... && go vet ./...
```

实机复验（栈现成，guidev 真板）：重建三 exe → 重启 hub/TUI → 在 s-cd900d49… 会话重派 `team_dispatch`：
worktree 模式应 spawn 成功（exit=0）且 jobs_manage fetch 回 done、父会话收到 echo 输出；
子转录/workunit 记录落 `project-c569c67a…` 格。

## 八、遗留裁决（不在本件）

- WP-4 阶段 6 规格前提（**未关联会话**+teammate）与产品作用域模型（一 Work Item=一 Session+一 worktree，必须落已绑定项目）不相容——改规格或给未绑定会话放行，待用户裁决。
- 阶段 6 的 15s 返回上限对真 API teammate 明显偏紧（本轮 spawn→done 实测 ~60s），重跑阶段 6-10 前需确认口径。
