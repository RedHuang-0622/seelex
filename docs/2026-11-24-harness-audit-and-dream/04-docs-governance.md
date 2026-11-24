# `docs/` 历史文档治理方案

> 状态：**只读盘点与治理方案（未移动或删除任何文件）**　日期：2026-11-24
>
> 依据规范：根目录 [`AGENTS.md`](../../AGENTS.md) §2（文档放置规范）与 [`docs/README.md`](../README.md)。

---

## 1. 现状量化体检（实测数据）

对当前 `docs/` 目录与仓库根目录进行全量扫描，得到以下硬数据：

### 1.1 体量与月度膨胀趋势

| 指标 | 实测数值 | 说明 |
|---|---:|---|
| `docs/` 下 Markdown 总数 | **824 份** | 占全仓库 1,186 份 `.md` 的 **69.5%** |
| 日期工作包（`docs/YYYY-MM-DD-*`） | **156 个** | 已成为 `docs/` 根目录下最拥挤的实体 |
| 月度新增趋势 | 07 月 **22** → 08 月 **25** → 09 月 **33** → 10 月 **31** → 11 月 **45** | 增速翻倍，若不归档，年底将突破 200+ |
| `docs/README.md` 索引覆盖率 | 约 **25 / 156（16%）** | 84% 的历史工作包处于"未登记游离态" |
| 带状态标记的工作包文件 | **102 份**（跨 156 个包） | 大量旧包未标注「已完成 / 已取代 / 已废弃」，易误导新 Agent 当成现行设计 |
| 相对链接失效数 | **287 / 1,414（20.3%）** | 近 1/5 的文档内链已断 |
| 非 Markdown 附件 | **148 个** | `.json`(49)、`.png`(29)、`.py`(21)、`.html`(17)、`.log`(14)、`.txt`(11)、`.go`(4)、`.mjs`(4)、`.docx`(3)、`.pyc`(2) |

### 1.2 具体违规与混乱点（精确路径）

1. **违反 `AGENTS.md` §2 的根目录散落文件（2 处）**：
   - `docs/2026-11-04-hub-unification-handoff.md`（44KB）
   - `docs/2026-11-09-subsession-isolation-baseline.md`（7.7KB）
   > 按规则一次性文档应放入 `docs/YYYY-MM-DD-topic/`，不应平铺在 `docs/` 根目录。
2. **重名主题工作包冲突**：
   - `docs/2026-10-28-store-root-shrink/` 与 `docs/2026-11-02-store-root-shrink/`（同主题跨日重复建包）。
3. **高密度重叠主题簇（新维护者与 AI Agent 极易读错权威源）**：
   - `session` 相关工作包：**30 个**
   - `context` 相关：**12 个**、`compaction` 相关：**3 个**
   - `gui` 相关：**12 个**、`frontend` 相关：**3 个**
   - `plan` 相关：**8 个**（且 Plan 工具族已退役！）
   - `permission` 相关：**5 个**（v1 主体/位向量已删除，v2 生效）
   - `hub` / `dot` / `tui` / `store`：各 **4 个**
   - `teamwork` / `subagent` / `hitl` / `worktable`：各 **3 个**
4. **287 条断链的三大主因**：
   - 2026-08~10 架构重排导致旧路径全部失效：`../../seelebridge/...`（已迁 `backend/engine/assemble/`）、`../../sessionstore/...`（已迁 `store/`）、`../../application/core/...`（已迁 `kernel/`）。
   - `docs/2026-07-24-skill-user-context/finish-review.md` 等把 `../arch/...` 错写成 `../../arch/...`。
   - 历史工作包内存在 2 个误提交的 `.pyc` 缓存文件与大量一次性 `.log`。
5. **仓库根目录卫生问题（非 `docs/` 但同属知识库噪音）**：
   - `coverage-thesis`（4.1MB）、`thesis_coverage`（2.4MB）、`verify_snaps.py`（1.7KB）以及 `_tmp/`、`_scratch/`、`tmp/`、`.tmp/`、`_logs/` 多个重名临时目录并存。

---

## 2. 主题 → 唯一现行权威文档映射表（Truth Map）

治理的首要目标不是「删文档」，而是让**任何人/任何 AI 在 10 秒内找到唯一权威事实源**，绝不把 3 个月前的工作包当成现行口径：

| 主题域 | 唯一长期权威源（Active Authority） | 历史工作包数量 | 治理动作 |
|---|---|---:|---|
| 权限与沙箱 | [`docs/arch/permission-model-v2.md`](../arch/permission-model-v2.md) | 5 | 其余 `permission`/`ring-escape` 包与 `arch/agent-permission-subjects.md` 统一标 `superseded` 归档 |
| 上下文与前缀缓存 | [`docs/arch/context-prefix-stability-l1.md`](../arch/context-prefix-stability-l1.md) + [`docs/arch/context-prefix-chain.md`](../arch/context-prefix-chain.md) | 15 | 07–10 月 `context-*`/`compaction-*` 一次性包迁入 `archive/` |
| 会话存储与生命周期 | [`docs/2026-09-08-session-storage-architecture/my_design.md`](../2026-09-08-session-storage-architecture/my_design.md)（**建议升格为 `docs/arch/session-storage.md`**） | 30 | 将权威规范升格进 `docs/arch/`，其余 29 个 session 过程包全部归档 |
| Store DDD 拆分 | [`docs/2026-10-27-store-ddd-split/plan.md`](../2026-10-27-store-ddd-split/plan.md) | 4 | 合并 `10-28`/`11-02` 两次 `store-root-shrink` 结论进里程碑记录后归档 |
| Goal / Subagent / Teamwork | [`docs/arch/teamwork-leader-worker-architecture.md`](../arch/teamwork-leader-worker-architecture.md) + `2026-11-23-teamwork-subagent-unification` | 9 | 旧 `agent-team-*`、`teammate2subagent` 与退役 `plan-*`（8 包）归档并标 `retired` |
| GUI 架构与动效 | [`docs/gui/FRONTEND-CONSTITUTION.md`](../gui/FRONTEND-CONSTITUTION.md) + [`docs/gui/architecture.md`](../gui/architecture.md) | 15 | 07–10 月前端 review/revamp 包归档 |
| 运行时拓扑 / Hub / Sessiond | [`docs/arch/session-process-split.md`](../arch/session-process-split.md) + [`docs/arch/infra-binaries-and-entries.md`](../arch/infra-binaries-and-entries.md) | 12 | `hub-*`/`sessiond-*` 交付包与散落 handoff 归档 |
| Dots 与 IM | [`docs/arch/dots-storage-jurisdiction.md`](../arch/dots-storage-jurisdiction.md) | 4 | 保留 `2026-11-20-seelex-dot-im` 为活跃包，其余归档 |

---

## 3. 四层生命周期与归档治理方案

### 3.1 统一状态机（YAML Front Matter 契约）

所有位于 `docs/` 下的主文档（不含 `archive/` 内历史快照）统一要求顶部 YAML front matter：

```yaml
---
status: active          # active | draft | completed | superseded | retired
owner: context          # 所属领域
authority: docs/arch/context-prefix-stability-l1.md   # 若非权威，必须指向唯一权威
superseded_by: ""       # 状态为 superseded 时必填
updated: 2026-11-24
---
```

### 3.2 目录物理分层（不丢历史，但把工作区清干净）

```text
docs/
├── README.md                  # 权威文档地图（只索引活跃与长期事实源，不再手工枚举 150+ 历史包）
├── arch/                      # 【唯一长期架构事实源】强链接校验 + 强状态头校验
├── gui/                       # 【GUI 权威设计、Schema 与前端宪法】
├── product/                   # 【产品规格与路线图】
├── research/                  # 【外部调研与对比基线】
├── test/                      # 【测试策略与手工验证基线】
├── devlog/                    # 【按月汇总的研发日志】
├── 2026-11-*/                 # 【活跃工作包区】仅保留近 30 天或未结项工作包（硬上限 ≤ 15 个）
└── archive/                   # 【只读历史归档区】按月折叠，豁免旧代码断链报错
    ├── INDEX.md               # 由脚本自动生成的历史工作包全量索引（含原日期、主题、替代权威）
    ├── 2026-07/               # 22 个工作包原样迁入
    ├── 2026-08/               # 25 个工作包原样迁入
    ├── 2026-09/               # 33 个工作包原样迁入
    ├── 2026-10/               # 31 个工作包原样迁入
    └── 2026-11-completed/     # 11 月已结项包迁入
```

> **为什么用 `git mv` 进 `docs/archive/YYYY-MM/` 而不是删除？**
> 1. 保留完整 `git log --follow` 决策溯源（`pmstory.md` 与论文/复盘可随时回查）；
> 2. AI Agent 与维护者检索 `docs/` 顶层时，不再被 156 个同级文件夹淹没；
> 3. CI 链接检查器可对 `docs/arch/`、`docs/gui/`、`docs/2026-11-*`（活跃区）执行 **0 断链硬门禁**，而对 `docs/archive/` 免检历史代码路径断链，彻底根除「修不完的 287 条历史断链」悖论。

### 3.3 四个可立即执行的治理批次（供后续获批执行）

| 批次 | 范围 | 操作要点 | 风险 |
|---|---|---|---|
| **G1 卫生止血** | 仓库根 + `docs/` 根 | 删除 `.pyc`；将 `docs/` 根 2 个散落 `.md` 归入对应日期包；`.gitignore` 明确覆盖率产物与单一临时目录（收敛 `_tmp`/`tmp`/`.tmp`/`_scratch`）；与用户确认后清理 `coverage-thesis`（6.5MB） | 低（需遵循 `AGENTS.md` §0 删除前确认） |
| **G2 权威升格** | `docs/arch/` | 将被 `MEMORY.md` 引用的 `2026-09-08-session-storage-architecture/my_design.md` 等长期事实升格至 `docs/arch/`，并同步更新 `MEMORY.md` / `AGENTS.md` 中的引用路径 | 低 |
| **G3 批量归档** | 07–10 月 111 个包 + 11 月已结项包 | 用脚本批量 `git mv` 至 `docs/archive/YYYY-MM/`，自动生成 `docs/archive/INDEX.md`，并在原 `docs/README.md` 只保留「长期权威地图 + 活跃包列表」 | 低（纯文档移动） |
| **G4 CI 防反弹** | `scripts/check_docs_hygiene.py` + `.github/workflows` | 每次 PR 自动检查：① `docs/` 根无违规散落文件；② 活跃区与 `arch/` 相对链接 0 失效；③ 活跃日期包 ≤ 15 个（超限提示归档）；④ `arch/` 文档均含 `status:` 头 | 无 |

---

## 4. `scripts/check_docs_hygiene.py` 门禁检查项设计

```text
1. RootAllowlistCheck:   docs/ 根文件仅允许 {README.md}；目录仅允许 {arch,gui,product,research,test,devlog,thesis,archive,YYYY-MM-DD-*}
2. ActiveQuotaCheck:     docs/YYYY-MM-DD-* 数量 > 15 时输出 Warning（> 25 报错），列出超过 30 天未更新的候选归档包
3. BrokenLinkCheck:      扫描 docs/{arch,gui,product,research,test} 与活跃包内全部相对 Markdown 链接，目标必须存在（豁免 docs/archive/）
4. FrontMatterCheck:     docs/arch/*.md 必须声明 status:，且若为 superseded/retired 必须有 superseded_by 指向存在文件
5. BinaryJunkCheck:      禁止 *.pyc、*.log（>100KB）进入 docs/
```
