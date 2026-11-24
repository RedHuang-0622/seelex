# Harness 深化方案（2026-11-24）

> 状态：**方案，未实施，未改任何代码**
> 产出：4 份设计文档 + 1 份实现详细设计 + 1 个可离线打开的预览页
> 全部结论基于当前工作树的实码与实测，每条都带 `文件:行号` 或可复现命令

打开预览：**`docs/2026-11-24-harness-deepening/preview.html`**（双击即可，无外部依赖）

---

## 一条主线，五个落点

这五份不是五个独立提案。它们指向同一件事：

> **把「每一次请求都要付的成本」和「只该付一次的成本」分开。**

| 文档 | 主题 | 在这条主线上的位置 |
|---|---|---|
| [`01-context-hygiene.md`](01-context-hygiene.md) | 不让模型降智 | 每轮 context 里**不该有**的噪音 |
| [`02-cache-hit.md`](02-cache-hit.md) | 缓存命中 | 每轮都**重新付一次**的前缀成本 |
| [`03-motion-language.md`](03-motion-language.md) | 动画语言 | 界面用**两套物理**描述同一件事 |
| [`04-docs-governance.md`](04-docs-governance.md) | 文档治理 | 知识每天**重新找一次**的成本 |
| [`05-dream-design.md`](05-dream-design.md) | Dream 离线巩固 | 知识每轮**重新学一次**的成本 → 一次性沉淀 |

读完 01 会觉得"降智是位置问题"；读完 05 会发现"降智的解药是允许忘记"。
**01 和 05 是一对**：一个减少进入上下文的东西，一个让被丢掉的东西夜里能回来。

---

## 每份的核心结论（一页速览）

### 01 · 上下文卫生

- **唯一的结构性断点**：`seelectx/assembler.go` 把「按当前 query 选取」的记忆块放在第 3 段，而第 4 段自称"稳定前缀栈"。**易变块放在了稳定段前面。**
- 工具面有 **6 对废弃别名**（`todo_init`/`todolist_init` 等），是真注册的两个工具，不是别名映射（`backend/tool/task/tools.go` L66/L90）；白名单还复制在 4–5 处。
- 压缩摘要是**无标注的有损转述**——模型分不清"用户原话"和"我自己三轮前的总结"。
- 修法按性价比排序，第 1 项是改 1 处拼接顺序。

### 02 · 缓存命中

- 前缀结构**已经设计对了**（`sort.Strings(names)` 保工具面稳定、历史逐字不变、`fabricate=false`）。别动这三条。
- 断点按影响：记忆块（P1）> 插件切换（P1，长会话中途切 = 整段历史重新计费）> 第 5 段名不副实（P2）。
- **性价比最高的一件是"段级哈希 + `prefix_break_at` 归因"**——在拿到断点直方图之前，任何优化都是猜。
- 顺手可解"没有可复现基线"：前缀是否相同是纯字节问题，fake provider 就够，不需要真实模型。

### 03 · 动画语言

- 有真弹簧引擎（解析解 + 采样成 CSS `linear()`），但 CSS 侧 `linear()` 出现 **0 次**——两套物理轨道并存。
- 3 个 `@keyframes` 全是同一个"扫光"母题；L4558 一条 `transition:none !important` 关掉 9 个组件——**关掉是止损，不是设计**。
- 宪法 A01–A16 覆盖"通用交互"，但看板的**时间性事件**（派发/开闸/合并/裁决/收口）一条都没有。
- 新增 **E01–E12 事件动作表**，并把弹簧采样注入 CSS 变量，让两套轨道逐条合一。

### 04 · 文档治理

- 982 文件 / 39.6 MB / 150 个日期目录 / 420 个 README / CHANGELOG 3,784 行覆盖 6 个版本。
- **文档 : 代码 = 5:1**，而且开始"代替"代码而不是"描述"代码。
- 铁证：`docs/arch/context-improvement-plan.md` 标 `2025-12-21 / 状态:方案评审中`——比仓库首个 commit 还早，躺在"已采纳决策"目录里。
- 三层文档 + `verified-against: <commit>` + 一条门禁。前两项今天就能做完且完全可逆。

### 05 · Dream

- 定义：读已结束会话 → 提炼 → 以 **append-only + supersedes** 写入记忆库 → 重渲染 `MEMORY.md`。
- **能落地是因为基础设施已经全在**：`store/memory` 已有 append-only + supersede 语义、`MEMORY.md` 确定性投影、`seelectx/memory` 消费侧**一行都不用改**。
- 三条铁律：输入只读 / 只 append / 整批可回滚。
- **核心价值不是"记住更多"，是"允许忘记"**——它是 01 的结构性解药。
- 8 条可测验收，第 2 条（字节级回滚）必须最先写。

---

## 建议的执行次序

| 序 | 动作 | 归属 | 量 |
|---|---|---|---|
| 1 | 记忆块移出第 3 段 | 01/02 | 1 处 |
| 2 | 加段级哈希 + 断点归因 | 02 | ~100 行 |
| 3 | 废弃别名从 schema 过滤 + 白名单收敛为 SSOT | 01 | 小 |
| 4 | 150 个日期目录 `git mv` 进 `docs/archive/` | 04 | 1 小时 |
| 5 | `springEasing` 注入 CSS 变量 + 清 `--dur-*` 别名 | 03 | 小 |
| 6 | E01/E05/E06 工作项三态动效 | 03 | 中 |
| 7 | `e2e/prefix_cache_test.go` 对照 | 02 | ~150 行 |
| 8 | Dream M1（手动 + observed + project scope + 报告） | 05 | 中 |

第 1–4 项加起来不到两天，且都不触碰业务逻辑。

---

## 一条反向提醒

这个仓库半年内做过六轮结构性拆分（`docs/` 目录名就是证据：runtime-split → module-split → decoupling → application-split → architecture-reshape → application-modularization → backend-middle-modularization → assembly-slimming → store-ddd-split → store-root-shrink ×2 → gui-dependency-pruning → gui-slimming → tui-slimming）。

**所以这五份方案全都刻意选择"小切口、可逆、可度量"**，并且在每份末尾都写了"别做的事"。

如果这五份被理解成"第七轮重构的立项书"，那它们就失败了。

---

## 证据与可复现性

所有数字均可在当前工作树复现。关键命令：

```powershell
# 代码量（排除测试/vendor/tmp）
$f = Get-ChildItem -Recurse -File -Filter *.go | Where-Object { $_.FullName -notmatch '\\vendor\\|\\tmp\\|\\\.tmp\\|_test\.go$' }
($f | ForEach-Object { (Get-Content $_.FullName | Measure-Object -Line).Lines } | Measure-Object -Sum).Sum

# 文档体量
(Get-ChildItem docs -Recurse -File).Count
[math]::Round(((Get-ChildItem docs -Recurse -File | Measure-Object Length -Sum).Sum/1MB),1)

# 前端动效事实
$css = 'gui\frontend\dist\styles.css'
(Select-String -Path $css -Pattern '@keyframes' -AllMatches).Count   # 3
(Select-String -Path $css -Pattern 'linear\('   -AllMatches).Count   # 0

# 废弃别名是真注册的工具
Select-String -Path backend\tool\task\tools.go -Pattern 'RegisterTool\("todolist'
```

已核验的构建与测试状态（本轮实测）：
- `go build ./...` → **exit 0**
- `go test ./kernel/... ./store/... ./application/... ./contract/... ./middle/...` → **2 处失败**
  - `application/hub/server: TestHelloReportsImplementedMethods`（HEAD 新增 5 个 `dot.*` 方法未同步清单，真红）
  - `store: TestRouterConcurrentProjectIsolation`（全仓并发跑红、单跑绿，flaky）

> 这两处与本文档的五份方案无关，但属于同一类问题（**清单/门禁与实现漂移**），修它们只需要几分钟，建议顺手做掉。

---

## 文件清单

```
docs/2026-11-24-harness-deepening/
├── README.md                  ← 本文件
├── preview.html               ← 单页预览（双击打开，零依赖）
├── 01-context-hygiene.md
├── 02-cache-hit.md
├── 03-motion-language.md
├── 04-docs-governance.md
└── 05-dream-design.md
```
