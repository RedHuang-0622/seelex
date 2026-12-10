# 工具权责模型（已退役）：主体 × 路由组 × 位 → 四模式 + 工具声明

状态：**已退役（2026-11-22，破坏性替换）**　取代此文的权威口径：
[`permission-model-v2.md`](permission-model-v2.md)（两旋钮 + 工具声明 + mandate）、
[`permission-v2-program.md`](permission-v2-program.md)（跨仓三阶段 P1→P2→P3）。

本文保留作**历史锚点与迁移映射**：仓库内多处旧链接指向这里，此处不再描述任何
"当前实现"。凡本文与代码冲突，以代码与 `permission-model-v2.md` 为准。

---

## 1. 退役了什么（旧模型 → 新模型）

| 旧概念（本文原文口径） | 现状 | 新落点 |
|---|---|---|
| **主体**（`root` / `sub` / `emp_ro` / `emp_rw`） | 删除。执行面不再按"谁在调用"分档 | 主代理面按**会话模式**；被委派面按**派工单 mandate**（`Sandbox=workspace_write × Approval=never`） |
| **位**（Linux 式 rwx）与 `BitEnforcer` | 删除。不再有位运算、缺位口径与逐格授权 | 工具声明 `Effect`（FSRead/FSWrite/Proc/Net/Desktop）× `Risk`（Routine/Dangerous/Irreversible） |
| **权限向量** / 档位向量预设（`TierVector` / `TierCells`） | 删除。角色级权限向量与角色权限面板整链退场 | 会话级四模式（`confirm` / `auto_high` / `plan` / `full`）+「允许操作电脑」收窄开关 |
| **sudo / 提权页 / 角色会话审批归属** | 删除。被委派面零审批卡，越界返回结构化 `AccessRefusal` | 审批只发生在**委派边界**（`subagents_dispatch` / `team_plan` / `team_dispatch` / worker 派发） |
| **规则表**（`PermissionRulesForShell` / 委派 ask 规则） | 删除。委派点 ask 改由声明 `AlwaysAsk` 结构性表达 | `defaultpolicy.Judge` 的唯一判据 |
| **路由组表**（工具名 → `ro/rw/rw_session/rw_desktop/ctl/sched/adm/bash`） | **保留但不是判据**：只服务工具面目录与前端图标；组不参与 allow/ask/deny | 判定读 `Decl.Effect`；组集合收敛属独立"路由组重构"批次 |

## 2. 旧档位映射（只读时发生一次）

| 旧档位（持久化 `permission_tier`） | 新模式 |
|---|---|
| `manual` | `confirm` |
| `edit` | `auto_high` |
| `auto` | `auto_high` |
| `full` | `full` |

映射唯一实现在上游 `tools/permission/defaultpolicy.MigrateLegacyTier`，下游经
`backend/limit/policy.ProfileForLegacyTier` 注入；读到只有旧档位的会话时**一次性写回**
新模式并清空旧键（`kernel/limit/profile.RestoreFor`）。旧配置键
`permission.rules` / `groups` / `subjects` / `missing_bit` 容忍解析、不参与判定，
启动时告警一条。

## 3. 安全边界的去向（旧文 §7 的遗留问题）

旧文记录的两条漂移风险已由新模型正面回答，不再需要"双份名单"：

1. **沙箱外全权 vs 越权**：被委派面在 `workspace_write` 沙箱内全权、零审批；
   破坏性命令与逃逸构造（子壳/解释器/下载即执行）在任何模式都拒绝，
   被委派面按 `AccessRefusal` 落成结构化理由，不进上下文。
2. **越权提权页污染上下文**：已删除。审批卡只出现在委派边界，执行面没有人类在环。

## 4. 历史实现落点（仅考古）

旧文提到的 `backend/tool/registry/permission_policy.go` 主体类策略、
`backend/limit/policy/tiers.go` 的档位向量、`main.go` 的 `setupPermissionGate` 覆盖合并，
均已在 P3 的 S3a/S3b/S3c 批次删除或改写成
`backend/tool/registry/permission_judge.go`（判定接线）与
`kernel/limit/profile`（模式编排）。

旧文原文可在 Git 历史中查阅（最后有效版本：2026-10-25）。
