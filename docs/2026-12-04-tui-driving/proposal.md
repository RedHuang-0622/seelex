# TUI 驱动优化议案

日期：2026-12-04
背景：为了让 `mbd-studio` 插件跑到"真前端可用"，被迫用 pty + 屏幕匹配去驱动 TUI。
一次完整验收要写 ~200 行驱动脚本、踩 7 个输入/审批坑，且判定只能靠会话落盘反查。
本议案给出把这条路径工程化的方案，按投入产出排序。

## 0 现状与痛点（按痛感排序）

| # | 痛点 | 证据 |
|---|---|---|
| 1 | **没有单回合非交互入口** | TUI 产物是 split-only，`-frontend backend` 明确拒绝（`product_frontends_default.go:18`）；要跑一次真回合只能开 pty |
| 2 | **审批卡必须人工按** | `-permission full` 不放行 Proc/Dangerous；MCP 工具全是这一类，一次建模会话要按十几次 |
| 3 | **两套栈不能共存** | 管道名写死 `\\.\pipe\seelex-hub`（`wire_windows.go:88`），第二个 frontend 直接 `HUB_MISMATCH` 退出 |
| 4 | **输入不可预测** | 欢迎页吞首键；长文本折叠成粘贴吞 Enter；`/命令 参数` 弹建议吞 Enter |
| 5 | **没有机器可读的事件流** | 帧日志在内存环形缓冲；`sessiond` 日志有 attach 但没有工具结果 |
| 6 | **空 store 首启死路**（已修） | `enterSession` 回 0 行即报错；已补 `beginFirstSession` |

## 1 P0：恢复"单回合非交互执行"入口

**做什么**：新增一个不依赖前端 UI 的执行面，形态二选一（推荐 A）：

- **A. TUI 产物内置 `-prompt`**：`seelex -frontend tui -prompt "..." -permission full`
  起 split 栈、提交一回合、把事件按 NDJSON 打到 stdout、回合结束退出（exit 0/1）。
- B. 独立子命令 `seelex-exec`（新 main 包）：只做 hub+sessiond 驱动，不渲染。

**为什么是 P0**：它同时消灭痛点 1/4/5——没有按键、没有屏幕、没有粘贴折叠，CI 可直接跑。
今天验证插件的全部人工驱动脚本都可以删掉。

**实现要点**：
- 复用 `console/backend_console.go` 的 `submitBackendPrompt` + `EventLogger` 形状（已经写好、
  只是随 backend 前端退役而不可达），把它接到 split 驱动上。
- 事件输出已被 `sessiond`/hub 的 observer 通道覆盖；只需订阅并序列化，不新增协议。
- 退出码：回合成功 0、工具/模型失败 1、配置错误 2。

**验收**：
- `seelex -frontend tui -prompt "调用 activeModel"` 在干净环境里 30s 内输出 NDJSON 并退出。
- 同一条命令在 CI（无 TTY）可跑。
- 用它复跑今天的 mbd-studio 验收，删除 pty 驱动脚本。

**成本**：中（1 个入口 + 事件序列化 + 2 个用例），不需要改协议。

## 2 P1：测试/自动化用的审批策略

**做什么**：允许显式、可审计地跳过交互审批，仅限 Proc/Dangerous 且只在指定 flag 下：

```
-permission full -auto-approve=mcp        # 只自动批 MCP 工具
-AUTO_APPROVE 环境变量（仅测试构建）      # 或单独 tag
```

**为什么**：MCP 工具天生是 `Proc/Dangerous`，一次建模要按十几次；这是 P0 之外最大的摩擦。
**必须**：默认关闭、回执里写明"本次运行 N 次自动批准"，且 `switch_plugin`、`bash` 这类
改变系统面的工具**不在**可自动批准集合内（白名单按工具名前缀，如 `*-mcp-*`/`<plugin>__*`）。

**验收**：无 flag 时行为与今天完全一致；带 flag 时审批回执标 auto；`switch_plugin` 仍要求人工。

**成本**：小（权限策略里加一个白名单分支 + 用例）。

## 3 P2：管道名按安装身份派生

**做什么**：`defaultPipePath()` 从固定名改为 `\\.\pipe\seelex-hub-<installID>`
（`installID` 已由 stateDir 派生，`hubwire.InstallID`）。

**为什么**：现在两套栈不可能并存——并行任务、开发机多版本、CI 并行 job 都会撞。
endpoint 文件已经按 stateDir 隔离了，只有管道名没跟上，是明显的不一致。

**验收**：两个不同 `SEELEX_HUB_STATE_DIR` 的 TUI 可同时运行、互不干扰；同一 state 下第二个
实例仍按单实例语义连到第一个。

**成本**：小（一处命名 + 兼容旧名的迁移说明；旧名仅在未设置 stateDir 时保留）。

## 4 P3：输入语义确定化（TUI 本身）

三条小修，都是"非人类输入"下的可预测性：

1. **首屏不再吞键**：欢迎页收到任意字符时，把该字符留给输入框而不是只当"开始"。
2. **粘贴折叠不要吞 Enter**：已折成占位符时，Enter 应直接提交（代码里有这条意图，
   但 `checkPaste()` 在 `case "enter"` 分支先返回，实际吞掉了）。
3. **建议弹窗下的 Enter**：建议已高亮且输入以 `/` 开头时，第一次 Enter 选建议、第二次提交
   ——现在第二次也被吞。

**验收**：pty 里"一次输入 + 一次 Enter"即可提交长文本与 `/cmd args`；现有 TUI 单测全绿。

**成本**：小，但碰 `tui.go` 的按键状态机，需要补 3 个用例。

## 5 P4：转录落盘开关

**做什么**：`SEELEX_TUI_TRANSCRIPT=<path>` 时，把气泡渲染成纯文本追加写盘（不含 ANSI）。
**为什么**：现在帧日志只在内存环形缓冲，出问题只能靠 pty 抓屏。
**验收**：设置后文件里能看到用户输入、工具调用、助手正文、审批记录。
**成本**：小（`DriverClient.logf` 旁边加一条 writer）。

## 6 P5：把 E2E 驱动脚本沉淀进仓库

**做什么**：`scripts/tui-e2e.py` + `docs/test/tui-e2e.md`：封装今天的 6 条纪律（隔离、
欢迎页、分片打字、审批、帧内检测、会话落盘判据）。
**前置**：P0 落地后此脚本只服务"UI 层抽查"，不再是唯一验收手段。
**成本**：小；但**不建议**在 P0 之前投入——那等于把 workaround 固化。

## 7 建议排期

```
P0（非交互入口）  →  P1（审批策略）  →  P2（管道隔离）  →  P3（输入语义）  →  P4/P5
   验收主力              去掉人工按键         并行/CI 可共存       少踩坑          可观测/沉淀
```

P0+P1 完成后，今天这套 pty 流程可以整体退场；P3 是纯体验修复，可并行插队。

## 8 与本轮已交付的关系

- 已修（本批）：空 store 首启引导（痛点 6）、插件 MCP 工具被 include 挡掉、
  切插件后冻结工具视图不失效。这三条是**插件能用**的前提，与本文的**驱动难用**是两件事。
- 未改：审批策略（P1）、管道名（P2）、输入语义（P3）——都需要你拍板是否立项。
