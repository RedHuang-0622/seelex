# P6 · store 根收缩（`wi-p6-store-root-shrink`）

工作项来源：`wi-p6-arch-gate-repair` §5.2 裁定 A 的跟进债（见
`docs/2026-11-07-p6-arch-gate-repair/README.md` §5.2）。本轮把 M10 从「登记止血」
推进到「实质收缩」，但**没有一次做完 8 个符号**——下面第 2 节逐个写明卡在哪，
这是本轮要交回 leader 的主要事实。

## 1. 落地的收缩（改后读数）

### 1.1 符号归位

| 符号 | 原落点 | 新落点 | 说明 |
|------|--------|--------|------|
| `WriteScope` | `store/writescope.go` | `store/session`（`writescope.go`） | 真搬，根包不再有该类型 |
| `HostRole` / `HostRoleHub` / `HostRoleSessiond` | 同上 | 同上 | 同上 |
| `ErrCrossSessionWrite` | 同上 | 同上 | `errors.Is` 判据身份不变 |
| `SessionScope` / `HubScope` | 同上 | 同上 | 便捷构造 |
| `Config` / `Config.Normalize` | `store/sessionstore.go` | `store/session`（`config.go`） | 落点口径 `<defaultPath>/sessions-json` 仍只有这一处 |
| （留在根包）`guardWriteScope` | `store/writescope.go` | `store/writescope.go` | 签名带 `*storeEngine`，是引擎内部写前判据，搬走就要把引擎字段交出去 |

**没有留任何兼容别名**：根包的 `WriteScope`/`HostRole…`/`Config` 是**物理删除**，
调用点全部改指域包。`grep -rn "store\.\(WriteScope\|HostRole\|ErrCrossSessionWrite\|SessionScope\|HubScope\|Config\)\b"`
在改后为空（唯一例外是注释文字）。

### 1.2 M10 允许清单：13 → 12

改前/改后差集（`store/testdata/m10_root_store_import_allowlist.json`）：

```text
- boot/sessiond_assembly.go     （原来只用 store.SessionScope，现在用 storesession.SessionScope）
count: 13 → 12
```

同时把门禁里那条**松上限**一起下调：`e2e/store_ddd_m10_facade_gate_test.go` 的
`len(productionImports) > 80` → `> 12`（精确成员比对已经钉住集合，80 只是给"多一个
文件顺手 import 根 store"留余量）。这是收缩方向，不是放宽。

`boot/` 里仍然 import 根 `store` 的文件（4 个，均已在 allowlist）：`hub.go`、
`hub_index.go`、`hub_journal.go`、`hub_reads.go`；`sessiond_assembly.go` 已清零。

### 1.3 调用点改动量

| 面 | 文件数 | 说明 |
|----|--------|------|
| `store/` 生产 | 5（`sessionstore.go`、`stores.go`、`json_layout.go`、`module_heads.go`、`writescope.go`） | 类型名 + `Open` 签名 |
| `store/` 测试 | 16 | `Config{}`/`WriteScope`/`ErrCrossSessionWrite`/`SessionScope` 加包前缀 |
| `boot/` | 4（`hub.go`、`hub_index.go`、`runtime.go`、`sessiond_assembly.go`） | `InitStoreScoped` 的 scope 参数类型改域包 |
| `test/` | 2（`sessiond_driver_test.go`、`sessiond_recover_process_test.go`） | `Config{}.Normalize` → `storesession.Config{}` |
| 新增 | 2（`store/session/config.go`、`store/session/writescope.go`） | 真实现，非转发 |

### 1.4 判据读数（本 worktree 实测）

```text
go build ./...                                   = 0
go build -tags gui ./...                         = 0
go vet ./...                                     = 0
go test ./store/ -run 'M10|GodType|DependencyClosure' -count=1  = ok (3.911s)
go test ./e2e/ -run 'TestStoreDDDM10FacadeGate' -count=1        = ok (0.681s)
go test ./e2e/ -count=1                                          = ok (34.133s，全部 e2e 门禁绿)
go test ./boot/ ./store/ -count=1                                = ok (6.189s / 150.259s)
gofmt -l store boot                              = 空
```

`M10` 允许清单的**陈旧条目**检查也顺带成为本次的判据：门禁会为"不再 import 根 store
却还在清单里"的文件报错，所以 13 → 12 不是手动记账，是被判据逼出来的。

## 2. 本轮**没有**下沉的 6 个符号：逐个现场

原则：不是"时间不够"，每一个都指到具体行。原工作项写的"正解是下沉到域包"是对的，
但其中 4 个符号的**实现**长在根包的未导出机制上，下沉必须先动那些机制。

### 2.1 `Router` —— 被 god_type ratchet 按名字钉住（工作项允许的"停下来"条件）

- `store/god_type_ratchet_test.go:41` 的 `godTypeNames` 里第一条就是 `"Router"`；
  同文件的 `TestGodTypeMethodSurfaceOnlyShrinks` 有两条硬判据：
  `本包没有声明类型 %s：类型搬走必须同步基线`、`基线登记了未受 ratchet 管理的类型 %s`。
  也就是说：把 `Router` 搬出根包 = 这道门禁必须改 `godTypeNames` 或改基线，
  **正是工作项禁止的"自行放宽那道门禁"**。
- 次生耦合：`Router` 的方法面记录在 `store/testdata/god_type_methods.json`，方法实现
  通篇用 `jsonRepository`/`storeEngine` 的未导出字段（`repository`、`opsMu/opsCond`
  由 `store/stores.go:67` 直接构造 `&Router{repository: repository}`）。

→ 结论：`Router` 的落点变更属于 **god_type 拆分**工作项（先让 `Router` 可被外部构造、
方法面继续下沉），不该在"根包收缩"这一件里顺手改门禁。

### 2.2 `Stores` / `OpenStores` —— 组装的是根包未导出内部

`store/stores.go` 的 `OpenStoresScoped`（第 52 行起）做了四件只有根包能做的事：

```text
:62  jsonRepository, ok := repository.(*jsonRepository)   // 断言未导出具体类型
:67  router := &Router{repository: repository}            // 填未导出字段
:69  layout := jsonRepository.layout                      // 未导出字段
:76  leaseEpochs := NewLeaseEpochStore(jsonRepository.root)
```

另有 `artifactScopeResolver` / `rolePermissionLayout` 两个适配器同样只认
`*jsonRepository`（`:105`）。要搬到 `store/bundle` 之类的新包，根包必须先交出
"仓库 → 布局/根路径"的公开面，而那等于把 `jsonRepository` 的字段面公开——是同一件事
的另一个名字，不是收缩。**必须先做 2.1（`Router`/`jsonRepository` 拆分）。**

### 2.3 `SessionScanner` —— 依赖 9 个根包未导出机制

`store/session_scan.go` 读盘用的是根包的模块 head 解码与事件库读取：

```text
:186  var envelope moduleHeadFile            （module_heads.go 未导出类型）
:190  decodeHeadPayload[messageHead](envelope)（未导出泛型函数 + 未导出类型）
:211  readEventLogFilePresent(...)           （event_store.go 未导出函数）
:243  readEventLogFile(...) / :262 mergeEventLogEntries(...)
:211  frameworkEventLogFile / frameworkEventLegacyFile（sessionstore.go 未导出常量）
```

这三组机制同时被 `Router.ReadFrameworkEvents` 等生产路径使用，**不能搬走、也不该
为它开公开面**（开面就是"把债务换个名字"）。正解是把"事件库读法"先下沉成
`store/journal`（scanner 与 `Router` 共用），`SessionScanner` 才有落点。

副产品：`Config` 归位后 `boot/hub_index.go` 只剩 `store.NewSessionScanner` 一处依赖，
**它离清零只差这一步**。

### 2.4 `SessionReads` / `SessionPage` / `SessionProjectLookup` —— 打穿 `Router` 内部

`store/session_reads.go` 的 `page` 路径：

```text
:136  reads.router.withRepositoryAt(...)      // 未导出方法
:137  repository.(*jsonRepository)            // 未导出类型
:142  jsonRepository.sessionDir(key)          // 未导出方法
:156  engine.readMessageHead(key)             // storeEngine 未导出方法
:187  engine.pageHistoryRows(key, ...)        // 未导出（LRU 摘要行补位判据）
:215  reads.router.jsonRepository()           // 未导出
```

且判据文件 `store/session_reads_test.go` 用 `OpenStores` + `NewCommitWriter` +
`stores.Router` 造真数据（可以直接改成 `package store_test` 形式），但实现侧的
6 个未导出调用点决定了：**`SessionReads` 只能跟着 2.1 一起走**（先把 `Router` 的
读面收敛成公开方法，或把 page 逻辑下沉到 `store/session` 的读取器）。

### 2.5 `LeaseArbiter` / `LeaseEpochStore`（`NewLeaseArbiter` / `NewLeaseEpochStore`）

唯一的生产消费点是 `boot/hub.go:353`，而同一函数还要 `store.OpenStores` 与
`*store.Stores`（2.2）。单独搬这两个类型**不会让任何一个 boot 文件的 import 清零**，
只会多一次搬迁成本。建议与 2.2 同批做。

## 3. 建议的后续拆分顺序（每步都能单独验收）

1. **`wi-p6-journal-sink`**：把事件库读法（`readEventLogFilePresent` /
   `readEventLogFile` / `mergeEventLogEntries` + 两个文件名常量）与模块 head 解码
   （`moduleHeadFile` / `decodeHeadPayload`）下沉 `store/journal`，`Router` 与
   `SessionScanner` 改为消费它 → `SessionScanner` 随之下沉 `store/scan`，
   `boot/hub_index.go` 清零（12 → 11）。
2. **`wi-p6-router-godtype`**：`Router` 方法面继续下沉 + 提供外部可构造入口（要动
   `god_type_methods.json` 基线，属 ratchet 工作项，需要 leader 明确授权）。
3. **`wi-p6-store-bundle`**：`Router` 可外部构造之后，`Stores`/`OpenStores`/
   `LeaseArbiter`/`LeaseEpochStore` 一次搬到组合包，`boot/hub.go`、`hub_journal.go`、
   `hub_reads.go`、`runtime.go` 先后清零（12 → 8 以下）。
4. **`SessionReads`** 随第 2/3 步的读面公开一起下沉。

## 4. 本轮没做的事（纪律声明）

- 没有改任何 ratchet 的断言语义、没有加 skip、没有把白名单改通配；
- 没有为"让 boot 少改"在根包留转发函数或 `type X = Y` 别名；
- 没有动 `store/god_type_ratchet_test.go`、`store/testdata/god_type_methods.json`、
  `e2e/store_boundary_test.go` 的 I6 允许清单；
- 唯一改动的门禁字面量是 1.2 的**上限下调**（80 → 12），方向是收缩；
- 用户主工作区里未提交的 7 项界面改动：本 worktree 内一字未动。
