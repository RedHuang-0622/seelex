# GUI Backend

## 生态位

`gui` 是 Wails/WebView 桌面适配器，负责 Go/JavaScript 边界、事件转发、目录选择和关闭协调，不拥有聊天、session、project 或 Plan 业务状态。

主要调用方：GUI 产品组合根 `infra/gui`（`seelex_gui.exe`）与 `gui/frontend/dist` 前端模块。

## 依赖边界（M4，2026-11-11）

`docs/2026-11-10-gui-slimming/plan.md` 落地后的事实（门禁
`test/runtime_topology_baseline_test.go` 的 `TestGUIClosureIsContractOnly` 钉着）：

- **split 驱动形态（GUI 产品形态）**：本包只消费 `contract/*`（wire 契约：Snapshot/
  SessionInfo/ToolResultPage/Event/ReplayResult 等）与 `driver/port`（窄端口）、
  `driver/boardview`；生产文件**不得 import `application`**。
- 事件信封权威在 `contract/protocol/event.go`；`kernel/event` 只保留 Hub/订阅/
  分类判据，对 wire 类型做同身份别名。
- mono 形态（通用 `seelex` 入口）仍经 `application.Service` 进程内装配——那是
  通用入口的路径，不在 GUI 产品闭包里。
- 产品组合根是 `infra/gui`（构建目标见 `scripts/build-dev.sh`，回滚变量
  `SEELEX_GUI_BUILD_PACKAGE=.`）。M4 后真产物约 14.7 MiB（基线 33.20 MiB，-56%；
  口径差异见 `docs/2026-11-10-gui-slimming/baseline.md`）。

历史描述（mono 进程内装配的 `application.Service` 复用）保留在下文架构章节，
代表通用入口路径；split 形态的装配走 `gui.DriverDependencies`（`driver_deps.go`）。

发行布局把前端分成两层：启动核心（HTML/CSS/业务 JS）嵌入可执行文件，
约 5.3 MiB 的离线 vendor（mermaid/pdf.js/xterm/highlight）放在
`<exe>/frontend/vendor`，由 `frontendAssets` 覆盖到同一 `fs.FS`。构建脚本
必须一并交付该目录；单拷 exe 仍能启动，但对应预览/终端会走前端既有降级分支。
开发时若目录缺失，会从仓库祖先目录的 `gui/frontend/dist/vendor` 自动定位。
GUI 构建标签不再链接 TUI；TUI 使用不带 `gui` 标签的独立二进制。

发行布局把前端分成两层：启动核心（HTML/CSS/业务 JS）嵌入可执行文件，
约 5.3 MiB 的离线 vendor（mermaid/pdf.js/xterm/highlight）放在
`<exe>/frontend/vendor`，由 `frontendAssets` 覆盖到同一 `fs.FS`。构建脚本
必须一并交付该目录；单拷 exe 仍能启动，但对应预览/终端会走前端既有降级分支。
开发时若目录缺失，会从仓库祖先目录的 `gui/frontend/dist/vendor` 自动定位。
GUI 构建标签不再链接 TUI；TUI 使用不带 `gui` 标签的独立二进制。

外置覆盖不止 vendor：`frontendAssets` 还会找**第一个带 `assets/` 或 `themes/` 的前端根**
（`locateFrontendBrand`），把品牌图与主题资源也做成"放文件即可替换"。覆盖是逐文件的
（外置优先、缺失回落内嵌），目录列举是外置优先 + 内嵌补齐的并集；两条消费面共用
`frontendResourceRoots` 这一条链，不另起第二套找资源逻辑。

运行期图标（托盘）由 `internal/brandicons` 包解析，GUI 托盘与 hub 托盘共用同一份实现
（该包不能放在 `gui/` 下：`infra/hub` 的闭包门禁禁止依赖任何 `gui/*` 包）：
`gui.Options.IconRoot`（显式）→ `$SEELEX_ICON_DIR` → `<exe>/icons` → `<exe>/../icons` →
内置兜底，目录内先 `tray.ico` 后 `tray.png`。缺失、路径指向不存在或文件损坏时显式降级到内嵌图标
（`gui/icons/seelex.ico` 的生成副本）并写一行终端日志，托盘不会因此起不来。exe 自身图标是链接期资源
（`scripts/make-icon.sh`），不在这一条链上。


## 架构图

```mermaid
flowchart TB
    WEB["gui/frontend/dist<br/>原生 HTML/CSS/ES modules"] -->|Wails invoke| BR["gui.Bridge"]
    BR --> SVC["application.Service"]
    SVC --> HUB["middle/protocol/event.Hub"]
    HUB -->|seelex:event 推送| BR
    BR --> WEB

    subgraph FACES["Bridge 暴露的调用面"]
        F1["聊天与会话：Submit / BeginNewSession / ResumeSession / ForkSessionLatest / EditUserMessageAndFork"]
        F2["审批：ResolveInteraction"]
        F3["运行时：SetPermissionProfile（四模式） / SetAllowDesktop（允许操作电脑） / SetAllowNet（允许联网）"]
        F4["团队与目标：team.* / goal.*"]
        F5["文件：工作树列举与内容详情"]
    end
    BR --> FACES
    FACES --> SVC

    DLG["dialogs：平台目录选择"] --> BR
    SHUT["shutdown：等任一会话（含后台）运行完成的 graceful close"] --> BR
    RUN["run_wails / run_stub（build tags）"] --> BR
```

## 时序图：事件转发与重同步

```mermaid
sequenceDiagram
    autonumber
    participant FE as 前端 reducer
    participant BR as gui.Bridge
    participant HUB as middle/protocol/event.Hub
    participant SVC as application.Service

    FE->>BR: Snapshot()
    BR->>SVC: Snapshot()
    SVC-->>FE: 权威快照
    FE->>BR: AckEvents(watermark)
    BR->>HUB: 记录已确认水位
    loop 正常路径
        HUB-->>BR: Event 增量
        BR-->>FE: seelex:event
        FE->>BR: AckEvents
    end
    note over FE,BR: DeliverySeq 出现缺口时先增量补取
    FE->>BR: ReplayEvents(sinceSeq)
    BR->>HUB: ReplaySince(sinceSeq)
    HUB-->>FE: 补发事件或 Covered=false
    FE->>BR: Snapshot()（补不齐才整份重拉）
```

关闭路径：`CloseMainWindow` 走 graceful close（等待运行中会话收尾），
`Stop-Process -Force` 不会释放数据根锁——残留锁由 `lock_auto_recover` 兜底。

## 文件结构

| 文件 | 职责 |
|---|---|
| `bridge.go` | Wails 暴露方法、Application interface 和事件 relay。 |
| `terminal_bridge.go` | 右栏终端子页的 Bridge 方法（`TerminalOpen/Write/Resize/Close/List`）与 `seelex:terminal` 事件外投；工作目录取后端当前工作区根。 |
| [`terminal/`](terminal/README.md) | 本地终端会话管理（跨平台 PTY 多开、读写、resize、退出码）。 |
| `assets.go` | `//go:embed frontend/dist`。 |
| `bridge_prompt.go` | v30 M4/D11：提示词优化桥（`OptimizePrompt` 转发到 `port.PromptOptimizer`，经板 `prompt.optimize` 隧道到活宿主；三处对比预览卡共用一个方法）。 |
| `bridge_dots.go`（M4 增量） | dots 面板两条只读数据面：`DotTaskBoard`（板 dot.dispatch.list，K→Workers 看板）与 `DotChatSessions`（板 dot.chat.list，群头栏驻群成员）；`DotUpdate`（dot.edit update，自定义提示词 + 多项目路由说明）。 |
| `run_wails.go` / `run_stub.go` | build tags 下的真实 GUI 与不可用 stub。 |
| `webhost.go` / `webhost_rpc.go` | 纯 Go Web Dev Build 宿主（零 Wails/CGO）：复用 `*Bridge`、`EventEmitter` 与静态资源（`FrontendDir` 无缓存直读或回落内嵌），提供 `POST /api/bridge/{Method}`、SSE `/api/events`、环回安全校验与可选文件热重载 `seelex:reload`。 |
| `icon_preferences.go` | 图标客制化偏好（图标集 + 逐项覆盖）的宿主读写面与用户自定义 SVG 安全校验/降级出声。 |
| `frontend/dist/icon-registry.js` / `icon-settings.js` | 前端唯一图标语义名注册表（内置默认 + 离线 Google Material Symbols + 三档优先级降级）与设置面控制器。 |
| `dialogs_gui.go` / `dialogs_stub.go` | 平台目录选择适配。 |
| `composer_media.go` | 输入框图片附件的桥面：`AttachComposerImage`（base64 解码 → 媒体域落盘 + 随图入队）、`ComposerImageData`（按 ref 读回缩略图字节）、`OpenComposerImage`（定位原图交给系统默认查看器）。提交时 `SubmitToSession` 的第三个参数把 ref 解析成展示元数据写进用户消息（见「输入框图片附件」§）。 |
| `composer_drop.go` / `composer_picker_gui.go` / `composer_picker_stub.go` | 输入框的路径通道：`InspectComposerPath` / `AttachComposerPath`（拖放）与 `PickComposerFiles`（原生多选对话框）共用同一套校验与**两条大小线**（`dto.DocumentFormatOf` 只取身份、不按格式拒绝；软线 32 MiB 提示、硬线 100 MiB 拒绝），文件选择框的过滤条件是「所有文件」；路径不回渲染层（见「输入框原生拖放与文档附件」§）。 |
| `openfile_gui.go` / `openfile_windows.go` / `openfile_unix.go` / `openfile_stub.go` | 「用系统默认程序打开原图」的平台分支（rundll32 / open / xdg-open）；无 GUI 构建显式报不支持。 |
| `shutdown.go` | 等待任一会话（含后台）运行完成的 graceful close；超时取消全部 running sid 并等待收尾。 |
| `fork_live_probe_test.go` | 真实 API headless fork 探针（env 门控，opt-in；顶层 Submit → subagents_dispatch 链路 1/10/100 并发对照）。 |
| `role_live_probe_test.go` | R2/R4 真实 API headless 冒烟（env 门控）：真实 Submit 物化主会话 → `role.*` 建 TL/写 draft/sync/floor/角色 wire → `schedule.*` → goroutine/mutex/block pprof 现场。 |
| `team_board_wiring_test.go` | 团队看板必须在嵌入前端里真的接起来（**保留面**）。`headless_team.go`（`team.*` RPC）与 `team_live_probe_test.go` / `team_work*_live_probe_test.go` / `goal_team_wiring_live_probe_test.go`（`team.*` 真 API 冒烟）**已删除**（2026-10-12 J-1a 随 Agent Team 用户面退场，整份删除）。 |
| `session_fork_live_probe_test.go` | **会话分叉**（`ForkSessionLatest`）真实 API 冒烟（env 门控）：A→B→C 分叉后制造"A 在途收尾 × C 运行"的并发窗口，断言 C 自身各轮俱在、继承前缀可见、且无 A 在途内容污染。 |
| `backend/engine/assemble/custom_role_live_probe_test.go` | provider role 能力实验（env 门控）：把非标准逻辑角色 `tl` 放入真实请求历史，确认 provider 是否接受自定义 role 名。 |
| [`frontend/`](frontend/README.md) | 原生 HTML/CSS/ES modules 前端。 |

## Bridge 契约

`Application` 是 GUI 需要的最小端口。`Bridge` 暴露 Snapshot、Submit、BeginNewSession、`SaveComposerDraft`（草稿未发送输入防抖落盘，跨重启恢复）、ResumeSession、`ForkSessionLatest`（从会话最新完整轮次分支出新会话并切换，返回子会话 ID）、`EditUserMessageAndFork`（编辑一条保留窗口内的用户输入，从其上一完整段落边界创建 child 并原子提交修改文本）、`ReorderQueuedInput`/`RecallQueuedInput`（排队中的输入调换顺序/撤回到输入框，只作用于回合运行期间的会话队列）、Cancel、Interaction、Plugin/Account/Effort/Full Access、history pagination、workspace、session storage settings、`UpdateWorkItemStatus`（工作表格 todo 三态）等方法，并把 Application Event 统一转发为 `seelex:event`。`BeginNewSession` 只进入 Application draft（早分配真实 SID，不建引擎 bundle），GUI 不通过 `/new` 字符串命令抢先创建 Session。

消息编辑不是 `ForkSessionLatest` 的前端组合：renderer 只调用
`EditUserMessageAndFork(parent, request)`。`request.operation_id` 在打开编辑器时生成，
提交重试复用；`request.expected_revision` 取 `Snapshot.ConversationRevision`。成功
回执后 Bridge 等待目录收敛并重订阅 child；失败时编辑器保留用户文本，不切换视图。
消息的复制/编辑动作只消费快照里的 `event_seq`、`editable`、`edit_disabled_reason`，
复制正文仍走 conversation view 既有的 `copyText` 通道。子会话顶部血缘条只读取
`session.forked_from`，返回入口使用 `parent_session_id`。

`CreateWorkspaces` 是项目 temp list 的批量提交口：它只登记 workspace，不绑定当前会话。
前端确认多个目录后一次调用，随后用户从刷新后的项目列表选择一个开始会话；单条
`CreateWorkspace` 保留“创建并立即绑定当前视图”的既有语义。批量创建经当前会话的
`workspace.write` 路由到归属 sessiond（可能唤醒初始空草稿宿主）；GUI 侧写面代理在
成功后让该会话恢复项目目录读取，并在切换到新建会话时把旧纯空草稿 `session.evict`
回收（只释放宿主，不删会话记录）。

受控浏览器桥面：`BrowserProjection(sessionID)` 拉取该会话最新投影帧；
`BrowserResolveHandoff(sessionID, requestID, action)` 解析人工接管（`resume`/`abort`），
`sessionID` 取投影帧所属会话（缺失/`default` 时回落当前视图会话），沿
`gui.Bridge` → `port.BrowserProjectionActions` → `hubclient` → `browser.action` 传递，
由板路由到拥有受控浏览器的 sessiond 宿主。

### 输入框图片附件（拖拽 / 粘贴，2026-10-30）

用户对某个界面不满意时，最省事的表达是**把那张截图拖进输入框**再补一句"这里不对"。
这条链刻意不与工作区文件引用合用（`file-reference.js` 传路径文本、由 agent 自己读）：
图片传的是**字节**，由模型直接看。两个入口：

- `Bridge.AttachComposerImage(sessionID, name, mimeType, width, height, dataBase64)`
  → `contract/dto.ComposerImageRequest` → 媒体域 `SessionMedia.AttachUserImage`：
  校验 MIME 白名单（png/jpeg/webp/gif/bmp）与扩展名、把字节落进**该会话自己**的媒体
  分区、并挂进「下一次请求随图」队列（与 computer use 截图同一条 `storeMedia` + `attach`，
  所以归属、配额与「至多送一次」只有一份实现）。返回 `dto.ComposerImage`（ref/name/
  bytes/尺寸）作为前端去重与「点开」的凭据。
- `Bridge.OpenComposerImage(sessionID, ref)` → `SessionMedia.MediaFilePath` 拿到原图
  的真实位置，再交给平台默认程序（Windows `rundll32 url.dll,FileProtocolHandler`、
  macOS `open`、Linux `xdg-open`；实现在 build-tagged 的 `openfile_*.go`，无 GUI 构建
  显式报不支持）。**路径不回到渲染层**：缩略图用渲染进程自己的 objectURL，"点开"才走
  后端定位文件。

两个动作都是**用户动作**：不触发权限审批、不进执行选择页面（与文件保存同一条口径）。
端口 `gui.Dependencies.Composer`（形状由 GUI 自己声明）由组合根从
`Runtime.ComposerMedia()` 注入——媒体域属于 backend，应用层不认识它，所以这一格是
唯一不走 `Components` 的依赖（见 `boot/monoapp/frontend_gui.go`）。

#### 发出去之后：图片属于那条用户消息（2026-10-30）

只在输入框里看得见图是不够的——用户发了"这句话 + 这张图"，如果消息里没有图，用户
自己（以及刷新后的任何人）就只看得到半句话。所以图片在**提交那一刻**被绑到消息上：

- `Bridge.SubmitToSession(sessionID, text, imageRefs)`：输入框里那几个 ref 先经
  `SessionMedia.ResolveUserImages` 按**该会话**的媒体分区解析成展示元数据
  （`dto.ComposerImage`，只读 meta 文件，不读几 MB 的图本体），然后交给
  `SubmitApplication.SubmitToSessionWithImages`。解析不出来就让整条提交失败——宁可
  让用户重拍，也不写一条指着打不开的图的消息。
- 图片随 `conversation.Request.Images` 走完整条队列（入队存 payload、晋升按批次合并
  去重），起始时写进这条 **user 事件行**（`protocol.TranscriptEvent.Images`）；
  实时视图行（`MessageOrigin.Images` → `Message.Images`）与冷恢复投影
  （`ProjectConversationEvents`）都只从这一行照抄，因此不存在"实时有图、重启没图"。
- 渲染层拿到的仍只有 ref（字节不进快照与 transcript）：
  `Bridge.ComposerImageData(sessionID, ref)` → `SessionMedia.ReadUserImage` 按
  (会话, ref) 读回字节，`message-images.js` 拼成 data URL、按 ref 缓存并注水。
  点缩略图仍走 `OpenComposerImage`（系统默认查看器打开原图）。
- sigil 输入（`/` `#` `$`）走的是后端路由器，那条路不吃图片：前端此时**不**清输入框
  里的缩略图条，并明确提示"命令 / 插件 / 技能输入不随图"。

`MediaMeta`（store/artifact）就是为了这条链加的"只读元数据"面：提交时只要名字/类型/
尺寸去写一行用户消息，不必把图读进内存。

### 输入框原生拖放与文档附件（2026-12-09）

HTML5 drop 在 WebView2 里拿不到某些来源的字节（微信、资源管理器给出的虚拟文件/临时
文件），因此输入框增加一条**路径通道**，与既有字节通道并存：

- **双通道**：`run_wails.go` 开 `DragAndDrop.EnableFileDrop`，输入框标
  `--wails-drop-target: drop`；`window.runtime.OnFileDrop` 拿到绝对路径后
  `InspectComposerPath`（只读 name/bytes/mtime/kind）→ `claim` → `AttachComposerPath`
  （宿主当场读字节，复用 `AttachUserImage` / `AttachUserDocument` 的落盘链）。HTML5
  `File`/粘贴仍走 `AttachComposerImage` / `AttachComposerDocument` 的 base64 通道。
- **去重只有一份判据**：键是 `composerFileKey(file)` 的 `name|size|lastModified`；
  `createComposerDropLedger` 是 200ms 账本。两条通道抢同一个键，同一份文件即使被
  Wails 与 HTML5 各看到一次也只上传一次（原生通道 claim 失败时不再调用 Attach）。
- **降级链**：`OnFileDrop`（真实路径）→ HTML5 `File` → `text/uri-list` → 明确提示
  「微信等应用给的是虚拟文件，请先另存为本地文件」。诊断统一打在
  `console.warn("[composer-drop]", stage, {types, files, items, uriList})`，不静默。
- **路径校验**（`composer_drop.go`）：只接受绝对路径、普通文件；拒绝目录、符号链接、
  空文件与超硬线（100 MiB）；图片按扩展名白名单 + 文件头嗅探双重判定（桥面不信任渲染层）。
- **文件按钮走同一条路径链**：`Bridge.PickComposerFiles`（`composer_picker_gui.go`）
  用原生多选对话框返回绝对路径，前端随后与拖拽完全相同：`InspectComposerPath` →
  `claim` → `AttachComposerPath`。非 Wails 预览没有原生对话框，退回
  `<input type=file>` 的 base64 字节通道（`attachComposerFiles`）。
- **两条入口同一接受面**：图片（png/jpeg/webp/gif/bmp）走随图通道；**其余任何文件**
  （md / 代码 / office / pdf / 文本 / 陌生扩展名）一律走文档链——2026-12-11 起不再有
  "格式白名单"（用户拖一份 `xxx.md` 进来被"只支持 xlsx/docx/pptx/pdf/csv/txt"挡掉，
  是本地把"没列出来的名字"当成了"不能读"）。拒绝面只剩一条：硬线 100 MiB
  （前端 `DOCUMENT_MAX_BYTES` = 桥面 `composerDocumentHardLimit` =
  `dto.ComposerDocumentMaxBytes`）；超过软线 32 MiB 只提示
  （`dto.DocumentFormatSpec.SizeNotice`），照常附上。
- **文档边界不变**：消息里只有 `ref/name/mime_type/bytes` 元数据，字节留在该会话的
  媒体分区，provider 只拿元数据/引用，不把 docx/xlsx/pptx/md/代码内联进消息。文档身份由
  `contract/dto.DocumentFormatOf` 唯一判定，MIME 由 `dto.DocumentMIMETypeOf` 唯一换算。
- 子代理弹层仍只走 HTML5 通道（本轮只为主动输入框注入 drop target）。

### 多仓库 git（方向 A，2026-10-19）

工作区根下可能有若干互不相干的 git 仓库（根本身是仓库 / 若干子目录各自是仓库 /
仓库里套仓库）。只读 git 面因此多了「选仓库」这一维：

- `Bridge.WorkspaceGitRepos()` 发现当前工作区内的仓库（BFS、有界：深度 6、目录预算
  20000、仓库上限 64 钳 1..256；`.git` 目录或文件都算仓库，仓库内部继续下钻）。只
  返回相对路径与分支名，绝不下发绝对仓库路径；`Truncated`/`Scanned` 如实上报。
  **未绑定工作区或后端不支持时返回带 `Error` 文案的空结果**（不是 Go error——面板
  显示"不可用"，不是整块渲染失败）。
- 四条只读查询带上了 `repo` 参数（相对工作区根，`""`/`"."` = 工作区根）：
  `WorkspaceGitLog(repo, limit)`、`WorkspaceChanges(repo, limit)`、
  `WorkspaceGitCommitDetail(repo, hash, limit)`、
  `WorkspaceGitCommitFileContent(repo, hash, relPath, limit)`。
- `repo` 的解析与 containment 在应用层
  （`application/workspace/application.go`）：绝对路径、`..` 逃逸、软链逃逸都是
  **调用方传错参数 → Go error**（不是 `Result.Error`，那一位留给"这不是 git 仓库"
  这类可展示状态）。端口签名与 git 查询语义一律不变。
- 前端：`gui/frontend/dist/git-repos.js` 的 `buildRepoTabs`/`resolveSelectedRepo`
  决定标签栏与默认选中，`app.js` 只做接线（见 `gui/frontend/README.md`）。

### 端口核对

```text
python scripts/check_gui_ports.py
```

脚本静态核对三件事：前端字面 `invoke("...")` 与 `composerSubmitPlan` 的 RPC
必须在 `*Bridge` 导出方法里；`PROCESS_KINDS` 必须是 `middle/protocol/event`
已登记的 `EventKind`；`runtime.EventsOn("...")` 的通道名必须与 Bridge emit
的 `seelex:event` / `seelex:ready` / `seelex:terminal` 一致。动态变量方法名
无法静态解析时脚本会显式报数，不用“没查到”冒充“对齐”。

会改变会话目录的命令（`BeginNewSession`/`DeleteSession`/`ArchiveSession`/`ForkSessionLatest`/`EditUserMessageAndFork`/`SetSessionMeta`）在返回前调用 `settleCatalog()`：等 `Application.WaitCatalogRefresh` 的目录刷新回执（预算 `sessionCatalogSettleTimeout`），使 renderer 紧接着重拉的 `Snapshot()` 已携带权威列表。等待超时不算失败也不向上报错——命令本身已成功，未收敛的列表由 worker 发布的 `snapshot.changed` 补齐，前端不得为此回填旧列表。

启动视图选择（2026-11-12 用户口径修正）：split GUI 启动时视图为空，首帧 `Snapshot` 经 `ensureViewSession` 进入**新草稿会话**——与新会话按钮共用同一份 `driverDraft.Begin`（`session.create` → `view.Select`；M3 lazy spawn 不再 `session.resume`，未物化空草稿的快照跳过会唤醒宿主的附加读面），不再按 `LastActiveAt` 自动唤醒最近活跃的历史会话（旧兜底会让"重启总是回到上一次退出时的会话"）。历史会话完整保留在目录里，由用户显式恢复；生命周期端口未装配时保持空视图并上报，快照照常报错。`Begin` 对身份有两条约束（2026-11-13 QA 发现 4"一发两会话"的修复）：**单飞**——同时只允许一个 Begin 在跑，并发快照轮询（启动兜底与 Bridge.Start 同窗）等在同一个 flight 上共享结果；**草稿槽**——铸造只发生在意图落地之前，失败重试复用已铸造的 sid（create 已成功只补 resume，板对重复 `session.create` 显式拒绝），成功进入视图即消费槽（下一次显式 Begin 照旧铸新会话；"已在草稿则幂等"的按钮判定仍由前端 `session.draft` 门负责，不复制第二份）。判据与 sessiond 侧同语义实现对齐（`kernel/sessionpolicy` 的草稿槽：一份进入新草稿的意图 = 一个早分配 SID）。回归钉子：`TestDriverSnapshotStartsDraftSessionWhenViewStartsEmpty`、`TestDriverSnapshotRacesEnterExactlyOneDraftSession`、`TestDriverDraftBeginRetryAfterFailureReusesMintedDraftSlot`（driver_deps_test.go），真进程级 `TestGUIDraftFirstTurnEventsArriveLive`（driver_draft_first_turn_live_test.go：并发快照 vs Bridge.Start 只装配一个宿主 + 草稿首/次回合事件 10s 内到渲染层）。

一次会话切换（`BeginNewSession` / `ResumeSession` 成功后的订阅对齐）只读一遍视图快照：`syncSubscriptionToView` 读一次权威快照做会话键比较，不一致时把**同一份**快照交给 `resubscribeWithSnapshot`——它同时充当订阅键（G2）与新 relay 首帧 `seelex:ready` 的权威基线（B3c），比较/订阅/基线三处复用，不跨时刻重读拼接（`Start` 与 relay 会话键漂移路径同理：各自只读一次，贯穿订阅建立全程）。回归钉子见 `bridge_snapshot_once_test.go`。订阅换代完成后还会作废驱动侧附加读面缓存（`InvalidateReadCaches`）：切换前那次快照是在旧 observer filter 下算的（hub empty-draft 可见性按 `attachedSessionIDs` 去重 + `sessions` 1s TTL），否则紧接的 refresh 会复用旧目录，新建空草稿出现重复行或当前草稿缺失。

`ArchiveSession` 的目录收敛按目标会话所在项目做范围刷新：归档行从该项目格子
过滤（record 状态 archived 是唯一标记，不存在全局数组上的归档位），其它项目
列表与数据五片不受影响。

会话级冷读宿主面（C1）：`Bridge.ListSessions()` 返回权威会话目录（与快照目录
同源）；`Bridge.SnapshotOf(sessionID)` 对未驻留会话返回 `Resident=false` 的
record 只读基线；`Bridge.GetSessionTranscript(sessionID, fromSeq, toSeq)` 按
Seq 区间读事件日志（`(0,0)` = 全量）。三者均不要求目标会话加载引擎。

子代理详情数据面（G7）：弹窗只保留三块权威面——会话记录 / 上下文 / 功能打点，
全部来自 `Bridge.SubagentSessionDetail(nodeID, sessionID)`（v25：sessionID 是隧道路由键，板按它把请求转发到归属 sessiond 的 subagentview.Coordinator——split 形态下详情数据只在宿主进程里；`SubagentDetail` 载荷：截断会话
+ 上下文快照 + 工作项打点）。原先驱动「第一视角」的
`SubagentDetailStreamStart/Stop` + `seelex:subagent_live` 订阅、以及
`nodeDetailPollTimer` 2s 轮询都已删除（`TestEmbeddedFrontendExists` 的禁流式/
禁轮询断言相应启用）。

后台作业行的详情（同一个入口、不同的载荷格）：工作表格里 `async:<句柄>` 的行不是
会话，`SubagentDetail.Async` 给的是**作业读数 + 输出尾部**——状态 / 已落盘字节 /
行数 / 退出码 / 命令行 / 日志路径，外加上游执行域的有界输出窗口（`RuntimePort.AsyncOutputTail`，
不推进 fetch 游标、不进模型上下文）。没有这一格时，详情弹窗只能永远停在「加载会话
记录…」（2026-10-29 用户实测的"空文"）。

**「这件事的会话」读面（团队看板的对话区）**：进程内 teammate 会话实时流与 node 第一视角
回放已在 B10b 随旧 agent-team 执行面下线（`runtime_teammate_session_live.go`、
`runtime_live.go` 已删除）。新模型里下级会话是 hub 管理的会话：列表读
`execution.subagent_list`（经快照 `runtime.subagent_lists` 进入前端），正文读
`job_output`（或会话自身的 `session.snapshot`）。这里只保留应用层可选读面
`applicationexecution.BoardReader` 的形状，未装配时返回空视图。

统一会话与 WorkItem 执行读面：`Bridge.ConversationView/ConversationChat/RecoverConversation`
按 `ConversationSessionRef.kind` 路由 main/subagent/teammate；teammate 必须带 WorkItem。
`Bridge.WorkItemExecution(mainSessionID, itemID, offset, limit)` 是 WorkItem 详情与 teammate
当前/历史 WorkItem 共用的唯一 `WorkItemExecutionView` 来源；`Bridge.TeammateInspection`
返回当前 WorkItem、base/effective prompt、安全插件能力、limit 与权限向量。插件投影只含
名称、工具、技能、MCP 名称/transport 与来源，不含 command/env/URL、绝对路径或 Prompt 正文。

前端消费同一个读面：`agent-conversation-view.js` 把统一记录映射回主会话组件，并挂载
同一个 `createConversationView`（动效、骨架、滚动与流式语义不复写）；输入框从
`#composer-template` 克隆，提交时显式调用 `ConversationChat(ref, message)`，因此
subagent 与 teammate 的输入永远对齐它们各自的会话，不会落到主会话 ambient view。

会话内用户输入索引：`Bridge.SessionInputIndex(sessionID)` 返回该会话**全量**
用户输入索引（seq/round 序号 + 有界问题摘要 + 该轮最后一条非空 assistant 回复
开头 + 是否在当前已加载窗口），轻量零正文（不依赖已加载视图，未驻留会话也可用）；
前端右侧等距刻度轨据此铺满整个会话；静止时刻线等长，指针进入后才产生局部
波浪。点击未加载的刻度先经 `LoadMoreHistory` 回读那一页再定位。

relay 只订阅一次 `SubscribeSession("")`（跟随当前视图会话）：会话归属由
application 在事件投递端判定，Bridge 不保存 `currentSessionID` 副本，渲染层收不到
别会话的事件，因此切换/新建/分支都只是应用层命令，不需要重建订阅。宿主应用不支持
会话级订阅时退回全局订阅（此时应用自身也没有多会话状态可污染）。

事件投递回执（C4）：`EventEmitter` 没有返回值，Go→WebView 这条腿丢了什么 Bridge
无从得知。因此 relay 优先申请**带重放窗口的订阅**（可选端口
`SubscribeSessionWithReplay`），渲染层每应用一批事件回报水位（`Bridge.AckEvents`，
150ms 合并），并可在 `delivery_seq` 缺口处主动 `Bridge.ReplayEvents` 增量补取。
水位落后时 `catchUpRenderer` 把窗口内未确认的事件重推（重复对渲染层是幂等的，
按 `delivery_seq` 去重），重推封顶 `eventResendMaxTries` 次；窗口已淘汰则改投一条带
当前水位的 `resync.required`，让渲染层整份重拉并把水位抬到该处。运行期因此不再
需要"每秒轮询 Snapshot"的兜底对账。

每会话游标记忆与原子挂接（B3，2026-11-07）：Bridge 在内存里维护
`sessionCursors`（事件所属会话 → 渲染层已确认的 seq）。重订阅把记忆游标作为
`FromCursor` 带回（板按 per-session 游标补播重放环）——"关旧订阅 → 建新订阅"
之间的空窗由此闭合；`ackedSeq` 同步从记忆游标起步，不再清零。渲染层另可用
`Bridge.AttachSession`（`session.attach`，v23）做原子挂接：一次带回基线一屏 +
宿主视图现场 + source_seq 水位 + 书签后的持久补读页 + 宿主期号；缓存期号与当前
宿主不一致时回执显式 `resync=full`，渲染层整份重装基线。设计事实源见
[docs/2026-11-07-hot-session-attach/plan.md](../docs/2026-11-07-hot-session-attach/plan.md)。

快照读与书签（B3c-4）：`DriverView.snapshot` 在读面具备 `port.Attacher`
时一律走 `session.attach`——书签 `(watermark, hostEpoch)` 记在
`DriverView.bookmarks`（source_seq 坐标，与 `sessionCursors` 的推送 seq 是两条
坐标轴），基线经既有 `ApplySnapshot` 安装，补读行经 boardview B12 `ExtendTail`
按 `Seq` 归位（早于基线的并入更早段、晚于基线的接在尾部），`resync=full` 时整份
重装（含丢掉已翻旧页）。书签只推进到**已交付给窗口**的行：补读页
`HasMore=true` 时停在 `NextAfterSeq`，不跳到水位。旧 `session.snapshot`
路径只保留给无 Attacher 的替身（删除里程碑见设计文档兼容台账）。

快照锁协议与并发（P0-1）：`DriverView.snapshot` 是三段式——锁内只取当前会话/
书签快照，释放 `v.mu` 后执行 `Attach`（或旧 `Reads.Snapshot`）RPC，返回后重新
加锁校验会话与书签代际再写入；RPC 期间 `Select`/`SessionID`/后台书签同步不再在
`v.mu` 上排队。相同 `(会话, 书签, noWake)` 的并发 Attach 经 `attachWithFlight`
在途合并（singleflight，等待 done 通道而非 `v.mu`）。Attach 返回时若视图已切到
别的会话则丢弃旧响应并按当前会话重试；书签在途被推进时同 epoch 且当前水位已覆盖
则该响应只用于投影不倒退书签，否则按最新书签重试（有界 `snapshotMaxAttempts`）。

空草稿不唤醒宿主（P0-3）：`driverDraft` 铸造的未物化空草稿记录在
`DriverView.emptyDrafts`（保留回收资格），其中**普通无工作区绑定**的初始草稿还记
入 `deferredReads`：快照对这类会话跳过 `account.list` / 子代理列表等经 hub
`invokeOwner→Wake` 拉起 sessiond 的附加读面（`session.attach` 本身由 hub
`isUnmaterializedEmptyDraft` 短路，不会唤醒宿主）。
**`workspace.read(catalog)` 是这条规则的例外、照常读**：目录（项目清单 + 会话→
工作区绑定表）是板侧 `workspace_index.json` 的持久事实，hub 侧由
`answerWorkspaceCatalogLocally`（`application/hub/server/account_read_rpc.go`）
直接用 `workspaceadapter.Port.List()` + `Repo.AllBindings()` 投影作答，全程不进入
`invokeOwner`，因此不唤醒宿主；首帧的分组依据（`workspaces` /
`session_workspaces`）就靠它到位，否则整屏会话会误落「未关联会话」。带
workspaceID 新建的草稿，或经 `BindWorkspace` / `CreateWorkspace(s)` 写过的草稿，
在首次提交前即移出
`deferredReads` 正常读取（保证项目 chip/账户目录可见）。离开视图的纯空草稿经
`lifecycle.EvictSession`（`session.evict`）安全回收宿驻留，不删会话记录/草稿行；
首条消息提交成功（`noteSessionSubmitted`）、显式恢复（`Resume`）后清除标记并收起
其它遗留空草稿宿主。新建会话、草稿行与草稿恢复语义不变。

附加只读读面并行与缓存（P1-5）：`accounts` / `sessions` / `workspace` /
`subagents` 四个附加读面并行加载，单读面失败只经 `report` 发声、不拖垮整份快照；
成功结果按会话键进入 `DriverView` 缓存（TTL `readSurfaceCacheTTL`），会话切换、
提交与会话目录/工作区/账号/板级关键事件（`Bridge.invalidateReadCachesForEvent`
经可选接口 `InvalidateReadCaches`）立即失效，普通流式增量事件不作废缓存。

历史窗口坐标（A）：`projectDriverSnapshot` 产出的 `history_offset` /
`total_messages` / `has_more_history` 由 `driverWindowFacts` 一处产出，三者同一
坐标系——宿主视图给出可见总数时全用可见消息空间（`offset+visible==total`），
视图缺席时全用行空间；不再把 `rows[0].Seq-1`（行号）与可见消息总数混用。

后台同步（B4，`session_background.go`）：装配处（`split_frontend_gui.go`）对
`DriverView.StartBackgroundSync(ctx)` 启动每会话书签轮询——每 5s 对 ≤8 个非当前
会话按书签 Attach（v24 `noWake=true`：宿主未绑定时板子**不拉起宿主进程**，直接回
`HOST_UNREACHABLE`；否则被 LRU 淘汰的会话会被轮询唤醒复活，hub 陷入"唤醒↔淘汰"
死循环），把 watermark 推到最新；失败进 60s 退避，书签表上界 32 按
lastAttempt LRU 裁剪。**只推进书签、不缓存行数据**：行渲染永远走 attach 基线
一条投影路径。前台挂接（`DriverView.snapshot` / `Bridge.AttachSession`，用户回到会话）
保持 `noWake=false`，宿主不在时照常唤醒。淘汰失效不用专门订阅——会话被 LRU
淘汰后 attach 回 `resync=full` 或 `HOST_UNREACHABLE`（前者就地换书签，后者退避），
正确性已覆盖；板侧的 `{"kind":"evicted"}` board_event 广播（lru.go 已有）当前
会话过滤订阅收不到 @board 流，消费留待订阅模型需要它时再接。

子代理 `subagent.changed`、`subagent.tool.started`、`subagent.tool.completed` 与其他 Application Event 使用同一 relay，不在 Bridge 内改写 payload。`tool_full_chain_test.go` 从 `Bridge.Submit` 进入，覆盖 ToolHookBridge → Application/EventHub → Bridge emitter → `seelex:event`，并验证 `Bridge.SetFullAccess(true)` 会释放既有审批、投影 Snapshot、relay `runtime.changed`。

工作台领域增量 `board.changed` 使用同一 relay（payload 只带一个领域 Board，
不整份 runtime）；`Bridge.UpdateWorkItemStatus(id, status)` 只做参数透传，业务校验在
application 层（v1 仅支持 `todo:` 前缀行的 pending/doing/done）。已知问题：
todo 行 ID 的号不是清单索引，而回写按索引解析它（
`docs/devlog/2026-09-19-worktable-global-scope.md` §7.5）。

启动配置容错：`Options.StartupWarning` 非空时，启动期配置警告（如
`accounts.yaml` 解析失败）以系统通知进入会话可见区（`application.Service.AddNotice`）。
GUI 不再弹阻塞式原生对话框，旧会话窗口即使当前账号档异常也能立即进入；涉及模型调用的
操作再按真实错误提示。

task 体系增量 `task.changed`（逐任务状态/打点/retry）同样经 relay；主动
`taskadd` 是模型可调用的 harness 工具（注册表幂等去重），不经 Bridge。

A2A 角色管理面（右侧栏「状态 → Agent Team」子页数据源）：
`Bridge.AgentTeam*`（装配 / 角色 CRUD / 工作顺序 / 团队库 / 员工库 / 母本 / 员工提示词）**已退场**（2026-10-12 J-1a）。
`AgentTeamGlobalConfig` / `AgentTeamSaveTeam` / `AgentTeamSaveCurrentTeam` /
`AgentTeamDeleteTeam` / `AgentTeamMaterializeTeam` /
`AgentTeamPutRole` / `AgentTeamDeleteRole` / `AgentTeamSetOrder` /
`AgentTeamInstantiateRole` / `AgentTeamSaveEmployee` / `AgentTeamDeleteEmployee` /
`AgentTeamSetDefaultOrder` / `AgentTeamPublishToGlobal` / `AgentTeamRolePrompt` /
`AgentTeamOptimizePrompt` **全部删除**（是删除，不是"退场保留"）。**留下来的只有**
`AgentTeamRoleSnapshot`——团队看板「员工会话」入口的角色会话只读观察面（去掉的是它对已删
`AgentTeamView` 的回退），以及团队看板自己的读面（`TeammateSessionLive*`）。

> **下面四段是退场前的面板口径（历史，2026-10-12 J-1a 起不再适用）**：其中提到的
> `gui/frontend/dist/agent-team-view.js`（**已删除**：2026-10-12 J-1a）、`#team-section`、`team.*` RPC、团队库
> （`team/library.json`）与员工库/默认顺序母本（`team/employees.json`、`team/order.json`）
> 读写面都已随退场删除；仍然适用的只有最后一段里的「角色会话只读观察面」。
`sessionID` 传空 = 当前视图会话，
Bridge 不保存 `currentSessionID` 副本。顺序的唯一事实是会话
`lifecycle.order_policy`/`order_roles` 与角色注册表：前端只提交用户改动后的完整
顺序表（拖拽落点/摘除/恢复）或单个角色，Bridge 不缓存也不推导第二份顺序；
定时任务 agent 单独分区、永不进入 `order_roles`（设计稿 §7.1）。前端只读渲染 +
动作转发在 `frontend/dist/agent-team-view.js`（**已删除**：2026-10-12 J-1a 随面板退场；只读那一半现为 `dist/role-session-view.js`），面板 DOM 挂在
状态子页的 `#team-section`。

注（2026-09-15 第二轮）：`AgentTeamSaveCurrentTeam` / `AgentTeamPublishToGlobal` /
`AgentTeamSetDefaultOrder` 三个"整表级"写动作**在 Bridge 面上保留**（headless、
工具面与后续宿主仍可用），但 GUI 面板已不再暴露它们的入口——面板里的同类动作改成
行内最小动作：员工库逐行「入库」（`AgentTeamSaveEmployee`），团队从当前会话起手走
「团队」面板的「从当前会话填充 + 保存团队」（`AgentTeamSaveTeam`）。

**员工 CRUD 与发言调度（2026-09-15）**：「增加/修改员工」走
`AgentTeamInstantiateRole`（与 `team.put_role` 同一条幂等覆盖语义，区别只在于它还
负责建角色会话并回报执行者绑定），「删除员工」走 `AgentTeamDeleteRole`，顺序编辑走
`AgentTeamSetOrder`。`dto.TeamView.schedule` 是**运行时**的发言调度投影
（`application/assembly/agentteam/runtime.go`，**已删除**：2026-10-15 A04/A15 随发言环退场）：发言环成员（= `order_roles` − `user`）
→ 下一个该发言的角色、轮次/上限与逃生状态
（`round_limit`/`no_progress`/`no_automatic_turn`/`empty_ring`/`external_break`）。
`user` 不在环里（它的发言机会是回合尾消息队列被整批提升为下一轮），所以面板的
「下一个」永远不会指向用户；前端 `agent-team-view.js`（**已删除**：2026-10-12 J-1a）的「发言调度」块只渲染后端事实，
不下发也不缓存顺序。

**员工装配（提示词/权限）与团队库（2026-09-21）**：

- 「入职 / 修改员工」面板提交 `dto.RoleSpec`（含 `system_prompt` / `tools_policy` /
  `model_policy` / `presence_policy`）；Bridge 只做 trim + 窄转发，落盘仍是会话角色
  注册表。回读经 `TeamView.members` 的登记字段（前端编辑面板要回填，否则一次编辑会
  把提示词/权限清空）。
- `AgentTeamRolePrompt(sessionID, roleName)` 是只读提示词查询（ADVISOR 回合用它取
  已装配提示词，装配根注入的读面见 `backend/engine/assemble/runtime_role_prompt.go`）；
  `AgentTeamOptimizePrompt(sessionID, request)` 跑一次有界 LLM 回合产出候选文本 +
  改动理由，**不落盘、不写会话消息**（落盘仍走入职/保存）。
- 团队库（**全局** `team/library.json`）走 `AgentTeamLibrary`（列表）/
  `AgentTeamSaveTeam`（按 `team_id` 幂等 upsert）/`AgentTeamSaveCurrentTeam`（把当前
  会话在编员工存成库条目）/`AgentTeamDeleteTeam`（幂等）/`AgentTeamMaterializeTeam`
  （库条目 → `TeamSpec` → 既有工厂：建角色会话 + 写会话注册表 + 写 `lifecycle` 顺序）。
  团队库条目与会话在编员工是**两份不同的事实**（见 `store/README.md`）。
- **全局母本（2026-09-15）**：团队库 / 员工库（`team/employees.json`）/ 默认顺序
  （`team/order.json`）都是全局粒度；会话读的是母本**深拷贝副本**（会话在编员工表 +
  lifecycle 顺序），会话内入职/改序只改副本。`AgentTeamGlobalConfig` 读母本 + 会话副本
  投影；`AgentTeamSaveEmployee`/`AgentTeamDeleteEmployee`/`AgentTeamSetDefaultOrder`
  是库管理（直写全局）；`AgentTeamPublishToGlobal` 是「入库当前会话」（原「确认·普及
  搭配到全局」，会话副本 → 员工库 + 默认顺序 + 团队库条目）。
- **面板读侧口径（2026-09-15 第二轮）**：GUI 的「员工库」块展示的是**可用员工**——
  `TeamGlobalConfig.employees`（全局母本）∪ `TeamGlobalConfig.composition.employees`
  ∪ `TeamView.members`（本会话在编），在 `agent-team-view.js`（**已删除**：2026-10-12 J-1a）的 `employeePool()`
  里读侧合并、按 `role_name` 去重、母本优先，行上标 `库` / `本会话`。合并只发生在
  展示层：两份事实仍分属两个作用域，写动作也只写母本（`AgentTeamSaveEmployee`）。
  这样"会话里明明有人、员工库却是 0 人"不再出现，拖拽也能直接拿这些人进发言顺序
  （拖到员工栏 = 未在编的先 `AgentTeamInstantiateRole` 落到会话，再
  `AgentTeamSetOrder` 落到位置）。

**员工面板去小字（2026-09-15 第三轮）**：「入职 / 修改员工 / 新建员工」三处冷加载
面板不再渲染字段说明与底部作用域说明（原来那批 9.5px / 10px 小字），同一批事实改挂
控件与提交键的 `title`（hover 才出现），下拉选项标签自己把话说完（"只读（不写文件 /
不执行命令）"）；「优化提示词」的运行态回执改用独立类 `team-prompt-state`，不再借备注
样式。面板因此可以被断言为"零备注"：`agent-team-view.test.mjs`（**已删除**：2026-10-12 J-1a）覆盖两种作用域 × 四个
面板实例，`gui/bridge_test.go` 在嵌入产物上锁同一条不变量。**团队面板（新建 / 编辑
团队）的同类小字本轮未动**，连同其它可优化项见
[`docs/devlog/2026-09-15-agentteam-panel-optimization.md`](../docs/devlog/2026-09-15-agentteam-panel-optimization.md)。

**两个 agent 的区分（2026-09-12）**：成员表把逻辑角色名渲染成用户可读身份
（`main` → `EXEC`、`tl`/`techlead` → `ADVISOR`），成员行可点击打开该角色的
**独立会话**（`AgentTeamRoleSnapshot` → `dto.RoleSnapshot`，弹窗
`#role-session-modal`）：主对话只显示 EXEC 的可见消息，ADVISOR 自己的
`role_rows`/`draft_rows`、`role_session_id`、join/compact 与 floor 状态在这里
按角色身份单独展示。角色会话号由工厂按 `(team_id, role_name)` 派生、不落注册表，
所以 Bridge 在 `roleSessionID` 为空时先读一次成员表解析，再把可展示错误返回前端。

Bridge 方法只做参数转换和调用，不维护镜像业务状态。DSN 等敏感配置必须由 backend redaction 后再返回 renderer。

**主会话权限模式与能力开关（会话粒度）**：`Bridge.SetPermissionProfile(profile)` 转发到
`Application.SetPermissionProfile`，返回**真正生效**的四模式（`confirm` / `auto_high` /
`plan` / `full`；前端不得靠"取反本地旧状态"猜方向：快照滞后一格时会把模式画错）；旧档位
值由后端折算，未识别值显式报错。`Bridge.SetAllowDesktop(on)` 是同一会话上的「允许操作
电脑」收窄开关，**不是第五个模式**，同样返回真正生效值（`full` + 关闭 = 除电脑操作外全通）。
`Bridge.SetAllowNet(on)` 是同级的「允许联网」开关（默认关）：它不是第五个模式，只决定
`confirm` / `auto_high`（`workspace_write`）下能否出网；`plan` 永不可联网、`full` 恒可联网，
开关在这两档无实际作用（前端按 `netToggleAppliesTo` / `netToggleHint` 如实说明）。
headless 上也暴露同名 `SetPermissionProfile` / `SetAllowDesktop` / `SetAllowNet` RPC
（`headless/driver_actions.go`），用例
`gui/headless_permission_test.go:TestHeadlessSetPermissionProfileDispatch`。四模式目录由后端
下发（`RuntimeState.permission_profiles`），前端只按序渲染；chip / 开关的纯解析口径抽在
`frontend/dist/permission-profile.js`（`node --test` 用例
`frontend/dist/permission-profile.test.mjs`），app.js 只负责 DOM 写入。模式与开关的**归属与
落盘**不在 GUI：由 `application/assembly` 按会话写入会话级设置并跨重启读回（见
`store/README.md`），GUI 只是切换入口之一（composer 四模式 chip + `#allow-desktop` +
并列的「允许联网」开关、CLI `/permission`、headless RPC）。

## masteragent 工作台（Dot 面板，v26/v26.1）

左列「Agent」页是 masteragent（Dot）管理面：**按项目分组**的 Dot 列表（用户语义分组；
空项目归「未分组」），行 = 展示名 + 绑定/运行态/busy 徽标 + 行尾动作键（启动/停止/
绑定渠道/看板/删除）。数据是 **pull 式**（Dot 是数据根级实体，不走会话快照）：
列表走 `Bridge.DotList()`，打开面板与每次变更后刷新；六个写动作是显式命令
（`DotCreate/DotStart/DotStop/DotDelete/DotBindChannel/DotUnbindChannel`），失败 toast 出原文。

主区在**当前会话是某个 masteragent 的 master 会话**（或它的任务/worker 会话）时，
对话区上方挂**任务会话进程状态条**：`Bridge.DotBoard(dotID)` 读 master 快照的 View
投影（`runtime.teamwork_board` / `scheduled_tasks`），按"进程行"渲染——任务行
（权威状态词表直陈 + live ● / interrupted ⚠）、worker 段（在编 teammate 的
干活中/空闲）、作业与定时任务段；行 hover 展开上下文（worktree / 卡点 / 下一步 /
备注 / 时间），点击行经 `data-jump-session` 走 `resumeSessionFromList` 切换骨架
跳进该会话；跳进任务会话后进程条**留住**（归属由"会话 id ∈ 所属 master 看板"判，
本行高亮）。拉取在会话切换时触发、同一会话 3s 节流，⟳ 强制刷新；读不到（宿主未起）
收起条，不挡会话区。桥面只是搬运：状态词表与任务判定都在板侧投影
（`dto.TeamworkBoardView` / `dto.DotView`），前端不造第二份判据。

防裸 id 纪律（GUI QA 三轮教训）：展示名遮蔽 id；会话/Dot id 只出现在
`data-dot-id` / `data-dot-open` / `data-jump-session` 属性（事件委托的机器可读键），
不进可见文本。接线守卫：`gui/dot_wiring_test.go`（渲染件 import/调用 + index.html
落点 + 桥面九方法）；纯函数用例在 `gui/frontend/dist/dot-view.test.mjs`。

## 右栏终端（本地 PTY，2026-09-17；2026-11-05 迁入右栏）

`Bridge.TerminalOpen/TerminalWrite/TerminalResize/TerminalClose/TerminalList` 是下栏
终端（VS Code 式面板）的**全部**后端面，实现落在 [`terminal/`](terminal/README.md)：

- `TerminalOpen(TerminalOpenOptions{shell,args,dir,cols,rows})` → `TerminalSession`
  （`id/title/shell/dir/cols/rows/running/exit_code`）。`dir` 缺省取**后端当前会话
  绑定的工作区根**（`Snapshot.CurrentWorkspace.RootPath`），未绑定时回退启动项目根
  ——终端的 cwd 属于后端事实，渲染层不指定路径。
- `TerminalWrite(id, data)`：`data` 是 base64 原始字节（与输出事件同一套编码，
  前端 `TextEncoder` 编码后直接送，不做字符串转义假设）。
- `TerminalResize(id, cols, rows)`：前端 xterm `fit()` 后的真实行列数。
- `TerminalClose(id)` / `TerminalList()`：结束一个会话 / 列当前会话（重连对账）。

输出与退出走**独立事件名** `seelex:terminal`（不是 `seelex:event`）：负载
`{id, kind: "output"|"exit", data?: base64, exit_code?}`。它不进 Snapshot、不占
`delivery_seq` 水位、不参与回执重推——终端是用户的本地 shell，与会话状态无关；
丢帧由前端重开终端兜底（面板本身不做 gap/resync）。

边界（Review 时最容易被越界的三处）：

1. **不进 Agent 工具面**：`subagents_dispatch`/工具策略里没有终端，模型无法驱动它；
2. **不进 headless 控制面**：`headless/headless.go` 的 `dispatch` 不分发 `Terminal*`
   （终端是本地交互能力，不是可远程编排的 API）；
3. **随宿主退出**：`Bridge.Stop()` 调 `closeTerminals()` 杀全部子进程并关 PTY；
   不这么做会在 Windows 上留下悬挂 shell 与 conhost。

## 关闭语义

生产 split 形态由 hub 持有唯一托盘；GUI 收到
`SEELEX_HUB_OWNS_TRAY=1` 后不再启动 systray，关窗直接结束 GUI frontend，
hub 与 sessiond 继续运行。hub 托盘负责 `打开 Seelex 窗口`、`关闭当前 GUI`、
`收掉全部会话宿主` 与 `完全关闭 Seelex`；完全关闭按 sessiond → 全部 frontend
→ hub 的顺序收尾。

单独启动 GUI（没有 hub-owned tray）时保留既有便携语义：关窗只隐藏，GUI 自己的
托盘提供 `关闭当前前端` 与 `全局退出`。两条形态共用同一 `frontend.close` /
`board.shutdown` 协议，不按进程名判断业务。

如果 `frontend.close` 的 RPC 失败，本进程只做本地退出并留痕，绝不回退成
`board.shutdown`；没有 sessiond 时 hub 会随最后一个 frontend 离开而自退。

全局退出请求使用 `board.shutdown(wait=true)`，frontend 在本进程退出前等到所有在线
sessiond 消失；随后 hub 吊销并终止所有在线 frontend，最后关闭自身。mono/无 hub
形态仍走本地 `BeginGracefulShutdown`、`WaitForIdle` 与超时取消兜底。

等待超时（默认 5s）表示工具、审批或 Provider 未收敛：此时调用
`CancelAllChats` 取消**全部**运行中会话（不只视图会话——后台会话同样占用
引擎与持久化通道），随后再等一个短预算让每个 runChat 走正常收尾（逐会话
flush 完成才标记 idle），到点仍未收敛才按最佳努力退出。

## 窗口外观与标题栏（Frameless，2026-10-31）

`run_wails.Run` 里 `Frameless: true`：系统标题栏整条去掉，窗口顶条由前端自己画
——`index.html` 的 `.topbar` 就是标题栏（品牌 + 拖动区 + 终端/设置 + 最小化/最大化-
还原/关闭三键）。用户口径：把 exe 自带的顶栏删掉，换成与 UI 融为一体的顶栏；同时删掉
原来挂在顶栏右边的那串读数（连接点 / provider · model / 用量 / 两个诊断徽标）。

三条实现约束，改动前先读：

1. **只关标题栏，不关窗口装饰**。Windows 侧 `DisableFramelessWindowDecorations` 保持
   缺省 `false`，所以 Aero 投影与 Win11 圆角照旧；关掉装饰会得到一块既没有投影也没有
   圆角的矩形。
2. **拖动与缩放的接力在两边**。拖动走 Wails 运行时的 CSS 契约（`.topbar` 上写
   `--wails-draggable: drag`，按钮块写 `no-drag`，自定义属性会继承，见
   `frontend/dist/styles.css` 第 3 / 13.1b 节）；缩放走 Wails 关掉 `WM_NCCALCSIZE`
   之后的前端 resize 边框（`DisableResize` 保持 false 才启用）。
3. **关闭必须走 `runtime.Quit`**（`frontend/dist/window-controls.js`）。上面「关闭
   语义」那一节的优雅关闭挂在 `OnBeforeClose` 上，另起一条退出路径等于绕过它。

窗口三键只在真桌面出现：没有 Wails 窗口运行时（浏览器预览、单测）时整块保持
`hidden`，不留"点了没反应"的假按钮。行为判据见
`frontend/dist/window-controls.test.mjs` 与 `brand-and-topbar.test.mjs`。

## Build tags

- 普通构建：GUI stub，默认 TUI 不依赖 WebView。
- Wails GUI：`-tags "gui,desktop,production"`，启用 Wails runtime。这里的 `production` 是 Wails 构建约定的一部分，只区分真实桌面实现与 stub，不表示 Seelex 已达到 production-ready；项目成熟度以根 README 的 Developer Alpha 声明为准。
- pprof 采样：`-tags pprof`，Go 侧启动 `127.0.0.1:6060`（`SEELEX_PPROF_ADDR` 可覆盖）的 `/debug/pprof/*` 端口。用于排除法对照——GUI 内存大头在 WebView2 渲染进程，Go 侧 pprof 只能确认主进程小，救不了渲染进程。
- 前端文件编译时嵌入，修改 `frontend/dist` 后必须重建二进制。

## 会话内 HTML 渲染块的沙箱与帧缓冲（2026-10-19）

会话里的 `seelex-html` 围栏渲染成 `<iframe sandbox="allow-scripts" srcdoc=…>`：正文只进 srcdoc、**不给 `allow-same-origin`**、CSP 随文档内嵌（`default-src 'none'`，断网）、不给 forms/popups/top-navigation，跨帧出口只有 `postMessage` 一条（白名单与限流见 `gui/frontend/dist/embed-bridge.js`）。这些口径由 `gui/frontend/dist/html-embed.js` 一处生成，缓冲层不做任何改写。

渲染侧的闪屏根因在后端之外：`conversation-view.js` 原来只要行的 html 字符串变了就整行替换，行内 iframe 必然重建，新帧加载完成前是空白，而流式输出每帧都变。修法在 `gui/frontend/dist/embed-buffering.js`（渲染时序与判据见 `gui/frontend/README.md`「会话内 HTML 渲染块的渲染时序」）：帧有稳定身份（`data-embed-key`）、换行前被领养、内容变了才离屏重挂、流式期间零挂载、单/双缓冲可切。**Go 侧无改动**：Bridge 不下发也不感知渲染缓冲，工具/会话数据面一条都没变。

## 渲染内存治理（根因链）

WebView2（Chromium）渲染进程吃内存的根因是：每条工具输出的全文都进可见会话快照并被 `markdown()` 渲染进 DOM。治理分三层（对应 `config/seelex.yaml` limits 段与前端渲染）：

1. **快照截断（治本）**：`snapshot_tool_output_chars`（默认 8000）——超过该值的工具输出只把预览放进快照 `message.content` / `tool.result`，完整内容归档为 `result_ref`，前端"加载完整输出"经 `Bridge.ToolResultContent`（复用 `read_tool_result` 通道）按需分页读回。provider 侧历史不受此值影响（仍由 `max_tool_result_chars` 约束）。
2. **前端折叠（立竿见影）**：`components.js` 对工具输出渲染预算压到 4KB/40 行，超预算默认折叠成 `<details class="io-collapse">`；`conversation-view.js` 处理 `data-load-ref` 点击按 `result_ref` 异步拉全文。
3. **性能追踪钩子**：`perf-hooks.js`（`window.__seelexPerf`）每 10s 轮询 `Bridge.PerfStats`（无内容指标：快照 JSON 体积/会话字符数/单条最大/截断数/归档体积），与渲染进程侧 DOM 节点数、JS heap、渲染耗时对照，顶部状态区徽标展示；点击徽标在 console 打印最近 60 个样本。对照涨跌即可定位"谁在吃内存"，无需再靠任务管理器。

## Review 指南

- Bridge 是否仍为薄适配器，业务分支应进入 Application。
- 事件订阅 goroutine、Wails context 和关闭 channel 是否可退出。
- renderer 可见数据是否已脱敏。
- build-tag 两套实现是否保持相同导出 API。
- 新 Bridge 方法是否有 fakeApplication contract test。
- 右栏终端是否仍只对渲染层开放（工具面 / headless 控制面不得出现 `Terminal*`），
  宿主退出是否经 `closeTerminals()` 收干净。
- 快照截断是否保持"可见会话预览 + 完整内容可读回"两条通道一致（`ToolResultContent` 与 `read_tool_result` 共用 `toolResultContent`）。

## 测试

```text
go test ./gui -count=1
go test ./gui/terminal -count=1
go build -tags "gui,desktop,production" ./...
go build -tags pprof .
node --test gui/frontend/dist/*.test.mjs
```

装配表完整性（`TestDriverDependenciesFillEveryPort`）：零值 `DriverPortSet` 下
`Dependencies` 的每一格都必须是非 nil 桩，只允许少数**调用点已判空**的格（用例里
逐条写明理由）。它防的是同一类事故：Bridge 直接解引用某一格，而 `DriverDependencies`
漏搬——2026-11-30 就漏过 `DotTaskBoard` / `DotChatSessions` / `PromptOptimizer`
（真 GUI 点开右栏或优化卡即 nil panic），由用户旅程验收抓出。

用户旅程级验收（真板 + 真桥，按界面调用顺序；需 `-tags gui`）在
`test/gui_user_journey_test.go`：`go test -tags gui ./test/ -run TestGUIUserJourney -v -count=1`。

真实 API fork 并发探针（默认跳过；需要已构建的 headless 目标二进制）：

```powershell
$env:SMOKE_FORK_LIVE='1'
$env:SMOKE_FORK_LIVE_N='10'      # 子代理个数；SMOKE_FORK_LIVE_GOAL 可换题
go test ./gui -run TestRealAPIForkLiveProbe -v -count=1 -timeout 20m
```

真实 API R2/R4 群聊角色探针（默认跳过；目标二进制需包含 `role.*` 接口）：

```powershell
go build -tags pprof -o tmp/headless-smoke/seelex-pprof.exe .
$env:SMOKE_ROLE_LIVE='1'
$env:SMOKE_ROLE_LIVE_PPROF='1'
go test ./gui -run TestRealAPIRoleSessionLiveProbe -v -count=1 -timeout 20m
```

观测点：`role.snapshot` / `role.wire` 返回 `design_warnings` 与
`unassigned_role_rows`；报告落 `tmp/headless-smoke/reports/role-{mutex,block}-*.txt`
及 `fork-live-goroutine-role-live-*.txt`。race 版目标：
`go build -race -tags pprof -o tmp/headless-smoke/seelex-pprof-race.exe .`，
运行时设 `GORACE=halt_on_error=1`。

`team.*` headless RPC **已退场**（2026-10-12 J-1a）：`team.materialize` / `team.view` /
`team.put_role` / `team.delete_role` / `team.set_order` / `team.instantiate_role`，连同
`gui/headless_team.go` 与它的契约测试 `gui/headless_team_test.go` **已删除**（2026-10-12 J-1a 同一轮）。
要读角色会话/团队看板请用 `role.*`（`role.snapshot` 等）与团队看板读面（`TeammateSessionLive*`）。


`team.*` 真 API 冒烟（`TestRealAPIAgentTeamLiveProbe`）已随 J-1a 退场删除；离线冒烟改走
`role.*` 与 `subagents_dispatch` 那两组探针（报告落 `tmp/headless-smoke/reports/`）。


goal 自动装配与**会话分叉**的真机冒烟（默认跳过；同样需要已构建的 headless 目标）：

```powershell
# 隐式接线：只发 goal.begin，验收 team.view 自动出现 tl
$env:SMOKE_GOAL_TEAM_LIVE='1'; $env:SMOKE_GOAL_TEAM_LIVE_PPROF='1'
go test ./gui -run TestRealAPIGoalTeamWiringLiveProbe -v -count=1 -timeout 20m

# 会话分叉：继承前缀 + 自身各轮 + 无跨会话污染
$env:SMOKE_SESSION_FORK_LIVE='1'; $env:SMOKE_SESSION_FORK_LIVE_PPROF='1'
go test ./gui -run TestRealAPISessionForkLiveProbe -v -count=1 -timeout 30m
```

权威设计文档位于 [`docs/gui`](../docs/gui/README.md)。

## 事件与关闭生命周期

桌面宿主在启动时调用 `Bridge.Start`，在关闭时调用 `Bridge.Stop`；前者先发送 `seelex:ready` 快照，再将 Application Event 原样转发为 `seelex:event`。关闭运行中的会话会先进入 graceful drain，最长等待 5 秒；超时表示工具、审批或 Provider 未收敛，关闭协调器会取消全部运行中会话并等待取消收尾后退出，避免窗口无限处于拒绝关闭状态、也避免在后台会话数据落盘前强行退出。

## 文件与函数索引

> 由源码 doc 注释自动提取（首行摘要）；描述源码行为，与实现保持同步。
> 刷新方式：`python scripts/gen_core_readme_index.py`。

### appearance.go

- `func normalizeWindowTreatment(value string) string`
- `func readWindowAppearance(path string) windowAppearance` — readWindowAppearance 读外观设置。路径为空 / 文件不存在 / 内容损坏一律回落到默认
- `func writeWindowAppearance(path string, appearance windowAppearance) error`
- `func windowWantsTranslucency(path string) bool` — windowWantsTranslucency 就是 run_wails 启动期读的那一行：这份外观设置要不要把

### appearance_test.go

- `func TestReadWindowAppearanceFallsBackToOpaque(t *testing.T)`
- `func TestWindowAppearanceRoundTripsTranslucency(t *testing.T)`
- `func TestBridgeSetWindowAppearanceNormalizesTreatment(t *testing.T)` — SetWindowAppearance 是前端唯一入口：它必须把**未知材质词**归一成默认，而不是原样
- `func TestBridgeSetWindowAppearanceWithoutPathIsNoop(t *testing.T)` — 宿主没给落盘路径（浏览器预览 / 未接线）：写是 no-op，读回不透明，都不报错。

### assets_overlay.go

- `func frontendAssets() (fs.FS, error)` — frontendAssets 返回前端资源根：内嵌核心 + 可选的外部目录（vendor 大组件、品牌图与主题资源）。
- `func frontendResourceRoots() []string` — frontendResourceRoots 返回前端资源根在责任链上的候选（按优先级、去重保序）：
- `func locateFrontendVendor() string` — locateFrontendVendor 返回第一个带完整离线 vendor 的前端根（探针：
- `func locateFrontendBrand() string` — locateFrontendBrand 返回第一个带品牌图或主题目录的前端根。
- `func (overlay frontendOverlayFS) Open(name string) (fs.File, error)`
- `func (overlay frontendOverlayFS) ReadDir(name string) ([]fs.DirEntry, error)` — ReadDir 对可覆盖目录返回**并集**（外置优先、内嵌补齐）。
- `func (overlay frontendOverlayFS) ReadFile(name string) ([]byte, error)`
- `func (overlay frontendOverlayFS) Stat(name string) (fs.FileInfo, error)`
- `func isOverlayAsset(name string) bool` — isOverlayAsset 判断一个前端路径是否属于可被外置覆盖的目录（含目录本身）。

### assets_overlay_test.go

- `func TestFrontendOverlayPrefersExternalVendor(t *testing.T)` — TestFrontendOverlayPrefersExternalVendor 钉住瘦身后的资源边界：
- `func TestLocateFrontendVendorHonorsPackagedLayout(t *testing.T)` — TestLocateFrontendVendorHonorsPackagedLayout 验证发行目录布局：
- `func TestFrontendOverlayPrefersExternalBrandAssets(t *testing.T)` — TestFrontendOverlayPrefersExternalBrandAssets —— D3：品牌图与主题资源可外置覆盖。
- `func TestFrontendOverlayFallsBackToEmbeddedBrand(t *testing.T)` — TestFrontendOverlayFallsBackToEmbeddedBrand —— D4：外置只放了一部分时，
- `func TestFrontendOverlayDirListingUnionsExternalAndEmbedded(t *testing.T)` — TestFrontendOverlayDirListingUnionsExternalAndEmbedded —— D4：目录列举是并集，
- `func TestLocateFrontendBrandHonorsExplicitRoot(t *testing.T)` — TestLocateFrontendBrandHonorsExplicitRoot —— 只放品牌图（没有 vendor）的外置根

### bridge.go

- `func NewBridge(deps Dependencies, options Options) (*Bridge, error)` — NewBridge 按装配表构造桥面。
- `func discoverProject(root string) ProjectInfo`
- `func (bridge *Bridge) Start(ctx context.Context, emit EventEmitter)` — Start begins relaying the initial snapshot and subsequent Application events
- `func (bridge *Bridge) nextRelayGeneration() uint64` — nextRelayGeneration 分配一个新的 relay 代际序号（调用方不需要持有 mu）。
- `func (bridge *Bridge) relayIsCurrent(gen uint64) bool` — relayIsCurrent 报告指定代际是否仍是当前 relay（未被更新的 resubscribe
- `func (bridge *Bridge) startRelay(loopContext context.Context, emit EventEmitter, subscription viewStream, gen uint64, baseline application.Snapshot)` — startRelay 启动一个订阅的转发 goroutine（relay 生命周期随 bridge.ctx
- `func (bridge *Bridge) subscribeViewLocked(snapshot application.Snapshot) viewStream` — subscribeViewLocked 按**显式当前视图 sid** 订阅事件流（G2：订阅键含
- `func (bridge *Bridge) subscribedIDLocked() string` — subscribedIDLocked 返回当前订阅的会话键（无订阅时为空串）。
- `func (bridge *Bridge) resubscribe()` — resubscribe 在视图会话切换后重建事件订阅（G2：切换即重订阅，新订阅从
- `func (bridge *Bridge) resubscribeWithSnapshot(snapshot application.Snapshot)` — resubscribeWithSnapshot 用调用方给定的快照重建事件订阅：这份 snapshot 既是
- `func (bridge *Bridge) syncSubscriptionToView()` — syncSubscriptionToView 把事件订阅键对齐到应用的权威视图会话。应用可能在
- `func (bridge *Bridge) Stop()` — Stop cancels the event relay and waits until its goroutine has exited. It is
- `func (bridge *Bridge) AckEvents(seq uint64)` — AckEvents 是渲染层的应用回执（C4）：seq 是它已经应用过的最后一个
- `func (bridge *Bridge) ReplayEvents(sinceSeq uint64) application.ReplayResult` — ReplayEvents 供渲染层在 delivery_seq 跳号时主动增量补取（C4）：返回窗口内
- `func (bridge *Bridge) armResend()` — armResend 武装一次"等回执"的重推：同一时刻至多一个待触发定时器，
- `func (bridge *Bridge) catchUpRenderer()` — catchUpRenderer 比较渲染层回执水位与本订阅的投递水位：落后就把重放窗口里的
- `func (bridge *Bridge) stopResendLocked()`
- `func (bridge *Bridge) requestContext() context.Context`
- `func (bridge *Bridge) Info() AppInfo`
- `func (bridge *Bridge) settleCatalog()` — settleCatalog 在会改变会话目录的命令返回前等一轮目录刷新，使前端紧接着
- `func (bridge *Bridge) Snapshot() application.Snapshot`
- `func (bridge *Bridge) SubagentSessionDetail(nodeID, sessionID string) (*application.SubagentDetail, error)` — SubagentSessionDetail 返回子代理节点详情（会话记录 + 上下文快照 +
- `func (bridge *Bridge) ClearSubagentTree() error` — ClearSubagentTree 清空子代理树（工作区「子代理」分区清空按钮）。
- `func (bridge *Bridge) UpdateWorkItemStatus(id, status string) error` — UpdateWorkItemStatus 更新工作表格任务状态（参数透传；业务校验在
- `func (bridge *Bridge) Submit(text string) error`
- `func (bridge *Bridge) BeginNewSession() error`
- `func (bridge *Bridge) ResumeSession(sessionID string) error`
- `func (bridge *Bridge) ForkSessionLatest(sessionID string) (string, error)` — ForkSessionLatest 从会话最新完整轮次分支出新会话并切换（Wails 前端会话
- `func (bridge *Bridge) EditUserMessageAndFork(parentSessionID string, request model.EditUserMessageForkRequest) (model.EditUserMessageForkResult, error)` — EditUserMessageAndFork 是最小 GUI 写面：一次 RPC 内完成编辑源消息的分叉与
- `func (bridge *Bridge) CancelChat(requestID string) bool` — CancelChat 取消当前视图会话的运行中回合。request_id 可能滞后一个事件 tick，
- `func (bridge *Bridge) SubmitToSession(sessionID, text string, imageRefs []string) error` — SubmitToSession 向指定会话提交输入（会话级保护 API；与视图会话无关）。imageRefs 是输入框里挂着的图片 ref：先按该会话媒体分区解析成展示元数据，随这条输入写进用户消息（对话区据此在消息下面画缩略图），解析不出来就整条失败。
- `func (bridge *Bridge) ReorderQueuedInput(sessionID string, from, to int) error` — ReorderQueuedInput 调换目标会话排队输入的顺序（队列条目的 ↑/↓ 操作）。
- `func (bridge *Bridge) RecallQueuedInput(sessionID string, index int) (string, error)` — RecallQueuedInput 撤回目标会话的一条排队输入，返回其展示原文（渲染层把
- `func (bridge *Bridge) ActivateSession(sessionID string) error` — ActivateSession 切换指定会话为当前会话（M1：切换即恢复，运行中拒绝）。
- `func (bridge *Bridge) SnapshotOf(sessionID string) (application.SessionSnapshot, error)` — SnapshotOf 返回指定会话的权威会话快照（G3：SessionSnapshot，进程级目录
- `func (bridge *Bridge) ListSessions() []application.SessionInfo` — ListSessions 返回权威会话目录（C1 冷读宿主面；与会话树同一数据源）。
- `func (bridge *Bridge) SessionInputIndex(sessionID string) (model.SessionInputIndex, error)` — SessionInputIndex 返回指定会话的全量用户输入索引（对话区右侧索引数据源：
- `func (bridge *Bridge) GetSessionTranscript(sessionID string, fromSeq, toSeq uint64) ([]application.TranscriptEvent, error)` — GetSessionTranscript 按 Seq 区间读取会话事件日志（C1；未驻留会话同样
- `func (bridge *Bridge) SubscribeSession(sessionID string, buffer int) (application.Subscription, error)` — SubscribeSession 返回按会话过滤的事件订阅（M1：chat 生命周期事件携带
- `func (bridge *Bridge) ResolveInteraction(id, optionID string) error`
- `func (bridge *Bridge) SelectAccount(name string) error`
- `func (bridge *Bridge) SwitchEffort(level string) error`
- `func (bridge *Bridge) SetReasoningEffort(effort string) error` — SetReasoningEffort 下发"想多深"（composer 底部「推理强度」拉条）。
- `func (bridge *Bridge) SetLoopLimit(limit int) error` — SetLoopLimit 下发"跑多少轮"（composer 底部「循环次数」拉条）。
- `func (bridge *Bridge) SetSessionReleaseWindow(window int) (int, error)` — SetSessionReleaseWindow 改「受保护集之外最多保留几个已加载会话」（设置弹窗 →
- `func (bridge *Bridge) SessionReleaseWindow() int` — SessionReleaseWindow 读当前生效的会话驻留窗口（弹窗打开时读一次；与
- `func (bridge *Bridge) SetAccountWindow(name string, window int) (int, error)` — SetAccountWindow 改一个账号的上下文窗口（设置 → 账号）。window <= 0 = 清掉该账号
- `func (bridge *Bridge) AccountWindowPresets() []int` — AccountWindowPresets 返回界面挡位（token，升序）——**后端下发**，前端不自己写死
- `func (bridge *Bridge) AccountRoles() []string` — AccountRoles 返回角色卡下账户新增/编辑的角色词表。
- `func (bridge *Bridge) AddAccount(draft application.AccountDraft) (application.AccountAddResult, error)` — AddAccount 在角色卡下新增账号：写账号档 + 热注册进运行时。
- `func (bridge *Bridge) AccountDetails(name string) (application.AccountDetails, error)` — AccountDetails 读取编辑账户窗口需要的非秘密字段（密钥永不回传）。
- `func (bridge *Bridge) UpdateAccount(update application.AccountUpdate) (application.AccountDetails, error)` — UpdateAccount 原位更新账户；api_key 留空保留原密钥。
- `func (bridge *Bridge) DeleteAccount(name string) (application.AccountDetails, error)` — DeleteAccount 删除账户并返回被删条目的非秘密回执。
- `func (bridge *Bridge) AccountBalance(name string) (application.AccountBalance, error)` — AccountBalance 查一个账号此刻的余额（角色卡账户行）。
- `func (bridge *Bridge) SwitchPlugin(name string) error`
- `func (bridge *Bridge) ReloadPlugins() error` — ReloadPlugins 重扫插件根并事务式应用差异（「插件 Skill」页刷新键的落点）：
- `func (bridge *Bridge) LoadMoreHistory(limit int) error`
- `func (bridge *Bridge) LoadLatestHistory() error`
- `func (bridge *Bridge) SetWindowAppearance(skin, treatment string) error` — SetWindowAppearance 落盘"当前皮肤 + 由它派生的窗口材质"。前端在换肤回流时调用
- `func (bridge *Bridge) Suggestions(input string) []application.Suggestion`
- `func (bridge *Bridge) DeleteSession(sessionID string) error`
- `func (bridge *Bridge) ArchiveSession(sessionID string) error` — ArchiveSession 归档指定会话（C2）：转发 application 门控，成功后等目录
- `func (bridge *Bridge) SetSessionMeta(sessionID string, pinned bool, alias string, sortOrder int) error` — SetSessionMeta 写会话展示元数据（置顶/别名/排序位）。参数保持扁平供 renderer
- `func (bridge *Bridge) CreateWorkspace(name, rootPath, gitRemote string) error`
- `func (bridge *Bridge) CreateWorkspaces(requests []dto.WorkspaceCreateRequest) (dto.WorkspaceCreateBatchResult, error)` — CreateWorkspaces 批量登记项目（不绑定当前会话）；前端在确认 temp list 后一次提交。
- `func (bridge *Bridge) BindWorkspace(workspaceID string) error`
- `func (bridge *Bridge) UnbindWorkspace()`
- `func (bridge *Bridge) SetFullAccess(on bool) (bool, error)` — SetFullAccess 切换全权模式并返回**真正生效的值**：前端据此渲染开关，
- `func (bridge *Bridge) SetPermissionProfile(profile string) (string, error)` — SetPermissionProfile 切换视图会话的权限模式（confirm / auto_high / plan / full，
- `func (bridge *Bridge) SetAllowDesktop(on bool) (bool, error)` — SetAllowDesktop 切换视图会话的「允许操作电脑」收窄开关并返回**真正生效的值**。
- `func (bridge *Bridge) SetAllowNet(on bool) (bool, error)` — SetAllowNet 切换视图会话的「允许联网」开关并返回**真正生效的值**。
- `func (bridge *Bridge) SetRoleAccount(role, account string) (dto.PermissionRoleInfo, error)` — SetRoleAccount 设置某个角色优先使用的账号，并返回落盘后读回的整行。
- `func permissionRoleGroups(accounts []model.AccountInfo) ([]string, map[string][]model.AccountInfo)` — permissionRoleGroups 把账号列表按角色归并：返回角色顺序（按账号出现顺序，稳定）
- `func permissionRoleInfoFor(role string, accounts []model.AccountInfo, current string) dto.PermissionRoleInfo` — permissionRoleInfoFor 组装「按角色」的一行：账号名 + 展示用供应商/模型 + 当前账号。
- `func (bridge *Bridge) SetDefaultPlugin(name string) error` — SetDefaultPlugin 设"这个会话默认装载的 plugin"。
- `func (bridge *Bridge) ScheduleTask(spec dto.ScheduledTaskSpec) (*dto.ScheduledTaskStatus, error)`
- `func (bridge *Bridge) UpdateScheduledTask(id string, spec dto.ScheduledTaskSpec) (*dto.ScheduledTaskStatus, error)` — UpdateScheduledTask 编辑既有定时/周期任务（同一份 spec 形状；任务 ID 是操作键，
- `func (bridge *Bridge) CancelScheduledTask(id string) error` — CancelScheduledTask 取消并移除定时/周期任务。
- `func (bridge *Bridge) roleSessionTarget(sessionID string) string` — roleSessionTarget 解析目标会话：显式 ID 优先，空值取当前视图会话。
- `func (bridge *Bridge) AgentTeamRoleSnapshot(sessionID, roleName, roleSessionID string) (dto.RoleSnapshot, error)` — AgentTeamRoleSnapshot 读取某个角色会话的只读观察面（成员行「查看会话」/ 团队看板
- `func (bridge *Bridge) TeammateSessionLive(roleSessionID string) (dto.TeammateSessionLiveView, error)` — TeammateSessionLive 读取**当前 teammate 会话**的实时只读投影（"这件事的会话此刻在
- `func (bridge *Bridge) TeammateSessionLivePage(roleSessionID string, offset, limit int) (dto.TeammateSessionLiveView, error)` — TeammateSessionLivePage 是同一份读数的**分页读法**（有界窗口 + 分页）：前端"翻页"用
- `func (bridge *Bridge) teammateSessionLive(roleSessionID string, offset, limit int, paginated bool) (dto.TeammateSessionLiveView, error)` — teammateSessionLive 是上面两个读法的共同实现（同一份参数归一：只读、不写任何状态）。
- `func (bridge *Bridge) WorkItemExecution(mainSessionID, itemID string, offset, limit int) (dto.WorkItemExecutionView, error)` — WorkItemExecution is the single server read for WorkItem details and the
- `func (bridge *Bridge) TeammateInspection(mainSessionID, role string) (dto.TeammateInspectionView, error)` — TeammateInspection returns prompt, plugin, limit, and permission details.
- `func (bridge *Bridge) ConversationView(ref dto.ConversationSessionRef, offset, limit int) (dto.SessionRecordPage, error)`
- `func (bridge *Bridge) ConversationChat(ref dto.ConversationSessionRef, message string, waitMS int) (dto.ChatReceipt, error)`
- `func (bridge *Bridge) RecoverConversation(ref dto.ConversationSessionRef) (dto.SessionRecovery, error)`
- `func (bridge *Bridge) SearchHistory(query string, limit int) (application.SearchResult, error)` — ── Agent Team 装配面已退场（2026-10-12 J-1a）
- `func (bridge *Bridge) WorkspaceTree(relPath string, depth int) (dto.TreeListing, error)` — WorkspaceTree 转发工作树目录列表（参数与业务校验在 application 层）。
- `func (bridge *Bridge) WorkspaceFileCount() (dto.TreeCount, error)` — WorkspaceFileCount 转发工作区文件统计。
- `func (bridge *Bridge) WorkspaceGitRepos() (dto.GitReposResult, error)` — WorkspaceGitRepos 转发「工作区内 git 仓库发现」（仓库标签栏数据源；扫描边界、
- `func (bridge *Bridge) WorkspaceGitLog(repo string, limit int) (dto.GitLogResult, error)` — WorkspaceGitLog 转发指定仓库的 git 提交记录（repo 相对工作区根，"." = 工作
- `func (bridge *Bridge) WorkspaceChanges(repo string, limit int) (dto.WorkspaceChangesResult, error)` — WorkspaceChanges 转发指定仓库的未提交改动（repo 口径同 WorkspaceGitLog；暂存/
- `func (bridge *Bridge) WorkspaceGitCommitDetail(repo, hash string, limit int) (dto.GitCommitDetail, error)` — WorkspaceGitCommitDetail 转发指定仓库某个提交的改动文件清单（提交记录「点开
- `func (bridge *Bridge) WorkspaceGitCommitFileContent(repo, hash, relPath string, limit int64) (dto.FileContent, error)` — WorkspaceGitCommitFileContent 转发指定仓库"某文件在某个提交时的内容"读取
- `func (bridge *Bridge) WorkspaceFileContent(relPath string, limit int64) (dto.FileContent, error)` — WorkspaceFileContent 转发工作树文件预览读取（containment/敏感过滤/上限
- `func (bridge *Bridge) WorkspaceWriteFile(relPath, content string) (dto.FileWriteResult, error)` — WorkspaceWriteFile 转发工作树文件写入（「文件详情」面板的编辑保存）：用户
- `func (bridge *Bridge) OpenWorkspaceFile(relPath string) (string, error)` — OpenWorkspaceFile 用本机 office 套件以可见窗口打开当前工作区内的文件。
- `func (bridge *Bridge) ToolResultContent(resultRef string, offset, limit int) (application.ToolResultPage, error)` — ToolResultContent 按 result_ref 分页读回完整工具输出（快照被截断的
- `func (bridge *Bridge) PerfStats() application.PerfStats` — PerfStats 返回性能追踪钩子的后端数据面（无内容指标：快照载荷体积/
- `func (bridge *Bridge) ToolRecordBoard() application.ToolRecordBoard` — ToolRecordBoard 返回工具记录看板（会话级读数：当前视图会话自己的累计）。
- `func (bridge *Bridge) SetToolRecordEnabled(enabled bool) (bool, error)` — SetToolRecordEnabled 开关工具记录计数（设置里那一个开关；返回生效值）。
- `func (bridge *Bridge) PromptLayers() []application.PromptLayer` — PromptLayers 返回当前会话注入的 prompt 前缀层（轨迹视图数据源）。

### bridge_events_test.go

- `func (fake *replayAwareFakeApplication) SubscribeSessionWithReplay( sessionID string, buffer, replayWindow int, ) (application.Subscription, error)`
- `func (fake *replayAwareFakeApplication) deps() Dependencies` — deps 把变体自己绑进 ViewEvents 端口：重放窗口这条路只有它实现。
- `func newAppliedRenderer(dropSeq uint64) *appliedRenderer`
- `func (renderer *appliedRenderer) emit(name string, payload any)`
- `func (renderer *appliedRenderer) count(seq uint64) int`
- `func (renderer *appliedRenderer) kindCount(kind application.EventKind) int`
- `func (renderer *appliedRenderer) awaitCount(t *testing.T, seq uint64, want int)` — awaitCount 等待某个 delivery_seq 至少被应用 want 次。
- `func (renderer *appliedRenderer) awaitKind(t *testing.T, kind application.EventKind, want int)` — awaitKind 等待某个事件类型至少到达 want 次。
- `func (renderer *appliedRenderer) pollUntil(ready func() bool) error`
- `func awaitWatermark(t *testing.T, subscription application.Subscription, atLeast uint64)` — awaitWatermark 等待 hub 给本订阅分配到 at least 序号（作为发布的同步点）。
- `func startReplayBridge(t *testing.T, app *replayAwareFakeApplication, renderer *appliedRenderer) *Bridge`
- `func TestBridgeResendsEventsTheRendererHasNotAcked(t *testing.T)` — TestBridgeResendsEventsTheRendererHasNotAcked 是 C4 的主场景：Go→WebView 丢了
- `func TestBridgeFallsBackToResyncWhenWindowEvicted(t *testing.T)` — TestBridgeFallsBackToResyncWhenWindowEvicted 覆盖补不齐的分支：落后事件已滑出
- `func TestBridgeRelayGenerationSupersedesStaleRelay(t *testing.T)` — TestBridgeRelayGenerationSupersedesStaleRelay 验证 resubscribe 换代语义：
- `func TestBridgeReplayEventsRequiresRunningRelay(t *testing.T)` — TestBridgeReplayEventsRequiresRunningRelay 确认未启动时补取显式不可用：

### bridge_input_index_test.go

- `func (stub *stubInputIndexApplication) SessionInputIndex(sessionID string) (model.SessionInputIndex, error)`
- `func (stub *stubInputIndexApplication) deps() Dependencies`
- `func TestBridgeSessionInputIndexForwards(t *testing.T)` — TestBridgeSessionInputIndexForwards SessionInputIndex 只转发一次，
- `func TestBridgeSessionInputIndexUnavailableIsExplicit(t *testing.T)` — TestBridgeSessionInputIndexUnavailableIsExplicit 未装配该面时返回可展示错误
- `func TestBridgeSessionInputIndexSurfacesApplicationError(t *testing.T)` — TestBridgeSessionInputIndexSurfacesApplicationError application 层错误

### bridge_message_edit_test.go

- `func (*stubSessionCatalog) ListSessions() []application.SessionInfo`
- `func (*stubSessionCatalog) SnapshotOf(string) (application.SessionSnapshot, error)`
- `func (*stubSessionCatalog) GetSessionTranscript(string, uint64, uint64) ([]application.TranscriptEvent, error)`
- `func (*stubSessionCatalog) SessionInputIndex(string) (model.SessionInputIndex, error)`
- `func (*stubSessionCatalog) WaitCatalogRefresh(context.Context) error`
- `func (stub *stubMessageEditForkApplication) EditUserMessageAndFork(_ context.Context, parentID string, request model.EditUserMessageForkRequest) (model.EditUserMessageForkResult, error)`
- `func TestBridgeForwardsEditUserMessageAndFork(t *testing.T)`
- `func TestBridgeEditUserMessageAndForkUnavailableIsExplicit(t *testing.T)`

### bridge_session_test.go

- `func (fake *sessionAwareFakeApplication) SubmitToSession(_ context.Context, sessionID, text string) error`
- `func (fake *sessionAwareFakeApplication) Resume(sessionID string) error`
- `func (fake *sessionAwareFakeApplication) ForkLatest(sessionID string) (string, error)`
- `func (fake *sessionAwareFakeApplication) Begin() error`
- `func (fake *sessionAwareFakeApplication) SnapshotOf(sessionID string) (application.SessionSnapshot, error)`
- `func (fake *sessionAwareFakeApplication) SubscribeSession(sessionID string, buffer int) (application.Subscription, error)`
- `func (fake *sessionAwareFakeApplication) SubscribeSessionWithReplay(string, int, int) (application.Subscription, error)` — SubscribeSessionWithReplay 刻意返回错误：本替身模拟"只有无窗口会话订阅"的宿主，
- `func (fake *sessionAwareFakeApplication) deps() Dependencies` — deps 把变体自己绑进它驱动的逐 owner 端口。
- `func (fake *sessionAwareFakeApplication) subscriptionKeys() []string` — subscriptionKeys 返回订阅键的快照：中继 goroutine 会并发追加
- `func TestBridgeSessionAwareAPIsRouteToApplication(t *testing.T)`
- `func TestBridgeRelaySubscribesToViewOnce(t *testing.T)` — TestBridgeRelaySubscribesToViewOnce 验证订阅键含显式当前视图 sid（G2）：
- `func TestBridgeRelaysCompactionProgressToRenderer(t *testing.T)` — TestBridgeRelaysCompactionProgressToRenderer 钉住 GUI 这一段中继不吞门禁进度。

### bridge_snapshot_once_test.go

- `func TestBridgeViewSwitchReadsSnapshotOnce(t *testing.T)` — bridge_snapshot_once_test.go — "一次会话切换只读一遍快照"的回归钉子。

### bridge_test.go

- `func (fake *recordingCancelApplication) CancelChat(requestID string) bool`
- `func newFakeApplication() *fakeApplication`
- `func (fake *fakeApplication) Snapshot() application.Snapshot`
- `func (*fakeApplication) BeginGracefulShutdown()`
- `func (*fakeApplication) WaitForIdle(context.Context) error`
- `func (fake *fakeApplication) Subscribe(buffer int) application.Subscription`
- `func (fake *fakeApplication) Submit(_ context.Context, text string) error`
- `func (fake *fakeApplication) BeginNewSession() error`
- `func (fake *fakeApplication) ResumeSession(sessionID string) error`
- `func (fake *fakeApplication) ForkSessionLatest(sessionID string) (string, error)`
- `func (fake *fakeApplication) CancelChat(requestID string) bool`
- `func (fake *fakeApplication) ResolveInteraction(_ context.Context, id, optionID string) error`
- `func (fake *fakeApplication) Resolve(ctx context.Context, id, optionID string) error`
- `func (fake *fakeApplication) SelectAccount(_ context.Context, name string) error`
- `func (fake *fakeApplication) SwitchEffort(level string) error`
- `func (fake *fakeApplication) SetReasoningEffort(effort string) error`
- `func (fake *fakeApplication) SetLoopLimit(limit int) error`
- `func (fake *fakeApplication) SetSessionReleaseWindow(window int) (int, error)`
- `func (fake *fakeApplication) SessionReleaseWindow() int`
- `func (fake *fakeApplication) SetAccountWindow(_ context.Context, name string, window int) (int, error)` — SetAccountWindow 模仿后端语义：0 = 清掉该账号的覆盖，返回**生效值**。
- `func (fake *fakeApplication) AddAccount(_ context.Context, draft application.AccountDraft) (application.AccountAddResult, error)` — AddAccount 记录被转发的草稿，回执由测试摆。
- `func (fake *fakeApplication) AccountDetails(name string) (application.AccountDetails, error)`
- `func (fake *fakeApplication) UpdateAccount(update application.AccountUpdate) (application.AccountDetails, error)`
- `func (fake *fakeApplication) DeleteAccount(name string) (application.AccountDetails, error)`
- `func (fake *fakeApplication) AccountBalance(_ context.Context, name string) (application.AccountBalance, error)` — AccountBalance 记录被查询的账号名，读数由测试摆。
- `func (fake *fakeApplication) SwitchPlugin(_ context.Context, name string) error`
- `func (fake *fakeApplication) ReloadPlugins(_ context.Context) error`
- `func (fake *fakeApplication) LoadMoreHistory(limit int) error`
- `func (fake *fakeApplication) LoadLatestHistory() error`
- `func (fake *fakeApplication) Suggestions(input string) []application.Suggestion`
- `func (fake *fakeApplication) DeleteSession(sessionID string) error`
- `func (fake *fakeApplication) ArchiveSession(sessionID string) error`
- `func (fake *fakeApplication) ListSessions() []application.SessionInfo`
- `func (fake *fakeApplication) GetSessionTranscript(sessionID string, fromSeq, toSeq uint64) ([]application.TranscriptEvent, error)`
- `func (fake *fakeApplication) SetSessionMeta(sessionID string, meta application.SessionMeta) error`
- `func (fake *fakeApplication) WaitCatalogRefresh(ctx context.Context) error` — WaitCatalogRefresh 记录 Bridge 的目录收敛等待；catalogGate 非空时阻塞到该
- `func (fake *fakeApplication) CreateWorkspace(name, rootPath, gitRemote string) error`
- `func (fake *fakeApplication) CreateWorkspaces(requests []dto.WorkspaceCreateRequest) (dto.WorkspaceCreateBatchResult, error)`
- `func (fake *fakeApplication) BindWorkspace(workspaceID string) error`
- `func (fake *fakeApplication) UnbindWorkspace()`
- `func (fake *fakeApplication) SetFullAccess(_ context.Context, on bool) (bool, error)`
- `func (fake *fakeApplication) SetPermissionProfile(_ context.Context, profile string) (string, error)`
- `func (fake *fakeApplication) SetAllowDesktop(_ context.Context, on bool) (bool, error)`
- `func (fake *fakeApplication) SetAllowNet(_ context.Context, on bool) (bool, error)`
- `func (fake *fakeApplication) SubagentSessionDetail(string) (*application.SubagentDetail, error)`
- `func (fake *fakeApplication) ScheduleTask(_ context.Context, spec assemble.ScheduledTaskSpec) (*assemble.ScheduledTaskStatus, error)`
- `func (fake *fakeApplication) UpdateScheduledTask(_ context.Context, id string, spec assemble.ScheduledTaskSpec) (*assemble.ScheduledTaskStatus, error)`
- `func (fake *fakeApplication) CancelScheduledTask(id string) error`
- `func (fake *fakeApplication) ClearSubagentTree() error`
- `func (fake *fakeApplication) UpdateWorkItemStatus(id, status string) error`
- `func (fake *fakeApplication) SearchHistory(_ context.Context, query string, limit int) (seelexctxsearch.Result, error)`
- `func (fake *fakeApplication) WorkspaceTree(relPath string, depth int) (dto.TreeListing, error)`
- `func (fake *fakeApplication) WorkspaceFileCount() (dto.TreeCount, error)`
- `func (fake *fakeApplication) WorkspaceGitRepos() (dto.GitReposResult, error)`
- `func (fake *fakeApplication) WorkspaceGitLog(repo string, limit int) (dto.GitLogResult, error)`
- `func (fake *fakeApplication) WorkspaceChanges(repo string, limit int) (dto.WorkspaceChangesResult, error)`
- `func (fake *fakeApplication) WorkspaceGitCommitDetail(repo, hash string, limit int) (dto.GitCommitDetail, error)`
- `func (fake *fakeApplication) WorkspaceGitCommitFileContent(repo, hash, relPath string, limit int64) (dto.FileContent, error)`
- `func (fake *fakeApplication) WorkspaceFileContent(relPath string, limit int64) (dto.FileContent, error)`
- `func (fake *fakeApplication) WorkspaceWriteFile(relPath, content string) (dto.FileWriteResult, error)`
- `func (fake *fakeApplication) ToolResultContent(_ context.Context, resultRef string, offset, limit int) (application.ToolResultPage, error)`
- `func (fake *fakeApplication) PerfStats() application.PerfStats`
- `func (fake *fakeApplication) PromptLayers() []application.PromptLayer`
- `func (fake *fakeApplication) Layers() []application.PromptLayer`
- `func (fake *fakeApplication) Begin() error`
- `func (fake *fakeApplication) Resume(sessionID string) error`
- `func (fake *fakeApplication) ForkLatest(sessionID string) (string, error)`
- `func (fake *fakeApplication) Delete(sessionID string) error`
- `func (fake *fakeApplication) Archive(sessionID string) error`
- `func (fake *fakeApplication) SubmitToSession(_ context.Context, sessionID, text string) error`
- `func (fake *fakeApplication) AnyChatRunning() bool`
- `func (*fakeApplication) CancelAllChats()`
- `func (fake *fakeApplication) SnapshotOf(sessionID string) (application.SessionSnapshot, error)`
- `func (*fakeApplication) SessionInputIndex(string) (model.SessionInputIndex, error)`
- `func (*fakeApplication) ReorderQueuedInput(string, int, int) error`
- `func (*fakeApplication) RecallQueuedInput(string, int) (string, error)`
- `func (*fakeApplication) View(context.Context, dto.ConversationSessionRef, dto.ConversationViewRequest) (dto.SessionRecordPage, error)`
- `func (*fakeApplication) Chat(context.Context, dto.ConversationSessionRef, dto.ConversationChatRequest) (dto.ChatReceipt, error)`
- `func (*fakeApplication) Recover(context.Context, dto.ConversationSessionRef) (dto.SessionRecovery, error)`
- `func (*fakeApplication) RoleSnapshot(string, string, string) (dto.RoleSnapshot, error)`
- `func (fake *fakeApplication) Tree(relPath string, depth int) (dto.TreeListing, error)`
- `func (fake *fakeApplication) FileCount() (dto.TreeCount, error)`
- `func (fake *fakeApplication) FileContent(relPath string, limit int64) (dto.FileContent, error)`
- `func (fake *fakeApplication) WriteFile(relPath, content string) (dto.FileWriteResult, error)`
- `func (fake *fakeApplication) GitLog(repo string, limit int) (dto.GitLogResult, error)`
- `func (fake *fakeApplication) Changes(repo string, limit int) (dto.WorkspaceChangesResult, error)`
- `func (fake *fakeApplication) CommitDetail(repo, hash string, limit int) (dto.GitCommitDetail, error)`
- `func (fake *fakeApplication) CommitFileContent(repo, hash, relPath string, limit int64) (dto.FileContent, error)`
- `func (fake *fakeApplication) WorkItemExecution(context.Context, string, string, dto.ConversationViewRequest) (dto.WorkItemExecutionView, error)`
- `func (*fakeApplication) TeammateInspection(context.Context, string, string) (dto.TeammateInspectionView, error)`
- `func (*fakeApplication) SessionLive(sessionID string) dto.TeammateSessionLiveView`
- `func (*fakeApplication) SessionPage(sessionID string, offset, limit int) dto.TeammateSessionLiveView`
- `func (fake *fakeApplication) Detail(nodeID string) (*application.SubagentDetail, error)`
- `func (*fakeApplication) ClearTree() error`
- `func (*fakeApplication) Board() application.ToolRecordBoard`
- `func (*fakeApplication) Enabled() bool`
- `func (*fakeApplication) SetEnabled(enabled bool) (bool, error)`
- `func TestNewBridgeRequiresApplication(t *testing.T)`
- `func TestBridgeDiscoversProjectSources(t *testing.T)`
- `func TestBridgeDoesNotTreatLaunchDirectoryAsProject(t *testing.T)`
- `func TestBridgeSubmitForwardsFrontendRequestToApplication(t *testing.T)`
- `func TestBridgeForwardsOtherCommands(t *testing.T)`
- `func TestBridgeWorkspaceTreeForwardsArguments(t *testing.T)`
- `func TestBridgeCreateWorkspacesForwardsBatch(t *testing.T)`
- `func TestBridgeWorkspaceFileCountForwards(t *testing.T)`
- `func TestBridgeWorkspaceGitReposForwards(t *testing.T)`
- `func TestBridgeWorkspaceGitLogForwardsRepoAndLimit(t *testing.T)`
- `func TestBridgeWorkspaceChangesForwardsLimit(t *testing.T)`
- `func TestBridgeWorkspaceGitCommitDetailForwardsHash(t *testing.T)`
- `func TestBridgeWorkspaceGitCommitFileContentForwardsHashPathAndLimit(t *testing.T)`
- `func TestBridgeWorkspaceFileContentForwardsPathAndLimit(t *testing.T)`
- `func TestBridgeWorkspaceWriteFileForwardsPathAndContent(t *testing.T)`
- `func TestEmbeddedFilePreviewEditWiring(t *testing.T)` — TestEmbeddedFilePreviewEditWiring：「文件详情」面板的编辑面必须在嵌入前端里
- `func TestEmbeddedGitCommitDrilldownWiring(t *testing.T)` — TestEmbeddedGitCommitDrilldownWiring：提交记录的两次下钻必须在嵌入前端里真的
- `func TestBridgeForwardsScheduledTaskCommands(t *testing.T)`
- `func TestBridgeSearchHistoryForwardsQueryAndReturnsAuthoritativeResult(t *testing.T)`
- `func TestBridgeCancelChatForwardsOnce(t *testing.T)` — TestBridgeCancelChatForwardsOnce：取消对象的归属判断在 application 层
- `func TestBridgeArchiveSessionForwardsOnce(t *testing.T)` — TestBridgeArchiveSessionForwardsOnce C2：ArchiveSession 只转发一次到
- `func TestBridgeSessionReadAPIsForwardOnce(t *testing.T)` — TestBridgeSessionReadAPIsForwardOnce C1：冷读宿主面（ListSessions /
- `func (app *serialResumeApp) Resume(sessionID string) error`
- `func TestBridgeSwitchCommandsSerialize(t *testing.T)` — TestBridgeSwitchCommandsSerialize 忙时高频事件下并发点击多个会话时，切换
- `func TestBridgeSettlesSessionCatalogBeforeReturning(t *testing.T)` — TestBridgeSettlesSessionCatalogBeforeReturning 会改变会话目录的命令必须在
- `func (fake *closeFakeApplication) CancelChat(requestID string) bool`
- `func (fake *closeFakeApplication) CancelAllChats()`
- `func newCloseFakeApplication(running bool) *closeFakeApplication`
- `func (fake *closeFakeApplication) BeginGracefulShutdown()`
- `func (fake *closeFakeApplication) WaitForIdle(ctx context.Context) error`
- `func newActivityCloseFakeApplication(viewRunning, anyRunning bool) *activityCloseFakeApplication`
- `func (fake *activityCloseFakeApplication) AnyChatRunning() bool`
- `func (fake *activityCloseFakeApplication) CancelAllChats()` — CancelAllChats 模拟取消全部运行中会话：取消后各 runChat 收尾并把进程
- `func TestCloseCoordinatorWaitsForRunningChat(t *testing.T)`
- `func TestCloseCoordinatorWaitsForBackgroundRunningChat(t *testing.T)` — TestCloseCoordinatorWaitsForBackgroundRunningChat G0c 回归：视图会话空闲
- `func TestCloseCoordinatorAllowsIdleClose(t *testing.T)`
- `func TestCloseCoordinatorCancelsStalledChatAndQuits(t *testing.T)`
- `func TestCloseCoordinatorCancelsAllRunningSessionsAfterTimeout(t *testing.T)` — TestCloseCoordinatorCancelsAllRunningSessionsAfterTimeout G0c 超时路径：
- `func TestBridgeRelaysApplicationEvents(t *testing.T)`
- `func TestBridgeRelaysToolCompletedEventToFrontend(t *testing.T)`
- `func TestBridgeRelaysSubagentToolEventsToSeelexEvent(t *testing.T)`
- `func TestEmbeddedFrontendExists(t *testing.T)`
- `func TestEmbeddedWorkbenchInlineSummary(t *testing.T)` — TestEmbeddedWorkbenchInlineSummary：工作台不再用按钮 + 弹窗查看表格；
- `func TestEmbeddedScheduledToggleInline(t *testing.T)` — TestEmbeddedScheduledToggleInline：新建定时任务弹窗的「创建后立即启用」开关与文案
- `func TestEmbeddedScheduledFormPromptOnly(t *testing.T)` — TestEmbeddedScheduledFormPromptOnly：中栏定时任务编辑器只做提示词任务。
- `func TestEmbeddedScheduledFormCarriesWorkspacePicker(t *testing.T)` — TestEmbeddedScheduledFormCarriesWorkspacePicker：中栏编辑器要能选工作区。
- `func TestEmbeddedScheduledEditEntryWired(t *testing.T)` — TestEmbeddedScheduledEditEntryWired：定时任务面板要有**编辑**入口，且提交时
- `func TestEmbeddedScheduledPayloadDelegatedToView(t *testing.T)` — TestEmbeddedScheduledPayloadDelegatedToView：弹窗载荷形状只有一处事实
- `func TestScheduledTaskRunAtWireContract(t *testing.T)` — TestScheduledTaskRunAtWireContract：把"空串会让整次调用进不去 Go"这件事钉在
- `func TestEmbeddedScheduledToggleHasOwnSkin(t *testing.T)` — TestEmbeddedScheduledToggleHasOwnSkin：勾选框要有自己的皮。
- `func TestEmbeddedKnobSliderHitAreaOverlayOnRail(t *testing.T)` — TestEmbeddedKnobSliderHitAreaOverlayOnRail：composer 两条运行参数拉条的隐形 range
- `func TestEmbeddedLoopLimitBounds(t *testing.T)` — TestEmbeddedLoopLimitBounds：循环次数的三个数字必须在同一条链上——
- `func cssRuleBody(source, selector string) string` — cssRuleBody 取出 `selector { ... }` 里花括号内的声明块（第一个选择器匹配处）。
- `func cssDeclaration(body, property string) string` — cssDeclaration 取出声明块里某条属性的值。
- `func cssTrackCount(value string) int` — cssTrackCount 数出 grid-template-columns 的轨道条数：`minmax(0, 1fr)` 这类函数里
- `func elementInner(html, id string) (string, bool)` — elementInner 取出 id 对应元素的内部 HTML（不含自身的开闭标签）。
- `func directChildCount(inner string) int` — directChildCount 数出一段 HTML 里**直接子元素**的个数（不计文本与自闭合标签）。
- `func TestEmbeddedLeftPanelScrollerChain(t *testing.T)` — TestEmbeddedLeftPanelScrollerChain：左栏保留两条纵向滚轮——会话列表与每个展开的
- `func TestEmbeddedQueueSingleLineRows(t *testing.T)` — TestEmbeddedQueueSingleLineRows：消息队列的每条是一行（用户口径：形状照 Qoder 的
- `func TestEmbeddedChatQueueCardStack(t *testing.T)` — TestEmbeddedChatQueueCardStack：聊天框与消息队列是同一套卡片语言（用户口径：
- `func waitEmitted(t *testing.T, events <-chan emittedEvent) emittedEvent`
- `func TestBridgeUpdateWorkItemStatusForwardsAndReturnsErrors(t *testing.T)`
- `func TestBridgeForwardsForkSession(t *testing.T)`
- `func TestBridgeForwardsPermissionProfile(t *testing.T)` — TestBridgeForwardsPermissionProfile：权限模式切换必须原样转发到 application 并

### bridge_view_drift_test.go

- `func TestBridgeSelfHealsSubscriptionAfterAsyncViewRollback(t *testing.T)`
- `func TestBridgeSameSessionRetryAfterRollbackHealsSubscription(t *testing.T)` — TestBridgeSameSessionRetryAfterRollbackHealsSubscription 复现二次伤害路径：

### dependencies_test.go

- `func frontendDependencies(service *assembly.Service) Dependencies` — frontendDependencies 把一条真实流水线的 owner 绑成 GUI 依赖表，供打穿真实实现
- `func (fake *fakeApplication) deps() Dependencies` — deps 装配本记录器提供的全部端口。某个用例要驱动变体替身时，在自己的类型上
- `func (fake fakeAccounts) AddAccount(ctx context.Context, draft application.AccountDraft) (application.AccountAddResult, error)`
- `func (fake fakeAccounts) AccountDetails(name string) (application.AccountDetails, error)`
- `func (fake fakeAccounts) UpdateAccount(update application.AccountUpdate) (application.AccountDetails, error)`
- `func (fake fakeAccounts) DeleteAccount(name string) (application.AccountDetails, error)`
- `func (fake fakeAccounts) AccountBalance(ctx context.Context, name string) (application.AccountBalance, error)`
- `func (fake fakeAccounts) SelectAccount(ctx context.Context, name string) error`
- `func (fake fakeAccounts) SetAccountWindow(ctx context.Context, name string, window int) (int, error)`
- `func (fake fakeSwitches) SetFullAccess(ctx context.Context, on bool) (bool, error)`
- `func (fake fakeSwitches) SetPermissionProfile(ctx context.Context, profile string) (string, error)`
- `func (fake fakeSwitches) SetAllowDesktop(ctx context.Context, on bool) (bool, error)`
- `func (fake fakeSwitches) SetAllowNet(ctx context.Context, on bool) (bool, error)`
- `func (fake fakeSwitches) SwitchEffort(level string) error`
- `func (fake fakeSwitches) SetReasoningEffort(effort string) error`
- `func (fake fakeSwitches) SetLoopLimit(limit int) error`
- `func (fake fakeSwitches) SetSessionReleaseWindow(window int) (int, error)`
- `func (fake fakeSwitches) SessionReleaseWindow() int`
- `func (fake fakeSwitches) SwitchPlugin(ctx context.Context, name string) error`
- `func (fake *fakeRoleSettings) RoleAccount(_, _ string) (string, bool, error)`
- `func (fake *fakeRoleSettings) SetRoleAccount(_, _, account string) error`
- `func (fake fakeCompletion) Suggestions(value string) []application.Suggestion`
- `func (fake fakeHistory) LoadMoreHistory(limit int) error`
- `func (fake fakeHistory) LoadLatestHistory() error`
- `func (fake fakeReferences) ToolResultContent(resultRef string, offset, limit int) (application.ToolResultPage, error)`
- `func (fake fakeViewSnapshot) Snapshot() application.Snapshot`
- `func (fake fakeViewEvents) Subscribe(buffer int) application.Subscription`
- `func (fake fakeViewEvents) SubscribeSession(_ string, buffer int) (application.Subscription, error)` — SubscribeSession 转发到记录器的全量订阅：基础记录器不区分会话路由（路由判据
- `func (fake fakeViewEvents) SubscribeSessionWithReplay(string, int, int) (application.Subscription, error)`

### dialogs_gui.go

- `func (bridge *Bridge) PickDirectory() (string, error)` — PickDirectory 打开原生目录选择对话框，返回所选路径。

### dialogs_stub.go

- `func (bridge *Bridge) PickDirectory() (string, error)` — PickDirectory stub：非 GUI 构建不支持原生对话框。

### fork_live_probe_test.go

- `func TestRealAPIForkLiveProbe(t *testing.T)`
- `func forkLiveRepoRoot(t *testing.T) string`
- `func forkLiveFreePort(t *testing.T) string`
- `func forkLiveEnvPath(name, fallback string) string`
- `func forkLiveEnvInt(name string, fallback int) int`
- `func forkLiveSpawn(t *testing.T, target, repoRoot, storeDir, port, pprofAddr string) *forkLiveProc`
- `func (p *forkLiveProc) stop()`
- `func (p *forkLiveProc) waitHealthy(ctx context.Context, t *testing.T, deadline time.Time)`
- `func (p *forkLiveProc) rpc(ctx context.Context, method string, args ...any) (json.RawMessage, error)`
- `func (p *forkLiveProc) snapshot(ctx context.Context) (model.Snapshot, error)`
- `func forkLiveRows(items []model.WorkItem) []forkLiveRowState`
- `func forkLiveTree(nodes []dto.SubAgentTreeNode) []forkLiveTreeNode`
- `func forkLiveCompact(rows []forkLiveRowState, tree []forkLiveTreeNode) string`
- `func forkLiveShortAssignee(assignee string) string`
- `func forkLiveStatusCounts(rows []forkLiveRowState) map[string]int`
- `func forkLiveTreeCounts(nodes []forkLiveTreeNode) map[string]int`
- `func forkLiveForkTool(messages []model.Message) *model.ToolCall`
- `func forkLiveStderrWarnings(stderr string) []string`
- `func forkLiveAssertOutcome(t *testing.T, rows []forkLiveRowState, tree []forkLiveTreeNode, n int)`
- `func forkLiveDumpReport(t *testing.T, repoRoot string, report forkLiveReport)`
- `func forkLiveDumpGoroutines(t *testing.T, pprofAddr, repoRoot, suffix string)`

### goal_board_wiring_test.go

- `func TestEmbeddedGoalBoardWiring(t *testing.T)` — TestEmbeddedGoalBoardWiring：「目标」子页的面板必须在嵌入前端里真的接起来。

### headless_goal_test.go

- `func (fake *fakeGoal) BeginFor(_ context.Context, sessionID string, request goaldomain.BeginRequest) (*goaldomain.GoalRecord, error)`
- `func (fake *fakeGoal) UpdateFor(_ context.Context, sessionID string, request goaldomain.UpdateRequest) (*goaldomain.GoalRecord, error)`
- `func (fake *fakeGoal) DoneFor(_ context.Context, sessionID string, request goaldomain.FinishRequest, abort bool) (*goaldomain.GoalRecord, error)`
- `func (fake *fakeGoal) StatusFor(sessionID string) (goaldomain.StatusView, error)`
- `func (fake *fakeGoal) GovernanceViewFor(sessionID string) *dto.GoalGovernanceView`
- `func TestHeadlessGoalChainReplication(t *testing.T)` — TestHeadlessGoalChainReplication 复刻验收 goal 治理的 gui headless 链路：
- `func remarshal(value any, destination any) error`

### headless_permission_test.go

- `func TestHeadlessSetPermissionProfileDispatch(t *testing.T)`

### headless_ports_test.go

- `func (fake *fakeSubmission) Submit(_ context.Context, text string) error`
- `func (fake *fakeDraft) Begin() error`
- `func (fake *fakeResume) Resume(sessionID string) error`
- `func (fake *fakeTurn) CancelChat(requestID string) bool`
- `func (fake *fakeTurn) WaitForIdle(ctx context.Context) error`
- `func (fake *fakeEvents) Subscribe(buffer int) application.Subscription`
- `func (fake *fakeSnapshot) Snapshot() application.Snapshot`
- `func (fake *fakeHistoryPager) LoadMoreHistory(limit int) error`
- `func (fake *fakeHistoryPager) LoadLatestHistory() error`
- `func (fake *fakeCatalog) ListSessions() []application.SessionInfo`
- `func (fake *fakeCatalog) SnapshotOf(string) (application.SessionSnapshot, error)` — SnapshotOf 未被任何 headless 用例驱动（目录读数面由 session/query 自己的用例覆盖），
- `func (fake *fakeCatalog) WaitCatalogRefresh(ctx context.Context) error`
- `func (fake *fakePerf) PerfStats() application.PerfStats`
- `func (fake *fakePolicy) SetPermissionProfile(profile string) (string, error)`
- `func (fake *fakePolicy) SetAllowDesktop(on bool) (bool, error)`
- `func (fake *fakePolicy) SetAllowNet(on bool) (bool, error)`
- `func newHeadlessTestOwners() *headlessTestOwners`

### headless_role_test.go

- `func newFakeRoleStore() *fakeRoleStore`
- `func (app *fakeRoleStore) CreateRoleSession(mainSessionID, roleName, roleSessionID string, joinSeq uint64) (dto.RoleSessionInfo, error)`
- `func (app *fakeRoleStore) AppendRoleDraft(mainSessionID, roleName, roleSessionID string, rows []dto.RoleDraftRow) error`
- `func (app *fakeRoleStore) ReadRoleDraft(mainSessionID, roleName, roleSessionID string) ([]dto.RoleDraftRow, error)`
- `func (app *fakeRoleStore) SyncRoleDraft(mainSessionID, roleName, roleSessionID string, order []string) (dto.RoleDraftSyncResult, error)`
- `func (app *fakeRoleStore) AppendRoleSessionRows(mainSessionID, roleName, roleSessionID string, rows []dto.RoleRow) error`
- `func (app *fakeRoleStore) ReadRoleSessionRows(mainSessionID, roleName, roleSessionID string) ([]dto.RoleRow, error)`
- `func (app *fakeRoleStore) RoleSnapshot(mainSessionID, roleName, roleSessionID string) (dto.RoleSnapshot, error)`
- `func (app *fakeRoleStore) AssembleRoleWire(mainSessionID, roleName, roleSessionID string, budget, k int) (dto.RoleWireSnapshot, error)`
- `func (app *fakeRoleStore) SetLifecycleOrder(sessionID, policy string, roles []string) error`
- `func (app *fakeRoleStore) SetRoleLifecycle(mainSessionID, roleName, roleSessionID string, joinSeq uint64, ref *dto.CompactFrameRef) error`
- `func (app *fakeRoleStore) ListRoleSessions(mainSessionID string) ([]string, error)`
- `func (app *fakeRoleStore) ScheduleRegister(sessionID string, payload dto.ScheduleEventPayload) error`
- `func (app *fakeRoleStore) ScheduleCancel(sessionID string, payload dto.ScheduleEventPayload) error`
- `func (app *fakeRoleStore) ScheduleFire(sessionID string, payload dto.ScheduleEventPayload) error`
- `func TestHeadlessRoleRPC(t *testing.T)`

### headless_subagent_test.go

- `func (app *fakeSubagents) ListRecovery(sessionID string) ([]dto.SubagentRecoveryView, error)`
- `func (app *fakeSubagents) ResumeInterrupted(_ context.Context, sessionID string) (dto.SubagentResumeReport, error)`
- `func (app *fakeSubagents) Fork(_ context.Context, sessionID string, specs []dto.SubagentForkSpec) (string, error)`
- `func (app *fakeSubagents) Resume(_ context.Context, sessionID, nodeID string) (dto.SubagentResumeResult, error)`
- `func TestHeadlessSubagentRPC(t *testing.T)`

### headless_test.go

- `func newHeadlessTestServer(t *testing.T, deps headless.Dependencies) string` — newHeadlessTestServer 在回环监听器上起控制面，接收的是测试装配表交出的
- `func headlessRPC(t *testing.T, base, method string, args ...any) headless.Response`
- `func TestHeadlessHealthAndRPC(t *testing.T)` — TestHeadlessHealthAndRPC 验证 headless 冒烟接口的命令面：方法映射到
- `func TestHeadlessEventsStream(t *testing.T)` — TestHeadlessEventsStream 验证 /events 以 SSE 推送会话事件（公开元数据面）。
- `func TestHeadlessWaitRPC(t *testing.T)` — TestHeadlessWaitRPC 验证异步等待口（WaitIdle / WaitCatalogRefresh）：
- `func TestHeadlessPagingCommands(t *testing.T)` — TestHeadlessPagingCommands 覆盖历史分页命令面：LoadMoreHistory(limit=0 =

### permission_roles_test.go

- `func TestPermissionRoleGroupsUseExplicitAccountRole(t *testing.T)`
- `func TestBridgeSetRoleAccountRejectsCrossRoleAccount(t *testing.T)`

### review_request_bridge_test.go

- `func TestBridgeSnapshotCarriesReviewRequest(t *testing.T)` — TestBridgeSnapshotCarriesReviewRequest 是 J-2 的 **GUI 面 bridge 断言**：待审阅

### role_live_probe_test.go

- `func TestRealAPIRoleSessionLiveProbe(t *testing.T)`
- `func roleLiveSessionID(t *testing.T, ctx context.Context, proc *forkLiveProc) string`
- `func roleLiveSnapshot(ctx context.Context, proc *forkLiveProc, mainSessionID, roleName, roleSessionID string) (dto.RoleSnapshot, error)`
- `func roleLiveDraftRows(ctx context.Context, proc *forkLiveProc, mainSessionID, roleName, roleSessionID string) ([]dto.RoleDraftRow, error)`
- `func roleLiveWire(ctx context.Context, proc *forkLiveProc, mainSessionID, roleName, roleSessionID string) (dto.RoleWireSnapshot, error)`
- `func roleLiveAssertFloorAndRoleRows(t *testing.T, snapshot dto.RoleSnapshot)`
- `func roleLiveDumpMutex(t *testing.T, pprofAddr, repoRoot string)`
- `func roleLiveDumpProfile(t *testing.T, pprofAddr, repoRoot, profile string)`

### run_stub.go

- `func Available() bool`
- `func Run(Dependencies, Options) error` — Run reports how to enable the desktop frontend in non-GUI builds.

### run_wails.go

- `func Available() bool`
- `func Run(deps Dependencies, config Options) error`

### session_fork_live_probe_test.go

- `func TestRealAPISessionForkLiveProbe(t *testing.T)`
- `func sessionForkLiveConversation(t *testing.T, ctx context.Context, proc *forkLiveProc) string`

### shutdown.go

- `func newCloseCoordinator(turn TurnControl, quit func()) *closeCoordinator`
- `func newCloseCoordinatorWithTimeout(turn TurnControl, quit func(), timeout time.Duration) *closeCoordinator`
- `func (coordinator *closeCoordinator) BeforeClose() bool` — BeforeClose returns true when the native window close must be prevented.
- `func (coordinator *closeCoordinator) hasActiveChat() bool` — hasActiveChat 报告是否存在任一会话的运行中回合。AnyChatRunning 读取每个
- `func (coordinator *closeCoordinator) finishWhenIdle()`
- `func (coordinator *closeCoordinator) cancelActiveChats()` — cancelActiveChats 取消全部运行中会话（视图会话与后台会话）。
- `func (coordinator *closeCoordinator) completeClose()`

### startup_warning_test.go

- `func TestGUIStartupWarningsAreNonBlocking(t *testing.T)` — TestGUIStartupWarningsAreNonBlocking：账号档异常不能让旧会话“看起来打不开”。

### subagent_live_probe_test.go

- `func TestRealAPISubagentResumeLiveProbe(t *testing.T)`
- `func subagentLiveWaitActive(ctx context.Context, proc *forkLiveProc, sessionID string, deadline time.Time, forkDone <-chan error) (dto.SubagentRecoveryView, error)` — subagentLiveWaitActive 轮询 subagent.list，等待出现未终结的残留记录。
- `func subagentLiveWaitConverged(ctx context.Context, proc *forkLiveProc, sessionID string, budget time.Duration) (bool, error)` — subagentLiveWaitConverged 轮询直到表格里不再有残留单元。
- `func subagentLiveList(ctx context.Context, proc *forkLiveProc, sessionID string) ([]dto.SubagentRecoveryView, error)`
- `func subagentLiveRecover(ctx context.Context, proc *forkLiveProc, sessionID string) (dto.SubagentResumeReport, error)`
- `func subagentLiveRequestLogLines(path string) int` — subagentLiveRequestLogLines 返回请求日志行数（不解析正文，避免泄漏会话内容）。
- `func subagentLiveWriteReport(t *testing.T, repoRoot string, report map[string]any)`
- `func subagentLiveClearStaleLock(storeDir string)` — subagentLiveClearStaleLock 清理被硬中断进程遗留的数据根锁，等价于运维

### subagent_route_smoke_test.go

- `func TestHeadlessSubagentRouteSmoke(t *testing.T)`

### team_board_wiring_test.go

- `func TestEmbeddedTeamBoardWiring(t *testing.T)` — TestEmbeddedTeamBoardWiring：团队看板必须在嵌入前端里真的接起来（契约
- `func TestEmbeddedBoardArchiveVisibilityWiring(t *testing.T)` — TestEmbeddedBoardArchiveVisibilityWiring 是**存档可见面**的接线守卫（设计契约

### terminal_bridge.go

- `func (bridge *Bridge) TerminalOpen(options TerminalOpenOptions) (TerminalSession, error)` — TerminalOpen 打开一个新终端（下栏面板的「+」）并返回会话元数据。
- `func (bridge *Bridge) TerminalWrite(id, data string) error` — TerminalWrite 把用户输入写入终端；data 是 base64 编码的原始字节（与输出
- `func (bridge *Bridge) TerminalResize(id string, cols, rows int) error` — TerminalResize 按前端 fit 后的真实尺寸调整终端。
- `func (bridge *Bridge) TerminalClose(id string) error` — TerminalClose 结束并回收一个终端。
- `func (bridge *Bridge) TerminalList() []TerminalSession` — TerminalList 返回当前终端会话（前端重连/重绘时的权威来源）。
- `func (bridge *Bridge) terminalManager() *terminal.Manager` — terminalManager 惰性创建进程级终端管理器（首次使用时创建；事件经
- `func (bridge *Bridge) emitTerminalEvent(event terminal.Event)` — emitTerminalEvent 把终端事件投递给渲染层（未就绪时丢弃：终端是用户显式
- `func (bridge *Bridge) terminalDir() string` — terminalDir 给出新终端的工作目录：当前会话绑定的工作区根优先，未绑定时回退
- `func (bridge *Bridge) closeTerminals()` — closeTerminals 结束全部终端（宿主退出路径）。未创建过管理器时零开销。

### tool_full_chain_test.go

- `func (engine *guiChainEngine) ChatStream(ctx context.Context, input string, onChunk func(string)) (string, error)`
- `func (engine *guiChainEngine) History() []application.EngineMessage`
- `func (engine *guiChainEngine) ClearHistory()`
- `func (*guiChainEngine) ReplaceHistory(string, []application.EngineMessage) error`
- `func (engine *guiChainEngine) SessionID() string`
- `func (engine *guiChainEngine) StartSession() string`
- `func (engine *guiChainEngine) ActivateSession(sessionID string) error`
- `func (*guiChainEngine) SetSystemPrompt(string)`
- `func (*guiChainEngine) SetMaxLoops(int)`
- `func (*guiChainEngine) TraceText() string`
- `func (*guiChainEngine) TokenCount() string`
- `func (*guiChainEngine) AppendHistory(contract.EngineMessage)`
- `func (*guiChainEngine) SubAgentTree() []dto.SubAgentTreeNode`
- `func (*guiChainRuntime) Model() string`
- `func (*guiChainRuntime) Provider() string`
- `func (*guiChainRuntime) Accounts() []application.AccountInfo`
- `func (*guiChainRuntime) SelectAccount(string) bool`
- `func (*guiChainRuntime) VisibleTools(context.Context) []application.Tool`
- `func (*guiChainRuntime) ActivePlugin() string`
- `func (runtime *guiChainRuntime) FullAccess() bool`
- `func (runtime *guiChainRuntime) SetFullAccess(on bool)`
- `func (runtime *guiChainRuntime) SetFullAccessFor(sessionID string, on bool)`
- `func (*guiChainRuntime) SetRuntimeVisibilityProjection(assemble.RuntimeVisibilityProjection)`
- `func (*guiChainRuntime) SetParentEvidenceProjection(assemble.ParentEvidenceProjection)`
- `func (runtime *guiChainRuntime) PermissionProfile() string`
- `func (runtime *guiChainRuntime) SetAllowDesktopFor(sessionID string, allow bool)`
- `func (runtime *guiChainRuntime) SetAllowNetFor(sessionID string, allow bool)`
- `func (runtime *guiChainRuntime) SetPermissionProfileFor(sessionID, profile string) error`
- `func (*guiChainRuntime) DrainSubagentContexts() []string`
- `func (*guiChainRuntime) SetSubagentPolicy(dto.SubagentPolicy)`
- `func (*guiChainRuntime) SetSubagentPolicyFor(string, dto.SubagentPolicy)`
- `func (*guiChainRuntime) BindProjectRoot(string) error`
- `func (*guiChainRuntime) UnbindProjectRoot()`
- `func (*guiChainRuntime) BindProjectRootFor(string, string) error`
- `func (*guiChainRuntime) UnbindProjectRootFor(string)`
- `func (*guiChainRuntime) SetCurrentTaskBatch(string, string)`
- `func (*guiChainRuntime) TodoSnapshot() []dto.TodoItem`
- `func (*guiChainRuntime) SetTodoStatus(int, dto.TodoItemStatus) error`
- `func (*guiChainRuntime) TaskSnapshot() []dto.TaskRecord`
- `func (*guiChainRuntime) TaskSnapshotFor(string) []dto.TaskRecord`
- `func (*guiChainRuntime) ReleaseSessionAsync(string) int`
- `func (*guiChainRuntime) AsyncPendingFor(string) int`
- `func (*guiChainRuntime) AsyncRunsSnapshot() []dto.AsyncRunRecord`
- `func (*guiChainRuntime) AsyncRunEvents() <-chan struct`
- `func (*guiChainRuntime) TaskAdd(dto.TaskSpec) (dto.TaskRecord, bool, error)`
- `func (*guiChainRuntime) TaskAddFor(string, dto.TaskSpec) (dto.TaskRecord, bool, error)`
- `func (*guiChainRuntime) ResolveTaskByKey(string) (dto.TaskRecord, bool, error)`
- `func (*guiChainRuntime) ResolveTaskByKeyFor(string, string) (dto.TaskRecord, bool, error)`
- `func (*guiChainRuntime) TaskSetStatus(string, dto.TaskStatus, string) (dto.TaskRecord, error)`
- `func (*guiChainRuntime) TaskSetStatusFor(string, string, dto.TaskStatus, string) (dto.TaskRecord, error)`
- `func (*guiChainRuntime) TaskAttachParticipant(string, string) (dto.TaskRecord, error)`
- `func (*guiChainRuntime) TaskChangedChannel() <-chan dto.TaskRecord`
- `func (*guiChainRuntime) SubagentTreeEvents() <-chan struct`
- `func (*guiChainRuntime) TakeServedRoute(string) (dto.ServedRoute, bool)`
- `func (*guiChainRuntime) SwitchSessionTasks(string, []dto.TaskRecord)`
- `func (*guiChainRuntime) SetSessionWorkspace(string, string)`
- `func (*guiChainRuntime) ScheduledCommands() []assemble.ScheduledCommandInfo`
- `func (*guiChainRuntime) ScheduledTasksSnapshot() []assemble.ScheduledTaskStatus`
- `func (*guiChainRuntime) ScheduleTask(context.Context, assemble.ScheduledTaskSpec) (*assemble.ScheduledTaskStatus, error)`
- `func (*guiChainRuntime) UpdateScheduledTask(context.Context, string, assemble.ScheduledTaskSpec) (*assemble.ScheduledTaskStatus, error)`
- `func (*guiChainRuntime) CancelScheduledTask(string) error`
- `func (*guiChainRuntime) ClearSubagentTree() error`
- `func (*guiChainRuntime) RestoreSubagentAnchors(string) error`
- `func (*guiChainRuntime) ListSubagentRecovery(string) ([]dto.SubagentRecoveryView, error)`
- `func (*guiChainRuntime) ResumeInterruptedSubagents(context.Context, string) (dto.SubagentResumeReport, error)`
- `func (*guiChainRuntime) ResumeSubagent(context.Context, string, string) (dto.SubagentResumeResult, error)`
- `func (*guiChainRuntime) ForkSubagents(context.Context, string, []dto.SubagentForkSpec) (string, error)`
- `func (*guiChainRuntime) SetSubagentParentRepairer(func(string) error)`
- `func (*guiChainRuntime) SearchHistory(context.Context, string, int) (seelexctxsearch.Result, error)`
- `func (*guiChainPlugins) All() []application.PluginInfo`
- `func (*guiChainPlugins) Activate(context.Context, string) error`
- `func (*guiChainPlugins) Deactivate(context.Context) error`
- `func (*guiChainPlugins) Current() (application.PluginInfo, bool)`
- `func (*guiChainSkills) All() []application.SkillInfo`
- `func (*guiChainSkills) Get(string) (application.SkillInfo, bool)`
- `func (*guiChainSessions) SaveCurrent(string) error`
- `func (*guiChainSessions) Delete(string) error`
- `func (*guiChainSessions) List() []application.SessionInfo`
- `func (*guiChainSessions) LoadHistory(string) ([]application.EngineMessage, error)`
- `func (*guiChainSessions) LoadHistoryRange(string, int, int) ([]application.EngineMessage, int, error)`
- `func (*guiChainSessions) SetWorkspace(string)`
- `func (*guiChainSessions) Workspace() string`
- `func guiChainExternalPorts(runtime contract.RuntimePort) assembly.ExternalPorts` — guiChainExternalPorts 是 gui 测试包自己的端口表：生产装配表在 boot，而 boot
- `func newGUIChainApplication(t *testing.T) (*assembly.Service, Dependencies, application.ApprovalBroker)` — newGUIChainApplication 返回一条真实流水线、按同一份 owner 绑好的 GUI 依赖表
- `func TestGUIBackendPortRelaysToolCompletion(t *testing.T)`
- `func TestGUIBackendFullAccessReleasesPendingApproval(t *testing.T)`

## split 形态的装配面（GUI 作为驱动前端）

`gui/driver_deps.go` 是 **split 形态下 GUI 的唯一装配器**：

```go
deps, view := gui.DriverDependencies(gui.DriverPortSet{
    Catalog: ports.Catalog, Reads: ports.Reads, Lifecycle: ports.Lifecycle,
    Turns: ports.Turns, Answers: ports.Answers,
    Observations: ports.Observations, Residency: ports.Residency,
    Subagents: ports.Subagents, // execution.subagent_list → runtime.subagent_lists
}, gui.DriverOptions{DriverID: "seelex-gui", InitialSessionID: sessionID, Report: logLine})
```

`ports` 来自 `boot.DriverPortsFromClient(client)`（唯一折端口入口）。`gui` 不能 import
`boot`（boot 已经 import gui），所以参数是 `DriverPortSet`——`boot.DriverPorts` 里 GUI
用得上的端口最小镜像，装配处做字段搬运。

文件头那张表是**格 → 端口 → 板上 RPC → 状态**的对账依据，逐格说明三件事：

- **已接**：`ViewSnapshot`（session.snapshot 的有损投影）、`History`（session.history +
  驱动侧翻页窗口）、`SessionCatalog.ListSessions/SnapshotOf`、`SessionSubmit` /
  `Submission`（纯文本与 `/` `#` `$` 经 conversation.chat 到 Application；
  `SubmitToSessionWithImages` 经 `port.SessionSubmitter` 把已由 `media.attach`
  落盘的 ref 带进 `turn.on.attachments`，由目标 sessiond 解析并写入用户行。
  `turn.on` 仅在纯文本兼容装配中作为回退）、`Turn.CancelChat`（turn.off）、`Interaction`
  （interaction.answer）、`Resume`（session.resume）、`Meta` 的置顶位（session.pin）、
  `Observations`、`Residency`、`Draft`（session.create + session.resume）。观察者注册由
  装配器补 `observer_id/driver_id`；视图会话切换时先 `observer.unregister` 再注册新
  `filter`，否则同一连接的第二观察者会被 hubclient 拒绝，界面退化成只读一次快照。
  `replay` 帧里的条目与实时帧共用同一份 push 投影（`board_event` 保持 `board.event`，
  不把 `@board` 保留流当会话键）；旧流关闭后的 `ReplaySince` 不再尝试注册，避免与下一条
  主订阅争抢同一连接的唯一观察者槽位；
- **部分接**：`Turn` 的另外四格是本进程语义（split 下没有本进程回合），`Meta` 的别名/
  排序位没有线上方法；`SessionCatalog` 的 `GetSessionTranscript` / `SessionInputIndex` /
  `WaitCatalogRefresh` 明说未接线；
- **已接（快照本地面）**：`Completion` 使用
  `session.snapshot.runtime.input_suggestions` 的权威候选目录，在驱动内复用
  `application/input` 的前缀过滤与排序；没有新增补全 RPC；
- **已接（代理树读面）**：`Subagents`（`port.Subagents.SubagentList`，
  `execution.subagent_list`）由 `ViewSnapshot` 按当前会话递归读取（最多 3 层、
  visited 去重），折成 `runtime.subagent_lists` 的每会话回执集合；单层读失败只
  `report` 一行并保留已有部分，不让快照整体失败。前端 `agent-tree-source.js`
  是唯一消费点，`runtime.subagent_tree` 在 GUI 侧已退役。`Dependencies.Subagents`
  （`port.SubagentInspector` 的 Detail/ClearTree）是另一个概念，仍是 unwired 兜底；
- **未接**（`gui/driver_stubs.go`）：账号/旋钮/目标/角色设定/Prompts/Perf/消息编辑/
  队列/统一会话/历史检索/引用/工作区/定时任务/工作项/子代理详情/角色会话/工具台账/
  SSH/分叉/删除/归档的剩余语义——桩方法返回 `*gui.UnwiredError`，文案点名缺哪个端口、对应
  板上哪条 RPC（或"板上没有这条 RPC"）。**没有 error 通道**的六个读法只能回零值，由
  `noteUnwiredOnce` 各打一行原因，不静默。

`gui.DriverView` 是驱动侧的视图状态（当前视图会话 + 已翻出的旧页）：视图会话与翻页窗口
都是前端本地状态（`driver/port/local.go` 的判定），split 形态下只能由驱动自己记。

`session.snapshot` 的持久行负责稳定身份、`row_seq` 与翻页顺序，sessiond 的富
`view.conversation` 负责工具卡片、思考内容与模型归属。两者合并时以持久行顺序为骨架，
富行只能增强已落盘行，不能追加无持久事实的临时行；同一工具轮的 `assistant` 持久角色与
`tool` 富角色按工具载荷兼容对齐，`message-<seq>-<part>` 的持久分片 ID 也可回到
`message-<seq>` 的逻辑身份，但仅限角色或工具载荷同时相容的情况。工具调用与结果因此
在冷恢复、会话切换和权威快照刷新后仍保持同一张卡片，不会退化成裸工具输出正文。

判据：`gui/driver_deps_test.go`（假端口的进程内用例，逐格断言"说出了缺什么"，并钉住
新会话 create→resume→Submit 的视图连续性、多轮工具行在 ID 漂移下仍保持顺序与工具载荷）、
`gui/driver_snapshot_concurrency_test.go`（锁不跨 Attach、并发/切换/书签冲突语义、
普通空草稿不触发唤醒读面、workspace 绑定草稿首次提交前读项目目录、旧初始草稿宿主
回收、附加读面并行/缓存/失败语义）
与 `gui/driver_deps_live_test.go`（真 hub +
真 sessiond + 真驱动连接：列得出会话、读得到快照、observer 注册到 `synced`、发一句话
真的落到 sessiond 且事件能回推、未接的格报错含端口与 RPC）。hubclient 的
`Unobserve → Observe(new filter)` 由 `boot/hubclient_observe_filter_test.go` 钉住。

## Agent 工作台（dots 形态）的界面归属

`workspaceMode = "dots"` 时左右栏与聊天（agent）形态**结构性隔离**，不复用 workeragent 组件：

- 左栏（`#left-page-dots`）三段：**Dot 运维**（`renderDotOpsPanel`：身份包 / 自定义提示词 + 优化卡 / 逐项目路由 / 渠道绑定 / 启停）→ **Dots 列表**（`renderDots`）→ **会话**（`renderDotWindowList`：私聊 / 项目群聊 / 传唤，点击切会话）。
- 右栏（`#dot-dock`，与 `#right-host` 并列）：**群聊 Todo**（`groupDispatchesByChat` 按 K 锚点会话的 kind 过滤 dispatch 账本）/ **Dot Todo**（全部派发单）/ **Worker 指针**（dispatch workers + `dot.session.list`，点击只重定向到对应 agent 会话）。`applyDotDock` 是唯一切换判据，dots 形态连 `#right-tabs` 一起隐藏。
- 干预主体有两个且都不在 GUI 里新造入口：用户经 agent 会话页（中断 / 继续输入），Dot 经 `dot_dispatch_workers` / `dot_cancel_dispatch` / `dot_resume_worker` 工具面。

验证：`node --test gui/frontend/dist/dot-ops-and-dock.test.mjs`；`go test ./gui/ -run TestEmbeddedDotPanelWiring`。
