# 执行提示词 v2（teammate → subagent 重构）

用途：直接交给执行 Agent。事实源是 [`plan.md`](plan.md) 与 [`frontend-spec.md`](frontend-spec.md)；本文件只做任务书。

---

## 1. 目标

把 Seelex 的长任务执行面收敛成：

- **Goal**：唯一聚合根（目标 + 计划 + 派发台账）。
- **Teamwork**：Goal 下的计划/派发能力，不再是并列领域，不再有 `$teamwork` skill。
- **Subagent**：唯一执行单元，强制跨进程；`teammate` 从代码/wire/工具/文档/UI 退役，留给未来的 workeragent。
- **Agent Profile**：固定角色 × 固定插件/技能，派发时装配；覆盖产品/软工/硬件/教学/论文/设计/视频等领域。

---

## 2. 硬约束（违反即退回）

1. **顺序**：设计复核 → 改名/契约 → 跨进程/派发 → Goal 吸收 Teamwork → Profile 目录/主代理 → 插件技能打包 → 前端样式 → 全领域角色 → 退场。不得先填角色再改接口。
2. **先红后绿**：每条缺陷先提交失败用例（或新包编译失败），再实现，再复跑同一用例；禁止改测试迁就实现。
3. **单一实现**：派发执行、profile 解析、goal 生命周期、teammate 映射各只有一处。交付必须列删除清单（文件:行 → 新唯一位置）。
4. **依赖方向**：`backend` 不 import `application`；`application` 不 import `backend`；跨层只经 `contract` 端口；`internal/host` 是唯一双向适配层；`boot` 是组合根。
5. **跨进程强制**：`SubsessionSpawner` 未装配 = 派发失败；没有产品级同进程回退；`SEELEX_SUBSESSION_PROCESS` 退役。测试默认开真实子进程；CI 无权限时单独 job 或显式跳过。
6. **技能必须开源**：`SKILL.md` 正文一律 vendored，带 `PROVENANCE.md`（upstream/commit/license/sha256/redistributable）；禁止手写技能正文。NC/source-available 不进入发行包。
7. **权限不随 profile/plugin 走**：profile 只声明 `tools_policy`（沙箱档）；权限授予仍由派工单/宿主决定。
8. **子代理不得再派子代理**：工具面隐藏 + spawn 端口拒绝，错误码统一。
9. **前端**：业务/UI 只按 `frontend-spec.md` 改；不改甘特几何/依赖判据；不新增动画；先改测试期望再改 CSS。
10. **不碰用户数据**：不执行 `make clean/release`、`rebuild-gui`、`git clean/reset`；不动 `.seelex`、`config/*.yaml`、`dist/`。需要时按 `MEMORY.md` 中文预警并等待确认。

---

## 3. 作业优先级

### P0 — 设计复核

- 读 `plan.md` §0.1/§0.3 与 `frontend-spec.md`；确认 R1–R6、F1–F5。
- 产出：拍板记录 + 每条缺陷的红测名。
- 门：不改代码；用户确认。

### P1 — 改名与契约（teammate → subagent）

- DTO：`Subagent` / `Goal` / `Plan` / `AgentProfile`；`ConversationKind` = `main|subagent` + `bound`。
- `workunit.Kind` = `job|subagent` + `Persistence`；旧 `teammate` 只在解码。
- `SubsessionSpawnRequest` 增加 profile/goal/plan/item/batch/persistence。
- `sessiond` 增加 `--persistence`；`--kind=teammate` 兼容一版。
- 前端 `agent-conversation-view.js` 读 `bound`，显示“子代理”。
- 门：`go build ./...` 绿；旧持久化样本可读；`TestNoNewTeammateIdentifier` 绿。

### P2 — 强制跨进程与单一派发

- `SubsessionSpawner` 强制；未装配失败；开关退役。
- `internal/host/goalwork_ports.go` 实现 `Executor`。
- `fork` 改调 `contract.DispatchPort`；`subagent_dispatch` 支持单条/批量；批次取消。
- `sessiond` 放行 subagent 的 `--plugin`。
- 句柄统一 `bs-`；`bg_manage` 唯一，`jobs_manage` 兼容。
- 计划锁缩到预留/校验/记账。
- 门：D1/D2/D6/D9/D10/D11/D12/D18/D19/D20 转绿；4 并发起 4 进程、无孤儿。

### P3 — Goal 吸收 Teamwork

- 删除 `plugins/default/teamwork/SKILL.md`；内容并入 `plugins/default/goal/SKILL.md`。
- 工具改名：`goal_plan/work/item/milestone/join/close`、`subagent_dispatch/message/context/items/accept/fail/recover`；`team_*` alias 一版。
- Plan 头增加 `goal_id`；`goal_plan` 绑定 active Goal。
- `goal_done` 在飞门禁（`force`）。
- 工具可见性：`goal_begin`/`goal_done` 常显；其他 goal/subagent 工具在 goal active 时可见；子代理不可见。
- 权限组：goal/subagent 归 ctl；新增 `agent_manage`。
- 门：D4/D5/D14/D15 转绿；`TestGoalSkillOwnsOrchestrationTools` 绿。

### P4 — Agent Profile 目录与主代理提示词

- `backend/engine/agentprofile`（loader/registry/store）。
- `agents/README.md`、`agents/main-agent/agent.md`、`agents/general-purpose/agent.md`。
- `agent_list/get/create/update/delete`；`agent_manage` 组。
- 覆盖顺序：project > user > builtin；builtin 不可删。
- 主代理提示词：kernel assets + main-agent overlay。
- 门：D7/D17 转绿；子代理看不到 `agent_*`。

### P5 — 领域插件与开源技能打包

- 插件：`product`、`software-engineering`、`design-studio`、`academic-writing`、`video-studio`、`teaching`、`prompt-studio`（`hardware` 扩展）。
- `scripts/vendor_skill.py` + `PROVENANCE.md` + `curated.yaml`。
- `scripts/check_skill_provenance.py` 进 `make release`。
- 门：D8 转绿；许可证 allowlist；NC 不出发行包。

### P6 — 前端样式（M6）

- 按 `frontend-spec.md`：去边框、圆角、不透明纯色、白字状态、去 locked 透明度、对比度测试。
- 先改 `team-board-view.test.mjs` 的 5 组旧断言，再改 CSS。
- 门：`node --test gui/frontend/dist/*.test.mjs` 绿；GUI 手工走查 7 条全过。

### P7 — 全领域角色

- `plan.md` §1.5 的全部 profile；每个 profile 的 sandbox/预算落表。
- `$prompt-optimizer`。
- 每个 profile 一条端到端派发（fake provider）。
- 门：`TestEveryBuiltinProfileResolves`、`TestProfileDispatchMatrix` 绿。

### P8 — 退场与 ratchet

- 删除 fork plan/node 派发路径；删除 `team_*`/`jobs_manage` alias；`teammate` 只留解码。
- 更新 README、`curated.yaml`、方法数 ratchet、结构门禁。
- 门：全仓测试绿；删除清单完整；`TestRemovedForkPlanDispatchZeroRefs` 绿。

---

## 4. 每批交付格式（缺一项退回）

1. 首次失败证据（红测名 + 输出原文）。
2. 修改清单（文件 → 变更点）。
3. 删除/合并清单（文件:行 → 新唯一位置）。
4. 验证输出（受影响包命令与结果原文）。
5. 结构证据（DTO/interface/struct、依赖边、文件规模）。
6. 未触碰文件。
7. 阻塞与待裁决。

---

## 5. 停止条件

- 需要改既有 wire 字段的语义（非新增）才能继续，且没有兼容解码方案。
- 需要 `backend` import `application` 或反向依赖。
- 发现同一判据已有第二份实现，合并会触碰两个以上领域包。
- 跨进程在目标环境不可用且没有 CI 例外方案。
- 许可证无法确认允许再分发（NC / source-available）。
- 需要删除/移动用户数据或执行 clean/release。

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

重点：

```text
go test ./backend/engine/assemble -run 'Subagent|SingleDispatch|ProfileHash' -count=1 -v
go test ./boot/sessiondapp -run 'Subagent|SpawnerMandatory|SubsessionSpawn' -count=1 -v
go test ./backend/tool/fork -run 'Profile|BatchKill' -count=1 -v
go test ./backend/multiagent/teamwork -run 'Dispatch|PlanLock|Goal' -count=1 -v
go test ./application/assembly -run 'PlanBinds|GoalDoneInFlight' -count=1 -v
go test ./backend/engine/plugin -run 'Provenance|Vendored' -count=1 -v
go test ./test -run 'ToolMeta|Curated|GoalSkill|NoTeammate' -count=1 -v
node --test gui/frontend/dist/team-board-view.test.mjs
```

---

## 7. 一句话

**先把 teammate 这个名字从代码、wire、工具、前端和技能里清干净；再让 Goal 真正拥有 Plan 和派发；最后才是填 20 个领域的 Profile 和它们背后的开源技能。**
