# `docs/` 文档门禁与历史工作包归档预演报告（Dry-Run）

> 状态：**只读预演报告（未移动、未删除、未修改任何既有文档或代码）**　日期：2026-11-25
>
> 依据规范：[`AGENTS.md`](../../AGENTS.md) §0（危险操作铁律）、§2（文档放置规范）、§4（链接规则）、[`MEMORY.md`](../../MEMORY.md)、[`04-docs-governance.md`](04-docs-governance.md)。

---

## 1. 门禁脚本与单元测试验证结果

新增只读门禁与预演脚本及单元测试：
- [`scripts/check_docs_hygiene.py`](../../scripts/check_docs_hygiene.py)（支持 `--check` 与 `--plan-archive` 只读模式）
- [`scripts/check_docs_hygiene_test.py`](../../scripts/check_docs_hygiene_test.py)（临时目录夹具测试断链、根散落文件、超配额告警/报错、`docs/arch/*.md` 状态头、二进制/大日志垃圾与活权威保护）

实测验证命令与结果：

```text
> python -m unittest scripts/check_docs_hygiene_test.py
Ran 6 tests in 0.537s — OK
```

```text
> python scripts/check_docs_hygiene.py --check --today 2026-11-25
Dated packages: 157 (active <=30d: 56, stale >30d: 101)
Markdown files scanned for links: 344
Exit code: 1
- Root allowlist violations: 2
- Active package quota exceeded: 157 (> error threshold 25; 101 packages > 30 days)
- Broken relative links: 85 (其中活跃区与核心目录 13 条，历史 research/2026-08~09 调研报告 72 条)
- docs/arch/*.md missing status declaration: 13
- Binary/large log junk in docs/: 8 (2 *.pyc + 6 *.log > 100KB)
```

---

## 2. 当前活跃区断链精确修复清单（不含历史待归档包）

以下 13 条为 `docs/arch/`、`docs/test/` 及近 30 天活跃工作包（`2026-10-27` ~ `2026-11-25`）内的实测断链（共扫描 344 份 Markdown）：

| 位置 (`文件:行`) | 失效目标 | 修复建议 |
|---|---|---|
| [`docs/arch/agent-team-seat-vs-claim.md:243`](../arch/agent-team-seat-vs-claim.md#L243) | `../../.seelex/perf/REPORT-latest.md` | 改用文字说明或仓库内固定基线报告（`.seelex/` 为未入库运行时目录） |
| [`docs/arch/agent-team-seat-vs-claim.md:279`](../arch/agent-team-seat-vs-claim.md#L279) | `../../.seelex/perf/REPORT-latest.md` | 同上 |
| [`docs/test/REPORT-perf-baseline.md:6`](../test/REPORT-perf-baseline.md#L6) | `REPORT-latest.md` | 补充生成命令说明或移除对未入库文件的相对链接 |
| [`docs/2026-10-28-frontend-motion/audit.md:7`](../2026-10-28-frontend-motion/audit.md#L7) | `../../gui/FRONTEND-CONSTITUTION.md` | 修正层级为 `../gui/FRONTEND-CONSTITUTION.md` |
| [`docs/2026-10-30-ui-revamp/analysis.md:5`](../2026-10-30-ui-revamp/analysis.md#L5) | `../../gui/FRONTEND-CONSTITUTION.md` | 修正层级为 `../gui/FRONTEND-CONSTITUTION.md` |
| [`docs/2026-10-30-ui-revamp/delivery.md:4`](../2026-10-30-ui-revamp/delivery.md#L4) | `../../gui/FRONTEND-CONSTITUTION.md` | 修正层级为 `../gui/FRONTEND-CONSTITUTION.md` |
| [`docs/2026-11-05-session-event-authority-and-board-domains/plan.md:73`](../2026-11-05-session-event-authority-and-board-domains/plan.md#L73) | `../../application/hub/hostappend.go` | 核对或改写为代码符号引用（若文件已迁移/重命名） |
| [`docs/2026-11-05-session-event-authority-and-board-domains/plan.md:75`](../2026-11-05-session-event-authority-and-board-domains/plan.md#L75) | `../../boot/hubapp/hub_journal.go` | 同上 |
| [`docs/2026-11-06-gui-dependency-pruning/goal-draft/segments/00-scope.md:4`](../2026-11-06-gui-dependency-pruning/goal-draft/segments/00-scope.md#L4) | `../plan.md` | 修正层级为 `../../plan.md`（位于 `goal-draft/segments/` 子目录） |
| [`docs/2026-11-10-gui-slimming/devgoal流程.md:12`](../2026-11-10-gui-slimming/devgoal流程.md#L12) | `./test-report.md` | 指向实际报告文件名或移除模板占位链接 |
| [`docs/2026-11-10-gui-slimming/devgoal流程.md:13`](../2026-11-10-gui-slimming/devgoal流程.md#L13) | `./finish-review.md` | 同上 |
| [`docs/2026-11-20-tool-sandbox-permission/plan.md:150`](../2026-11-20-tool-sandbox-permission/plan.md#L150) | `../../arch/session-split-implementation-spec.md` | 修正层级为 `../arch/session-split-implementation-spec.md` |
| [`docs/2026-11-20-tool-sandbox-permission/plan.md:151`](../2026-11-20-tool-sandbox-permission/plan.md#L151) | `../../2026-11-07-split-only-transport/plan.md` | 修正层级为 `../2026-11-07-split-only-transport/plan.md` |

> 注：其余 72 条断链全部位于 `docs/research/2026-08-*` 与 `docs/research/2026-09-*` 的历史调研报告中（引用了已重排的 `seelebridge/`、`sessionstore/`、`seelexctx/`、`application/core/` 旧路径），建议在归档或标注 `historical` 时统一豁免或迁入 `docs/archive/`。

### 2.1 `docs/arch/*.md` 缺少状态声明清单（13 份）

以下文件顶部 25 行缺少 YAML `status:` 或 `> 状态：...` 声明：
1. `docs/arch/agent-team-phase2-and-goal-vs-vmodel.md`
2. `docs/arch/agent-team-seat-vs-claim.md`
3. `docs/arch/agent-team-work-vs-market.md`
4. `docs/arch/design-decisions-mcp-storage.md`
5. `docs/arch/goal-auto-continue.md`
6. `docs/arch/mcp-call-chain-flowchart.md`
7. `docs/arch/plan.md`
8. `docs/arch/session-snapshot-liveness.md`
9. `docs/arch/state-machine-inventory.md`
10. `docs/arch/subagent-visibility-design.md`
11. `docs/arch/teamwork-leader-worker-architecture.md`
12. `docs/arch/workunit-duplication-inventory.md`
13. `docs/arch/workunit-progress-read-surface.md`

---

## 3. 被 `MEMORY.md` / `AGENTS.md` 引用的受保护文档清单与升格方案

`--plan-archive` 交叉扫描识别出以下 **3 个** 被根级协作规范直接引用的日期工作包（**禁止直接 `git mv` 移入 `archive/`**）：

| 受保护工作包 | 引用方与精确路径 | 升格与迁移方案（须先升格再归档原包） |
|---|---|---|
| `docs/2026-09-08-session-storage-architecture` | `MEMORY.md` (`2026-09-08-session-storage-architecture/my_design.md`)<br>`docs/README.md` (`2026-09-08-session-storage-architecture/README.md`) | 将 `my_design.md` 的现行存储契约升格为 `docs/arch/session-storage.md`；同步更新 `MEMORY.md`、`docs/README.md` 指向新权威；随后才可将原过程包（含 `implementation-M1-M4.md`、`benchmarks/`）迁入 `docs/archive/2026-09/` |
| `docs/2026-10-15-architecture-reshape` | `MEMORY.md` (`2026-10-15-architecture-reshape/plan.md`) | 将 `plan.md` §1（入口与装配目标模型）升格为 `docs/arch/entry-and-wiring-topology.md`；同步更新 `MEMORY.md`；随后可将原包迁入 `docs/archive/2026-10/` |
| `docs/2026-10-27-store-ddd-split` | `AGENTS.md` (`2026-10-27-store-ddd-split/plan.md`, `milestones.md`, `external-change-protocol.md`) | 当前 Store DDD 拆分仍处于活跃治理引用中，建议暂留或待完成后将协议升格至 `docs/arch/store-ddd-architecture.md` 并更新 `AGENTS.md` §10 链接 |

另：`docs/README.md` 当前索引了 **22 个** 超过 30 天的历史工作包（含 `2026-08-01-seele-v2-underlying-refactor` 等）。执行归档时须同步精简 `docs/README.md`，将历史条目链接切换至 `docs/archive/INDEX.md` 或对应归档路径。

---

## 4. 待用户确认后才能执行的移动 / 清理清单（遵守 `AGENTS.md` §0）

> [!WARNING]
> **危险操作预警（遵循 `AGENTS.md` §0 与 `MEMORY.md`）**
> 本次预演**未执行任何文件移动、重命名或删除**。以下操作均需用户明确确认后，方可在下一阶段执行。

### 4.1 影响范围与可恢复性评估

1. **运行中 `seelex` 进程与用户数据**：本次待清理/移动对象全部位于 `docs/` 文档目录，不涉及 `.seelex/` 会话记录、`config/accounts.yaml` 等真实配置或 `dist/` 产物；但执行任何 `rm` 前仍须按 `AGENTS.md` §0 检查进程与工作区脏状态。
2. **可恢复性**：
   - `git mv` 移动 99 个历史包及 2 个 `docs/` 根散落文件：**完全可恢复**（Git 历史保留，`git log --follow` 可溯源）。
   - 删除 `docs/thesis/__pycache__/*.pyc`（2 个编译缓存）：**可恢复**（Python 运行时可重新生成，且应加入 `.gitignore`）。
   - 清理或压缩 `docs/` 内 >100KB 的 `agent-logs/*.log`（6 个文件，共约 1.13MB）：**删除后不可恢复**（若未入库或需保留调试轨迹，建议先移出仓库外临时目录备份或仅保留摘要）。

### 4.2 待确认清单 A：`docs/` 根散落文件归位（2 项，建议 `git mv`）

| 现路径 | 建议操作 | 目标路径 |
|---|---|---|
| `docs/2026-11-04-hub-unification-handoff.md` | `git mv` | `docs/2026-11-04-runtime-topology/hub-unification-handoff.md`（或新建 `docs/2026-11-04-hub-unification-handoff/README.md`） |
| `docs/2026-11-09-subsession-isolation-baseline.md` | `git mv` | `docs/2026-11-08-subsession-isolation/baseline.md`（或新建 `docs/2026-11-09-subsession-isolation-baseline/README.md`） |

### 4.3 待确认清单 B：二进制与超大日志清理（8 项）

| 路径 | 类型 / 大小 | 建议操作 |
|---|---|---|
| `docs/thesis/__pycache__/make_figures.cpython-311.pyc` | Python 字节码 | 确认后删除并补充 `.gitignore` |
| `docs/thesis/__pycache__/make_figures_ext.cpython-311.pyc` | Python 字节码 | 确认后删除并补充 `.gitignore` |
| `docs/2026-11-07-split-only-transport/agent-logs/WP-1-round2.log` | 大日志 (100KB) | 确认是否删改或移出 `docs/` |
| `docs/2026-11-07-split-only-transport/agent-logs/WP-4.log` | 大日志 (363KB) | 同上 |
| `docs/2026-11-11-tui-slimming/agent-logs/tag-matrix.log` | 大日志 (120KB) | 同上 |
| `docs/2026-11-11-tui-slimming/agent-logs/build-switch-root-retire.log` | 大日志 (183KB) | 同上 |
| `docs/2026-11-11-tui-slimming/agent-logs/contract-only.log` | 大日志 (102KB) | 同上 |
| `docs/2026-11-11-tui-slimming/agent-logs/sidebar-boards.log` | 大日志 (263KB) | 同上 |

### 4.4 待确认清单 C：99 个超 30 天历史工作包 `git mv` 预演清单

按月份分组统计（排除 3 个受保护活权威包与 55 个近 30 天活跃包，共 **99** 个）：
- `docs/archive/2026-07/`：**22** 个
- `docs/archive/2026-08/`：**24** 个（已排除 `2026-09-08-*` 等）
- `docs/archive/2026-09/`：**31** 个（已排除受保护的 `2026-09-08-session-storage-architecture`）
- `docs/archive/2026-10/`：**22** 个（已排除受保护的 `2026-10-15-architecture-reshape` 与 `2026-10-27-store-ddd-split`，以及 10-27~10-30 近 30 天包）

> 完整 99 条 `git mv` 命令与 `docs/archive/INDEX.md` 预览草稿可通过运行以下命令实时生成并核对：
> ```text
> python scripts/check_docs_hygiene.py --plan-archive --today 2026-11-25
> ```

```text
git mv docs/2026-07-23-gui-client-stability docs/archive/2026-07/2026-07-23-gui-client-stability
git mv docs/2026-07-23-gui-codex-style-front-review docs/archive/2026-07/2026-07-23-gui-codex-style-front-review
git mv docs/2026-07-23-gui-docs-ci docs/archive/2026-07/2026-07-23-gui-docs-ci
git mv docs/2026-07-23-gui-markdown-rendering-front-review docs/archive/2026-07/2026-07-23-gui-markdown-rendering-front-review
git mv docs/2026-07-23-prerelease-and-gui-plan docs/archive/2026-07/2026-07-23-p0-and-gui-plan
git mv docs/2026-07-23-prerelease-front-review docs/archive/2026-07/2026-07-23-release-p0-front-review
git mv docs/2026-07-24-golden-journey-minimal docs/archive/2026-07/2026-07-24-golden-journey-minimal
git mv docs/2026-07-24-gui-documentation-architecture-review docs/archive/2026-07/2026-07-24-gui-documentation-architecture-review
git mv docs/2026-07-24-skill-user-context docs/archive/2026-07/2026-07-24-skill-user-context
git mv docs/2026-07-26-gui-conversation-windowing docs/archive/2026-07/2026-07-26-gui-conversation-windowing
git mv docs/2026-07-26-plan-session-workspace-fix docs/archive/2026-07/2026-07-26-plan-session-workspace-fix
git mv docs/2026-07-27-seele-workplan-parallel docs/archive/2026-07/2026-07-27-seele-workplan-parallel
git mv docs/2026-07-27-workplan-e2e-a2a-review docs/archive/2026-07/2026-07-27-workplan-e2e-a2a-review
git mv docs/2026-07-28-ci-issue-agent docs/archive/2026-07/2026-07-28-ci-issue-agent
git mv docs/2026-07-28-plan-json-dsl docs/archive/2026-07/2026-07-28-plan-json-dsl
git mv docs/2026-07-28-plan-panel-lazy-session docs/archive/2026-07/2026-07-28-plan-panel-lazy-session
git mv docs/2026-07-28-project-session-scope docs/archive/2026-07/2026-07-28-project-session-scope
git mv docs/2026-07-28-seele-pre-remediation docs/archive/2026-07/2026-07-28-seele-pre-m8-remediation
git mv docs/2026-07-28-session-storage-settings docs/archive/2026-07/2026-07-28-session-storage-settings
git mv docs/2026-07-29-planact-context-control docs/archive/2026-07/2026-07-29-planact-context-control
git mv docs/2026-07-29-replan docs/archive/2026-07/2026-07-29-replan
git mv docs/2026-07-30-context-summary docs/archive/2026-07/2026-07-30-context-summary
git mv docs/2026-08-01-seele-v2-underlying-refactor docs/archive/2026-08/2026-08-01-seele-v2-underlying-refactor
git mv docs/2026-08-03-subagent-fork-architecture docs/archive/2026-08/2026-08-03-subagent-fork-architecture
git mv docs/2026-08-04-context-memory-lifecycle docs/archive/2026-08/2026-08-04-context-memory-lifecycle
git mv docs/2026-08-04-liveness-remediation docs/archive/2026-08/2026-08-04-liveness-remediation
git mv docs/2026-08-05-session-resume-memory docs/archive/2026-08/2026-08-05-session-resume-memory
git mv docs/2026-08-05-session-storage-modularization docs/archive/2026-08/2026-08-05-session-storage-modularization
git mv docs/2026-08-06-agent-landscape-research docs/archive/2026-08/2026-08-06-agent-landscape-research
git mv docs/2026-08-07-agile-a2a docs/archive/2026-08/2026-08-07-agile-a2a
git mv docs/2026-08-07-loopx-context-research docs/archive/2026-08/2026-08-07-loopx-context-research
git mv docs/2026-08-07-technical-blog docs/archive/2026-08/2026-08-07-technical-blog
git mv docs/2026-08-09-worktable docs/archive/2026-08/2026-08-09-worktable
git mv docs/2026-08-10-runtime-split docs/archive/2026-08/2026-08-10-runtime-split
git mv docs/2026-08-12-module-split docs/archive/2026-08/2026-08-12-module-split
git mv docs/2026-08-13-seelebridge-thin-bridge docs/archive/2026-08/2026-08-13-seelebridge-thin-bridge
git mv docs/2026-08-14-decoupling docs/archive/2026-08/2026-08-14-decoupling
git mv docs/2026-08-14-probe-context-plugin docs/archive/2026-08/2026-08-14-probe-context-plugin
git mv docs/2026-08-14-runtime-refactor docs/archive/2026-08/2026-08-14-runtime-refactor
git mv docs/2026-08-16-frontend-aesthetic docs/archive/2026-08/2026-08-16-frontend-aesthetic
git mv docs/2026-08-22-application-split docs/archive/2026-08/2026-08-22-application-split
git mv docs/2026-08-22-full-code-review docs/archive/2026-08/2026-08-22-full-code-review
git mv docs/2026-08-22-worktable-traceboard docs/archive/2026-08/2026-08-22-worktable-traceboard
git mv docs/2026-08-23-session-dialog-sidebar docs/archive/2026-08/2026-08-23-session-dialog-sidebar
git mv docs/2026-08-23-worktable-sharding-filetree docs/archive/2026-08/2026-08-23-worktable-sharding-filetree
git mv docs/2026-08-30-context-prefix-chain docs/archive/2026-08/2026-08-30-context-prefix-chain
git mv docs/2026-08-30-session-resource-refactor docs/archive/2026-08/2026-08-30-session-resource-refactor
git mv docs/2026-09-01-session-thin-wrapper docs/archive/2026-09/2026-09-01-session-thin-wrapper
git mv docs/2026-09-02-session-subsystem-remediation docs/archive/2026-09/2026-09-02-session-subsystem-remediation
git mv docs/2026-09-06-alias-engine-prompt-lock docs/archive/2026-09/2026-09-06-alias-engine-prompt-lock
git mv docs/2026-09-06-compaction-dag docs/archive/2026-09/2026-09-06-compaction-dag
git mv docs/2026-09-06-hot-session-switch-intermittent docs/archive/2026-09/2026-09-06-hot-session-switch-intermittent
git mv docs/2026-09-06-session-switch-context-isolation docs/archive/2026-09/2026-09-06-session-switch-context-isolation
git mv docs/2026-09-07-goal-domain-techleader docs/archive/2026-09/2026-09-07-goal-domain-techleader
git mv docs/2026-09-07-seele-a2a-framework-req docs/archive/2026-09/2026-09-07-seele-a2a-framework-req
git mv docs/2026-09-07-session-order-log docs/archive/2026-09/2026-09-07-session-order-log
git mv docs/2026-09-08-context-restore-review docs/archive/2026-09/2026-09-08-context-restore-review
git mv docs/2026-09-08-govern-loop docs/archive/2026-09/2026-09-08-govern-loop
git mv docs/2026-09-08-interrupted-round-truncation docs/archive/2026-09/2026-09-08-interrupted-round-truncation
git mv docs/2026-09-08-kaiti-report docs/archive/2026-09/2026-09-08-kaiti-report
git mv docs/2026-09-08-seelex-open-report docs/archive/2026-09/2026-09-08-seelex-open-report
git mv docs/2026-09-08-session-rollout-recovery docs/archive/2026-09/2026-09-08-session-rollout-p2
git mv docs/2026-09-10-a2a-agentteam-recovery docs/archive/2026-09/2026-09-10-a2a-agentteam-recovery
git mv docs/2026-09-10-backend-cache-goal-session docs/archive/2026-09/2026-09-10-backend-cache-goal-session
git mv docs/2026-09-11-session-fork-regression docs/archive/2026-09/2026-09-11-session-fork-regression
git mv docs/2026-09-11-session-history-paging-wheel docs/archive/2026-09/2026-09-11-session-history-paging-wheel
git mv docs/2026-09-13-seele-limits-concurrency docs/archive/2026-09/2026-09-13-seele-limits-concurrency
git mv docs/2026-09-13-seele-multimodal-interaction docs/archive/2026-09/2026-09-13-seele-multimodal-interaction
git mv docs/2026-09-15-agent-permission-routing-groups docs/archive/2026-09/2026-09-15-agent-permission-routing-groups
git mv docs/2026-09-16-next-session-prompt docs/archive/2026-09/2026-09-16-next-session-prompt
git mv docs/2026-09-16-ring-escape-permission-bearing docs/archive/2026-09/2026-09-16-ring-escape-permission-bearing
git mv docs/2026-09-16-session-permission-tiers docs/archive/2026-09/2026-09-16-session-permission-tiers
git mv docs/2026-09-16-team-work-record-dataflow docs/archive/2026-09/2026-09-16-team-work-record-dataflow
git mv docs/2026-09-24-async-tool-deferred-ack docs/archive/2026-09/2026-09-24-async-tool-deferred-ack
git mv docs/2026-09-25-compaction-blocking-and-usage-curve docs/archive/2026-09/2026-09-25-compaction-blocking-and-usage-curve
git mv docs/2026-09-25-linux-vm-demo docs/archive/2026-09/2026-09-25-linux-vm-demo
git mv docs/2026-09-26-subprocess-contract docs/archive/2026-09/2026-09-26-subprocess-contract
git mv docs/2026-09-27-gui-render-flash-and-jank docs/archive/2026-09/2026-09-27-gui-render-flash-and-jank
git mv docs/2026-09-29-context-compaction-fold-review docs/archive/2026-09/2026-09-29-context-compaction-fold-review
git mv docs/2026-10-05-seelex-product-film-v2 docs/archive/2026-10/2026-10-05-seelex-product-film-v2
git mv docs/2026-10-06-workunit-jobs-port docs/archive/2026-10/2026-10-06-workunit-jobs-port
git mv docs/2026-10-12-frontend-consistency-and-fixes docs/archive/2026-10/2026-10-12-frontend-consistency-and-fixes
git mv docs/2026-10-13-seelex-dot-a2a-star-topology docs/archive/2026-10/2026-10-13-seelex-dot-a2a-star-topology
git mv docs/2026-10-13-seelex-project-board docs/archive/2026-10/2026-10-13-seelex-project-board
git mv docs/2026-10-14-memory-cpu-accumulation docs/archive/2026-10/2026-10-14-memory-cpu-accumulation
git mv docs/2026-10-15-perf-observability-and-multi-binary docs/archive/2026-10/2026-10-15-perf-observability-and-multi-binary
git mv docs/2026-10-15-product-architecture-pre-design docs/archive/2026-10/2026-10-15-product-architecture-pre-design
git mv docs/2026-10-15-product-direction-doc-review docs/archive/2026-10/2026-10-15-product-direction-doc-review
git mv docs/2026-10-15-teamwork-defect-audit docs/archive/2026-10/2026-10-15-teamwork-defect-audit
git mv docs/2026-10-19-three-defect-fixes docs/archive/2026-10/2026-10-19-three-defect-fixes
git mv docs/2026-10-21-deepseek-output-boundary-cache docs/archive/2026-10/2026-10-21-deepseek-output-boundary-cache
git mv docs/2026-10-23-permission-assembly-mvp docs/archive/2026-10/2026-10-23-permission-assembly-mvp
git mv docs/2026-10-24-session-resume-performance docs/archive/2026-10/2026-10-24-session-resume-performance
git mv docs/2026-10-24-settings-assembly docs/archive/2026-10/2026-10-24-settings-assembly
git mv docs/2026-10-25-application-modularization docs/archive/2026-10/2026-10-25-application-modularization
git mv docs/2026-10-25-backend-middle-modularization docs/archive/2026-10/2026-10-25-backend-middle-modularization
git mv docs/2026-10-25-headless-http-dot docs/archive/2026-10/2026-10-25-headless-http-dot
git mv docs/2026-10-25-message-edit-fork docs/archive/2026-10/2026-10-25-message-edit-fork
git mv docs/2026-10-25-teammate-dialog-and-teamwork-hardening docs/archive/2026-10/2026-10-25-teammate-dialog-and-teamwork-hardening
```
