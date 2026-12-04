# 2026-12-04 GUI 全链路性能诊断与专项优化（诊断 + 设计）

状态：**诊断完成、第一轮实施完成、验收数据见 [`report.md`](report.md)**。本文件是执行清单：
每条缺陷都带"能证明它的红测或计数读数"，每个里程碑都带验收门。

配套：

- 真实浏览器渲染台架：`gui/frontend/bench/`（`run-bench.mjs` 分位计时 + `profile.mjs` CPU 采样）
- 原始数据：`gui/frontend/bench/results/*.json`（优化前后各若干轮，机器可处理）
- 历史 sessiond 装配读数：`dist/seelex-gui-dev/.seelex/logs/sessiond-launch-*.log`（13 段探针，2528 次启动）

---

## 0 工程纪律

1. **先量后改**：任何"慢"的结论必须有可复现读数（分位计时或确定性计数），不接受"看代码觉得慢"。
   本轮所有改动都有修改前数据：`results/before-*.json` 是改动前那一版工作树跑出来的。
2. **测生产模块**：台架加载真实 `index.html` DOM、真实 `styles.css` 与生产模块（`createChatView` /
   `createConversationView` / `renderConversationModel`），只把后端换成合成快照；不复制实现去测副本。
3. **单一实现**：抽出模块的地方同时删掉旧实现（`app.js` 的 `fileBase64` 循环、`resizePrompt` 的
   两段式量高），并用源码断言钉住"第二份实现不得复活"。
4. **不改超时掩盖慢**：`CallTimeout` 的调整只发生在"预算短于被调用方的合法唤醒窗口"这一格，
   且必须能指出被误分类的那一类失败；不许把 15s 直接改成 60s 了事（见报告 §未达标项）。
5. **不改测试迁就实现**：两处源码断言（`aria-busy` 写法、`embedBuffer.setStreaming` 调用形态）
   改成等价的行为/结构断言时，同时在用例里写明"改的是什么、为什么不算放宽"。
6. **保留用户未提交改动**：只动与本专项相关的文件，不 `git checkout`/`reset` 任何他人改动。
7. **不删诊断能力**：`conversationRenderProbe` / `renderStats` / `messageRenderCacheStats` /
   `lastMainThreadBlockMs` 全部保留（探针从"每帧"改成"结构变化 + 每 250ms"）。

---

## 1 灵感 + 模型

### 1.1 外部灵感

| 来源 | 抄哪一条 |
|---|---|
| Codex / VS Code 的 append-only 渲染 | 流式期间**只碰变化的那一行**，已完成行保持稳定，不做整页重建 |
| React 的 fiber 时间切片（理念） | 诊断探针这类"可选工作"必须可让路：它不能进每一帧的关键路径 |
| Chrome `longtask` / `performance.now()` 观测口径 | 帧耗时必须在**真浏览器**里量；假 DOM 的 `getBoundingClientRect` 是零成本的 |
| Web Worker + transferable ArrayBuffer | 大块二进制转换不上主线程，且不复制第二份内存 |
| LRU 缓存按**实体**而不是按**版本**做 key | 传"内容指纹"当 key，等于给每一帧的每个中间版本留一条记录，长会话必然互相淘汰 |

### 1.2 目标模型（愿景）

用户感知的每一格都有一条明确的预算，并且**都可以从读数上判死**：

| 用户动作 | 预算 | 本轮是否建立可复现测量 |
|---|---:|---|
| 输入框敲键 | ≤ 50ms（p99） | 是（台架 `keystroke`） |
| 流式帧渲染（单帧） | ≤ 50ms，且不随会话规模线性恶化 | 是（台架 `stream-40/140/420/1050/longctx`） |
| 图片粘贴 → 预览可见 | ≤ 200ms | 是（台架 `paste-preview`） |
| 图片粘贴 → 本地编码完成 | 不阻塞主线程 | 是（台架 `paste-base64`，主线程占用为判据） |
| 权限切换 | ≤ 1s（p99） | 部分（驱动段分位在 Go 用例里；全链需真机） |
| 新建会话（sessiond 装配段） | ≤ 6s（p99） | 是（历史探针 2528 次启动的分位） |
| Session Attach | ≤ 1s | 部分（预算判定 + 失败语义；全链需真机） |
| Prompt Optimize | ≤ 1s（本地受理）；模型完成独立统计 | 部分（预算分类已修；模型延迟不可控） |

### 1.3 伪代码（关键分支，改后口径）

```text
conversation-view.render(model, options):
    mode = options.scrollMode
    before = scrollState()                    # 一次只读
    anchor = (mode in {preserve, anchor}) ? captureScrollAnchor() : null   # ← 贴尾时不抓
    ...reconcile(...)                         # 只碰变化的行
    structureChanged = repaintBoundary || appended>0 || replaced>0
    probeDue = options.probe != false && (structureChanged || settleBoundary
                                          || firstRender || now-lastProbe >= 250ms)
    if probeDue:
        rows = measureRows()                  # 全窗一次（rect + checkVisibility）
        wheel.refresh(rows)                   # 轮轴复用同一份测量，不再自己扫两遍
        publishProbe(rows)
    else if structureChanged:
        wheel.refresh()                        # 兜底：结构变了但探针被关掉
    saveSignatures(model)                     # 逐消息按对象身份记忆，不再每帧 normalize 全文

components.renderConversationModel(messages):
    for item in items:
        html = cachedMessageHTML(item.message, key, above, below, payloads)
        #  cache[key] = {fingerprint, html}   # key = 行身份（不是内容指纹）
        #  fingerprint 里的 contentFingerprint 按正文串身份记忆

app.fileBase64(file) -> composer-encoding.fileToBase64(file)
    worker 可用 → postMessage(buffer, [buffer]) → 回收 base64（主线程 ≈ 0）
    worker 不可用 → 每 32KB 让出一次事件循环

app.attachComposerImages(files):
    并发 3 路；每张完成后 **只追加自己那一枚 chip**（不重写整条 innerHTML）

app 图片点击（chip / 消息缩略图）:
    有本地 blob:/data: URL → openImageViewer(src)      # 不需要任何路径
    否则 → OpenComposerImage（宿主支持时；失败原话回报）

hubclient.policy(...)            → callWithTimeout(..., LifecycleWakeBudget)
hubclient.Attach(noWake=false)   → callWithTimeout(..., LifecycleWakeBudget)
hubclient.Attach(noWake=true)    → callWithTimeout(..., CallTimeout)   # 后台不挂 35s
hubclient.OptimizePrompt(...)    → callWithTimeout(..., ModelCallBudget)

client-state.mergeProcessContext():
    空目录 + 退化载荷（无 session.id 且无进程运行原件）→ 沿用上一次的目录
```

### 1.4 采用的设计模式

| 模式 | 解决什么 |
|---|---|
| 单一实现 + 薄包装（`composer-metrics.js` / `composer-encoding.js` / `image-viewer.js`） | 判据散在 `app.js` 各处必然漂移；抽出后既有 node 用例又能被台架直接测 |
| 预算化诊断（探针按 250ms 节流，结构变化立即） | 诊断不再是每帧固定成本，但读数仍然新鲜 |
| 缓存按实体 key + 值内指纹 | 容量上界 = 活着的行数，流式增长不产生垃圾条目 |
| 判据函数化（`catalogForRender` / `messageQueueSignature` / `messageSignature`） | 状态管理与 UI 解耦，可离线单测 |
| 有界并发 + 增量 DOM 追加 | 多图粘贴不再串行等待、不再反复重建已有 chip |

### 1.5 需要改动的文件（分层）

- 前端渲染：`gui/frontend/dist/{conversation-view.js, conversation-wheel.js, components.js, chat-view.js}`
- 前端输入：`gui/frontend/dist/{app.js, composer-metrics.js(新), file-reference.js}`
- 前端图片：`gui/frontend/dist/{app.js, composer-encoding.js(新), image-viewer.js(新)}`
- 前端状态：`gui/frontend/dist/client-state.js`
- 驱动/预算：`driver/hubclient/{client.go, read.go, p3.go, promptopt.go}`
- 台架：`gui/frontend/bench/{serve.mjs, cdp.mjs, bench.html, bench-page.mjs, run-bench.mjs, profile.mjs}`
- 用例：`composer-metrics.test.mjs`、`composer-encoding.test.mjs`、`image-viewer.test.mjs`（新）
  + `conversation-view.test.mjs`、`client-state.test.mjs`（改写/追加）
  + `driver/hubclient/wake_budget_units_test.go`（新）

---

## 2 调研依据与架构

### 2.1 现状包级结构（与本专项相关的边）

```mermaid
graph LR
  subgraph GUI["gui（Wails 宿主）"]
    APP["frontend/dist/app.js<br/>编排 / 桥面调用"]
    VIEW["conversation-view.js<br/>keyed 对账 + 探针"]
    CHAT["chat-view.js<br/>队列条 + 输入区锁"]
    COMP["components.js<br/>行渲染 + 行缓存"]
    CS["client-state.js<br/>Snapshot/Event reducer"]
  end
  subgraph DRV["driver"]
    HC["hubclient<br/>命令-回执 + 预算"]
    PORT["port<br/>窄端口"]
  end
  HUB["application/hub/server<br/>板：路由 + 唤醒"]
  SD["sessiond<br/>装配 + 会话宿主"]
  APP --> VIEW --> COMP
  APP --> CHAT --> VIEW
  APP --> CS
  APP --> PORT
  PORT -.结构满足.-> HC
  HC -- "policy.write / session.attach / media.* / prompt.optimize" --> HUB
  HUB -- "转发到 unit（必要时先唤醒）" --> SD
```

### 2.2 五条链路（计时起点/终点与阻塞点）

**① 流式帧（TTFT 之后每帧）**

```mermaid
sequenceDiagram
  participant B as hub/sessiond
  participant C as stream-cadence(50ms)
  participant A as app.renderIncremental
  participant M as renderConversationModel
  participant V as conversationView.render
  B->>C: message.delta（合批 40ms 上游）
  C->>A: push(frame) → 50ms 合并 latest-wins
  A->>M: 重建整页模型（**行缓存 key=行身份**）
  A->>V: keyed 对账（只碰变化行）
  V->>V: 结构变 → 量几何 + 轮轴 + 探针；否则按 250ms 节流
  A->>A: renderTrajectory（轨迹子页未激活时可延后）
```

**② 输入框击键**

```mermaid
sequenceDiagram
  participant U as 用户
  participant P as #prompt
  participant M as composer-metrics
  participant S as Suggestions(RPC)
  U->>P: input 事件
  P->>M: sync()（变短才重置；值不变不写；--composer-h 少写）
  P->>P: fileReferenceStripHTML（无 @ / 斜杠 / 点 → 直接返回）
  P->>S: 尾沿防抖 120ms + 请求序号取消
```

**③ 图片粘贴**

```mermaid
sequenceDiagram
  participant U as 用户
  participant A as app.attachComposerImages
  participant E as composer-encoding(Worker)
  participant B as Bridge.AttachComposerImage
  U->>A: paste（clipboard file）
  A->>E: fileToBase64（transfer ArrayBuffer）
  E-->>A: base64（主线程不阻塞）
  A->>B: AttachComposerImage
  B-->>A: ref
  A->>A: 追加一枚 chip（objectURL 预览；**无磁盘路径参与**）
  U->>A: 点缩略图
  A->>A: openImageViewer(blob:)  ← 不再要求 MediaFilePath
```

**④ 权限切换**

```mermaid
sequenceDiagram
  participant U as 用户
  participant G as app.js（chip）
  participant BR as Bridge.SetPermissionProfile
  participant HC as hubclient.policy
  participant HUB as hub
  participant SD as sessiond
  U->>G: 点四模式之一
  G->>BR: invoke
  BR->>HC: SetPermissionProfileFor
  HC->>HUB: policy.write（**LifecycleWakeBudget**）
  HUB->>SD: 转发（必要时先唤醒，waitBind ≤ 20s）
  SD-->>HC: 生效模式
  HC-->>G: 回执（真正生效值）
  G->>G: 按回执重绘 chip → 再拉一次整份快照对齐
```

**⑤ Session Attach / 新建会话**

```mermaid
sequenceDiagram
  participant G as GUI
  participant BR as Bridge
  participant HC as hubclient.Attach
  participant HUB as hub
  participant SD as sessiond（可能休眠）
  G->>HC: Attach(noWake=false)
  HC->>HUB: session.attach（前台 → 唤醒预算）
  HUB->>SD: 拉起进程 + 装配（探针 13 段）+ host.register
  SD-->>HUB: attach 回执（基线 + 补读页）
  HUB-->>G: 合入
  Note over G,HUB: 失败时列表**不得**被空目录覆盖（catalogForRender）
```

### 2.3 判据发生点

| 判据 | 唯一实现 |
|---|---|
| 一帧要不要量几何 | `conversation-view.js` `PROBE_BUDGET_MS` + `structureChanged` |
| 某行要不要重渲染 | `components.js` `cachedMessageHTML`（key=行身份，值含指纹） |
| 队列条要不要重画 | `chat-view.js` `messageQueueSignature` |
| 输入框要不要写高度/变量 | `composer-metrics.js` `sync()` |
| 大图怎么转换 | `composer-encoding.js` `fileToBase64` |
| 图片能不能看 | `image-viewer.js` `openImageViewer`（只看可显示引用） |
| 空目录能不能覆盖列表 | `client-state.js` `catalogForRender` |
| 等多久才算失败 | `hubclient` 三个预算常量（`CallTimeout` / `LifecycleWakeBudget` / `ModelCallBudget`） |

---

## 3 现状与缺陷

### 3.1 缺陷表（每条都带"证明它的读数"）

| # | 现象 | 根因（位置） | 证明（红测/读数） | 状态 |
|---|---|---|---|---|
| D1 | 流式期间每帧强制布局 4204 次（1050 行），帧 p50 62ms / max 94ms | `conversation-view.js` `render()` 每帧对全部行 `getBoundingClientRect` + `getComputedStyle` 出探针，再让轮轴自己扫两遍 | 台架 `before-*.json` `stream-1050`：`rectPerFrame.p50=4204`、`computedPerFrame.p50=1051` | 已修 |
| D2 | 贴尾场景下锚点扫描是纯浪费（要扫到第一条可见行 = 整个窗口） | `render()` 无条件 `captureScrollAnchor(container)` | 同 D1 的 rect 计数；修后 `rectPerFrame.p50=0`（稳态帧） | 已修 |
| D3 | 千行会话每帧有几百行 markdown 被重新渲染 | `components.js` 行缓存 key = **内容指纹**，流式一帧就多一条版本条目，600 条上限立刻互相淘汰 | `profile.mjs`（改前）：`isHorizontalRule 8.7%` + `renderInline 6.8%` + `escapeHtml 9.1%`；修后 `markdownRendersPerFrame=1` | 已修 |
| D4 | 百万字符级历史把帧耗时推到 112ms | 每帧对全部正文做 `normalizeText`（`conversation-view` 的签名集）与 `contentFingerprint`（O(总字符)） | 台架 `before-*.json` `stream-1050-longctx p50=112.3`；修后 10.7 | 已修 |
| D5 | 队列条每帧全量序列化 + `innerHTML` 比较 + 一次 `offsetHeight` 强制布局 | `chat-view.js` `renderMessageQueueHost` | 台架 `innerHTMLPerFrame`；修后按签名早退 | 已修 |
| D6 | 每帧重复写 `aria-busy` / `data-stream-phase` | `render()` 无条件 `setAttribute` / `dataset` 赋值 | 源码断言（`conversation-view.test.mjs`）钉住"值变了才写" | 已修 |
| D7 | 击键时 `resizePrompt` 写-读-写-读，且每键重写 `--composer-h` | `app.js` `resizePrompt` + `syncComposerMetrics` | 台架 `keystroke`：`setPropertyPerKeystroke.p50=1`；用例 `composer-metrics.test.mjs` | 已修 |
| D8 | 每键都对整段草稿跑引用正则，并重写 chip 条 innerHTML | `file-reference.js` `fileReferenceTokens` / `app.js` `renderComposerFileRefs` | 早筛（无 `@`/`/`/`.` 直接返回）+ 产出相同不写 DOM | 已修 |
| D9 | 前缀建议 RPC 每键一次、全部在飞 | `app.js` `updateInlineSuggestions` | 尾沿防抖 120ms + 序号取消（`INLINE_SUGGEST_DEBOUNCE_MS`） | 已修 |
| D10 | 8.5MB 图粘贴使主线程阻塞 341–570ms | `app.js` `fileBase64`（32KB `String.fromCharCode(...)` + `btoa`） | 台架 `paste-base64`（同一次运行内对照）：legacy 341–570ms → 模块 0.1ms | 已修 |
| D11 | 多图串行上传、每张完成都重写整条 chip 条 | `app.js` `attachComposerImages` | 有界并发 3 + `appendComposerAttachmentChip` | 已修 |
| D12 | **粘贴的图点不开**（"打开图片失败：…MediaFilePath 未接线"） | `app.js` 两处图片点击只走 `OpenComposerImage`，而该路径要求主机绝对路径，split 形态刻意不下发 | `image-viewer.test.mjs`（消息图走 data URL、chip 走 blob URL） | 已修 |
| D13 | 权限切换在 **15s** 处失败 | `hubclient.policy()` 用缺省 `CallTimeout` 等一个"板子正在唤醒 sessiond"的调用（板侧 waitBind 20s） | `wake_budget_units_test.go`：回执延到 300ms（缺省预算 100ms）时，改前必失败、改后成功；现场日志 `sessiond-launch-*.log` 有"收到无法关联的回执帧"（客户端已放弃、板子才回） | 已修（预算分类） |
| D14 | Session Attach 超时 15s，随后会话列表先消失再恢复 | 同 D13（前台 attach 走缺省预算）；列表侧缺少"空目录不得覆盖非空目录"的判据 | `wake_budget_units_test.go` 两个 Attach 用例；`client-state.test.mjs` 三条 `catalogForRender` 用例 | 部分修（触发源 + 防线；真机复现未采集） |
| D15 | Prompt Optimize 报"等回执超时（15s）" | `hubclient.OptimizePrompt` 用缺省预算等一次**模型改写** | `wake_budget_units_test.go` `TestPromptOptimizeUsesModelCallBudget` | 已修（预算分类） |
| D16 | 新建会话偶发 3–11s（任务书里的 5540ms 是尾部，不是中位） | sessiond 装配（插件扫描 19/2528 次 > 500ms；一次 3524ms）+ 进程启动 | 历史探针 2528 次：`total` p50=311 p95=782 p99=1911 max=11111；`plugins` p50=9 p95=28 p99=135 max=3524 | **未修**（见报告 §未达标项） |

### 3.2 缺陷与用例的对应

- D1/D2/D4/D5/D6：`gui/frontend/bench`（真浏览器读数）+ `conversation-view.test.mjs` 的源码/行为断言
- D3：`components.js` 的 `messageRenderCacheStats()` 读数（台架 `markdownRendersPerFrame`）+ 既有 `components.test.mjs`
- D7：`composer-metrics.test.mjs`（5 条）
- D8/D9：`file-reference.test.mjs` / `composer-input.test.mjs`（既有）+ `app.js` 源码断言
- D10/D11：`composer-encoding.test.mjs`（5 条）+ 台架 `paste-base64`
- D12：`image-viewer.test.mjs`（5 条）
- D13/D14/D15：`driver/hubclient/wake_budget_units_test.go`（5 条，含 1000 次分位计时）
- D14 列表侧：`client-state.test.mjs`（3 条 `catalogForRender`）
- D16：历史探针分位（无新用例；它已是常开探针，读数即证据）

---

## 4 里程碑与测试

| 里程碑 | 内容 | 验收门（不通过不进下一步） |
|---|---|---|
| M0 台架 | 真浏览器台架 + CPU profile 脚本 + JSON 落盘 | `--quick` 跑通并产出 JSON；数字与任务书量级一致（140 行 ≈ 17ms 档） |
| M1 渲染 | D1/D2/D3/D4/D5/D6 | `stream-1050` p50 ≤ 20ms、`rectPerFrame.p50=0`、`markdownRendersPerFrame≈1`；`node --test` 全绿 |
| M2 输入 | D7/D8/D9 | `keystroke` p99 ≤ 10ms、`cssVar` 每键 0；`composer-metrics.test.mjs` 绿 |
| M3 图片 | D10/D11/D12 | `paste-base64` 主线程占用 ≤ 1ms（8.5MB）；`image-viewer.test.mjs` 绿 |
| M4 预算分类 | D13/D15（+D14 触发源） | `go test ./driver/hubclient/` 绿；1000 次驱动段 p99 < 1s |
| M5 列表韧性 | D14 防线 | `client-state.test.mjs` 的 `catalogForRender` 三条绿 |
| M6 装配（未做，下一步） | D16：先给 `InitApplication` 与 `Session.Resume` 加**二级探针**（现在这两段各是一整块黑盒），再按读数决定优化谁；`plugins` 段的 manifest 缓存是一处便宜收口，排在其后 | 验收门：新建会话型装配（无 resume）在"并发冷启动 + 扫描器在场"下 p99 ≤ 6s 且 max ≤ 6s；先有子分段读数，再谈优化 |

### 4.1 新增测试

- `composer-metrics.test.mjs`：值不变不写、变长只加一次读、变短必须先重置、180px 封顶、无 composer 不写变量。
- `composer-encoding.test.mjs`：与标准 base64 逐字相同、让步路径单次占用 < 总时长、空内容返回空串、无字节显式失败、`app.js` 不再有第二份循环。
- `image-viewer.test.mjs`：只吃可显示引用、Esc/遮罩关闭并归还焦点、空地址不弹壳、外部打开失败原话回报、`app.js` 两处点击都先走应用内查看。
- `wake_budget_units_test.go`：policy/前台 attach/prompt 走各自预算；后台 attach 保持缺省；1000 次分位计时。

### 4.2 旧测试翻新清单

| 文件 | 动作 | 说明 |
|---|---|---|
| `conversation-view.test.mjs` | 改 1 条 | "容器暴露 aria-busy" 原来断言字面表达式；改为断言"判据来自 `options.streaming`" + "写入前比对旧值"，并注明改写理由 |
| `client-state.test.mjs` | 追加 3 条 | `catalogForRender` 的三态判据 |
| 其余 149 个前端测试文件 | 保留 | 全绿（1390 条） |

---

## 5 验证与保障

### 5.1 静态门禁

```text
node --check gui/frontend/dist/app.js        # 以及其它被改的 .js
node --test gui/frontend/dist/*.test.mjs     # 1390 pass / 0 fail
go build ./...
go vet ./driver/hubclient/ ./gui/
go test ./driver/hubclient/ -count=1
```

### 5.2 性能（热路径基准 + 目标值）

| 场景 | 目标 | 实测（改后） |
|---|---|---|
| `stream-1050` 单帧 | p50 ≤ 20ms | 10.7–16.5ms（多轮） |
| `stream-1050-longctx` | p50 ≤ 20ms | 10.7–11.8ms |
| `stream-*` 稳态帧的强制布局 | 0 | 0 |
| 稳定流式帧的 markdown 重渲染 | ≈1 行/帧 | 1 行/帧（40/140/420/1050 全部为 1） |
| `keystroke` | p99 ≤ 10ms，`--composer-h` 每键 0 写 | p99 5.8–7.5ms，0 写 |
| 8.5MB 图 base64 主线程占用 | ≤ 1ms | 0.1ms |

### 5.3 并发与竞态面

- 前端：图片上传有界并发 3；`Suggestions` 尾沿防抖 + 序号取消；chip 追加只动末尾节点。
- 驱动：`callWithTimeout` 的 pending 表摘除顺序未改（先摘再走，避免回执投进无人收的 channel）。
- 未在 Windows 本地跑 `-race`（`CGO_ENABLED=0`），因此不对竞态做任何断言。

### 5.4 上游接入口（证明新能力被链路真正消费）

| 新能力 | 消费点 | 证明 |
|---|---|---|
| `composer-metrics.js` | `app.js` `resizePrompt` / `syncComposerMetrics` | 台架 `source: "composer-metrics.js"`；用例断言 import |
| `composer-encoding.js` | `app.js` `fileBase64` | 台架 `paste-base64 next` 有值；用例断言旧循环已删 |
| `image-viewer.js` | `app.js` 两处图片点击 | `image-viewer.test.mjs` 的接线断言 |
| `catalogForRender` | `client-state.js` `mergeProcessContext` | `catalogForRender` 用例 + 源码调用 |
| 唤醒/模型预算 | `policy()` / `Attach` / `OptimizePrompt` | `wake_budget_units_test.go` 三个预算用例 |

### 5.5 反孤立门禁

- 新增的三个前端模块都有生产调用点（见上表），没有"只在测试里出现"的导出。
- `messageSignature` / `messageQueueSignature` / `measureRows` / `wheelRowsFrom` 都有唯一调用点。
- 旧实现的删除有源码断言（`fileBase64` 循环、`resizePrompt` 的两段式量高）。

---

## 6 红测复跑

| 缺陷 | 复跑命令 | 期望 |
|---|---|---|
| D1/D2/D4 | `node gui/frontend/bench/run-bench.mjs --label now` | `stream-1050` 的 `rectPerFrame.p50 = 0`，p50 < 20ms |
| D3 | 同上 + 读 JSON 的 `markdownRendersPerFrame` | 每档都 = 1 |
| D5 | 同上，读 `innerHTMLPerFrame` | 稳态帧 ≤ 1（只有队列真的变了才写） |
| D7 | 同上，读 `keystroke` 行 | `rect`/`cssVar` 为 0，p99 ≤ 10ms |
| D10 | 同上，读 `paste-base64` | `next.mainThreadBlockMs` ≤ 1 |
| D12 | `node --test gui/frontend/dist/image-viewer.test.mjs` | 全绿 |
| D13/D14/D15 | `go test ./driver/hubclient/ -run 'TestPolicy|TestForeground|TestBackground|TestPromptOptimize' -v` | 全绿，且日志打印分位 |
| D14 列表 | `node --test gui/frontend/dist/client-state.test.mjs` | 全绿 |
| 全部 | `node --test gui/frontend/dist/*.test.mjs` | 1390 pass / 0 fail |

判定标准是"行为变正确 + 读数变好"，不是"断言被放宽"。
