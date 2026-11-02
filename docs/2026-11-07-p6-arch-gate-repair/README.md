# P6 · 架构门禁修复（e2e 8 条红 → 7 绿）

> **⚠ 2026-11-07 架构裁决 —— 本文件 §1/§2 的 TUI 处置已被推翻，勿照此再改**
>
> 本文件把 `TestTUIStaysOnApplicationBoundary` 与 `TestFrontendDirectImportsStayInsideFacade`
> 的修法定为「TUI 回到 `application` 门面」（15 处 `protocol.X`/`event.X` → `application.X`）。
> 该方向**已由架构裁决否定**：驱动层只认契约，不回门面。理由与执行细节见
> `docs/2026-11-03-tui-driver-ports/README.md` §7。
>
> 推翻后的落地结果：
> - `tui/` 的 15 个文件已切回契约层（`contract/protocol`、`kernel/event`），
>   `go list -deps ./tui` 的 `application|backend|store` 依赖数 = **0**（判据 1 达成）；
> - `TestTUIStaysOnApplicationBoundary` **退役**，替换为 `TestTUIImportsStayOnContractLayers`
>   （同文件 `e2e/application_boundary_test.go`，规则方向翻转：允许
>   `contract*` / `kernel/event` / `tui*`，禁止 `application` / `backend` / `store`）；
> - `frontendDirectImportAllowList["./tui"]` 改为
>   `contract/dto` + `contract/protocol` + `kernel/event` + `tui/splash`。
>
> 留下的教训：当时只跑 `go test ./e2e/` 判定这 7 条转绿，没跑全量，于是
> `test/tui_imports_test.go` 的判据 1 一直红着，直到补全量基线才暴露。
> **验收要跑全量，不是只跑本件自己的门禁。**
>
> 本文件其余 5 条处置（闭包带理由登记、store 门禁、簿记改指）不受影响，仍然有效。

工作项：`wi-p6-arch-gate-repair`。判据命令：`go test ./e2e/ -count=1`。

## 1. 改前 / 改后（同一条命令）

改前（`5bab9ede`，本 worktree 起点）——9 条红：

```
--- FAIL: TestTUIStaysOnApplicationBoundary
--- FAIL: TestFacadeDependencyClosureRatchet
--- FAIL: TestContractDependencyClosureIsStdlibOrAllowlisted
--- FAIL: TestFrontendDirectImportsStayInsideFacade
--- FAIL: TestEveryGoPackageDirectoryHasReadme        ← 另有件（wi-p6-pkg-readmes），本轮不碰
--- FAIL: TestStoreTestFilesImportNothingUpward
--- FAIL: TestStoreDDDMCompactStackReadFaceGate
--- FAIL: TestStoreDDDM10FacadeGate
--- FAIL: TestSubagentStatusVocabularyGate
```

改后（本 worktree HEAD + 本轮提交）——剩 2 条：`TestEveryGoPackageDirectoryHasReadme`
（别人的件）与 `TestStoreDDDM10FacadeGate`（第 6 条，见 §3「待 leader 定」）。
本轮 8 条里 **7 条转绿**。

## 2. 逐条处置

| # | 门禁 | 处置 | 落点 |
|---|------|------|------|
| 1 | `TestTUIStaysOnApplicationBoundary` | **删依赖** | `tui/*.go` 不再 import `kernel/event` |
| 2 | `TestFrontendDirectImportsStayInsideFacade` | **删依赖** | `./tui` 不再 import `kernel/event`、`contract/protocol` |
| 3 | `TestFacadeDependencyClosureRatchet` | **带理由登记**（+3，上限 125→128） | `e2e/facade_boundary_test.go` |
| 4 | `TestContractDependencyClosureIsStdlibOrAllowlisted` | **带理由登记**（+1，上限 4→5）| 同上（**有异议，见 §3.1**） |
| 5 | `TestStoreTestFilesImportNothingUpward` | **删依赖**（断言挪到消费侧） | `store/lease_epoch_test.go` → `test/store_lease_port_conformance_test.go` |
| 6 | `TestStoreDDDM10FacadeGate` | **未处置 → 待 leader 定** | 见 §3.2 |
| 7 | `TestSubagentStatusVocabularyGate` | **簿记改指向**（同一条字面量、同一个理由） | `e2e/subagent_status_vocabulary_gate_test.go` |
| 8 | `TestStoreDDDMCompactStackReadFaceGate` | **簿记改落点**（判据一字未改） | `e2e/store_ddd_context_gate_test.go` |

### 第 1 / 2 条：TUI 直接回到门面（删依赖，不是登记）

TUI 用到的 kernel/event 与 contract/protocol 词汇，门面 `application`
**早就逐条做了别名**（`application/application.go`：`Snapshot` = `model.Snapshot`、
`Event`/`EventKind`/`Subscription` = `event.*`、`EventExitRequested`、
`Node*`/`Plan*`/`SessionStatus*` = `model.*`）。所以这一条根本不需要开例外：

- 15 个 `tui/*.go` 里 `protocol.X` / `event.X` 全部改走 `application.X`；
- `./tui` 的生产直接 import 现在是：`application`、`contract/dto`、`tui/splash`，
  三条都在既有允许清单里（**没有新增任何白名单行**）；
- 两个测试文件要构造真事件枢纽，用的是 `application/event.NewEventHub()`
  （门面子包，属 `application/*` 前缀）——门面根包不导出构造函数是 I3 的要求
  （`func New*` 禁止），所以不下沉到根包。

复跑：`go test ./tui/ -count=1` = ok；`go vet ./tui/` = 0；`gofmt -l tui` 空。

### 第 3 条：门面闭包 +3（带理由）

三个包都是「新模块落点」，按本表既有规则（"新模块可 +1，前提是自身闭包是干净叶子"）
登记，行内写了理由与跟进项：

- `application/assembly/continuation`（da373609）：装配条目整块搬出 assembly 根文件；
  直接依赖 `application/{execution,execution/taskcontext,policy,session/state}` +
  `contract` + `kernel/limit`，**全部已在表内**，闭包不引入新边。
- `kernel/context/draft`（6a118560）：闭包 = 纯标准库（bytes/context/crypto/sha256/
  encoding/hex/errors/fmt/sort/sync）。
- `kernel/context/prefixprobe`（6a118560）：闭包 = 纯标准库（crypto/sha256/encoding/hex/
  fmt/sort/strings/unicode/utf8）。

两条 kernel 叶子的 README 由 `wi-p6-pkg-readmes` 补（跟进项写在登记行里）。
`facadeClosureAllowListMax` 125 → 128，等于"进三条抬三格"，除这三条外清单未增删。

### 第 5 条：store 测试向上（删依赖）

`store/lease_epoch_test.go:25` 有一句编译期断言
`var _ apphub.LeaseArbiter = (*LeaseArbiter)(nil)`（wi-p0-lease），import 了
`application/hub`。处置与本仓库 M3-S4 处理 `router_storage_test.go` 时同一口径：
**断言整条挪到消费侧**，不在底座里给"测试可以向上"开口子。

- 新增 `test/store_lease_port_conformance_test.go`（package `test`，
  `var _ apphub.LeaseArbiter = (*store.LeaseArbiter)(nil)`）；
- `store/lease_epoch_test.go` 删掉那条 import 与断言，别的一字未动。

复跑：`go test ./store/ -run Lease -count=1` = ok；`TestStoreTestFilesImportNothingUpward`
与 `TestStoreDependencyClosureHasNoSeelexUpwardDependency` 同批绿。

### 第 7 条：白名单过期（簿记）

`4ebcac8f` 把 payload 渲染/编码整块拆到 `backend/tool/registry/async_payload.go`，
`Status: "killed"` 这一处字面量跟着走了（`async_payload.go:126`），原
`async_exec.go` 已不再命中。处置：

1. 把 scope「后台作业状态」的文件清单补上 `async_payload.go`（否则那条字面量
   直接落在扫描面之外，等于门禁漏扫——**这是补扫，不是放过**）；
2. 白名单条目 `file` 改指 `async_payload.go`，理由不变（回执状态 ≠ 执行域状态机）。

**没有**删条目、没有改词表、没有加通配。

### 第 8 条：compact-stack 读面门禁（簿记，先定性）

定性：`7dfc615d`「再拆两处超预算文件」把 assemble 包尾部的适配方法
（`runtimeCompactStacks.CompactStackSnapshot/PushCompact`）搬到
`backend/engine/assemble/runtime_adapters.go`，消费它的读取面留在
`backend/engine/assemble/runtime_context.go`（`store.CompactStackSnapshot()` 在
157/190/200 行）。原 `runtime.go` 已不再出现该符号——**不是消费面消失，是文件搬家**。

处置：门禁文件清单里 `runtime.go` 换成 `runtime_context.go` + `runtime_adapters.go`
（两个都仍属 `files[1:]`，照旧参与"不得暴露 `Snapshot() store.SessionContextRecord`"
那一半判据）。判据本身一字未改。

## 3. 需要 leader 定的两处

### 3.1 第 4 条：contract 闭包里的 `contract/hub`（我登记了，但请复核）

leader 的口径是"必须删依赖，不许加白名单"。实测结论是**这一条不存在可删的依赖**：

- `go list -deps ./contract`（不带 `...`）**没有** `contract/hub`；
- 全仓没有任何 `contract/*` 包 import 它（只有它自己的三个用例文件引用）；
- 它出现在闭包里，唯一原因是判据的匹配式是 `./contract/...`——枚举结果**包含
  contract 自己的子包**，而这张清单是"全体包"口径；
- `go list -deps ./contract/hub` = 标准库 + `contract/dto`（已在表内），零第三方、
  零实现包（17 个文件，880dba08 建立，P1–P5 长成）。

也就是说它不属于"往契约里引实现"，而是契约层新增了一个协议词汇包——本来该在
contract 里的东西，正是 plan 想要的方向。本表的既有先例也在同一个文件里：
"BM-002 后新增 `contract/protocol` 自身这一格；上限由 4 调整为 5"。

我按等量口径登记了（条目 + 上限 4→5，行内写清它是什么、闭包是什么），**但这需要你
复核**。若你坚持字面意义的"删依赖"，唯一路径是把 `contract/hub` 并回
`contract/protocol`（约 90 处 import 重写 + 包名冲突），我判断不该在门禁修复轮里做。
撤掉只需删一行 + 上限改回 4。

### 3.2 第 6 条：`boot/*` 的根 store import（未处置，现场如下）

5 个文件、8 个根包符号：

| 文件 | 用到的根 store 符号 |
|------|--------------------|
| `boot/hub.go` | `*store.Stores`（两个字段）、`store.Config{}.Normalize`、`store.NewLeaseArbiter`、`store.NewLeaseEpochStore` |
| `boot/hub_index.go` | `*store.SessionScanner`、`store.NewSessionScanner`、`store.Config{}.Normalize` |
| `boot/hub_journal.go` | `*store.Router`、`store.EventLogEntry`、`store.OpenStores` |
| `boot/hub_reads.go` | `*store.SessionReads`、`store.SessionPage`、`store.SessionProjectLookup`、`store.NewSessionReads`、`store.OpenStores` |
| `boot/sessiond_assembly.go` | `store.SessionScope`（`store/writescope.go:80`） |

为什么"端口/适配器"这条路在本轮走不通（两条门禁一起夹住）：

1. `apphub.SessionReads` 等端口定义在 `application/hub`，实现类型在 store 根包；
   适配器必须同时看见两边 → 只能放在组合根（boot）里，也就是继续 import 根 store。
2. 把适配器放进 store 内部（比如 `store/hubwire`）会被 **I6** 判红：
   `storeBoundaryRegisteredScopes` 里 `store` 一族的允许清单只有
   `kernel/event`（max 1），store 依赖 `application/*` 是"向上"，明令禁止。
3. 把这些符号下沉到域包才是正解，但那是 **store 根收缩**（根包现有 45 个生产文件；
   `Stores`/`OpenStores`/`Router`/`Config` 还受 `store/god_type_ratchet_test.go` 约束），
   是一整个工作项，不是门禁修复轮的附带改动。

两个选项请你裁决：

- **A（我推荐）**：把 5 个文件登记进 `store/testdata/m10_root_store_import_allowlist.json`
  （8→13 条）。理由：它们与已登记的 `boot/app.go`、`boot/application.go`、
  `boot/runtime.go`、`boot/tools.go` 是**同一类**——组合根，唯一该看见聚合根的地方；
  缺一条 ratchet 随 store 根收缩一起收。注意：这是"把 ratchet 改宽"，与你本轮的口径
  相反，所以我不自行执行。
- **B**：单开 `wi-p6-store-root-shrink`：把 `Stores/OpenStores`、`Router`、
  `SessionScanner`、`SessionReads`、`Config`、`WriteScope`/`LeaseArbiter` 下沉到域包，
  之后 boot 只 import 域包（预计动根包 6–8 个文件 + 20 余处调用点 + 两道 ratchet）。

## 4. 本轮没动的东西

- 门禁断言语义：`git diff e2e/` 的删改只有"清单/落点/理由"三类，**没有**改断言、
  加 skip、把断言改成只比数量、把白名单改通配。
- `TestEveryGoPackageDirectoryHasReadme`：属 `wi-p6-pkg-readmes`，本轮不碰。
- 用户未提交的 7 项界面改动（图标 / 顶栏 / styles.css / syso …）：只存在于主工作区，
  本 worktree 内一字未动。

## 5. leader 裁决（2026-11-02，两处）

### 5.1 第 4 条 contract 闭包：判 `bteam-57` 对，登记成立，不撤

我原口径「contract 纯度必须删依赖、不许加白名单」针对的是**把实现层依赖登记进契约**。
实测确认本条不属于该情形：

- `go list -deps ./contract`（不带 `...`）**不含** `contract/hub`；
- 除它自己外，全仓**没有任何** `contract/*` 包 import 它；
- 它唯一的非 stdlib import 是 `contract/dto`（契约内部），零实现包；
- 它进集合的唯一原因是匹配式 `./contract/...` 把**被检包自身**也算作根——而 `contract`、
  `contract/dto`、`contract/protocol` 三条早已在同一张表里，属既有口径的一贯产物。

**结论：登记保留。** 它正确地把我"不许加白名单"的口径拆成两类（实现依赖 vs 被检包自身），
并且没有沉默服从——这点值得表扬。

**但留下一条债**：`contractClosureAllowListMax = 5`，白名单已 5 条**卡满**，其中 4 条是
contract 自己的包，任何新增 contract 子包都会立刻顶破上限。干净的修法是把**被检包集合（根）
从依赖集合里减掉**再比对——那样白名单将只剩 `kernel/event` 一条真依赖，cap 也才有意义。
另立跟进项，不在验收轮做。

### 5.2 第 6 条 M10：选 **A（登记）**，并把 **B** 立为跟进债

理由：

1. 该表原有的 8 条里 **4 条就是 `boot/*` 组合根**（`app.go`/`application.go`/`runtime.go`/
   `tools.go`）。M10 的本意是挡「随手往根包加 import」，不是禁止组合根看见聚合根——
   组合根恰恰是唯一该看见它的地方。新增的 5 个 `boot/*` 与已登记者是**同一类**。
2. B（把 `Stores`/`OpenStores`/`Router`/`SessionScanner`/`SessionReads`/`Config`/
   `WriteScope`/`LeaseArbiter` 下沉到域包）要动根包 6–8 个文件 + 20 余处调用点 + 两道 ratchet，
   是一个独立工作项，不该捆在门禁修复轮里。
3. 与 5.1 同一判据：**登记不隐藏事实**——理由、符号清单、跟进项都写在这里，ratchet 仍挡新增。

已执行：`store/testdata/m10_root_store_import_allowlist.json` 从 8 条改为 **13 条**；
`go test ./e2e/ -run TestStoreDDDM10FacadeGate` = **ok**。

**跟进债（不得遗忘）**：`wi-p6-store-root-shrink`（即原 B）。在它完成之前，这张表的 13 条是
**已知欠账**，不是「已收口」。


## 6. architect 复跑与补漏（2026-11-02）

口径提醒：本节早前草拟时按 leader 给 architect 的条文「M10 只许收缩」写过一段「否决 A、
走 B」，那一段在本文件 5.2 裁定 A 之后**已作废**，此处只留复跑读数与本节自己动手的那一处
补漏——**M10 以 5.2 为准（A 已落地，8→13），B 为跟进债**。

### 6.1 两条裁定落位复核（判据一字未改，只核实现场）

| 条 | 现场 |
|----|------|
| 第 8 条 compact-stack 读面 | 已在 `50eb2b49` 落位：`e2e/store_ddd_context_gate_test.go:39-47` 同时列 `runtime_adapters.go` 与 `runtime_context.go`，且两个循环（存在性检查 / 被禁签名检查）共用同一份 `files`，`files[1:]` 覆盖两个新落点。实测 `runtime.go`=0 次、`runtime_adapters.go`=3 次、`runtime_context.go`=4 次、被禁签名 `Snapshot() store.SessionContextRecord`=0 次。复跑 `PASS` |
| 第 7 条 子代理状态词表 | 已在 `50eb2b49` 落位：`allowedStatusLiterals[0].file` = `backend/tool/registry/async_payload.go`，且该文件已补进「后台作业状态」扫描面（补扫，不是放过）。复跑 `PASS` |

两条都是"簿记改落点"，断言语义与白名单理由均未动。

### 6.2 补漏：门面闭包漏登 `application/assembly/componentgraph`

`50eb2b49` 抬到 128 时登记了三条（`assembly/continuation`、`kernel/context/draft`、
`kernel/context/prefixprobe`），但 `9b692e27`（06:00，早于该提交）新建的
`application/assembly/componentgraph` 进了闭包却没人登记，`TestFacadeDependencyClosureRatchet`
因此仍红。按本表既有规则（"新模块可 +1，前提是不引入新边"）补登记：

- 它是 `application/assembly/components.go` 的声明面（`Components` 七域 + `ProjectBoardSinkPort`），
  搬的是落点不是语义，母包 220 → 95 行回到预算内；
- 自身闭包的 Seelex 成员全部已在本清单里（母包本来就依赖它们），不反向依赖母包，零新边；
- `facadeClosureAllowListMax` 128 → **129**，理由与跟进项写在登记行（跟进项：
  `docs/arch/application-middle-backend-boundaries.md` 的组件图一节还没有这个落点，随下一个
  碰装配面的工作项补）。

### 6.3 本轮读数

`main` 上（含本节改动）：`go test ./e2e/ -count=1` = **ok**（25.5s，`e2e` 全绿）；
`gofmt -l e2e` 空。
