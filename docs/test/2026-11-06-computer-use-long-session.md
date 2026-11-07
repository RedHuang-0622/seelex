# Seelex GUI long-session browser-use script

## 目的

用隔离工作区验证当前未提交实现的长会话 UI 链路：工作区绑定、多轮对话、todo/task
台账、文件写入、测试执行、subagent 后台派发、teammate 团队派发、Board 增量、冷
快照与会话恢复。

## 固定现场

- 工作区：`C:\Users\redre\Documents\seelex-cu-long-session-2026-11-06`
- 隔离会话数据：`C:\Users\redre\Documents\seelex-cu-long-session-2026-11-06-data\sessions`
- GUI 构建：`C:\Users\redre\Documents\seelex-cu-long-session-2026-11-06-data\app\seelex_gui.exe`
- 启动拓扑：必须使用 `-topology=split`；同目录需有 `seelex-hub.exe` 与
  `seelex-sessiond.exe`，并设置隔离的 `SEELEX_HUB_STATE_DIR`
- 进程判据：GUI 会话启动后必须同时看到 `seelex_gui.exe`、`seelex-hub.exe`
  与对应 `seelex-sessiond.exe`；只有 GUI 时本脚本无效
- 测试配置：应用从仓库工作目录读取现有配置；不查看、不复制、不打印凭据。

## 验收表

| 轮次 | 用户意图 | 预期工具/状态 | 通过判据 |
|---|---|---|---|
| 1 | 侦察工作区，建立 todo/task | `todo_init`/`todo_add`/`task_add` | GUI 工作台出现 todo 与 task 行 |
| 2 | 修复 summary 与版本校验 | 文件读取、写入、bash 测试 | 首轮测试由红转绿 |
| 3 | 强化输出语义与错误退出 | 编辑、测试 | CLI JSON 稳定、invalid 行退出 2 |
| 4 | 两名 subagent 并行审计 | `fork_subagents` + `bg_manage` | 返回两个 job handle，Board 出现 subagent 行 |
| 5 | 召唤 teammate 验收 | `team_plan`/`team_dispatch`/`team_accept`/`team_close` | 团队板出现 member/work item/audit |
| 6 | 冷恢复与会话核对 | 切换会话/重载快照 | 历史、Board、tool trace 不丢；无重复事件 |

## 每轮固定提示

### 第 1 轮

```text
你当前绑定的是 Release Readiness Console 测试工作区。请先只做侦察：
1. 阅读 README.md、TEAM_BRIEF.md、测试和数据；
2. 用 todo_init/todo_add 建立至少四个 todo；
3. 用 task_add 登记“实现 summary”“修复版本校验”“测试与文档核对”三个 task；
4. 本轮不要改文件。最后列出你建立了哪些台账项，并指出现有失败测试。
```

### 第 2 轮

```text
继续同一会话。现在修复 src/release_check.py，使现有测试通过。要求：
- 统计 ready/blocked/invalid；
- 只接受 major.minor.patch；
- packages 按字母排序且去重；
- 使用 bash 运行完整 unittest；
- 每完成一个 task 更新对应状态。
报告测试命令、退出码和结果摘要。
```

### 第 3 轮

```text
继续。增加一个边界用例：空 CSV 只输出 total=0 的空统计并退出 0；
JSON 必须 sort_keys 且没有临时文件名。运行完整测试。
检查当前 todo/task 进度并收口尚未完成的项。
```

### 第 4 轮

```text
继续。使用 fork_subagents 并行派发两个子代理，不要串行自己做：
- id=edge-audit，目标：审查 release_check.py 的 CSV/版本边界，给出最小补丁建议；
- id=docs-audit，目标：核对 README、TEAM_BRIEF 与真实行为是否一致。
调用后立即返回两个 job handle；再用 bg_manage(op=observe) 查看一次状态。
不要等待两者完成。
```

### 第 5 轮

```text
继续同一会话。用 teamwork 工具创建一个单成员 verify 团队，创建一个工作项，
让该 teammate 检查完整测试结果和 JSON 输出。完成 work item 验收后 team_close
整队收口。明确报告 team id、member、work item 与收口结果。
```

### 第 6 轮

```text
继续。现在做最终验收：
1. 重新读取当前工作区并运行完整测试；
2. 汇总已完成的 todo/task、subagent 与 teammate 结果；
3. 说明当前 GUI 工作台里四个领域 Board 各自的状态；
4. 给出可复核的文件路径与测试命令。不要修改代码，除非测试失败。
```

## 断言

1. 六轮在同一 session 中完成，不切换工作区。
2. 第 1 轮后工作台已有 Todo 与 Task Board，内容不是只在聊天正文里。
3. 第 2/3 轮每轮都有真实 shell 工具完成记录。
4. subagent 派发不阻塞主回合，至少出现两个后台 handle。
5. teammate 操作产生团队看板投影，并在收口后显示终态。
6. 会话正文、tool trace、Board 水位在重载后一致；同一事件没有重复。
7. 测试工作区外文件不得被修改。
8. 普通 `todo_init/task_add` 完成后工作台应立即更新，不得依赖打开 subagent
   或冷重载才出现 Board 行。
