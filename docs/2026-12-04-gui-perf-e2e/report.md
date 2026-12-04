# 2026-12-04 GUI 全链路性能专项：验收报告

状态：**第一轮实施完成**。渲染 / 输入 / 图片三条链路达标并有真实浏览器读数；权限切换与
Session Attach 的**预算分类**已修并有驱动段分位；新建会话的**极端尾部**（1/2528）未达标，
如实列在 §6。

配套：[`plan.md`](plan.md)（诊断 + 设计 + 缺陷表）、`gui/frontend/bench/`（台架）、
`gui/frontend/bench/results/*.json`（原始数据）。

---

## 0 测量环境与口径

| 项 | 值 |
|---|---|
| 机器 | 本机 Windows（同一台机器上跑的前后两组） |
| 浏览器 | Chrome/158.0.8127.91（headless=new），Node v24.11.0 |
| 台架装配 | 真实 `index.html` DOM + 真实 `styles.css` + 生产模块（`createChatView` / `createConversationView` / `renderConversationModel`），后端换成合成快照 |
| 单帧计时 | `performance.now()` 夹住 `chatView.renderConversation(...)` 全过程（与生产调用序列一致） |
| 强制布局计数 | 台架给 `Element.prototype.getBoundingClientRect` / `getComputedStyle` / `innerHTML` 写入 / `CSSStyleDeclaration.setProperty` 装了只数不拦的计数器 |
| 噪声带 | **同一份未改动代码在同一台机器上重复测，波动可达 ±45%**（`paste-base64` 的 legacy 分支：377 / 497 / 588ms）。因此：① 结论优先看**确定性计数**（强制布局次数、每帧 markdown 渲染行数）；② 分位数字取多轮中位；③ 粘贴场景的对照放在**同一次运行内**（一次跑里同时测旧实现与新实现） |
| 不代表的东西 | 台架没有真实 provider、没有真实 sessiond、没有 Wails 桥往返。它证明"渲染/输入/编码这三段不再是瓶颈"，**不**证明端到端 TTFT |

复跑：

```text
node gui/frontend/bench/run-bench.mjs --label <tag>   # 全量
node gui/frontend/bench/profile.mjs --count 1050      # 单帧 CPU profile
node --test gui/frontend/dist/*.test.mjs              # 1390 pass / 0 fail
go test ./driver/hubclient/ -count=1
```

---

## 1 验收指标总表

| 指标 | 优化前（实测） | 优化后（实测） | P99 目标 | 结论 |
|---|---:|---:|---:|---|
| 权限切换（驱动 + wire 段，1000 次） | 15s 失败（缺省预算先到点） | p50 < 1µs / p95 0.52ms / p99 0.54ms / max 1.06ms，0 失败 | 1s | **驱动段达标**；全链需真机（§6） |
| TTFT（单帧渲染段，1050 行） | p50 62.5ms / max 121.5ms | p50 13.4ms / p95 28.8ms / max 67.3ms | 5s（端到端含 provider） | 渲染段达标；端到端未测（§6） |
| 新建会话（sessiond 装配段，2528 次历史探针） | p50 311ms / p95 782ms / p99 1911ms / **max 11111ms** | 未改动 | 6s | p99 达标，**max 未达标**（1/2528） |
| 输入框响应（击键，含高度同步与 CSS 变量） | p50 0.4ms / p99 7.2–13.6ms，每键 1 次 CSS 变量写 | p50 0.3ms / p99 7.5ms，每键 **0** 次写 | 50ms | 达标 |
| 图片粘贴预览（本地可见，1MB） | 23.9–35.7ms | 34.9ms | 200ms | 达标（前后同量级：这一段本来就不是瓶颈） |
| 图片粘贴编码（8.5MB，主线程占用） | 341–570ms | **0.0–0.1ms** | 不阻塞 | 达标（端到端 497→119ms） |
| Prompt Optimize | 15s 报"等回执超时" | 走模型预算（3min 外层），不再误判 | 本地 1s / 模型独立 | 分类已修；本地受理时延未单独埋点（§6） |
| Session Attach | 15s 超时 + 列表闪烁 | 前台走唤醒预算；空目录不再覆盖非空列表 | 1s | 触发源已修；1s 指标未测（§6） |

---

## 2 渲染链路（P0）

### 2.1 分位（每帧全链路：模型构建 + 对账 + 探针 + 轮轴 + 队列条）

| 会话规模 | 行数 / DOM 节点 | 优化前 p50 | 优化后 p50 | 优化后 p95 | 优化后 max |
|---|---:|---:|---:|---:|---:|
| 40 消息 | 41 / 1269 | 4.1ms | 2.6ms | 6.1ms | 8.1ms |
| 140 消息 | 141 / 2219 | 6.8ms | 3.5ms | 6.3ms | 13.9ms |
| 420 消息 | 421 / 4879 | 17.1ms | 7.7ms | 16.8ms | 36.3ms |
| 1050 消息 | 1051 / 10864 | **62.5ms** | **13.4ms** | 28.8ms | 67.3ms |
| 1050 消息 + 百万字符 | 1051 / 10864 | **112.3ms** | **12.7ms** | 36.2ms | 36.2ms |

50ms 更新节拍下：优化前 1050 行会话**永远跟不上**（单帧 62–112ms），优化后稳态帧 12–16ms，
留出 3 倍余量；探针帧（每 250ms 一次，含整窗几何测量）会把 `max` 抬到 36–67ms。

### 2.2 确定性计数（不受机器噪声影响，也是根因证据）

| 读数（1050 行稳态流式帧） | 优化前 | 优化后 |
|---|---:|---:|
| `getBoundingClientRect` / 帧 | **4204** | **0** |
| `getComputedStyle` / 帧 | 1051 | 0（探针帧用 `checkVisibility`） |
| markdown 重新渲染 / 帧 | 数百行（缓存互相淘汰） | **1**（只有正在增长的那一行） |
| 行缓存条目数 | 600（上限，含同一行的多个版本） | = 行数（1050，一行一条） |

CPU profile（`profile.mjs`，1050 行 × 25 帧的模型构建段）：总耗时 **1010ms → 102ms**；
改前自身耗时前列是 `wheelSnippet` 10.4% / `contentFingerprint` 9.3% / `escapeHtml` 9.1% /
`isHorizontalRule` 8.7%（markdown 在重跑），改后剩 `messageHTMLFingerprint` 15.6% +
`cachedMessageHTML` 11.6%（纯查表）。

### 2.3 改了什么（每条对应 plan.md 的缺陷号）

1. **探针预算化**（D1）：`PROBE_BUDGET_MS = 250`，结构变化（新行/整行重建/换会话/收尾边界）立即量，纯正文增长按预算节流。
2. **锚点按需**（D2）：`scrollMode` 不是 `preserve`/`anchor` 时不抓（贴尾时它要扫整个窗口）。
3. **行缓存换 key**（D3）：`messageHTMLCache` 从"内容指纹 key"改成"行身份 key + 值内指纹"，容量上界 = 活着的行数。
4. **正文指纹记忆**（D4）：`contentFingerprint` 按正文串身份缓存；`messageSignature` 按消息对象 + 正文身份记忆。
5. **轮轴复用测量**（D1）：`wheel.refresh(rows)` 收下渲染侧已经量好的行几何（原来一次 refresh 自己扫两遍）。
6. **队列条签名早退**（D5）：`messageQueueSignature` 没变就不拼 HTML、不比 `innerHTML`、不读 `offsetHeight`。
7. **属性幂等写**（D6）：`aria-busy` / `data-stream-phase` 值不变不写。

`renderStats`（`last:p/r;total:…`）、`__SEELEX_CONVERSATION_PROBE__`、`data-conversation-probe`
全部保留，读数仍在（只是探针帧变少）。

---

## 3 输入框链路（P0）

| 读数（40 次输入） | 优化前 | 优化后 |
|---|---:|---:|
| p50 | 0.4ms | 0.3ms |
| p99 | 7.2–13.6ms | 7.5ms |
| `--composer-h` 写入 / 次击键 | **1** | **0**（值不变不写） |
| 强制布局 / 次击键 | 2 次读（写-读-写-读） | 变长 2 读；变短才多一次重置写 |

改了什么：`resizePrompt` / `syncComposerMetrics` 合成 `composer-metrics.js` 一份实现
（D7）；引用 chip 扫描加早筛 + 产出相同不写 DOM（D8）；前缀建议 RPC 加 120ms 尾沿防抖
与序号取消（D9）。

诚实边界：台架量的是 `composer-metrics.sync()` 这一段（生产代码本体），**不含**
`updateInlineSuggestions` 的 RPC（防抖后每键 0 次 RPC，但那是结构性改动，不是时延读数）。

---

## 4 图片链路（P0）

### 4.1 编码（同一次运行内对照，规避机器噪声）

| 图片 | 旧实现 总耗时 / 主线程阻塞 | 新实现 总耗时 / 主线程阻塞 |
|---|---:|---:|
| 113KB | 6.6ms / 5.9ms | 15.8ms / **0.1ms** |
| 1.1MB | 53.8ms / 45.8ms | 21.6ms / **0.1ms** |
| 2.2MB | 105.8ms / 100.3ms | 48.2ms / **0.7ms** |
| 8.5MB | 497.5ms / 456.3ms | **119.4ms / 0.0ms** |

小图（113KB）端到端反而略慢：Worker 的启动/往返有固定开销（~10ms 量级）。取舍是
**主线程不再被占**——113KB 也不再让输入框卡住，这正是 200ms 预算要保的东西。

### 4.2 粘贴 → 预览可见（本地段）

1MB 图：23.9–35.7ms → 34.9ms（**同量级**）。这一段从来不是瓶颈：预览只依赖
`URL.createObjectURL(File)` + `<img>` 解码，没有磁盘路径参与。把它测出来是为了给
"200ms 预算"一个真实基线，而不是假设它没问题。

### 4.3 功能修复：图片"点不开"

- **现象**：粘贴截图后点缩略图 → `打开图片失败：split 形态下这一格没有来源：媒体原图路径（MediaFilePath）｜port.ComposerMedia 未接线 —— 主机绝对路径不下发；请用 media.read 读回字节`。
- **根因**：两处图片点击（输入框 chip、对话区随行图）**只**走 `OpenComposerImage`，而该路径的实现要求主机绝对路径——split 形态刻意不下发，剪贴板截图更没有路径。
- **修法**：可查看性只依赖"渲染层手里有没有可显示的字节引用"。
  - 输入框 chip：粘贴那一刻创建的 `blob:` objectURL 直接交给应用内查看器；
  - 对话区随行图：`message-images.js` 已经用 `media.read` 注水成 `data:` URL，直接交给查看器；
  - "用系统默认查看器打开"降级为弹窗里的次要动作，宿主不支持时把原话回报（不假装成功）。
- **不做的**：没有把主机路径塞回渲染层，也没有为了预览强制同步写盘。
- 用例：`image-viewer.test.mjs`（5 条，含 app.js 两处接线断言）。

---

## 5 权限切换 / Attach / Prompt Optimize（P0/P1）

### 5.1 定位

现场症状是三者都在 **15s** 处失败。`CallTimeout` 的缺省值正好是 15s，而板侧
`waitBind`（唤醒 sessiond：进程启动 + 装配 + `host.register`）上限 20s——**预算短于被调用方
的合法唤醒窗口**，于是"正在唤醒"被记成"RPC 失败/回执超时"。

现场日志的直接证据（`dist/seelex-gui-dev/.seelex/logs/sessiond-launch-20261125.log`，以及
另外 5 个日期）：

```text
[sessiond] 收到无法关联的回执帧（id="h146"）：可能是它已经超时
[sessiond] 收到无法关联的回执帧（id="h147"）：可能是它已经超时
[sessiond] 收到无法关联的回执帧（id="h148"）：可能是它已经超时
```

客户端已经放弃（超时），板子后来才把回执送回来——这是**分类错误**，不是后端慢。

### 5.2 改了什么

| 方法 | 改前 | 改后 | 理由 |
|---|---|---|---|
| `policy.*`（权限切换） | 缺省 15s | `LifecycleWakeBudget` 35s | 落在会话宿主上，宿主不在时先唤醒 |
| `session.attach(noWake=false)` | 缺省 15s | `LifecycleWakeBudget` | 前台 attach 会真的唤醒 |
| `session.attach(noWake=true)` | 缺省 15s | **保持缺省** | 后台书签轮询不拉起宿主，不该挂 35s |
| `session.snapshot` | 缺省 15s | `LifecycleWakeBudget` | 同一类 unit 转发 |
| `prompt.optimize` | 缺省 15s | `ModelCallBudget` 3min | 实质是等一次模型改写；真实超时在宿主里 |

**这不是"把超时调大掩盖慢"**：唤醒本身仍受板侧 20s 上限约束，装配慢照旧慢；改动只保证
"正在唤醒"不被记成"RPC 挂了"。报告里也没有因此声称任何链路变快。

### 5.3 分位（1000 次权限切换，驱动 + wire 段）

```text
go test ./driver/hubclient/ -run TestPolicySwitchDriverLatencyPercentiles -v
policy.write 驱动段：n=1000 p50<1µs p95=516µs p99=540.5µs max=1.063ms 失败=0
```

**边界**：这一段只含"GUI 发出 `policy.write` → 收到回执"的编解码与等待，不含 sessiond
装配、落盘、快照发布与前端渲染——所以它**不能**被当作"权限切换 P99 ≤ 1s 已达标"的证据，
只能说"驱动这一段不会吃掉 1s 预算"。

### 5.4 Session Attach 的列表闪烁（P1）

- 触发源：与 5.1 同一条预算问题（前台 attach 在 15s 放弃）。
- 防线：`client-state.js` 新增 `catalogForRender` —— 空目录只有在载荷**权威**时才允许清空
  列表；"既没有会话身份、也没有任何进程运行原件"的退化载荷不得覆盖已加载目录。
  三条用例分别钉住：退化载荷沿用旧列表、权威载荷允许清空（删光了要消失）、非数组沿用旧值。
- **诚实标注**：这条防线是按任务书的不变式建立的（"只有获得明确删除事件或可信的完整快照时，
  才允许移除对应会话"），**没有**在本机复现出"列表消失"的现场，因此没有"改前失败 / 改后
  通过"的真实红测。触发源（15s 超时）已修，防线留作兜底。

---

## 6 未达标 / 未验证项（如实列，不美化）

| 项 | 状态 | 原因 | 下一步 |
|---|---|---|---|
| 新建会话 **max** 11.1s > 6s | **未达标** | 见下方「按段落拆解」：**不是 plugins 主导**（慢块里 plugins 只当第一 7/73 次）；新建会话型装配最慢的 5 次里 4 次是 `application`（`InitApplication`）占大头 | ① 给 `InitApplication` 与 `Session.Resume` 加二级探针（这两段目前各是一块黑盒）；② `plugins` 段的 manifest 缓存是**一处便宜可做**的收口（19/2528 次 >500ms、max 3524ms），但它治不到 55/73 次 resume 主导的慢块，只能排在做完 ① 之后 |
| 新建会话 p50/p95/p99 | 达标（311 / 782 / 1911ms） | — | 与任务书的 5540ms 不符：那一档是**尾部**（同批数据 max 11111ms），不是中位。以可复现证据为准 |
| 权限切换 **全链** P99 ≤ 1s | **未验证** | 需要真 GUI + 真 hub + 真 sessiond 多进程环境；本机无可用 accounts 配置与 provider，且不能动用户数据根 | 用 `--debug-endpoint` 起 scratch 数据根做 GUI E2E（口径见 `docs/2026-11-12-new-session-perf/record.md`），把 GUI→hub→sessiond→回执→渲染全链埋点 |
| TTFT **端到端** P99 ≤ 5s | **未验证** | 依赖真实 provider（历史实测 provider 首字 ~1.2s 占主导）；本轮只证明"渲染段不再是瓶颈" | 同上真机 E2E；渲染段已把每帧 62→13ms |
| Session Attach P99 ≤ 1s | **未验证** | 同权限切换 | 同上 |
| Prompt Optimize 本地受理 ≤ 1s | **未验证（缺埋点）** | 预算分类已修，但"UI 受理 → 请求发出 → 后端 accepted"没有独立埋点 | 加 `prompt.optimize` 三段 Span（受理 / accepted / 完成） |
| 列表消失的真机红测 | **未复现** | 现场未采集到清空前后的快照序列 | 在 GUI 加 `client-state` 目录变更日志（只记条数与 revision），下次现场即取证 |
| `-race` | **未执行** | Windows 本地 `CGO_ENABLED=0` | CI（Linux）跑 `-race -coverpkg=./...` |
| 会话规模对照（Zcode 对照组） | **未做** | 需要同设备同 provider 跑对照，且 Zcode 是外部产品 | 按任务书 §七 的场景表做 A/B，明确记录不可控变量 |
| `go test ./gui` 全量 | **本环境有 1 条既有失败** | `TestGUIDraftFirstTurnEventsArriveLive`：`并发快照轮询下宿主装配应为 1 次…实际 0 次`。**与本次改动无关**——把 `hubclient.Snapshot` 的预算改动临时回退后该用例仍然同样失败（0.03s 内 0 次装配，属环境缺件）；`go test ./gui -short` 全绿 | 在具备 sessiond 产物/配置的环境跑全量；该用例是 `*_live_test.go` 一族 |

---

## 6.1 新建会话 max 11.1s 的按段落拆解（回答"为什么没达标、该往哪看"）

口径：`sessiond` 装配探针（`[probe] stage=*`）覆盖本机 9 个日志、**2522 次启动**。
`total` 就是这些段落之和，所以任一段爆掉 total 必爆。

**全部启动的段分布**

| 段 | n | p50 | p95 | p99 | max | >1s | >3s |
|---|---:|---:|---:|---:|---:|---:|---:|
| total | 2528 | 311 | 782 | 1911 | **11111** | 73 | 11 |
| `application`（`InitApplication`） | 2528 | 37 | 251 | 432 | **6476** | 5 | 2 |
| `resume`（`Session.Resume.Resume`） | 1998 | 236 | 556 | 1142 | **3857** | 27 | 4 |
| `plugins` | 2528 | 9 | 28 | 135 | 3524 | 3 | 1 |
| `engine` | 2528 | 1 | 5 | 29 | 874 | 0 | 0 |
| `runtime` | 2528 | 15 | 37 | 82 | 465 | 0 | 0 |
| 其余 7 段 | — | ≤5 | ≤16 | ≤48 | ≤449 | 0 | 0 |

**73 次慢块（total > 1s）里"占比最大的那一段"是谁**

- `resume` **55 次**（75%）
- `application` 11 次
- `plugins` 7 次

**新建会话（无 `resume` 的 524 次，即草稿会话）单独看**

- p50 186ms / p95 476ms / p99 1459ms / **max 11111ms**；>1s 8 次（1.5%），>3s 3 次（0.57%）
- 最慢 5 次的逐段：

```text
total=11111  application=6476  plugins=3524  engine=874  runtime=163  （其余 ≤37）
total= 3720  application=2961  plugins= 658  scheduled=29 activate=21
total= 3184  plugins    =2437  application=447
total= 2569  application=2430
total= 1911  application=1069  plugins= 630
```

结论（三条，逐条对应你的问题）：

1. **为什么仍然没达标**：本轮**一行都没改 sessiond 装配**——`plan.md` 的 D16 就写着"未做"。
   渲染/输入/图片/回执预算是另一条链路，改它们不会让装配的尾部变短。
   另外 6s 预算只覆盖**装配段**：p99 = 1911ms 是达标的，不达标的是 **max**（1/524 ≈ 0.19%）。
2. **我上一轮把下一步指错了方向（但 plugins 那一段本身没错）**：我说"插件 manifest 缓存是下一步"，
   是拿 `plugins` 的 **max（3524ms）** 推的，没看"谁主导慢块"。按段落统计，plugins 只占慢块的 7/73、
   新建会话型最慢 5 次里只有 1 次由它当第一——所以**先做它治不到 55 次 resume 主导、
   以及 6476ms 的 application**。正确顺序是：先把 `application` / `resume` 拆开量，
   再决定动哪一段；`plugins` 的 manifest 缓存（p99 135ms / max 3524ms，19/2528 次 >500ms）
   是一处便宜收口，排在后面做即可，不是"不做"。
3. **当前埋点不够回答"application 里花在哪"**：`InitApplication` 与 `Session.Resume.Resume`
   在探针里各是**一整块黑盒**（一段 6476ms、一段 3857ms）。这两段必须再分 3–5 段
   （store 读 / 历史反序列化 / 上下文与工具投影重建 / 注册表与模板构建），先有子分段读数，
   才谈优化谁。这是下一步的第一件事。

补充一条环境证据：73 次慢块里 **40 次集中在 2026-11-10 一天**，7 次是当天第一次启动
（冷缓存）。这更像"整机 IO/CPU 被抢（Defender 全盘扫描、多个 sessiond 并行冷启动）"而不是
某段确定性变慢——所以即使按段落优化，验收也必须在"并发冷启动 + 扫描器在场"的条件下量，
否则读数只代表空载机器。

## 6.2 二级探针（已落地）：把黑盒拆开量

一级探针只能回答"哪一大段慢"。本轮加了第二级读数，**只报名字、不报耗时**——
计时与日志格式留在组合根（`boot/sessiondapp` 的 `stageSpans`），应用层不认识日志：

| 二级名字 | 位置 | 覆盖什么 |
|---|---|---|
| `coldload.read` | `application/session/history.resumeSessionCold` | 三次持久读（record / history / transcript） |
| `coldload.assemble` | 同上 | 历史装配（窗口裁剪、事件到消息的投影） |
| `coldload.restore` | 同上 | 装进引擎（尾部窗口 → 引擎历史） |
| `coldload.profile` | 同上 | 读该会话的权限模式（**又一次磁盘读**） |
| `coldload.locked` | 同上 | 视图锁内的激活 / 任务恢复 / 视图安装 |
| `coldload.publish` | 同上 | 发布首个快照/投影 |

**为什么装配段（`application.*`）这轮只做到一级**：两道门挡住了。

1. `application/assembly` 有行数预算（`application/testdata/application_budget.json`
   的 `assembly_production_line_limit = 6898`，**已顶格**）；往里塞 6 个 mark 会直接
   顶穿那道 ratchet。
2. `boot/sessiondapp/application.go` 与 `contract/ports.go` 此刻正被**别人未提交的
   插件刷新改动**占着——探针是纯观测面，不该逼这两处为它腾位置（探针最终走
   `application/session/history` 的包级 `SetStageProbe`，与同目录的 `probeOut`
   同一条纪律：进程启动时设一次，之后只读）。

所以装配段的三分（`application.ports` / `application.new` / `application.dream`）与
`assembly.New` 内部的六分，都排到"装配层腾出预算 + 那两处落地"之后（plan.md M6）。

跑法（`-v` 看毫秒；`SEELEX_PROBE_SEED_MESSAGES` 调历史规模）：

```text
go test ./boot/sessiondapp/ -run 'TestAssemblyProbeStaysPresent|TestColdLoadStageProbes' -v
SEELEX_PROBE_SEED_MESSAGES=1000 go test ./boot/sessiondapp/ -run TestColdLoadStageProbes -v
```

冷恢复按历史长度的实测（本机，临时数据根，seed = 事件行数）：

| seed | read | assemble | restore | profile | locked | publish | resume（一级） |
|---:|---:|---:|---:|---:|---:|---:|---:|
| 1 | 4 | 11 | 2 | 7 | 0 | 5 | 30 |
| 200 | 8 | 10 | 8 | 7 | 0 | 12 | 46 |
| 1000 | 29 | 23 | 34 | 9 | 0 | 14 | 111 |

三条结论（本节唯一属于推断的部分，其余都是读数）：

1. **`read` / `assemble` / `restore` 随历史线性增长**（1→1000 行各涨 5–17 倍），是
   "历史越长越慢"的真实来源；而 `profile`（5–9ms）与 `publish`（5–14ms）几乎是**固定成本**。
   3857ms 那种尾部要么是历史确实很长，要么是这三段撞上磁盘/扫描器——两者都能在下一
   现场用这组名字直接判死。
2. **`coldload.profile` 是一次可以从关键路径上摘掉的磁盘读**：会话权限模式在冷恢复里
   单独读一次设置 blob（5–9ms，与历史长度无关）。它属于"打开会话后才需要"的信息，
   完全可以先出内容、再补模式，或与 `read` 的几次读合并。
3. 装配侧空载实测 `stage=application` 5–6ms、`resume` 30–46ms——正常路径都不慢，
   6.5s / 3.8s 都是尾部；所以下一步不是"优化某个函数"，而是**让尾部可归因**
   （段内探针已在冷恢复落地，装配段等预算）。

---

## 7 本次交付清单

### 7.1 新增

| 路径 | 说明 |
|---|---|
| `gui/frontend/bench/serve.mjs` `cdp.mjs` `bench.html` `bench-page.mjs` `run-bench.mjs` `profile.mjs` | 真浏览器渲染台架（分位 + CPU profile，JSON 落盘） |
| `gui/frontend/dist/composer-metrics.js` + `.test.mjs` | 输入框高度与 `--composer-h` 的唯一实现（5 条用例） |
| `gui/frontend/dist/composer-encoding.js` + `.test.mjs` | base64 移出主线程（Worker + 让步回退，5 条用例） |
| `gui/frontend/dist/image-viewer.js` + `.test.mjs` | 应用内看图，不依赖主机路径（5 条用例） |
| `driver/hubclient/wake_budget_units_test.go` | 三个回执预算的判定 + 1000 次分位计时（5 条用例） |
| `docs/2026-12-04-gui-perf-e2e/{plan.md,report.md}` | 本专项的诊断/设计/验收 |

### 7.2 删除的重复实现（单一实现纪律）

| 旧位置 | 新唯一位置 |
|---|---|
| `app.js` `resizePrompt` / `syncComposerMetrics` 的两段式量高与无条件变量写 | `composer-metrics.js` `createComposerMetrics().sync()`（`app.js` 只剩薄包装） |
| `app.js` `fileBase64` 的 32KB `String.fromCharCode(...)` + `btoa` 循环 | `composer-encoding.js` `fileToBase64()`（源码断言钉住旧循环不得复活） |
| `conversation-view.js` 每帧自建 `existingKeys`（扫 DOM） | `renderedKeys`（对账表镜像） |
| `conversation-view.js` 每帧 `getComputedStyle` 判 painted | `rowPainted()`（`checkVisibility` 优先，唯一判据） |
| `conversation-wheel.js` `refresh()` 内部两次 `rowsFromDOM()` | `refresh(rows)` 复用渲染侧 `measureRows()` |
| `app.js` 两处图片点击各自 `OpenComposerImage` | `image-viewer.js` `openImageViewer()` 先行，系统查看器为次要动作 |

### 7.3 改动

`conversation-view.js`、`components.js`、`chat-view.js`、`conversation-wheel.js`、
`client-state.js`、`file-reference.js`、`app.js`、
`driver/hubclient/{client.go, read.go, p3.go, promptopt.go}`、
`conversation-view.test.mjs`（改 1 条）、`client-state.test.mjs`（追加 3 条）、
模块 README（`gui/frontend/README.md`、`driver/hubclient/README.md`）。

---

## 8 尚存技术债务与建议

1. **sessiond 装配尾部**（最大项，见 §6.1 的按段落拆解）：主导慢块的是 `resume`
   （55/73）与 `application`（新建会话型最慢 5 次里 4 次由它占大头，最坏 6476ms），
   不是 `plugins`（只占 7/73）。下一步顺序：
   ① 给 `InitApplication` 与 `Session.Resume.Resume` 加二级探针（store 读 / 反序列化 /
   上下文与工具投影重建 / 注册表与模板构建），先拿到子分段读数再决定优化谁；
   ② 再补 `plugins` 段的 manifest 缓存（`plugin.md` + `SKILL.md` 的 path/size/mtime 指纹，
   不匹配就回退全扫）——它便宜、但只占慢块 7/73，不是主战场。
   **Worktree 仍保持异步加载**，不回关键路径。
2. **`snapshot.changed` 频率**：历史记录指出每回合 1–5 次整份重拉；渲染段已经便宜了，
   但整份 RPC + 反序列化仍是可省的成本。建议按 revision 合并（流式期间降频）。
3. **轨迹视图与对话渲染解耦**：本轮未改 `renderIncremental` 里每帧 `renderTrajectory`；
   轨迹子页未激活时它可以延后到终态/结构变化。
4. **权利切换的真机 E2E**：这是唯一能给出"P99 ≤ 1s 达标/不达标"的测量；建议按
   `docs/2026-11-12-new-session-perf/record.md` 的 scratch 数据根做法搭起来，作为常设门禁。
5. **错误分类落地**：本轮把"预算误分类"这一类治了；建议在 GUI 侧把失败按任务书 §九 的
   词表（Frontend Blocking / Render Backlog / RPC Timeout / Provider Error / Session Startup /
   Session Attach / Media Error / Recognition Error / Permission Inconsistency / Callback Lost /
   Stale Response）挂到 `onError` 上，稳定可统计。
6. **远端图片识别异步化**：现状是"字节随后一次请求发给模型"，没有独立的识别任务与结果回填；
   任务书 §3.3 的异步识别流水线属于新能力，需要新契约（媒体识别任务 + 结果绑定 ref），
   不在本轮范围。
