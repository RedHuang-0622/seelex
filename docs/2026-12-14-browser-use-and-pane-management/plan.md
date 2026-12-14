# Browser Use（原生 CDP）、工具族开关与 Max/Mini Pane 管理详细设计

> 状态：**设计待评审**（遵循 `AGENTS.md` §9 契约优先与 §12 详细设计文档标准）
> 日期：2026-12-14

---

## 0 工程纪律

1. **契约先行**：先定义零依赖契约（`contract/dto`、`contract/protocol`、`contract/ports.go`），再写宿主配置覆盖、领域实现与 GUI 适配；禁止反向依赖或把业务判据塞进 `gui/` 与 `application/assembly`。
2. **先红后绿**：每个里程碑均须先写契约/结构/行为红测，确认失败后再实现，不得修改测试去迁就实现。
3. **单一实现**：
   - 工具族开关判据（环境变量覆盖 > `runtime-limits.json` > 内置默认）只存在于一处；
   - 浏览器与桌面控制的工具禁用门控复用统一 `ToolCapabilityGate`，同时作用于 **Tool Definitions 下发裁剪** 与 **调用期拦截**，不在多个调用点重复判断；
   - GUI 右栏 Pane 状态机（`mini` / `docked` / `max` / `island`）唯一收口在 `gui/frontend/dist/right-pages.js`，禁止顶栏与右栏各自维护一份状态。
4. **安全与合规红线**：
   - `browser_handoff` 遇到登录、扫码、支付或人机验证（CAPTCHA）时**必须暂停并请求人工接管**，禁止在代码中实现验证码破解或反爬对抗绕过；
   - 浏览器持久化 `--user-data-dir` 必须落在 Seelex 受控数据根目录下，禁止直接挂载用户日常默认 Chrome Profile 目录以防损坏或越权泄露隐私。
5. **删除顺序与编译门槛**：
   - GUI 原有 `capsule` 语义在升级为 `mini` 后保留兼容映射过渡，待前端测试与样式迁移完成后清理旧冗余选择器；
   - 每批次通过 `gofmt -l .`、`go build ./...`、`go build -tags "gui,desktop,production" ./...`、`go vet ./...`、`go test ./...` 与 `node --test gui/frontend/dist/*.test.mjs`。
6. **Commit 边界**：按领域分批提交（契约与开关层 → `backend/tool/browser` 引擎 → GUI 设置与 Pane/投影页面），不混入无关改动；未经用户明确要求不自动 commit/push。

---

## 1 灵感 + 模型

### 1.1 外部灵感来源

1. **Browser-Use / OpenAI Operator / Claude Computer-Use 的架构演化**：
   - 用 **Accessibility Tree（无障碍树）+ 稳定元素引用 `ref`** 代替纯像素坐标点击，大幅降低多模态 token 消耗并提升点击准确率；
   - 仅在需要视觉确认时按需附带节流截图（复用 Seelex 既有的 `imageattach` 通道）。
2. **Antigravity / Codex 工作台的 Pane 与操作投影交互**：
   - **独立后台浏览器进程 + 操作投影**：Agent 在独立 Chrome 实例中走 CDP 后台操作，不抢占用户系统鼠标/键盘；GUI 右栏提供非侵入式操作投影（虚拟光标 + 状态胶囊）让用户可观测；
   - **全页最大化（Max Pane）与胶囊收起（Mini Pane）**：允许右栏任意副页（浏览器、终端、Diff、文件等）一键覆盖主对话区进入沉浸视图，并可通过右上角 `Restore Pane`（`Ctrl+Shift+M`）秒级还原。

### 1.2 目标领域模型愿景

- **Browser Use 工具域（`backend/tool/browser`）**：与 `backend/tool/computer` 平级，管理受控 Chrome/Edge 进程、持久化 Profile、标签页生命周期、CDP 动作派发与运行态投影帧发射。
- **工具族能力开关（Tool Capability Registry & Overlay）**：将 `computer_use` 与 `browser_use` 纳入统一的工具族能力管理；关闭后整组工具从模型可见目录中移除，并触发关联后台进程优雅回收。
- **前端统一四态 Pane（`mini` / `docked` / `max` / `island`）**：所有右栏已注册页面自动继承四态布局与快捷键，遵循《Seelex 前端宪法 v1.0》的零几何动画与单主信号约束。

### 1.3 需要达到的效果（可验收）

1. **后台无感操作**：Agent 执行 `browser_*` 工具时，用户本机的系统鼠标、键盘与当前前台工作窗口完全不受干扰。
2. **低脚本特征真实内核**：通过 CDP 启动本机真实 Chrome/Edge 并挂载独立持久化 `--user-data-dir`，避开 Playwright 驱动与 `--enable-automation` 标识，保留正常登录态与 Cookie。
3. **可观测 + 可接管**：右侧浏览器副页实时投影页面画面、Agent 虚拟光标坐标与状态胶囊；遇到登录/人机验证时调用 `browser_handoff` 暂停并支持一键唤起真实浏览器窗口由用户接管，完成后无缝继续。
4. **工具族可开关**：设置页可随时开启/关闭 `Computer Use` 与 `Browser Use`，关闭后模型不再看到对应工具，后台浏览器自动退出。
5. **Max/Mini Pane 普及**：任意副页支持 `Ctrl+Shift+M` 或右上角按钮全页最大化覆盖主区与右栏（保留顶栏与左侧导航），`Restore Pane` 一键还原；支持一键收起为 Mini Pane 胶囊。

### 1.4 关键调用链伪代码

```text
// 1. 工具族开关与工具目录裁剪（backend/engine/assemble & infra/sessiond）
func VisibleToolsForTurn(ctx, session, allTools):
    caps = capabilityOverlay.EffectiveSnapshot() // env > runtime-limits.json > default
    for tool in allTools:
        if tool.Group == "computer_use" && !caps.IsEffective("computer_use"):
            continue // 从发给模型的 Tool Definitions 中整组剔除
        if tool.Group == "browser_use" && !caps.IsEffective("browser_use"):
            continue
        emit(tool)

// 2. Browser Use 工具调用 + 投影 + HITL 接管（backend/tool/browser）
func ExecuteBrowserClick(ctx, sessionID, args):
    if !capabilityGate.IsEffective("browser_use"):
        return ErrCapabilityDisabled("browser_use")
    tab = manager.EnsureTab(sessionID, args.TabID)
    x, y = tab.ResolveTarget(args.Ref, args.X, args.Y) // 优先 Accessibility ref，其次坐标
    emitProjection(sessionID, tab, StateClicking, Cursor{X: x, Y: y, ClickPulse: true})
    err = tab.CDPClick(ctx, x, y, args.Button, args.Double)
    emitProjectionAfterThrottle(sessionID, tab, StateIdle) // 带节流新帧
    return formatResult(tab, err)

func ExecuteBrowserHandoff(ctx, sessionID, args):
    tab = manager.EnsureTab(sessionID, args.TabID)
    reqID = handoffCoordinator.CreatePending(sessionID, tab.ID, args.Reason)
    emitProjection(sessionID, tab, StateWaitingHuman, Handoff{RequestID: reqID, Reason: args.Reason})
    decision = handoffCoordinator.Wait(ctx, reqID) // 阻塞直到用户在 GUI 点击 resume / abort
    if decision == Abort:
        return ErrUserAbortedHandoff
    emitProjectionAfterThrottle(sessionID, tab, StateIdle)
    return "human_handoff_completed"
```

```javascript
// 3. GUI 四态 Pane 切换（gui/frontend/dist/right-pages.js）
function setPaneMode(nextMode) {
  const normalized = normalizePaneMode(nextMode); // "mini" | "docked" | "max" | "island"
  if (normalized === currentMode) return;
  if (normalized === "max" && currentMode !== "max") {
    lastNonMaxMode = currentMode === "island" ? "docked" : currentMode;
  }
  currentMode = normalized;
  doc.documentElement.dataset.rightMode = currentMode; // 即时更新 CSS Grid，不做 width/height 过渡
  if (currentMode === "max") {
    doc.body.classList.remove("is-pane-wide");
  }
  syncTopbarModeButtons(currentMode);
  syncPageActionButtons(currentMode);
  notifyActivePagePaneState(currentMode); // 触发 terminal resize / browser 投影坐标重算
  animatePaneRevealIfNeeded(stackHost);   // 仅 opacity + <=8px translate（A06）
}
```

### 1.5 采用的设计模式

| 设计模式 | 解决的问题 | 落点 |
|---|---|---|
| **Strategy / 零依赖 Port** | 解耦宿主设置存储、引擎工具装配与具体浏览器运行时 | `contract/ports.go`、`backend/limit/overlay` |
| **Facade / Manager** | 统一托管 Chrome 进程生命周期、持久化 Profile 锁与多 Tab 映射，防止僵尸进程 | `backend/tool/browser/manager.go` |
| **Observer（节流瞬态事件流）** | 高频光标与截图帧不污染持久化 Session Transcript，仅推最新态给活跃前端 | `gui/view_stream.go` (`browser_projection`) |
| **State Machine（唯一视图状态机）** | 消除顶栏模式切换、右栏按钮与快捷键之间的状态漂移 | `gui/frontend/dist/right-pages.js` |

### 1.6 需要改动的文件（分层清单）

- **契约层（`contract/`）**：
  - 新增 `contract/dto/tool_capabilities.go`
  - 新增 `contract/dto/browser_projection.go`
  - 修改 `contract/ports.go`（增加 `ToolCapabilityActions`、`BrowserProjectionActions` 窄端口）
  - 修改 `contract/protocol/event.go`（新增 `EventBrowserProjection`）
- **宿主配置与限流层（`backend/limit/overlay/`）**：
  - 修改 `backend/limit/overlay/overlay.go`（在 `runtime-limits.json` 持久化 `tool_capabilities`）
- **Browser Use 领域包（`backend/tool/browser/`）**：
  - 新增 `manager.go`（Chrome 启动参数、持久化 `--user-data-dir`、进程回收）
  - 新增 `cdp_client.go`（Go 原生 CDP 会话、Accessibility Tree 提取、DOM/输入事件）
  - 新增 `tools.go`、`tools_schema.go`（11 个 `browser_*` 工具与 `ToolMeta` 簇声明）
  - 新增 `projection.go`、`handoff.go`（节流投影事件发射与 `waiting_human` 挂起/恢复协调）
- **工程宿主装配层（`infra/sessiond/`、`backend/engine/assemble/`）**：
  - 在 `infra/sessiond` 按角色与 `ToolCapabilityGate` 注入 `browser_*` 与 `computer_*` 工具族；
  - 变更开关时触发 `bumpToolCatalogVersion` 并通知浏览器管理器回收进程。
- **Application 与 GUI 桥接层（`application/`、`gui/`）**：
  - 修改 `application/` 对应服务暴露开关读写与投影查询；
  - 新增 `gui/bridge_browser.go`、`gui/bridge_tools.go`（或扩展 `gui/bridge_policy.go`）；
  - 修改 `gui/view_stream.go` 透传 `browser_projection` 瞬态事件。
- **GUI 前端（`gui/frontend/dist/`）**：
  - 修改 `index.html`、`styles.css`（设置页工具族开关行、`data-right-mode="mini|docked|max|island"` 网格规则、`Restore Pane` 按钮）；
  - 修改 `right-pages.js`、`app.js`、`page-settings.js`（统一四态 Pane 状态机、快捷键 `Ctrl+Shift+M`、设置开关接线）；
  - 新增 `page-browser.js`（右栏受控浏览器投影页：画面画布、虚拟鼠标 + 状态胶囊、人工接管横幅）。

---

## 2 调研依据与架构

### 2.1 外部依据与规范对齐

1. **《Seelex 前端宪法 v1.0》**：
   - `§0.2` 低装饰密度：浏览器投影页在同一视口只保留一个主活动信号（光标旁的状态胶囊），任务空闲后立即静止；
   - `§1.3 A06` 切换动效：Pane 模式切换仅做 `opacity` + `<=8px` 位移；
   - `§1.5` 禁止行为：严禁对 `width` / `height` / `top` / `left` 做 CSS 过渡动画。
2. **《AGENTS.md》§8 & §10**：
   - `backend/tool/browser` 独立建包，不将职责塞入 `backend/tool/computer` 或 `store/` 根包；
   - 消费者在 `contract/ports.go` 定义窄端口。

### 2.2 包级架构与依赖方向

```mermaid
flowchart TB
    GUI["gui/frontend/dist<br/>(right-pages.js / page-browser.js / page-settings.js)"]
    BRIDGE["gui/ (Bridge & view_stream.go)"]
    APP["application/ (用例编排)"]
    CONTRACT["contract/ (零依赖 DTO / Ports / Protocol)"]
    SESSIOND["infra/sessiond (工程宿主装配)"]
    BROWSER["backend/tool/browser (CDP + Profile + Handoff)"]
    COMPUTER["backend/tool/computer (桌面原语)"]
    OVERLAY["backend/limit/overlay (runtime-limits.json)"]
    IMAGE["backend/tool/io/imageattach (视觉入队)"]

    GUI --> BRIDGE
    BRIDGE --> APP
    BRIDGE --> CONTRACT
    APP --> CONTRACT
    SESSIOND --> BROWSER
    SESSIOND --> COMPUTER
    SESSIOND --> OVERLAY
    BROWSER --> CONTRACT
    BROWSER --> IMAGE
    OVERLAY --> CONTRACT
```

### 2.3 Browser Use 动作投影与人工接管时序

```mermaid
sequenceDiagram
    participant Model as 模型回合
    participant Tool as backend/tool/browser
    participant CDP as 本地 Chrome (独立 Profile)
    participant Stream as gui/view_stream
    participant UI as page-browser.js (右栏/Max Pane)
    participant User as 用户

    Model->>Tool: browser_click(ref="e12")
    Tool->>Stream: browser_projection(state="clicking", cursor=(x,y), pulse=true)
    Stream-->>UI: 更新虚拟光标 + 状态胶囊 "Clicking"
    Tool->>CDP: Input.dispatchMouseEvent(x, y)
    CDP-->>Tool: 点击完成 + 页面截图帧
    Tool->>Stream: browser_projection(state="idle", frameDataURL)
    Tool-->>Model: 返回操作结果

    Note over Model,User: 遇到登录或人机验证 (CAPTCHA)
    Model->>Tool: browser_handoff(reason="请完成扫码登录")
    Tool->>Stream: browser_projection(state="waiting_human", handoff)
    Stream-->>UI: 高亮人工接管横幅 + "打开真实窗口"按钮
    User->>UI: 点击 "打开真实窗口" -> Bridge.BrowserFocusExternalWindow
    User->>CDP: 在真实 Chrome 窗口完成登录/验证
    User->>UI: 点击 "已完成，继续" -> Bridge.BrowserResolveHandoff(resume)
    UI-->>Tool: 唤醒阻塞中的 browser_handoff
    Tool-->>Model: 返回 handoff_completed，继续任务
```

---

## 3 现状与缺陷

### 3.1 现状结构

- **浏览器查看**：仅有纯前端 `<iframe>` 网页副页（`gui/frontend/dist/page-web.js:1-212`），供用户点击链接查看，后端 Agent 无法驱动、读取或交互。
- **桌面控制**：`backend/tool/computer/tools.go:13-46` 提供桌面级 `computer_*` 工具，由 `infra/sessiond` 按角色注入（见 `backend/engine/assemble/runtime_tools.go:352-353`），会抢占用户系统鼠标与键盘。
- **工具族开关**：`computer` 仅依赖静态环境变量 `SEELEX_COMPUTER_USE`，`runtime-limits.json`（`backend/limit/overlay/overlay.go:30`）尚无工具族开关表，设置页（`gui/frontend/dist/index.html`）无关闭入口。
- **Pane 布局**：`gui/frontend/dist/index.html:40-44` 仅有 `capsule` / `island` / `docked` 三模式，且 `body.is-pane-wide`（`gui/frontend/dist/right-pages.js:1072`、`gui/frontend/dist/styles.css:11103`）仅把右栏扩宽至 `min(760px, max(360px, 46vw))`，无法全页覆盖主对话区。

### 3.2 编号缺陷表

| 编号 | 现象 | 根因（文件:行） | 证明红测 |
|---|---|---|---|
| **D1** | Agent 无法在不抢占用户桌面键鼠的前提下操作真实网页 | 仓库缺少 CDP 浏览器工具域，仅有桌面控制 `backend/tool/computer/tools.go:34-46` 与纯展示 `gui/frontend/dist/page-web.js:5-9` | `TestBrowserToolsRegisteredWhenEnabled`（期望注册 `browser_*` 工具且不触发桌面鼠标注入，当前缺失失败） |
| **D2** | 用户无法在设置界面关闭 `computer_use` 或 `browser_use` 工具族 | `backend/limit/overlay/overlay.go:30-180` 仅持久化 `tool_record_enabled` 等字段，无 `tool_capabilities` 开关与工具目录剔除逻辑 | `TestToolCapabilitiesDisableHidesToolsAndStopsBrowser`（关闭能力后期望 `ToolDefinitions` 不含对应工具，当前失败） |
| **D3** | 右栏副页无法全页最大化覆盖主对话区，且缺乏统一的 `Max/Mini Pane` 状态机 | `gui/frontend/dist/styles.css:11103` 仅支持局部借宽 `is-pane-wide`，`gui/frontend/dist/index.html:40-44,514-518` 无 `max` 状态与 `Restore Pane` 控制契约 | `pane-mode-contract.test.mjs`（验证 `mini`/`docked`/`max` 状态切换、`Ctrl+Shift+M` 还原记忆与零几何动画规则，当前失败） |

---

## 4 里程碑与测试

### 4.1 实施里程碑（每步带验收门）

- **M1：契约与工具族开关底座**
  - 内容：新增 `contract/dto/tool_capabilities.go`、`contract/dto/browser_projection.go`、扩展 `contract/ports.go` 与 `backend/limit/overlay` 持久化；实现工具目录按开关动态裁剪。
  - 验收门：先红后绿通过 `TestToolCapabilitiesOverlayPrecedence` 与 `TestToolCapabilitiesDisableHidesTools`；`go build ./...` 与 `go vet ./...` 全绿。
- **M2：Browser Use CDP 运行时与 11 个工具**
  - 内容：实现 `backend/tool/browser/`（真实 Chrome/Edge 探测与持久化 `--user-data-dir` 启动、无 `--enable-automation`、CDP 动作与 Accessibility Tree 快照、`browser_handoff` 挂起恢复、节流投影发射），在 `infra/sessiond` 完成装配。
  - 验收门：单元与集成契约测试全绿（含并发读写 Profile 锁、关闭工具族回收进程测试）。
- **M3：GUI 桥接、设置页工具开关与 `Max/Mini Pane` 普及**
  - 内容：新增 `gui/bridge_browser.go` 与开关 Bridge 方法；在设置页落地 `Computer Use` / `Browser Use` 开关；在 `right-pages.js`、`index.html`、`styles.css` 落地四态 Pane（`mini`/`docked`/`max`/`island`）与 `Ctrl+Shift+M`；新增 `page-browser.js` 投影与人工接管界面。
  - 验收门：`go build -tags "gui,desktop,production" ./...`、`go test ./gui/...` 与 `node --test gui/frontend/dist/*.test.mjs` 全绿，且符合前端宪法动效检查。

### 4.2 新增测试矩阵

| 测试文件 | 验证重点 |
|---|---|
| `backend/limit/overlay/tool_capabilities_test.go` | 环境变量 > `runtime-limits.json` > 默认值优先级；原子写回不破坏现有字段 |
| `backend/tool/browser/manager_test.go` | Chrome 启动参数不含 `--enable-automation`；独立 Profile 路径隔离；关闭时进程回收 |
| `backend/tool/browser/tools_test.go` | `browser_snapshot` `ref` 解析、禁用门控拦截、`browser_handoff` 阻塞与 `resume`/`abort` 唤醒 |
| `gui/bridge_browser_test.go` | `SetToolCapabilityEnabled` 返回生效值；`browser_projection` 事件序列号 `Seq` 递增 |
| `gui/frontend/dist/pane-mode-contract.test.mjs` | `mini`/`docked`/`max` 状态转移、`Ctrl+Shift+M` 还原 `lastNonMaxMode`、禁止 `width/height` transition 静态门禁 |
| `gui/frontend/dist/page-browser.test.mjs` | `Seq` 乱序丢弃、虚拟光标归一化映射、各 `BrowserAgentState` 胶囊文案与 `waiting_human` 接管按钮状态 |

### 4.3 旧测试翻新清单

| 既有测试文件 | 处置 | 说明 |
|---|---|---|
| `gui/frontend/dist/page-web.test.mjs` | **保留** | 原用户点击链接打开的 `web:<url>` 沙箱副页继续独立存在，不破坏既有契约 |
| `gui/frontend/dist/right-pages*.test.mjs`（若引用 `capsule` / `is-pane-wide`） | **改写扩展** | 保留 `capsule` → `mini` 兼容断言，补充 `max` 态下清除 `is-pane-wide` 与还原验证 |
| `backend/engine/assemble/tool_meta_declaration_test.go` | **保留并联动验证** | 确保新增的 11 个 `browser_*` 工具全部声明 `ToolMeta` 簇属，`UndeclaredTools()` 为空 |
