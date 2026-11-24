# docs/ 历史文档治理方案

> 状态：方案（未实施）
> 依据：2026-11-24 对当前工作树的实测
> 适用：`docs/`、420 个模块 `README.md`、根目录 4 份治理类文档

---

## 0. 一句话结论

**docs/ 的信息量已经是代码的 5 倍，而且它不再"描述"代码，它开始"代替"代码。**

39.6 MB 文档 / 982 个文件，对应 20.7 万行生产代码（约 8 MB）。问题不是"文档多"——这个项目的文档诚实度罕见地高——问题是**没有一份文档知道自己什么时候该过期**。结果是同一个主题有 20 份互相矛盾的记录，而判断哪份是当前事实的成本，已经高于直接读代码。

---

## 1. 实测数据

### 1.1 体量与分布

| 项 | 实测值 |
|---|---|
| `docs/` 文件数 | **982** |
| `docs/` 总大小 | **39.6 MB** |
| 日期命名的工作包目录 `docs/YYYY-MM-DD-*` | **150 个** |
| `docs/devlog/` 条目 | **182** |
| 模块 `README.md`（全仓） | **420** |
| 根 `CHANGELOG.md` | **3,784 行 / 326 KB** |
| 根 `README.md` | 765 行 / 76 KB |
| `DESIGN.md` / `AGENTS.md` / `MEMORY.md` | 28 KB / 25 KB / 9.6 KB |
| 代码（非测试） | 207,292 行 ≈ 8 MB |

**文档 : 代码 ≈ 5 : 1（字节）**。

### 1.2 CHANGELOG 的粒度错位

3,784 行只覆盖 **6 个版本小节**（`## ` 级标题）。平均每版本 630 行。`[Unreleased]` 一节本身就有数百行，逐条记录"删除 `switch.permission_tier`""协议 v27 → v28"这一级细节。

这不是 changelog，这是**逐提交的迁移日志被放在了 changelog 的文件名下面**。它和 `git log` 的功能重叠，但比 `git log` 更难检索。

### 1.3 已经腐烂的"当前事实"

`docs/arch/context-improvement-plan.md`：

```
版本: v1.0
创建日期: 2025-12-21
状态: 方案评审中
```

三个问题叠在一份文件里：

1. **日期早于仓库存在**。本仓库首个 commit 是 `2026-07-13`。这份文档的日期与仓库时间线不自洽，说明它是从别处搬来的。
2. **状态是"方案评审中"**，而它描述的代码形态（`context/bridge.go` 约 250 行、`Export` 未用 `tracer.Tree`）早已不存在——今天的 `backend/engine/context/seelectx/` 是 13 个文件、约 200 KB（`dag.go` 28.7 KB、`controller.go` 21.1 KB、`frame.go` 19.8 KB……）。
3. **它放在 `docs/arch/`**，而 `AGENTS.md` §2 明确规定 `docs/arch/` 是"稳定架构、长期设计原则、已接受架构决策"。一份标着"评审中"的方案放在"已接受决策"目录里，等于污染了唯一被声明为权威的那一层。

一份文档同时违反了自己的放置规范和时效契约，而它在 `docs/arch/`——**这就是没有过期机制的必然结果**。

### 1.4 主题重复

同一目录名出现在两个日期下：

```
docs/2026-10-28-store-root-shrink/
docs/2026-11-02-store-root-shrink/     ← 同一个手术做了两遍，各留一份记录
```

`compaction` 相关文档仅 `docs/devlog/` 下就有 20 份以上（`2026-09-23-compaction-frame-visibility-and-panel-drift`、`2026-09-24-compaction-frontier-singleton-and-frame-popup`、`2026-09-29-compaction-fold-lock-granularity`、`2026-09-29-compaction-idempotency-margin`、`2026-10-01-compaction-session-scope-and-fold-fallback`、`2026-10-02-compaction-failure-trace-and-fold-wording-retirement`……）。

这些记录单看每一份都很有价值——它们记录了真实的踩坑过程。但**没有任何一份告诉你"现在压缩到底是怎么工作的"**。想知道当前行为，必须按日期倒序读二十份，然后自己在脑子里做一次 diff。

### 1.5 420 个 README 的成本

`AGENTS.md` §3 要求每个 Go package 都必须有 README，且必须覆盖十项内容（定位、职责/非职责、结构、核心实现、数据流、依赖方向、并发语义、扩展方式、Review 指南、测试验证），还要追加"自动生成的函数与索引"。

规则本身没错。但 420 份 × 十项 = 一个**必须靠自动生成才能维持**的文档体系。一旦某个包的 README 落后于代码，它就从资产变成负债——而且因为格式统一，**落后的 README 看起来和准确的 README 一模一样**，这是最危险的一种文档腐烂。

---

## 2. 诊断：三个根因

### 根因 A：文档按"时间"组织，而读者按"主题"查找

150 个日期目录 + 182 条 devlog，本质是一个**只追加的日志**。日志适合追溯，不适合检索当前事实。

### 根因 B：没有过期机制，只有新增机制

`AGENTS.md` 规定了文档该放哪、该写什么，但**没有任何一条规定文档何时失效、由谁退役**。于是文档只增不减：982 个文件里没有一个被标记为 superseded。

### 根因 C：权威层级没有物理隔离

`docs/arch/`（权威）、`docs/research/`（调研）、`docs/YYYY-MM-DD-*/`（一次性）、`docs/devlog/`（过程记录）在**目录上分开了，但在构建与检索上没有分开**。没有任何门禁阻止一份"评审中"的文档留在 `docs/arch/` 里。

---

## 3. 治理方案

### 3.1 建立三层文档（只保留三层的可检索性）

| 层 | 位置 | 语义 | 生命周期 |
|---|---|---|---|
| **事实层** | `<module>/README.md` | 代码现在是什么样 | 与代码同生命周期，代码变则必须变 |
| **决策层** | `docs/arch/`、`docs/gui/` | 为什么这样设计，且**已被采纳** | 长期有效，变更需新 ADR |
| **档案层** | `docs/archive/YYYY-MM-DD-*/` | 一次性方案、过程记录、调研 | **只读，不再维护，不参与检索** |

动作：把现有 150 个日期目录整体移入 `docs/archive/`，加一份 `docs/archive/README.md` 说明"本目录是历史档案，任何陈述都不代表当前实现"。

这一步不删任何内容，成本极低，收益是**让 `docs/` 根目录重新可浏览**。

### 3.2 给每份权威文档加强制 front matter

`docs/arch/` 与 `docs/product/` 下的每份文档，头部必须是机器可读的四行：

```yaml
---
status: accepted | superseded | draft     # 只允许这三个值
since: 2026-11-24
supersedes: <相对路径，可选>
verified-against: <commit sha>            # 这份文档描述的是哪个 commit 的代码
---
```

`verified-against` 是核心。它把"文档描述的是哪一版代码"从读者脑补变成可校验字段。

**门禁**（新增一个 `e2e` 结构测试，与既有的 `docs_contract_test.go` 同族）：
- `status: accepted` 的文档，`verified-against` 指向的 commit 若落后 HEAD 超过 N 个提交（建议 N=200），测试产出**警告列表**（不失败，避免阻塞）；
- `status: superseded` 的文档必须带 `superseded-by`，否则失败；
- `docs/arch/` 下出现 `status: draft` 或 `status` 缺失 → **失败**（这正是 `context-improvement-plan.md` 的老问题）。

### 3.3 CHANGELOG 降维

把 `CHANGELOG.md` 从 3,784 行压到每版本 30 行以内：

- 只保留：破坏性变更、协议/schema 版本变化、新增用户可见能力、已知回归。
- 逐条迁移细节（"删除 `BitEnforcer`""`switch.permission_tier` 退役"）移入 `docs/archive/<日期>/` 对应的过程记录里——那些细节本来就该活在日期目录里。
- 保留原则：**`git log` 已经是逐提交记录，CHANGELOG 不该重复它。**

### 3.4 devlog 合并为"主题线"

182 条 devlog 按主题合并，一个主题一份 `docs/devlog/<主题>.md`，内部按时间分节：

```
docs/devlog/compaction.md          ← 把 20+ 份 compaction 记录并成一份，末尾一节是「当前实现」
docs/devlog/session-storage.md
docs/devlog/permission-model.md
docs/devlog/gui-motion.md
```

每份末尾必须有 **「当前实现（as of <commit>）」** 一节——这一节是唯一的事实来源，前面的历史节只服务于"为什么走到这里"。

### 3.5 420 个 README 的分级

不是所有包都值得十项齐全：

| 包规模 | 要求 |
|---|---|
| ≥ 1000 行 或 有对外端口 | 十项齐全 + 函数索引（维持现状） |
| 300–1000 行 | 定位 / 边界 / 测试命令 三项即可 |
| < 300 行 或 纯类型包 | **不要求 README**，由父包 README 一段话覆盖 |

这条要写进 `AGENTS.md` §3，并删掉低价值包的 README。420 份里预计可以退掉一半以上——**退掉的那一半是净收益**，因为它们本来就在缓慢腐烂。

---

## 4. 落地顺序（按投入产出比）

| 序 | 动作 | 工作量 | 收益 |
|---|---|---|---|
| 1 | 150 个日期目录 → `docs/archive/` | 1 小时（`git mv`） | 根目录可浏览 |
| 2 | 修 `context-improvement-plan.md`：加 `status: superseded` 并移入 archive | 5 分钟 | 消除一份误导性"权威"文档 |
| 3 | CHANGELOG 压到 6 个版本 × 30 行 | 半天 | 326 KB → 约 8 KB |
| 4 | 加 front matter + `docs_contract_test.go` 门禁 | 1 天 | 文档开始有过期机制 |
| 5 | 182 条 devlog 合并为 ≤8 条主题线 | 2–3 天 | 检索成本下降一个数量级 |
| 6 | README 分级，退掉低价值包的 README | 2 天 | 420 → 约 180 |

**不要一次全做。第 1、2 项今天就能完成，且完全可逆**（`git mv` 保留历史）。

---

## 5. 反面提醒

这套方案最大的风险是变成**第七轮"重构"**——这个项目已经有六轮拆分了（见 `docs/` 目录名：runtime-split → module-split → decoupling → application-split → architecture-reshape → application-modularization → …）。

因此本方案刻意做两件事避免重蹈覆辙：

1. **不删任何内容**，只移动与合并。所有历史都在 `git log` 和 `docs/archive/` 里。
2. **不追求一次做对**，只追求"让下一次写入有地方可去、有规则可依"。文档治理的完成标志不是"文档整理干净了"，而是**"新增一份文档时，不需要任何人做决定"**。

---

## 附：可复现的统计命令

```powershell
# 体量
(Get-ChildItem docs -Recurse -File).Count
[math]::Round(((Get-ChildItem docs -Recurse -File | Measure-Object Length -Sum).Sum/1MB),1)

# 日期工作包
(Get-ChildItem docs -Directory | Where-Object { $_.Name -match '^\d{4}-\d{2}-\d{2}-' }).Count

# README 总量
(Get-ChildItem -Recurse -Filter README.md | Where-Object { $_.FullName -notmatch '\\vendor\\|\\tmp\\|node_modules' }).Count

# 代码量（排除测试、vendor、tmp）
$f = Get-ChildItem -Recurse -File -Filter *.go | Where-Object { $_.FullName -notmatch '\\vendor\\|\\tmp\\|\\\.tmp\\|_test\.go$' }
($f | ForEach-Object { (Get-Content $_.FullName | Measure-Object -Line).Lines } | Measure-Object -Sum).Sum

# 同名目录重复
Get-ChildItem docs -Directory | ForEach-Object { $_.Name -replace '^\d{4}-\d{2}-\d{2}-','' } | Group-Object | Where-Object Count -gt 1
```
