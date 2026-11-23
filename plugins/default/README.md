# Default Plugin

## 生态位

`default` 是未选择专业形态时的开放能力入口，允许所有已注册工具并展示全局 Skill。它适合通用对话、跨域任务和插件选择前的探索。

主要消费方：`plugin.Loader`（读取 manifest）、`seelebridge.Runtime`（注册工具过滤）、
`skill.Registry`（计算可见 Skill 集合）。

## 生命周期

```mermaid
stateDiagram-v2
    [*] --> DefaultActive: 启动基线（include / exclude 均为空）
    DefaultActive --> Specialized: 激活专用 Plugin（如 hardware）
    Specialized --> DefaultActive: 停用专用 Plugin
    note right of DefaultActive
        工具：全部已注册工具
        Skill：default/global 集合
    end note
    note right of Specialized
        工具：按插件 include / exclude 过滤
        Skill：只展示该插件发布的集合
    end note
```

工具可见性与执行授权是两层：`default` 不等于 full-access permission。

## 实现

- `plugin.md` 的 include/exclude 均为空，交由 Seele Tool holder 暴露全部工具。
- **不再有 Plan / Teamwork 独立 Skill**：`$plan`、`$plan-efficiency` 与 `$teamwork` **Skill** 均已退场（`plugins/default/teamwork/SKILL.md` 已删）。长任务编排统一归 `$goal`（`goal_plan/work/item/milestone/join/close` + `subagent_dispatch/message/context/items/accept/fail/recover`，旧 `team_*` 仅保留一版兼容别名），执行单元统一为跨进程 Subagent（派发时由 Agent Profile 装配领域插件）。
- 每个子目录是一个通用 Skill（`$` 前缀召回）。
- `$goal` 是唯一长任务编排技能：同时承载目标看板（正文/完成条件/打点）与里程碑屏障 / WorkItem DAG 计划、跨进程 Subagent 派发及在飞门禁收口。**不再有席位轮转。**
- 激活专用 Plugin 后，Registry 只展示该 Plugin 发布的 Skill；退出后恢复 default/global 集合。

## Skill 说明

| Skill | 定位 |
|---|---|
| `$goal` | 长任务唯一聚合根编排技能：目标看板（正文 + 完成条件 + 打点）+ `goal_plan/work/item/milestone/join/close` 计划面 + `subagent_dispatch/message/context/items/accept/fail/recover` 跨进程派发与验收（已吸收原 `$teamwork`） |
| `$plan-design` | 启发式方案设计：标杆调研、方案对比、技术选型 |
| `$plan-norm` | 约束式规范方案：ASPICE 追溯、变更影响分析、审查检查单 |
| `$code` | 代码实现：接口优先、增量验证 |
| `$code-aesthetics` | 代码审美：命名、简洁、可读、idiomatic |
| `$review` | 代码审查：正确性 / 安全性 / 性能 / 可维护性 / 一致性 |
| `$test` | 测试编写：单元 / 集成 / 边界，table-driven |
| `$cli-design` | CLI / TUI 交互设计：组件选型、配色、键盘映射 |
| `$cli-anything-wps` | 下载件（上游 MIT，sha256 记在目录 README）：WPS Office COM 自动化的 CLI，主力用法是 JSON 数据驱动 PPT 自动生成（模板背景 → matplotlib 图表 → `data.json` → PPTX+PDF），含元素编排、版式硬约束与 5 维质量阈值 |
| `$ssh` | 宿主机 SSH 薄封装：`SKILL.md` 说明 `ssh_run.sh` / `ssh_run.ps1` 的调用与失败码；Seelex 不保存地址/用户/口令，别名与密钥全部来自宿主机 `~/.ssh/config` 与既有密钥/agent |

## 非职责

Default 不等于 full-access permission。工具可见性与执行授权是两个独立层次。

## 依赖与生命周期

manifest 由 `plugin.Loader` 读取，Tool filter 由 `seelebridge.Runtime` 注册，Skill 可见性由 `skill.Registry` 计算。Default 通常是启动基线；专用 Plugin 停用后回到全局 Skill/工具视图。

## Review

- 新全局 Skill 是否真的适用于所有形态；领域专用 Skill 应放到对应 Plugin。
- 不要用 default 绕过 project scope 或 approval。

## 验证

```text
go test ./skill ./plugin . -run 'Plugin|Skill|Layout' -count=1
```
