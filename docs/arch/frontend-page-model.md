# 前端页面模型、子系统模型与工厂/兼容层

> 状态：2026-12-11 现状总结 + F1 实施口径。事实源：`gui/frontend/dist/*`、`docs/2026-12-11-right-pages-refactor/plan.md`、`docs/2026-12-11-main-agent-tree-and-region-pages/plan.md`。
> 本文回答三件事：① 当前页面模型；② 其它子系统的数据/状态模型；③ 为复用而做的工厂与兼容处理（F1–F4）。

## 1 页面模型（当前实现）

### 1.1 定义

一个页面 = `{ id, title, icon, shortcut?, mount }`；`mount(host, ports)` 返回 `{ update(model), destroy() }`。

- **注册表**：`right-pages.js` 的 `BUILTIN_PAGES` 是唯一清单（七页：status/workbench/files/git/subagent/settings/terminal，Ctrl+1…7）。
- **页面栈**：页签（×、拖拽排序、scrollIntoView）+ 页面体；全部关闭时显示起始引导（页面 + 本项目主会话入口）。
- **详情子页**：`openPage(id, { title, icon, mount })`，id 约定 `session:<id>` / `chat:<subID>` / `commit:<hash>` / `goal-detail` / `team:<kind>:<id>` / `role:<role>` / `node:<key>` / `skill:<plugin>/<skill>` / `web:<url>`；与内置页同一套页签/关闭/排序。
- **数据通道**：app.js 每次渲染 `rightPages.setModel({ snapshot })`，只有已挂载页面收到 `update(model)`；页面不订阅 `seelex:event`、不建第二份快照。
- **端口**：Bridge 唯一出口 `bridge-api.js`；跨页打开唯一口 `requestPage`；动效唯一实现 `animateSpring` / `prefersReducedMotion`。
- **让位**：`body.is-pane-wide` 类切换（设置页进入自动让位）；弹簧只动 opacity/transform。

### 1.2 页面生命周期

`openPage` → 建页签/页面体 → `mount` → 立即补一次当前 `model` → 激活；`closePage` → `handle.destroy()` → 摘除页签/页面体；`setModel` → 逐页 `handle.update`。

## 2 子系统模型

| 子系统 | 状态/事实归属 | 前端模型 | 主要端口/来源 |
|---|---|---|---|
| 会话/对话 | 后端 hub/sessiond | `snapshot.session/conversation/chat`；会话页（对话/轨迹分段） | `ConversationChat`、`Snapshot`、事件增量 |
| 输入队列 | 编辑队列=前端本地；就绪队列=服务端 append-only | `edit-queue.js` + `chat.input_queue_items` | `QueueCommit`、`SubmitToSessionWithReceipt` |
| 子代理/代理树 | 后端 hub/sessiond 投影 | `agent-tree.js`（`buildAgentTree`，project/mainagent/里程碑/subagent）+ `agent-tree-source.js` + 拓扑页 + 主区会话覆盖层 | `execution.subagent_list`、`work_table`、`SubagentSessionDetail` |
| 工作台 | 快照投影 | `page-workbench.js`（目标/任务/工具/团队/打点表） | `GoalPause/Continue`、`ToolRecordBoard`、`TeammateInspection` |
| 资源 | 工作区文件系统 | `page-files.js`（右侧导航 + 既有 `#code-split` 抽屉） | `WorkspaceTree/FileContent/WriteFile` |
| Git | 工作区 git | `page-git.js`（提交/工作区更改 + 提交详情子页） | `WorkspaceGitLog/Changes/CommitDetail/CommitFileContent` |
| 设置 | 后端配置 + 本地偏好 | `page-settings.js`（搬既有设置面） | 既有设置端口 + 本地 storage |
| 终端 | 后端 PTY | `page-terminal.js`（搬既有 `#terminal-panel`） | `TerminalOpen/Write/Resize/Close`、`seelex:terminal` |
| 技能/网页 | 插件目录 + 技能本地服务 | `page-skill.js`（SKILL.md）+ `page-web.js`（内置浏览器 iframe） | `ReadPluginDocument`、http(s) 页面 |
| 审批/交互 | 后端 interaction | 卡片内联 diff + 交互弹层（保留弹窗） | `interaction.*`、`WorkspaceDiff` |
| 快照/事件 | hub 事件流 | `client-state.js` reducer（gap/resync） | `seelex:event` |
| 状态 | 进程/会话读数 | `page-status.js`（指标/会话卡/上下文/账号） | `Snapshot`、`SnapshotOf`、`PerfStats`、`PromptLayers` |

## 3 工厂模式（F1 起）

### 3.1 目标

把“页面骨架/生命周期/接管既有节点/查看器/树投影”抽成可复用工厂，页面模块只写自己的内容；新页面不再各自复制 `destroyed` 标志、定时器清理、签名幂等写入。

### 3.2 工厂清单

| 工厂 | 解决什么 | 输入 | 输出 |
|---|---|---|---|
| `definePage`（page-factory.js） | 页面描述符校验/冻结/去重 | `{id,title,icon,shortcut?,mount}` | 冻结 descriptor |
| `createPageHandle` | 标准生命周期（destroyed、定时器/订阅回收、update 排队） | `{doc,host,onModel,onDestroy}` | `{update,destroy,destroyed()}` |
| `createAdoptedNodePage` | 把既有 DOM 节点整体搬进页面（设置/终端/详情弹窗模式） | `{sourceId,className,title,icon}` | `mount` 工厂（destroy 归还节点） |
| `createViewerPage` | 只读查看器（技能文档/网页） | `{title,icon,render}` | `mount` 工厂 |
| `createConversationSurface`（F2） | 主会话 / 侧会话 / 子代理会话三处同构对话面 | `{sessionRef,ports,mode}` | 对话面句柄 |
| `buildAgentTree`（`agent-tree.js`，F3） | 树投影（project/mainagent/里程碑/subagent） | snapshot 投影 + `agent-tree-source.js` | 树模型 + HTML |

### 3.3 不变量

- 工厂只做骨架，不持有业务判据；页面清单仍只在 `right-pages.js`。
- 工厂不得引入第二份快照/事件订阅；`update(model)` 仍是唯一数据推进。
- 接管型工厂必须保证节点身份不变（既有控制器/事件委托继续有效），destroy 归还原位。

## 4 兼容处理（F4 已归零）

### 4.1 台账（历史记录，全部已删除）

> 2026-12-11 F4：兼容层 `compat.js`（`legacyViewToPage`、旧视图 / 旧 storage 键 / 旧 modal id 词表、台账导出）**只有它自己的用例消费，运行时代码零 import**，因此连同 `compat.test.mjs` 整体删除。下表是历史台账，保留每条旧面的归零位置与命令，**不得据此恢复兼容层**；新增旧面适配前先证明运行时确有消费者。

| 旧面 | 新面 | 处理 | 删除里程碑 / 当前状态 |
|---|---|---|---|
| `dock-layout.js` 视图 `conversation/trajectory` | 会话页页内分段 | 模块已删除；`seelex.dock.v1` 不读取、不迁移 | 已删除（F4：`seelex.dock.v1` 在 `*.js` 零命中） |
| 旧视图 id `status/workbench/code/terminal` | 页面 id `status/workbench/files/terminal` | 映射表随 `compat.js` 删除；旧 id 不再解析，未知 id 回落 `status` | 已删除（F4） |
| `settings-modal` / `node-detail-modal` / `goal-detail-modal` / `team-page-modal` / `role-session-modal` | 页面/详情页源节点 | 已改名（`*-page`）；`legacy-*` 门禁钉住零引用 | 已删除 |
| `#right-tabs` 停靠页签 | 页面页签 | DOM 已删；`.right-tabs` 只是 dot-dock-tabs 的样式类，**保留** | 已删除（F4：`index.html`/`app.js`/`styles.css` 零命中，仅 `legacy` 门禁用例断言其不存在） |
| 旧 `pageIdForLegacyView` | `right-pages.js` 的 `BUILTIN_PAGES` + `resolvePage` | right-pages 不再导出；`compat.js` 亦已删除 | 已删除（F4） |
| 旧二级弹窗 `setModal` 路径 | 页面打开 | 已删 | 已删除 |

### 4.2 规则

- 兼容转发只允许一层，必须有删除里程碑与归零测试；不得在兼容层上加新能力。
- 旧 storage 键只读不写、不迁移；版本化键名（`seelex.*.vN`）避免猜。
- 删除前用零引用门禁用例钉住（index.html/app.js/styles.css/页面模块）。
- **兼容层不得复活**：旧视图 → 页面 id 的适配已无运行时面，新代码只认页面 id（未知 id 由 `resolvePage` 回落 `status`）。

### 4.3 归零命令（F4 复核）

```text
grep -rn "legacyViewToPage\|LEGACY_MODAL_IDS\|LEGACY_STORAGE_KEYS\|legacyCompatLedger" gui/frontend/dist --include=*.js --include=*.mjs
grep -rn "seelex.dock.v1" gui/frontend/dist --include=*.js
grep -rn 'id="right-tabs"' gui/frontend/dist
```

前两条零命中。第三条只在 `conversation-page.test.mjs` / `terminal-right-dock.test.mjs` 的 `assert.doesNotMatch` 正则字面量里出现（断言其**不存在**，不是使用），`index.html` / `app.js` / `styles.css` 零命中。

零运行时消费者由 `right-pages.test.mjs` 的「旧面归零」用例钉住（`compat.js` 必须 ENOENT 且 dist 下运行时代码不得再引用它）；旧 storage 键零读取由 `conversation-page.test.mjs` 的退役符号表钉住；旧 modal id / 旧停靠视图 id 由 `legacy-*-zero-reference.test.mjs` 钉住。

## 5 迁移路线

| 批次 | 内容 | 验收 |
|---|---|---|
| **F1** | `page-factory.js` + `compat.js`；迁移 terminal/settings 到 `createAdoptedNodePage`，skill/web 用 `createViewerPage`；删 `pageIdForLegacyView` 导出 | 工厂/兼容用例；全量绿；零引用 |
| **F2** | `createConversationSurface` 收口主会话/侧会话/子代理会话三处对话面；删 `#right-tabs` 残留 | 一致性用例（同一输入三处同构）；旧渲染零引用 |
| **F3** | `createAgentTree` 收口树模型（agent-tree.js 归入工厂） | 树/拓扑用例；单一实现 |
| **F4（2026-12-11 已完成）** | 兼容台账归零：删 `compat.js` / `compat.test.mjs`、旧 storage 读取、旧 id 残留与旧测试 | 台账每行有归零命令（§4.3）+ 零运行时消费者门禁 |

> 纪律：F1–F4 每批只做“可解释的一层”；不得为复用制造上帝工厂；工厂输入输出必须是页面/子系统真实需要的端口。

### 5.1 F2 到底是什么（会话面工厂）

**问题**：同一个“会话面”现在有三份实现路径——主会话页（app.js 的 `#conversation-shell` + 轨迹）、副页侧会话（`page-status.js` 的 `mountSessionDetail`）、子代理会话（`page-subagent.js` 的 `mountSubagentConversation`）。三者形状要求同构（气泡/工具行/时间/状态行/分页/输入区/项目 chip），但各自维护渲染与生命周期，容易漂移。

**F2 的产物**：`createConversationSurface({ doc, host, sessionRef, ports, mode })`：

- 输入：宿主、会话引用（主/副/子代理统一为 `sessionRef`）、端口（读历史/发消息）、模式（`chat` 只读/可输入）；
- 输出：`{ update(model), destroy(), setMode(mode) }`；
- 内部只用一个渲染模型（复用 `conversation-view.js` / `renderConversationModel`）、一个分页来源（`session.history`/`GetSessionTranscript` 既有端口）、一个输入提交口径（与 composer 相同的 submit plan）；
- 三个调用点变成同一工厂的三个 `sessionRef`，**不是**三份渲染代码。

**验收**：同一输入在三处渲染结果一致（一致性用例）；旧的两份 mount（`mountSessionDetail`/`mountSubagentConversation`）退化为工厂适配或删除。

### 5.2 F4 到底是什么（兼容台账归零）

**不是新功能**，是把 §4 台账里每一行“旧面→新面”的兼容路径**删干净**。2026-12-11 已完成，结果如下：

| 台账行 | F4 动作 | 结果 |
|---|---|---|
| 旧 storage `seelex.dock.v1` | 删读取代码与测试；确认零引用 | 已完成：`*.js` 零命中，`app.js` 不停靠 |
| 旧视图 id（status/workbench/code/terminal） | 确认无调用方后删映射 | 已完成：映射表随 `compat.js` 删除，只认页面 id |
| 旧弹窗 id（settings/node-detail/…） | 已改名；删旧 id 的残留引用与门禁白名单 | 已完成：`legacy-*` 门禁继续钉住 |
| `#right-tabs` 停靠页签 | 删 DOM/elements 注册；保留 `.right-tabs` 样式类（dot-dock-tabs 使用） | 已完成：`id="right-tabs"` 零命中 |
| 旧 `pageIdForLegacyView` | 调用方归零后删兼容层 | 已完成：`compat.js` + `compat.test.mjs` 已删除 |

**验收（已达成）**：台账每行都有归零命令（§4.3，grep 零命中）；`right-pages.test.mjs` 的「旧面归零」用例钉住“兼容层文件不存在 + 运行时代码零引用”；删除后没有留下任何“仍然必要的一层”——旧视图适配运行时零消费者，保留它只会成为下一轮开发的挂点。
