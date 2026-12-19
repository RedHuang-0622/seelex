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
- **不再有 Plan / Teamwork 独立 Skill**：`$plan`、`$plan-efficiency` 与 `$teamwork` **Skill** 均已退场（`plugins/default/teamwork/SKILL.md` 已删）。长任务编排统一归 `$goal`（`goal_plan/work/item/milestone/join/close` + `session_spawn` / `job_*`），执行单元统一为跨进程下级会话（派发时由 Agent Profile 装配领域插件）。
- 每个子目录是一个通用 Skill（`$` 前缀召回）。
- `$goal` 是唯一长任务编排技能：同时承载目标看板（正文/完成条件/打点）与里程碑屏障 / WorkItem DAG 计划、跨进程 Subagent 派发及在飞门禁收口。**不再有席位轮转。**
- 激活专用 Plugin 后，Registry 只展示该 Plugin 发布的 Skill；退出后恢复 default/global 集合。

## Skill 说明

`default` 只保留 5 个普世通用 Skill，收录标准：任何形态的 general agent 都会用到；约束靠算法、脚本或工具契约，不靠堆提示词；有可调用的 agentic CLI；单个 Skill 自成一体，不拆成互相引用的碎片。

| Skill | 定位 | 算法 / CLI 约束 |
|---|---|---|
| `$goal` | 长任务唯一聚合根：目标看板、里程碑屏障 + WorkItem DAG、跨进程 Subagent 派发与验收；已并入项目看板按需读取（`project_board_read`，派生投影，非事实源） | `goal_*` / `session_spawn` / `job_*` 工具契约；在飞门禁；DAG 依赖拓扑 |
| `$writing` | 文书写作与去 AI 味：README / 产品叙事 / 技术文档 | `writing_lint.py`：套话词表、分号链、超长句、节拍器分段、README 信息倒置，`--strict` 退出码做门禁 |
| `$desktop-discipline` | 共享桌面红线：禁止置顶覆盖、禁止抢前台、无窗口读图顺序 | 读图顺序 `read_file` → OCR → PIL/numpy → ffmpeg |
| `$visual-answer` | `seelex-html` 沙箱可视化回答与前端动效规范 | 沙箱帧：无网络、无应用访问 |
| `$ssh` | 宿主机 SSH 薄封装 | `ssh_run.sh` / `ssh_run.ps1`；不存地址与口令，失败显式报错 |

已退场（2026-12-08）：`code` / `code-aesthetics` / `review` / `test`（空口号模板，专业版在 `software-engineering` 的 `code-reviewer` / `test-master`）、`plan-design` / `plan-norm`（`$plan` 退场后无接收方）、`cli-design`（TUI 样板）、`cli-anything-wps`（与 `office/wps` 重复）、`project-board`（并入 `$goal`）。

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
