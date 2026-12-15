# backend/tool/browser

## 生态位

`backend/tool/browser` 是 Seelex 的受控浏览器（Browser Use）原生 CDP 工具域实现，负责启动/连接独立 Profile 的无头 Chrome/Edge 进程、管理多标签页与会话隔离、向模型暴露 `browser_*` 工具族，并将实时截图帧与人工接管提示投影到前端。

主要调用方：
- `boot/sessiondworkerapp`：在工程会话宿主启动时装配 `Manager` 与 `Tools`，并将投影回调接到 `Runtime.PublishLiveEvent`。
- `gui`（经端口或本地工具能力开关）：查询工具族清单、读取投影与转发用户直接键鼠输入。

## 职责与非职责

- **职责**：
  - 发现并连接本机 Chrome/Edge CDP 端点（含 `DevToolsActivePort`），管理独立持久化 Profile 与多标签页隔离。
  - 实现 `browser_open`、`browser_snapshot`、`browser_click`、`browser_type`、`browser_press`、`browser_scroll`、`browser_wait`、`browser_handoff`、`browser_tabs` 等工具处理器与参数 Schema。
  - 提供人工接管（`handoff`）挂起/恢复机制以及用户直接鼠标/滚轮/键盘输入（`user_input.go`）通道。
  - 经 `contract/dto` 广播 `BrowserProjectionFrame`（截图、URL、状态、虚拟光标、接管提示）。
- **非职责**：
  - 不依赖 `application/`、`gui/`、`tui/` 或 `store/`；不直接操作前端 DOM 或持久化会话账本。
  - 不做自动绕过登录/验证码/风控逻辑；遇到人机验证或登录必须走 `browser_handoff` 交由用户接管。

## 目录结构

| 文件 | 职责 |
|---|---|
| `cdp_client.go` | 轻量原生 Chrome DevTools Protocol WebSocket 客户端与请求/响应复用 |
| `manager.go` | 浏览器进程拉起、独立 Profile 管理、多标签页创建与会话隔离 |
| `projection.go` | 投影帧构建、截图抓取与状态发射 |
| `handoff.go` | 人工接管等待队列与决议（继续 / 中止）管理 |
| `user_input.go` | 用户直接键鼠/滚轮输入连接池与 CDP 派发 |
| `tools.go` | `Tools` 结构体、`Register` 注册与导航/快照/点击/输入处理器 |
| `tools_actions.go` | 按键、滚动、等待、人工接管处理器及辅助函数 |
| `tools_schema.go` | `browser_*` 工具名常量与 JSON Schema 定义 |
| `*_test.go` | 单元、并发与 opt-in 真机 Chrome CDP 冒烟测试 |

## 核心实现

- `Manager`：持有 CDP 客户端、标签页映射、并发锁与 `HandoffManager`，按 `(session_id, tab_id)` 隔离页面目标。
- `Tools`：接收 `Deps`（`Manager`、`IsEnabled`、`Register`、`StoreMedia`、`AttachImage`），把 CDP 能力注册进引擎工具注册表。
  会话归属按 `Deps.SessionID` → 执行 `ctx`（`task_context` / `internal/telemetry`）解析，二者皆空才回落 `"default"`；
  sessiond 每进程承载一个会话、注册时不带静态会话号，真实会话 ID 由引擎执行 ctx 注入，保证投影帧与
  `ProjectionHub.Latest(sessionID)` 使用同一键。
- `HandoffManager`：为 `browser_handoff` 创建挂起请求并阻塞等待前端决议或上下文取消。

## 数据流与生命周期

1. `boot/sessiondworkerapp` 创建 `Manager` 并注入 `onFrame` 回调（转发为 `browser.projection` 实时事件）。
2. 模型调用 `browser_open` / `browser_click` 等工具 → `Tools` 从执行 ctx 解析真实会话 ID，经 `Manager.EnsureTab` 获取目标标签页 → 发送 CDP 命令 → `emitState` 抓取画面并推送 `dto.BrowserProjectionFrame`（`session_id` 为真实会话，不再落到 `"default"`）。
3. 需用户登录/验证时，模型调用 `browser_handoff` → 推送 `waiting_human` 帧 → 用户通过 `user_input.go` 直接操作或解决接管提示后继续执行。
4. 宿主退出或清空 Profile 时关闭标签页并释放 CDP 连接。

## 依赖方向

- **允许依赖**：标准库、`contract/dto`、`github.com/RedHuang-0622/Seele/types`、`golang.org/x/net/websocket`（或项目既定 WebSocket 依赖）。
- **禁止反向依赖**：不得 import `application/`、`boot/`、`gui/`、`tui/`、`store/`。

## 并发与安全约束

- 标签页创建与查找持锁保护，长耗时 CDP 调用在释放管理锁后执行，避免阻塞并发会话与用户输入。
- 仅使用独立用户数据目录（Profile），不得读取或篡改用户日常浏览器主 Profile。
- `browser_handoff` 必须尊重 `ctx.Done()`，避免 goroutine 泄漏。

## 扩展方式

- 新增 `browser_*` 工具时：在 `tools_schema.go` 增加工具名与 Schema，在 `tools.go` / `tools_actions.go` 实现处理器并在 `Tools.Register()` 与 `AllToolNames()` 中登记；同步检查权限声明表 `backend/limit/policy`。

## Review 指南

- 单文件行数不得超过 `contract` 的 BM001 预算（500 行）。
- 任何新增动作都必须在开始与结束时发射状态帧，结束时清空过期的 `action_label`。
- 用户直接输入路径不得与 `EnsureTab` 形成锁竞争或连接泄漏。

## 测试与验证

```text
go test ./backend/tool/browser/... -count=1
```

关键测试：`manager_test.go`、`tools_test.go`、`concurrency_test.go`、`live_smoke_test.go`（默认 opt-in 跳过）。
