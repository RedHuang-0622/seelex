# 渲染性能台架（真实浏览器）

## 生态位

`gui/frontend/bench` 是 GUI 前端**渲染/输入/编码成本**的测量设施：用无头 Chrome（或 Edge）
加载**真实 `index.html` DOM + 真实 `styles.css` + 生产模块**，给一帧、一次击键、一次粘贴
计时，并把结果写成可机器处理的 JSON。

主要调用方：做前端性能改动的人（改前跑一次、改后跑一次），以及验收报告
[`docs/2026-12-04-gui-perf-e2e/report.md`](../../../docs/2026-12-04-gui-perf-e2e/report.md)。

## 职责与非职责

**做**

1. 在真浏览器里量：`getBoundingClientRect` 在假 DOM 里是零成本的，帧耗时只有在真实布局/
   样式/合成下才有意义；
2. 同时给出**确定性计数**（强制布局次数、每帧 markdown 渲染行数、`innerHTML` 写入次数、
   CSS 变量写入次数）与**分位时延**——前者是根因，后者是体验，缺一不可；
3. 支持 `--label` 归档（`results/<label>-<时间戳>.json`）与单帧 CPU 采样（`profile.mjs`）；
4. 保留"修改前对照"：`bench-page.mjs` 里的 `legacy*` 函数是**逐字复制**的旧实现，只在
   "模块还没抽出来"时作为对照，抽出后自动改测模块本体。

**不做**

- 不代表端到端 TTFT：没有 provider、没有 sessiond、没有 Wails 桥；
- 不测正确性（那是 `node --test` 的 `*.test.mjs` 的事）；
- 不引入任何运行时依赖（不用 puppeteer/jsdom）：CDP 客户端用 Node 24 自带的 `WebSocket` 手写。

## 文件

| 文件 | 职责 |
|---|---|
| `serve.mjs` | 静态服务（根 = `gui/frontend`，因此 `/dist/*.js` 的相对 import 与生产一致）；`no-store`，保证测的是当前工作树 |
| `cdp.mjs` | 最小 CDP 客户端：找浏览器 → 起独立 profile 的无头实例 → 连 `webSocketDebuggerUrl` → `send(method, params)` |
| `bench.html` | 台架页面（只引 `styles.css` 与 `bench-page.mjs`） |
| `bench-page.mjs` | 场景实现：把真实 `index.html` 的 DOM 搬进页面、`mountComposerTemplate`、装计数器、跑场景 |
| `run-bench.mjs` | 入口：起服务 → 起浏览器 → `bench.runAll(...)` → 打印摘要 + 落 JSON |
| `profile.mjs` | 入口：`Profiler.start/stop` 夹住"模型构建"循环，输出按**自身耗时**排序的函数表 |
| `results/` | 归档的原始数据（`before-*` = 改动前工作树，`after-*` = 改动后） |

## 场景

| 场景 | 量什么 | 关键读数 |
|---|---|---|
| `keystroke` | 输入框高度同步（生产 `composer-metrics`） | 每次击键的耗时、强制布局次数、`--composer-h` 写入次数 |
| `stream-<n>` | 一次 delta 的整帧渲染（`chatView.renderConversation`） | 帧耗时 p50/p90/p95/p99/max、每帧 rect/style/innerHTML 次数、**每帧 markdown 渲染行数** |
| `stream-<n>-longctx` | 同上，历史总量到百万字符级 | 同上（验证"不随字符量线性恶化"） |
| `stream-breakdown` | 把一帧拆成"模型构建 / 视图对账"两段计时 | 回答"这 20ms 花在哪一段" |
| `paste-preview` | File → objectURL → `<img>` 解码 → 首帧合成 | 本地预览可见时延（不含远端识别） |
| `paste-base64` | 旧实现 vs `composer-encoding.js` | 总耗时、**主线程占用**、base64 长度 |

## 用法

```text
node gui/frontend/bench/run-bench.mjs --label before     # 全量场景
node gui/frontend/bench/run-bench.mjs --quick            # 冒烟（少帧少规模）
node gui/frontend/bench/profile.mjs --count 1050 --frames 25 --top 14
```

浏览器查找顺序：`$SEELEX_BENCH_BROWSER` → `Program Files/Google/Chrome` →
`Program Files (x86)/Microsoft/Edge` → `Program Files/Microsoft/Edge`。
找不到时显式报错，不静默跳过。

## 并发与错误语义

- 每次运行使用**独立临时 profile**（`%TEMP%/seelex-bench-*`），退出后删除；不碰用户浏览器数据。
- 台架页面未就绪 / 场景抛错 / CDP 超时会以非零退出码失败，并打印浏览器 stderr 尾部。
- 结果文件只在成功时写；失败不写半份数据。

## Review 指南

1. **改了生产渲染代码就要重跑**：`results/` 里的 `after-*` 是当轮代码的证据，代码一变它就过期。
2. 看结论先看**确定性计数**：同一台机器重复测同一份代码，时延波动可达 ±45%（报告 §0 有实测），
   计数不会波动。
3. 新增场景时不要复制生产实现：能 import 就 import；必须复制时在注释里写清"复制自哪个文件哪一段、
   什么时候必须删掉这份复制"。
4. `legacy*` 函数只用于"修改前对照"，**不得**被生产代码引用。

## 测试与验证

台架本身没有单测（它是测量设施，不是被测量对象）。它的正确性判据是：

```text
node gui/frontend/bench/run-bench.mjs --quick     # 必须跑通并产出 JSON
```

并核对摘要里的量级与已知基线一致（例如 140 行会话的单帧在 10ms 量级，8MB 图的旧实现
主线程占用在数百毫秒量级）。量级不符先怀疑台架，不要直接怀疑生产代码。
