# 工具轮（tool domain）无闪屏渲染：append-only + 就地打补丁

> 工作包：`docs/2026-12-18-tool-round-append-only/`
> 范围：**只**覆盖对话区「工具轮」= 连续工具调用合并出的 tool domain 组件。
> 不覆盖：轮级 error 聚合语义（最后一条工具失败 → 整个工具域变红）——本次**保持现状**。

## 0 工程纪律

- 契约先行：工具域的**渲染语义不变**（折叠摘要内容、成员行内容、窗口条文案一字不改），
  本次只改**这些语义落到 DOM 的方式**（整块替换 → 追加 + 就地打补丁）。
- 先红后绿：先写会失败的用例（观测「工具域节点在更新过程中被替换」），
  再改实现，再复跑。红灯证据见 §6。
- 单一实现：成员行的 HTML **只由 components.js 渲染一次**
  （`renderToolDomainParts` 是唯一入口，`renderToolDomainList` 与模型共用），
  视图层不复制任何工具行标记规则。
- 删除顺序：工具域整块替换路径**保留**为兜底（结构不匹配 / 旧 DOM 替身缺 API 时退回），
  但正常路径不再走它。
- 备份 / commit：本工作包**不 commit、不 push**（由根 Agent 收口）。
- 迁移与告警：纯前端渲染路径变更，无 JSON / 事件 / 持久化格式变更，无迁移义务。

## 1 灵感 + 模型

### 1.1 灵感来源

- React / Vue 的 **keyed reconciliation**（同 key 复用节点、不同 key 增删）：
  抄的是「**同身份元素不重建，只改它变了的部分**」这条。
- 终端 UI（asciinema/tmux）的**增量重绘**：抄的是「只有变化的那几行被重写」。
- 仓库内既有先例：`conversation-view.js` 的 `patchMessageBody`（消息体只换 body，
  外壳/按钮/焦点全留）、`embed-buffering.js`（帧级 adopt/mount 判据抽成纯函数可单测）。
  本次沿用同一条路数：**判据抽成纯函数，DOM 应用留在视图层**。

### 1.2 目标领域模型

工具轮（tool domain）是「一段连续工具调用」的**一个**渲染行：

```
工具域行 <details data-tool-domain="true" data-conversation-key="tools:<首个成员 key>">
├─ 折叠摘要 <summary>          ← 聚合计数文案 + 最新成员状态徽标 + 权限图标
└─ 抽屉 .tool-call-drawer
   ├─ 抽屉头                    ← 「本段 N 次工具调用」+ 轨迹按钮
   └─ .tool-domain-list         ← 可见窗口（滑动窗口，默认最近 20 条）
      ├─ .tool-domain-window-bar ← 「加载更早 N 次 / 全部」
      └─ 成员行 <details data-conversation-key="tool:<调用 id>"> × N
```

不变量：

- **I1 成员身份**：每个成员行有自己的稳定 key（`tool:<调用 id>`）；
  同 key = 同一事实 = 同一个 DOM 节点（不重建）。
- **I2 窗口滑动**：可见窗口永远是成员序列的**尾部**；扩容时更早的成员**插到前面**，
  缩容/新调用时最老的成员**移出**、最新的**追加到末尾**。
- **I3 折叠摘要语义**：摘要文案 = `formatToolDomainSummary(成员)`（聚合计数），
  状态徽标 / 图标 / `data-trajectory-key` = **最新成员**。这些语义由 components.js 决定，
  视图层只负责把新值**写到既有节点上**。
- **I4 轮级 error 聚合**：外层 `<details>` 的状态类来自**最新成员**
  （`components.js` 的 `pendingTools.at(-1)` 代表），CSS 后代选择器让整块变红。
  本次**不改这条判据**，只保证**就地打补丁后外层类与新渲染完全一致**
  （逐字复制新渲染的 class，不在视图层重算状态）。

### 1.3 可验收效果

1. 工具域更新时，域行 DOM 节点**身份不变**（`reconcile` 的 `replaced` 计数不增）。
2. 新增一条工具调用：成员行**只追加**到窗口末尾，既有成员节点身份不变。
3. 既有成员状态变化（running → success）：该成员行**就地打补丁**（摘要字段改写），
   域行与其余成员节点身份不变。
4. 窗口滑动 / 「加载更早 N 次 / 全部」：成员集合按 key 对账（末尾追加、开头插入、
   越界移除），顺序始终等于模型的可见窗口顺序。
5. `node --test gui/frontend/dist/*.test.mjs` 全绿；既有工具域/工具行断言不回归。

### 1.4 伪代码

```javascript
// components.js（唯一渲染实现）
function renderToolDomainParts(members, payloads, visibleLimit, domainKey) {
  const rows = visibleMembers(members, visibleLimit)      // 滑动窗口切法（唯一）
    .map(m => ({ key: m.key, html: renderToolCall(m, m.key, false, false, payloads) }));
  return { rows, listHTML: renderToolDomainListHTML(rows, hiddenCount, domainKey) };
}

// conversation-view.js（视图层：追加 + 就地打补丁）
// memberCache：成员 key → 已落到 DOM 的成员 HTML（会话级状态，换会话清空）。
// 内容没变就完全不碰成员节点——正在跑的流光动画因此不被打断。
function patchToolDomainRow(live, next, item, payloads, memberCache) {
  if (!isDomainRow(live) || !isDomainRow(next)) return false;      // 结构不符 → 兜底整块替换
  if (!Array.isArray(item?.domainRows)) return false;
  const liveList = live.querySelector(".tool-domain-list");
  const nextList = next.querySelector(".tool-domain-list");
  if (!liveList || !nextList) return false;

  const uiState = captureUIState(live);          // 展开态 / io 展开 / 焦点 / 滚动位置
  if (!patchToolDomainSummary(live, next)) return false;           // 折叠摘要（不换节点）
  copyMessageRowAttributes(live, next);          // 外壳属性逐字复制（class / data-* / aria-busy）
  patchToolDomainDrawerHead(live, next);         // 抽屉头「本段 N 次工具调用」
  patchToolDomainWindowBar(liveList, nextList);  // 窗口条：出现/消失/文案

  const nextKeys = new Set(item.domainRows.map(row => row.key));
  for (const node of memberNodes(liveList))       // 滑出窗口的成员：移除
    if (!nextKeys.has(node.dataset.conversationKey)) { node.remove(); memberCache.delete(key); }

  const desired = [];
  for (const row of item.domainRows) {            // 模型给出的可见窗口顺序
    const existing = memberByKey(liveList, row.key);
    if (!existing) {
      const created = elementFromHTML(row.html);  // 新成员：建节点（末尾追加 / 开头插入）
      memberCache.set(row.key, row.html);
      desired.push(created);
      continue;
    }
    if (memberCache.get(row.key) !== row.html) patchToolDomainMember(existing, row, memberCache);
    desired.push(existing);
  }
  // 顺序对齐：新成员追加到末尾（更早的成员插到前面），既有成员不被搬动
  let cursor = bar ? bar.nextElementSibling : liveList.firstElementChild;
  for (const node of desired) {
    if (node === cursor) { cursor = cursor.nextElementSibling; continue; }
    liveList.insertBefore(node, cursor);
  }

  restoreUIState(live, uiState, payloads);        // 展开态/焦点/滚动原样复原
  return true;
}
```

### 1.5 采用的设计模式

| 模式 | 解决什么 |
|---|---|
| keyed reconciliation（同 key 复用节点） | 工具域更新不再整块重建 → 消除闪屏 |
| 命令式局部 patch（逐字段比对后写） | 摘要/成员状态变化只写变了的字段，不重建子树 |
| 纯函数判据 + DOM 应用分离 | 判据（窗口切分、成员顺序）可离线单测；DOM 差异留在视图层 |
| 兜底降级（结构不符 → 整块替换） | 任何未预期结构都不会白屏，退回今天的稳定行为 |

### 1.6 需要改动的文件（分层清单）

| 层 | 文件 | 改动 |
|---|---|---|
| 渲染 | `gui/frontend/dist/components.js` | 新增 `renderToolDomainParts`（成员行 + 列表的唯一渲染入口）；`renderToolCall` 的域分支改吃预渲染 parts（避免成员渲染两遍）；模型为域行带上 `domainRows` |
| 视图 | `gui/frontend/dist/conversation-view.js` | 新增工具域就地补丁（`patchToolDomainRow` 等）；`reconcile` 增加域行分支（成功计入 `patched`，不再计入 `replaced`）；`expandToolDomain` 改走同一套成员对账 |
| 测试 | `gui/frontend/dist/conversation-tool-domain-append.test.mjs`（新） | 红灯用例 + 绿断言（节点身份、追加顺序、窗口滑动、展开） |
| 测试 | `gui/frontend/dist/conversation-row-state.test.mjs` | 域行「整行重建」断言改为「原地 patch」断言（本次改的就是这条机制） |
| 文档 | `gui/frontend/README.md` | 同步 components.js / conversation-view.js 的行为描述 |

不改：`styles.css`、`app.js`、`index.html`、`page-workbench.js`、`goal-board-view.js`、
`workbench-summary.js`、`docs/gui/CHANGELOG.md`、任何 Go 文件。

## 2 调研依据与架构

### 2.1 外部条款摘要

- FRONTEND-CONSTITUTION §1.4「动效只属于实际变化的最小区域」、§3.2「不每个 chunk 重建整条消息」：
  工具域更新属于「内容面状态变化」，必须落到最小区域，不得整块重建。
- FRONTEND-CONSTITUTION §2 动效白名单：状态变化只在 opacity / transform 上做动效；
  reduced-motion 下不得播。
- 仓库 AGENTS.md §8「同一件事不许有第二份实现」：成员行标记规则只在 components.js 一处。

### 2.2 包级架构（mermaid）

```mermaid
flowchart TB
  subgraph 渲染层
    C[components.js<br/>renderToolDomainParts 唯一渲染入口]
  end
  subgraph 视图层
    V[conversation-view.js<br/>reconcile + patchToolDomainRow]
    S[state/chat-view.js<br/>模型与快照]
  end
  C -->|model.items[].domainRows/html| S
  S -->|model| V
  V -->|追加成员 / 就地打补丁| D[(DOM)]
  V -.->|结构不符时兜底| R[整块 replaceWith]
  P[panel-signatures.js<br/>面板级幂等签名] -.->|会话级签名，不判行内结构| S
```

### 2.3 数据流 / 时序（mermaid）

```mermaid
sequenceDiagram
  participant M as 模型
  participant R as reconcile
  participant P as patchToolDomainRow
  participant D as DOM
  M->>R: item{key:"tools:tool:call-1", domainRows:[{key,html}...]}
  R->>R: htmlByKey 有旧值 → 需要更新
  R->>P: live(域行) + next(新渲染) + item.domainRows
  P->>D: 外层属性/摘要/抽屉头 逐字段比对后写
  P->>D: 新成员 → elementFromHTML + 插入（末尾追加 / 开头插入）
  P->>D: 旧成员 → 摘要与抽屉就地打补丁
  P->>D: 越界成员 → remove
  P->>D: restoreUIState（展开态 / 焦点 / 滚动）
  P-->>R: true → 计入 patched（不再计入 replaced）
```

判定发生点：**是否整块替换**在 `reconcile`（域行分支）；**成员增删改**在
`patchToolDomainRow`（key 对账）；**成员标记规则**在 components.js。

## 3 现状与缺陷

| 编号 | 现象 | 根因（文件:行） | 能证明它的红测 |
|---|---|---|---|
| D1 | 工具域更新时整块被重建（闪屏） | `conversation-view.js:1006-1021`：工具行无 `.message-body` → `canPatchMessageBody` 恒 false → `node.replaceWith(replacement)` | `conversation-tool-domain-append.test.mjs`「工具域更新不整块重建」 |
| D2 | 整块重建顺带把折叠摘要重画一次（running 流光从头播） | 同上 + `conversation-view.js:1047` `animateToolDomainUpdate`（translateY 10px 落位动画打在重建节点上） | 同上（断言域行节点身份不变） |
| D3 | 成员行没有任何复用通道：状态一变就重建，行身份/展开态只能靠 restore 复原 | `conversation-view.js:1013-1021`（replaceWith 分支无域内成员通道） | 同上（成员节点身份不变） |
| D4 | 「加载更早 / 全部」整块换掉 `.tool-domain-list` | `conversation-view.js:628-664` `expandToolDomain` → `currentList.replaceWith(replacementList)` | 同上（展开后成员顺序与既有成员身份） |

缺陷与用例对应：D1/D2/D3 → 用例 A/B/C；D4 → 用例 D。

## 4 里程碑与测试

| 里程碑 | 内容 | 验收门 | 结果 |
|---|---|---|---|
| M0 | 设计文档（本文件） | 章节齐全、缺陷表每条有红测名 | ✅ |
| M1 | 红测：域行节点身份 / 整块替换计数 / 成员顺序 | 用例必须**失败**（当前整块替换） | ✅ 4/4 红（§6.1） |
| M2 | components.js：`renderToolDomainParts` + 模型带 `domainRows` | 既有 components/consistency 断言仍绿 | ✅ |
| M3 | 视图：域行就地补丁 + 成员 key 对账 | M1 绿；既有 conversation-* 断言仍绿 | ✅ 4/4 绿（§6.2） |
| M4 | 「加载更早 / 全部」改走同一套对账 | 用例 D 绿 | ✅ |
| M5 | README 同步 + 全量前端测试 | `node --test gui/frontend/dist/*.test.mjs` 全绿 | ✅ 1821/1821 绿（§6.2） |

新增测试设置：

- 用例 A（红→绿）：域行节点身份在更新前后相同；`data-render-stats` 的 `r` 不增、`p` 增。
- 用例 B：新成员**追加**在末尾，既有成员节点身份不变，无重复行。
- 用例 C：成员状态变化 → 该成员就地打补丁（节点身份不变），域行身份不变。
- 用例 D：窗口滑动（越过 20 条）与「加载更早 / 全部」→ 成员集合/顺序正确，越界成员消失。
- 用例 E：折叠摘要仍是最新成员的语义（`data-trajectory-key` / `aria-busy` / 摘要文案），
  且**不引入第二份状态判据**（不新增状态词表）。

旧测试翻新清单：

- `conversation-row-state.test.mjs`：**改写**「域行也走整行重建」这一条断言 →
  改成「域行原地 patch（节点身份不变）」；其余条目保留（展开态复原、焦点复原、
  滑出窗口的成员不写展开态到邻行）。
- `conversation-view.test.mjs`：保留（源码形状断言不动）。
- `components.test.mjs` / `consistency.test.mjs`：保留（渲染语义不变）。

## 5 验证与保障

- lint / 结构门禁：`node --check`（改动文件）+ `node --test gui/frontend/dist/*.test.mjs`；
  `dist-module-reachability.test.mjs` 保证没有新孤儿模块（本次不新增模块）。
- 性能（热路径）：工具域成员行 HTML **每帧只渲染一遍**（`renderToolDomainParts` 是唯一渲染点，
  视图层不再二次渲染）；对账是 O(可见成员数) 的 key 比对，无 DOM 全树扫描。
  目标：域行更新的每帧成本 ≈ 一次字符串比较 + 少量字段写，不再是整棵子树重建。
- 锁竞争 / 并发一致性：纯前端单线程渲染路径，无共享可变状态跨线程；视图层的
  `domainMemberCache`（成员 key → 已应用的成员 HTML）是**每会话**状态，
  换会话时清空（与会话级 DOM 身份边界一致）；它只用于「成员内容是否真的变了」的
  判据，不参与任何状态词表。
- 数据竞争：`node --test` 无 `-race` 概念；仓库级 `go test -race` 不涉及本次（无 Go 改动）。
- 上游接入口（反孤立）：域行就地补丁被 `reconcile` 的域行分支调用（用例 A 证明），
  「加载更早 / 全部」被 `expandToolDomain` 调用（用例 D 证明），
  模型 `domainRows` 被 `renderConversationModel` 产出（components 用例证明）。
- 反孤立门禁：`renderToolDomainParts` 是域成员渲染的唯一入口
  （`renderToolDomainList` / 模型 / 视图都走它），不出现第二份成员标记规则。

## 6 红测复跑

红灯用例名与期望：

- `conversation-tool-domain-append.test.mjs` →
  「工具域更新不整块重建：域行节点身份保持且 replaced 计数不增」
  期望：**失败**（当前实现整块替换，节点身份变化、`replaced` 计数 +1）。
- 同文件「工具域新成员只追加到窗口末尾，既有成员身份不变」→ 期望：**失败**。
- 同文件「既有成员状态变化时就地打补丁，不重建成员节点」→ 期望：**失败**。
- 同文件「窗口滑动与加载更早/全部：成员集合按 key 对账」→ 期望：**失败**。

复跑命令：

```powershell
node --test gui/frontend/dist/conversation-tool-domain-append.test.mjs
node --test (Get-ChildItem gui/frontend/dist/*.test.mjs | ForEach-Object { $_.FullName })
```

### 6.1 红灯证据（实现前）

```text
$ node --test gui/frontend/dist/conversation-tool-domain-append.test.mjs
✖ 工具域更新不整块重建：域行节点身份保持且整块替换计数不增 (206.2661ms)
✖ 工具域新成员只追加到窗口末尾，既有成员身份不变 (297.2528ms)
✖ 既有成员状态变化时就地打补丁，不重建成员节点 (271.9307ms)
✖ 窗口滑动与加载更早/全部：成员集合按 key 对账 (576.5433ms)
ℹ tests 4
ℹ pass 0
ℹ fail 4
```

首个失败的断言（红灯的根因证据——旧实现整块重建，新的 `<details>` 取代旧节点）：

```text
AssertionError [ERR_ASSERTION]: 工具域更新必须就地打补丁：域行节点身份不变
+ actual - expected
+ <ref *6> FakeNode {
- <ref *7> FakeNode {
  _classes: [
    'tool-run',
+     'is-success',
-     'is-running',
    'tool-call-row',
    'tool-domain',
```

### 6.2 绿灯证据（实现后）

```text
$ node --test gui/frontend/dist/conversation-tool-domain-append.test.mjs
✔ 工具域更新不整块重建：域行节点身份保持且整块替换计数不增 (40.1884ms)
✔ 工具域新成员只追加到窗口末尾，既有成员身份不变 (14.5098ms)
✔ 既有成员状态变化时就地打补丁，不重建成员节点 (5.2233ms)
✔ 窗口滑动与加载更早/全部：成员集合按 key 对账 (111.5182ms)
ℹ tests 4
ℹ pass 4
ℹ fail 0
```

```text
$ node --test (Get-ChildItem gui/frontend/dist/*.test.mjs | ForEach-Object { $_.FullName })
ℹ tests 1821
ℹ pass 1821
ℹ fail 0
ℹ duration_ms 24452.7139
```

旧测试翻新：`conversation-row-state.test.mjs` 的「域行也走整行重建」断言改写为
「工具域行就地打补丁：域行节点身份不变」；改写后该文件随全量套件一起绿。

判定标准是**行为变正确**（域行节点身份不变、成员按 key 增删），不是把断言放宽。
