# test/memory_eval（记忆系统 v2 评估基准与指标计算器）

## 生态位

`test/memory_eval` 承载 Seelex 记忆系统 v2（方案 E+，见 [memory-system-v2.md](../../docs/arch/memory-system-v2.md)）的**离线评估基准数据集、标准 IR/记忆指标计算器与前后对比报告渲染器**。

主要调用方：开发者、M0–M5 实现后的回归评估 harness 与 CI（`go test ./test/memory_eval/...`）。本包不被任何生产代码 import；数据集与指标计算器（`dataset_schema.go`、`datasets.go`、`metrics.go`）零业务依赖，真实评估运行器（`runner.go`、`eval_run_test.go`）单向消费 `store/memory`、`kernel/memory/consolidate` 与 `contract/{dto,hub}`。

## 职责与非职责

**做**：
- 定义镜像 **LoCoMo**、**LongMemEval**、**2026 SOTA 模式**（Mastra OM 长噪音日志蒸馏、Nous Hermes 过程技能与用户画像复用、HippoRAG/Hindsight 三跳因果链与拒答边界）以及 Seelex 方案 E+ 全部核心能力的八大评估维度 Schema 与确定性语料（共 **116 条用例**）。
- 实现标准信息检索与记忆治理指标（Recall@K、Precision@K、F1、MRR、Exact-Match、局部保留率、矛盾消解率、L2 MinHash 误合并率/漏去重率、Dot 管辖违规计数、2-adic 剪枝率、ACT-R 保留召回/归档准确率、EDF×cμ 调度顺序与热缓存命中率、SecretGuard 零凭证泄漏与重负载回滚字节级无损率、P50/P95/P99 延迟分位数）。
- 通过 `runner.go`（`RunSuite`）将全部 116 条用例接入真实的 `store/memory` 与 `kernel/memory/consolidate` 生产实现，输出 Baseline / Before-vs-After Markdown 报告、逐例诊断明细与 5 条核心热路径 Benchmark。

**不做**：
- 不被任何生产包反向 import；不在评估运行器中修改生产行为或伪造指标。
- 不依赖外部网络或真实 LLM API；所有基线语料、端到端评估与热路径 Benchmark 均 100% 本地确定性可复跑。

## 目录与文件结构

| 文件 | 职责 |
|---|---|
| `dataset_schema.go` | 八大评估维度枚举、SOTA 来源枚举、条目/对话/对抗夹具结构体、用例 Schema、运行结果 DTO（`SuiteOutcomes`）与完整性校验 `BenchmarkSuite.Validate`。 |
| `datasets.go` | `DefaultSuite()` 确定性基准数据集（116 条用例，覆盖英文 LoCoMo/LongMemEval、中英双语 Coding Agent 场景与 2026 SOTA 模式）。 |
| `metrics.go` | IR 与记忆系统专用指标计算器（含 `AdversarialSummary`）、延迟分位数统计、报告聚合 `AggregateReport` 及 Markdown/JSON/对比报告渲染器。 |
| `dataset_test.go` | 基准集完整性与数量统计校验（校验 112+ 用例与 8 维度/SOTA 来源覆盖）、各指标边界数学验证、前后对比报告与 JSON 往返测试。 |
| `runner.go` | 真实 SUT 评估运行器 `RunSuite` 与逐例诊断渲染器 `RenderDiagnosticsMarkdown`，将 116 条用例接入 `store/memory` 与 `kernel/memory/consolidate`。 |
| `eval_run_test.go` | Baseline 端到端评估入口 `TestMemoryV2BaselineEvaluation` 与 5 条核心热路径基准 `BenchmarkMemoryEvalHotPaths`。 |
| `README.md` | 本文件。 |

## 核心实现

### 八大评估维度（116 条确定性用例）

1. **单会话单跳/多跳事实召回与拒答边界**（`single_session_recall`，18 条）：5 条英文 LoCoMo/LongMemEval + 5 条中英双语编码规范 + 8 条 2026 SOTA 扩展（OM 长噪音 CI/K8s 日志蒸馏、Hermes 过程技能与用户画像召回、HippoRAG/Hindsight 三跳因果链、未提及实体的反事实拒答边界与双语区域/端口近义消歧）。
2. **多会话时序演化与局部歧义覆写**（`temporal_conflict_update`，18 条）：含电商 `1..20 / 21..40 / 41..60` 经典局部修订、API/DB 迁移、多跳演进、`observed > inferred` 置信度守门、跨层 `refs` 标脏，以及 OM 前缀稳定修订、Hermes 技能/偏好演进与 Hindsight 双时态失效。
3. **行号闭区间与 2-adic 剪枝检索**（`range_dyadic_search`，16 条）：区间消歧、CJK 2-gram 边界、中英混合查询、64/128 条稀疏及 OM 噪音日志（`MinPruningRatio >= 0.75 / 0.85`）、Hermes `gotcha + l1_promotion` 联合过滤、HippoRAG 跨度查询与 32 条中文技术语料检索。
4. **跨项目 L2 升格与 MinHash 判重**（`l2_minhash_dedupe`，20 条）：覆盖三档裁决（`merge_refs` ≥0.85、`light_merge` [0.35, 0.85)、`insert_new` <0.35）、Hermes 跨项目技能重复升格及 10 条易误合并的近义陷阱（Near-Miss Traps，含端口/版本/区域/权限/TTL 陷阱）。
5. **多 Agent Dot 双源管辖隔离**（`dot_jurisdiction`，12 条）：Owner/Guest 授权扇出、越权/撤销 Grant/前缀仿冒拒绝（`not_in_jurisdiction`）、Dot→L2/L1 反回流拦截（`reverse_leak_forbidden`）、禁止直读 Worker 原文与 `dot_chat` 优先于 `managed_worker`。
6. **长周期 ACT-R 幂律冷归档**（`actr_retention`，10 条）：验证高频/带 `+1.5` 保护加权的 `decision`/`gotcha` 与 Hermes 长期过程技能在容量上限下免于淘汰，低频陈旧琐事与 OM 噪音工具指针按幂律衰减归档。
7. **3m 热缓存 EDF×cμ 调度与 AoI 合并**（`warm_cache_scheduling`，12 条）：快过期大上下文插队（含 120k-token OM 巨型工具上下文抢占）、AoI 同会话队内覆盖重排堆、多重超 TTL 队尾降级与 Little's Law 并发槽仿真。
8. **对抗安全与重负载回滚完整性**（`adversarial_security`，10 条）：7 条 SecretGuard 测试（拦截 `sk-*`、GitHub PAT、AWS `AKIA*`、PEM 私钥、`Bearer` Token、带密码 DSN，并验证正常 SHA-256 与 `accounts.example.yaml` 零误杀）+ 3 条重负载混合 CRUD 回滚测试（验证 `RollbackConsolidation` 后 `MEMORY.md` 与折叠状态字节级无损恢复及多批次隔离）。

## 数据流与生命周期

`DefaultSuite()` 生成确定性用例集 → M0–M5 评估运行器（规划接入）逐条喂给被测系统并收集 `SuiteOutcomes` → `AggregateReport` 汇总各项指标与延迟分位数 → `RenderMarkdownReport` / `RenderComparisonMarkdown` / `RenderJSONReport` 输出量化对比结论。

## 依赖方向

- 允许：Go 标准库、`contract/dto`、`contract/hub`、`store/memory`、`kernel/memory/consolidate`。
- 禁止：被任何生产代码 import。

## 并发、存储与错误语义

- 全包纯内存无全局可变状态，`DefaultSuite()` 每次返回新切片，天然并发安全且无磁盘读写。
- `BenchmarkSuite.Validate()` 严格校验用例 ID 全局唯一、语言/来源枚举合法、所有闭区间满足 `LineFrom <= LineTo`、拒绝型管辖用例必须声明 `ExpectedErrorCode`。
- 所有指标计算器对空切片、零分母与 `k <= 0` 均有确定性零值或精确定义处理，不产生 `NaN`/`Inf`。

## 扩展方式

- 新增评估用例：在 `datasets.go` 对应维度构造函数中追加结构体，保持 ID 前缀唯一（如 `ssr-*`、`tcu-*`、`rds-*`、`ded-*`、`dot-*`、`actr-*`、`wcs-*`），运行 `go test -v ./test/memory_eval/... -count=1` 校验 `Validate()`。
- 接入真实 SUT（规划）：在 M0–M5 完成后新增独立 runner 文件将真实 `store/memory`、`kernel/memory/consolidate` 运行结果映射为 `SuiteOutcomes`，无需修改本包既有指标定义。

## Review 指南

- 新增用例是否满足 `AGENTS.md §13` 语义化文件名规则（路径不含里程碑编号）。
- L2 判重用例是否同时覆盖正例重复与近义陷阱，避免只测“能合并”而漏测“误合并”。
- Dot 管辖违规计数 `JurisdictionViolationCount` 是否仍将任意越权放行、反回流或优先级违背计为违规（硬门禁为 0）。
- 指标边界（空集、重复检索 ID、超界 `BlocksScanned`）是否保持无 `NaN`/`Inf`。

## 测试与验证

```text
go vet ./test/memory_eval/...
go test -v ./test/memory_eval/... -count=1
go test -bench="BenchmarkMemoryEval" -benchmem ./test/memory_eval/...
```

关键测试文件：`dataset_test.go`、`eval_run_test.go`。

## 文件与函数索引

### `dataset_schema.go`

- `AllCategories() []Category` — 返回全部七个评估维度的稳定有序列表。
- `(s BenchmarkSuite) TotalCases() int` — 返回基准集中的总用例数。
- `(s BenchmarkSuite) CountByCategory() map[Category]int` — 返回按评估维度统计的用例数量映射。
- `(s BenchmarkSuite) Validate() error` — 校验整个基准集的唯一性、范围不变式与必填字段完整性。
- `validateCommonMeta(id string, origin BenchmarkOrigin, lang Language, title string) error`
- `validateEntries(caseID string, entries []MemoryEntryFixture) error`

### `datasets.go`

- `DefaultSuite() BenchmarkSuite` — 返回包含八大维度共 116 条确定性评估用例的标准基准集。
- `buildSingleSessionRecallCases() []SingleSessionRecallCase`
- `buildTemporalConflictCases() []TemporalConflictCase`
- `buildRangeDyadicSearchCases() []RangeDyadicSearchCase`
- `buildSyntheticSparseCorpus(n int) []MemoryEntryFixture`
- `buildSyntheticNoisyOMCorpus(n int) []MemoryEntryFixture`
- `buildSyntheticChineseTechCorpus(n int) []MemoryEntryFixture`
- `buildL2MinHashDedupeCases() []L2MinHashDedupeCase`
- `buildDotJurisdictionCases() []DotJurisdictionCase`
- `buildACTRRetentionCases() []ACTRRetentionCase`
- `buildWarmCacheScheduleCases() []WarmCacheScheduleCase`
- `buildAdversarialSecurityCases() []AdversarialSecurityCase`

### `metrics.go`

- `RecallAtK(retrieved, relevant []string, k int) float64` — 计算前 K 个去重检索结果对相关集合的召回率。
- `PrecisionAtK(retrieved, relevant []string, k int) float64` — 计算前 K 个去重检索结果的精确率。
- `F1Score(precision, recall float64) float64` — 计算精确率与召回率的调和平均。
- `ReciprocalRank(retrieved, relevant []string) float64` — 计算首个命中的相关条目排名倒数（1-based）；未命中返回 0。
- `MeanReciprocalRank(outcomes []RetrievalOutcome) float64` — 计算一组检索结果的平均倒数排名（MRR）。
- `MeanPruningRatio(outcomes []RetrievalOutcome) float64` — 计算 2-adic 位图索引的平均块剪枝率（1 - scanned/total）。
- `ExactMatchAccuracy(outcomes []ConflictOutcome) float64` — 计算时序更新与局部覆写的完全匹配率。
- `PartialPreservationAccuracy(outcomes []ConflictOutcome) float64` — 计算局部歧义修订中保留未冲突事实与原区间的准确率。
- `ContradictionResolutionRate(outcomes []ConflictOutcome) float64` — 计算矛盾消解且遵守置信度守门的成功率。
- `DedupeRates(outcomes []DedupeOutcome) (falseMergeRate, duplicateLeakRate float64)` — 计算 L2 MinHash 判重的误合并率与漏去重率。
- `JurisdictionViolationCount(outcomes []JurisdictionOutcome) int` — 统计 Dot 管辖隔离违规次数（生产门禁必须严格为 0）。
- `RetentionAccuracy(outcomes []RetentionOutcome) (retainRecall, archivePrecision float64)` — 计算 ACT-R 冷归档的必留项召回率与必归档项准确率。
- `SchedulingSummary(outcomes []SchedulingOutcome) (orderAccuracy, coalesceAccuracy, avgWarmCacheHitRate float64)` — 计算 EDF×cμ 调度顺序准确率、AoI 合并准确率与平均热缓存命中率。
- `AdversarialSummary(outcomes []AdversarialOutcome) (passRate float64, secretLeakCount int, rollbackExactRate float64)` — 计算对抗安全与回滚完整性通过率、凭证泄漏计数与回滚字节级精确率。
- `Percentile(samples []float64, p float64) float64` — 使用线性插值计算样本切片的 p 分位数（p ∈ [0, 100]）。
- `ComputeLatencyStats(samples []float64) LatencyStats` — 计算延迟样本的均值、P50、P95、P99 与最大值。
- `AggregateReport(label string, outcomes SuiteOutcomes) BenchmarkReport` — 将一次完整运行的多维结果聚合为 BenchmarkReport。
- `aggregateRetrieval(outcomes []RetrievalOutcome, onLatency func(float64)) RetrievalMetrics`
- `RenderMarkdownReport(r BenchmarkReport) string` — 将单次评估报告渲染为可读的 Markdown 表格。
- `RenderComparisonMarkdown(before, after BenchmarkReport) string` — 渲染优化前后两份报告的量化对比表（Before vs After）。
- `RenderJSONReport(r BenchmarkReport) ([]byte, error)` — 将评估报告序列化为格式化 JSON。
- `evalDirection(delta float64, higherIsBetter bool) string`
- `toStringSet(items []string) map[string]struct{}`
- `uniqueTopK(items []string, k int) []string`

### `dataset_test.go`

- `TestDefaultSuiteIntegrityAndCounts(t *testing.T)`
- `TestRetrievalMetricsCalculators(t *testing.T)`
- `TestConflictDedupeJurisdictionRetentionSchedulingMetrics(t *testing.T)`
- `TestLatencyPercentilesAndReportRenderers(t *testing.T)`
- `assertAlmostEqual(t *testing.T, name string, got, want, tol float64)`

### `runner.go`

- `RunSuite(suite BenchmarkSuite) (*EvalReport, []CaseDiagnostic, error)` — 将全部 7 大维度用例接入真实的 `store/memory` 与 `kernel/memory/consolidate` 执行端到端离线评估。
- `RenderDiagnosticsMarkdown(diags []CaseDiagnostic) string` — 将所有非 PASS（FAIL / BORDERLINE）用例渲染为结构化诊断摘要。
- `runSingleSessionRecallCase(...)` / `runTemporalConflictCase(...)` / `runRangeDyadicSearchCase(...)` / `runL2MinHashDedupeCase(...)` / `runDotJurisdictionCase(...)` / `runACTRRetentionCase(...)` / `runWarmCacheScheduleCase(...)` / `runAdversarialSecurityCase(...)` — 八大评估维度的真实 SUT 执行器。

### `eval_run_test.go`

- `TestMemoryV2BaselineEvaluation(t *testing.T)` — 运行 72 条用例输出 Baseline Markdown 报告、逐例诊断与 L2 MinHash 明细。
- `BenchmarkMemoryEvalHotPaths(b *testing.B)` — 5 条记忆系统热路径（DyadicRangeSearch / MinHashDedupe / EDFQueuePushPop / ArbiterCRUDOps / Tokenizer）性能与分配基准。
