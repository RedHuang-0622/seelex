# 执行提示词（优化版，第一版）

> **已被取代（2026-11-23）**：按用户 N1–N6 裁决，改用
> [`docs/2026-11-23-teammate2subagent-refactor/execution-prompt.md`](../2026-11-23-teammate2subagent-refactor/execution-prompt.md)。
> 本文保留为第一版任务书，不再执行。

用途：直接交给执行 Agent。**事实源是 [`plan.md`](plan.md)**；本文件只做任务书，不重复设计细节。

---

## 1. 角色与目标

你是 Seelex 仓库的执行 Agent。目标是把「长任务执行面」统一成一个模型：

- **Workstream**：一次长任务 = 目标（Goal）+ 可选里程碑计划（Plan）+ 派发记录。
- **Subagent**：唯一执行单元，默认跨进程（`sessiond --role=subsession`）。
- **Agent Profile**：固定角色 × 固定插件/技能搭配，支持预置与用户自定义。

最终效果：`fork_subagents`（临时派发）与 `team_item`/`team_dispatch`（里程碑派发）走**同一条执行路径**，都能携带 profile、都能跨进程、都能单独收口；`goal` 与 `teamwork` 由一个应用层聚合统一生命周期；前端零改动。

---

## 2. 硬约束（违反即退回）

1. **顺序不可颠倒**：先设计门禁复核 → 再契约/端口/工具 → 最后填 agent 与技能。不得先写角色再补接口。
2. **先红后绿**：每一批必须先提交会失败的用例（或新包编译失败），再实现，再复跑同一用例。禁止改测试迁就实现。
3. **单一实现**：派发执行、profile 解析、goal 生命周期、teammate 映射各只有一处判据。交付必须列“删掉了哪些重复实现（文件:行 → 新唯一位置）”。
4. **依赖方向**：`backend` 不 import `application`；`application` 不 import `backend`；跨层只经 `contract` 端口；`internal/host` 是唯一同时认识两侧的适配层；`boot` 是组合根。
5. **前端业务/UI 零修改**：不碰 `gui/frontend/` 的渲染、交互、样式；最多新增一个 wire golden 测试文件。
6. **不碰用户数据**：不执行 `make clean/release`、`rebuild-gui`、`git clean/reset`；不动 `.seelex`、`config/*.yaml`、`dist/`。需要时先按 `MEMORY.md` 中文预警并等待确认。
7. **技能必须开源**：任何 `SKILL.md` 正文必须来自上游仓库并带 `PROVENANCE.md`（upstream / commit / license / sha256 / read_at / redistributable）。禁止自己写技能正文。
8. **许可证硬门**：NC 与 source-available 资产 `redistributable: false`，不得进入 `make release` 产物。
9. **权限不随 profile/plugin 走**：profile 只声明 `tools_policy`（沙箱档），不携带权限授予；权限仍由派工单/宿主决定。
10. **子代理不得再派子代理**：工具面隐藏 + 端口显式拒绝，两者错误码统一。

---

## 3. 作业优先级

### P0 — 设计门禁复核（不改代码）

- 读 `plan.md` §0.1 六个待拍板项，逐条确认或提出反对。
- 把每条缺陷（D1–D14）对应的红测名补进任务清单。
- 产出：一页“拍板记录 + 红测清单”。
- 门：用户确认 N1–N6；未确认不得进入 P1。

### P1 — 契约与端口（不动行为）

- 新增 `contract/dto/agentprofile.go`、`contract/dto/workstream.go`、`contract/workstream.go`（`DispatchPort`）。
- `RoleSpec`/成员行/看板增加 `ProfileID`、`ProfileHash`（只增）。
- `SubsessionSpawnRequest` 增加 `ProfileID`/`ProfileHash`/`GoalID`/`BatchID`/`Persistence`。
- `application/workstream` 定义 `Executor`/`ProfilePort`/`GoalPort`/`PlanPort`。
- 门：`go build ./...` 绿；旧 JSON golden 不变；D13 仍绿。

### P2 — 单一派发执行面（跨进程）

- `internal/host/workstream_ports.go` 实现 `Executor`，转给 `teamwork` 与 `assemble.Runtime.RunWorker`。
- `backend/tool/fork` 改调注入的 `contract.DispatchPort`；保留 schema/回执；批次取消组。
- `boot/sessiondapp/sessiond.go` 放行 `--kind=subagent --plugin=...`。
- `subsession_spawn.go` 落 profile 快照。
- 计划锁缩到“预留/校验/记账”，spawn 在锁外。
- 门：D1/D2/D6/D9/D10/D11 转绿；4 条并发子代理起 4 个进程；父关停无孤儿。

### P3 — Workstream 聚合（Goal + Teamwork）

- `application/workstream` 实现生命周期：`EnsureOpen`、`BindPlan`、`Dispatch`、`Close`。
- `team_plan` 绑定 active Goal；无 Goal 创建 implicit 并审计。
- `goal_done` 检查在飞派发，默认拒绝，`force` 允许。
- `team_close` 与 `goal_done` 顺序规则。
- 门：D5/D14 转绿；旧 goal/teamwork 用例全绿。

### P4 — Agent Profile 目录与工具

- `backend/engine/agentprofile`（loader/registry/store）、`agents/general-purpose/agent.md`。
- `agent_list/get/create/update/delete` + `agent_manage` 权限组。
- 覆盖顺序：project > user > builtin；删除 builtin 拒绝。
- 门：D7 转绿；`tool_meta_declaration_test.go` 绿；子代理工具面看不到 `agent_*`。

### P5 — 领域插件与开源技能入库

- `plugins/software-engineering`、`academic-writing`、`design-studio`、`video-studio`、`teaching`、`prompt-studio`。
- `scripts/vendor_skill.py`：pin commit、核对 license、复制正文、生成 `PROVENANCE.md`、写 `curated.yaml`。
- 门：D8 转绿；每个技能有 provenance；许可证 allowlist 绿；禁止手写正文。

### P6 — 预置角色目录（先 6 个主干）

- `general-purpose`、`backend-coding`、`frontend-taste-review-coding`、`test-case-building`、`teacher`、`de-ai-writing`。
- `$prompt-optimizer`（来自开源 `prompt-engineer`）。
- 门：每个 profile 至少一条端到端派发用例；用户新建 → 派发 → 改 prompt → 再派发，hash 不同。

### P7 — 退场与 ratchet

- 删除 fork 的 plan/node 派发路径。
- `teammate` 兼容映射登记（旧面/新面/首调用方/删除里程碑/归零命令）。
- 更新 README、`curated.yaml`、方法数 ratchet。
- 门：全仓测试绿；删除清单完整；`TestRemovedForkPlanDispatchZeroRefs` 绿。

---

## 4. 每批交付格式（缺一项退回）

1. **首次失败证据**：红测名 + 失败输出原文。
2. **修改清单**：文件 → 变更点。
3. **删除/合并清单**：文件:行 → 新唯一位置。
4. **验证输出**：受影响包测试命令与结果原文。
5. **结构证据**：新增/变更的 DTO、interface、struct；依赖边；文件规模变化。
6. **未触碰文件**：明确列出本轮没有改的高冲突文件。
7. **阻塞与待裁决**：遇到语义冲突立即停，不通过新增适配层绕过。

---

## 5. 停止条件（立即停并上报）

- 需要修改 `contract` 的既有 wire 字段（改名/删除）才能继续。
- 需要 `backend` import `application` 或反向依赖才能继续。
- 发现同一判据已有第二份实现，且合并会触碰两个以上领域包。
- 用户对 N1–N6 未拍板。
- 需要删除/移动用户数据或执行 clean/release。
- 许可证无法确认允许再分发（尤其 NC / source-available）。

---

## 6. 验证命令

```text
gofmt -l .
go build ./...
go build -tags "gui,desktop,production" ./...
go vet ./...
go test ./... -count=1 -timeout=120s
go test ./test/ -count=1
node --test gui/frontend/dist/*.test.mjs
git diff --check
```

重点红测：

```text
go test ./backend/engine/assemble -run 'ForkSubagent|SingleDispatch|ProfileHash' -count=1 -v
go test ./boot/sessiondapp -run 'SubsessionSubagent|SubsessionSpawn' -count=1 -v
go test ./backend/tool/fork -run 'Profile|BatchKill' -count=1 -v
go test ./backend/multiagent/teamwork -run 'DispatchProfile|PlanLock' -count=1 -v
go test ./application/assembly -run 'PlanBindsGoal|GoalDoneInFlight' -count=1 -v
go test ./backend/engine/plugin -run 'Provenance|Vendored' -count=1 -v
go test ./test -run 'ToolMeta|Curated' -count=1 -v
```

---

## 7. 一句话

**先把一条子代理做成真的跨进程、真的带 profile、真的只有一条执行路径；再把 goal 与 plan 收进一个 Workstream；最后才灌角色和技能。**
