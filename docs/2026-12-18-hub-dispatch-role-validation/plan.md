# hub 批量派发路径（dot.dispatch.create）的角色识别语义对齐

> 一次性工作包（docs/YYYY-MM-DD-topic/plan.md）。本文是执行者的验收清单，不是既成事实的说明书；
> 落地状态以代码与测试为准。

- 批次日期：2026-12-18
- 触发裁决：用户 2026-12-18「子代理派发时指定的 role 必须真的存在；不存在就直接报错，不能回退到
  `general-purpose` 后照常派发」；同日补充「workeragent 的派发也是一样的，这俩应该除了 role 注入的
  不同之外其他都相同吧，并且子代理派发支持一次性派多个子代理」。
- 范围：hub 批量派发路径 `dot.dispatch.create`（`application/hub/server/dot_dispatch_rpc.go`）与
  `boot/hubapp/hub_roles_test.go`。工具路径 `session_spawn`（`backend/tool/registry/child_sessions.go`）
  由另一批改动落地，本批**只读不改**。

## 0 工程纪律

1. **契约先行**：对外契约（批次回执结构、事件序列、账本口径、`contract/**`）逐字不变；本批只改
   一条判定语义——「角色显式指定但不成立时怎么办」。
2. **先红后绿**：先写会失败的用例（§6 有首次失败原文），再改实现，再绿。
3. **一份判据**：角色是否成立只有一份判据（`backend/tool/registry/child_sessions.go:260`
   `checkSubagentRole` → `backend/engine/agentprofile` 的 `ResolveForDispatch`）。hub 侧**不建**
   第二份角色名单 / 正则 / 字符串匹配；只允许「不成立时怎么办」这一层策略分叉（与工具路径同构）。
4. **删除顺序**：先删「回退 general-purpose + fault 日志后照常落账」的分支，再落新策略；旧符号
   `resolveDispatchWorkerRole` 零引用（反孤立门禁见 §5）。
5. **依赖边界**：`application/hub/server` 不 import `backend/**`（应用层只认端口）；判据经
   **已注入的窄端口** `Options.ResolveSubagentRole` 到达（端口定义在
   `application/hub/server/server.go:200`，实现在 `boot/hubapp/hub_roles.go:32`，组合根装配点
   `boot/hubapp/hub.go:525`）。本批**不新增**依赖边、不改端口签名。
6. **文件单车道**：本批只改 `application/hub/server/dot_dispatch_rpc.go`、该包内相关测试、
   `application/hub/server/server.go`（端口注释，D5）、`boot/hubapp/hub_roles_test.go`（定点）、
   `boot/dotsessiondapp/sessiond_dot_dispatch.go`（dot 客户端回执口径，D4）与
   `backend/tool/registry/README.md`（hub 路径 bullet，不整文件重写）及本工作包文档。
7. **禁止项**：不 commit / push、不 clean / release、不动 `.seelex/`、不读改 `config/*.yaml`。
8. **兼容语义**：本批是**行为收紧**（显式点名不成立的角色从「静默回退」改为「直接报错」）；未点名
   角色的 Worker 行为不变（回退 `general-purpose` 照常派发）。

## 1 灵感 + 模型

### 1.1 外部灵感来源

- **GitHub Actions / Kubernetes 的「引用不存在的资源 = 立刻失败」**：显式声明的依赖（`image:` /
  `configMap:`）解析不到时，编排器**拒绝调度**，而不是塞一个默认值继续跑。Seelex 的对应物就是
  管家显式点名的 `role_id`：它是一个「声明」，不是「建议」。
- **编译器对未定义符号的处置**：拼错的类型名不是「当成 any 继续编译」，而是编译期错误。子代理
  角色拼错同理——继续跑等于替调用方编了一个工种。

### 1.2 目标领域模型（愿景）

派发一条指令时，管家对每个 Worker 说的是「**这个活归哪个工种**」。这句话有两种形态：

- **点名了**（`role_id="backend-coding"`）：这是一个承诺——工种必须真实存在且可派发。做不到就是
  管家（或模型）判断错了，**当场说清楚**，而不是悄悄换一个工种开工。
- **没点名**（`role_id=`）：这是「随便哪个通用工种都行」——落到 `general-purpose`（不会裸跑：
  空装配的子会话没有 system prompt、没有 plugins）。

因此模型是：**角色是一个「有名字的承诺」**。承诺兑现不了 = 这次派发没发生（不建会话、不落账），
并且必须说清楚「谁、哪个名字、为什么兑现不了」。

### 1.3 要达到的效果（可验收）

1. 批量派发中某个 Worker 点名了不存在的 role → 该 Worker **零落账、零会话**；同批其它 Worker
   **照常派发**（一个失败不阻断整批）。
2. 报错点名：第几个 Worker、点名的 role、目录给出的理由；「不存在」与「存在但不可派发」可区分。
3. 没点名 role 的 Worker 照常派发，生效角色 `general-purpose`。
4. 工具路径与 hub 路径在「角色是否成立 / 是否回退 / 失败后落不落账」上语义一致。

### 1.4 伪代码（判定与调用链的关键分支）

```text
// application/hub/server/dot_dispatch_rpc.go（策略层，判据在端口那一侧）
planDispatchWorkers(workers, resolve):
    for each worker i:
        roleID = trim(worker.role_id)
        if resolve == nil:                 // 未装配角色目录：无从比对
            effective, fault = roleID, ""  //   如实按请求落账，不编造也不误拒
        else:
            effective, fault = resolve(roleID)   // 唯一判据（checkSubagentRole）
        if fault != "":                   // 角色不成立（语法非法/不存在/不可派发）
            rejections += {i, roleID, workspaceID, fault}   // 派发前拒绝：零落账
            continue                     //   不派会话号、不建会话、不落账
        if trim(effective) == "": effective = roleID
        sessionID = newSessionID()       // 只给通过校验的 Worker 派号
        plans += {i, sessionID, spec(roleID=effective, workspaceID, prompt)}

handleDotDispatchCreate(params):
    plans, rejections = planDispatchWorkers(params.workers, opts.ResolveSubagentRole)
    if len(plans) == 0:
        return error(rejections)         // 一个都派不出去：整单不落账、不建会话
    record = board.Create(plans)         // 账本里只有通过校验的 Worker
    for worker in record.workers:
        spawnDispatchWorker(worker)       // 建档 + Wake + 投首回合
    if len(rejections) > 0:
        return error(rejections, 已派发数, 派发号)   // 明确报错；同批其它 Worker 已照常派发
    return {record}                      // 回执结构逐字不变
```

### 1.5 采用的设计模式

| 模式 | 解决什么问题 |
|---|---|
| 端口 + 依赖倒置（消费方定义端口、组合根注入实现） | 判据留在 `backend/tool/registry` 一份；`application/hub/server` 不 import `backend/**`，依赖边不新增 |
| 判据 / 策略分离（criterion vs policy） | 「角色是否存在」是判据（一份）；「不成立时怎么办」是调用点策略（工具路径=拒绝，hub 路径=逐项拒绝） |
| 计划（plan）与执行（execute）分离 | 派发前先把一批请求分成「照常派发」与「派发前拒绝」两拨，副作用只发生在计划之后 |
| 早期失败（fail fast at the boundary） | 拒绝发生在建会话 / 落账之前，不留「先建后报错」的残局 |

### 1.6 需要改动的文件（分层清单）

| 层 | 文件 | 改动 |
|---|---|---|
| 应用层（协议翻译 + 策略） | `application/hub/server/dot_dispatch_rpc.go` | 删旧 `resolveDispatchWorkerRole`；新增 `planDispatchWorkers` / `dispatchRoleRejectionError` / 两个结构体；改 `handleDotDispatchCreate` |
| 应用层（测试） | `application/hub/server/dot_dispatch_role_test.go` | 旧用例翻新为三条策略用例 + 一条端到端用例 |
| 组合根（判据注入） | `boot/hubapp/hub_roles.go`（**未改**） | 已是同一判据的转调（`toolreg.ResolveSubagentRole` → `checkSubagentRole`） |
| 组合根（测试） | `boot/hubapp/hub_roles_test.go` | 端口契约改名 + 理由可区分 + 未点名缺省 + 真实判据端到端 |
| 应用层（端口注释，D5） | `application/hub/server/server.go` | `Options.ResolveSubagentRole` 注释改为「fault 非空 = 角色不成立，调用点派发前拒绝」 |
| 客户端消费口径（D4） | `boot/dotsessiondapp/sessiond_dot_dispatch.go` | `dotDispatchWorkersReply` 去掉旧「已回退通用子代理并完成派发」文案；回执 Worker 数少于请求数时不按位对齐、原样交回 |
| 文档 | `backend/tool/registry/README.md` | 新增「hub 批量派发路径」bullet（旧口径已过时） |
| 文档 | 本文件 | 设计与验收清单 |

## 2 调研依据与架构

### 2.1 外部条款摘要（本批依据的既有事实）

- 用户裁决（2026-12-18）：指定 role 必须真的存在；不存在就报错，不回退后照常派发。
- 用户补充（2026-12-18）：worker agent 的派发与子代理派发，除 role 注入方式外语义应相同；批量
  派发时单个无效项不得阻断同批其它项。
- 仓库既有事实：工具路径已落地 `resolveStrictSubagentRole`（`child_sessions.go:296`），
  `scopedSessionSpawn`（`:329`）在 `Spawn` **之前**拒绝、不建子代理、不落"失败但仍派发"的记录。

### 2.2 包级架构（mermaid）

```mermaid
graph LR
  subgraph 调用方
    DOT[Dot 管家<br/>dot_dispatch_workers 工具]
    SESS[session_spawn 工具]
  end
  subgraph 判据层backend
    REG[backend/tool/registry<br/>checkSubagentRole 唯一判据]
    AP[backend/engine/agentprofile<br/>Registry.ResolveForDispatch]
  end
  subgraph 组合根boot
    HR[boot/hubapp/hub_roles.go<br/>hubRoleResolver]
    WIRE[boot/hubapp/hub.go:525<br/>装配点]
  end
  subgraph 应用层application
    SVR[application/hub/server<br/>dot_dispatch_rpc.go<br/>planDispatchWorkers 策略]
    PORT[application/hub/server/server.go:200<br/>Options.ResolveSubagentRole 窄端口]
  end

  DOT -->|dot.dispatch.create| SVR
  SESS -->|profile 参数| REG
  SVR --> PORT
  WIRE --> PORT
  HR -->|实现端口| PORT
  HR -->|toolreg.ResolveSubagentRole| REG
  REG -->|目录查询| AP
  REG -.->|resolveStrictSubagentRole 拒绝| SESS
```

依赖方向：应用层只认端口（`Options.ResolveSubagentRole`），判据实现在组合根注入；
`backend/tool/registry` 不 import `backend/engine`（冻结台账），目录查询经窄端口透传。

### 2.3 数据流 / 时序（mermaid）

```mermaid
sequenceDiagram
  participant DOT as Dot 管家
  participant HUB as hub server<br/>handleDotDispatchCreate
  participant PORT as Options.ResolveSubagentRole
  participant DIR as agentprofile 目录<br/>(ResolveForDispatch)
  participant BOOK as 派发账本<br/>DispatchBoard.Create
  participant HOST as Worker 宿主

  DOT->>HUB: dot.dispatch.create{workers:[A(role=backend-coding), B(role=no-such-role), C(role=空)]}
  HUB->>PORT: resolve("backend-coding")
  PORT->>DIR: ResolveForDispatch
  DIR-->>PORT: ok
  PORT-->>HUB: ("backend-coding", "")
  HUB->>PORT: resolve("no-such-role")
  PORT->>DIR: ResolveForDispatch
  DIR-->>PORT: profile not found
  PORT-->>HUB: ("general-purpose", "角色 ... profile not found")
  Note over HUB: B 进拒绝名单：零落账、零会话（其它 Worker 不受影响）
  HUB->>PORT: resolve("")
  PORT-->>HUB: ("general-purpose", "")
  HUB->>BOOK: Create{workers:[A, C]}（B 不在账本里）
  BOOK-->>HUB: 派发单 dsp-xxx
  HUB->>HOST: 建档 + Wake + 投首回合（A、C）
  HUB-->>DOT: 报错：第 2 个 Worker（ws-b，role_id="no-such-role"）角色不成立：<目录理由>；<br/>这些 Worker 未派发；同批其余 2 个 Worker 已照常派发（派发单 dsp-xxx）
  Note over DOT: 看板 dot_task_board 可见已派发的 2 个 Worker
```

### 2.4 两条派发路径的逐项差异（用户要求逐项列出）

| 维度 | 工具路径 `session_spawn` | hub 路径 `dot.dispatch.create` | 判定 |
|---|---|---|---|
| 角色**注入**方式 | `profile` 参数 → 子会话装配的 Agent Profile | Worker 规格的 `role_id` → 派工账本里的工种标签 | **路径固有差异（保留）**：用户明确允许「role 注入不同」 |
| 判据 | `checkSubagentRole` → `ResolveForDispatch` | 同一条（经 `hubRoleResolver` 转调） | 一致 ✅ |
| 角色显式指定但不成立 | 当场拒绝，不派发、不落子代理记录 | **派发前**拒绝该 Worker：不建会话、不落账 | 一致 ✅（本批对齐） |
| 没点名 / 空串 | 回退 `general-purpose`（不会裸跑） | 回退 `general-purpose`（不会裸跑） | 一致 ✅（本批对齐） |
| 理由可区分「不存在 / 不可派发」 | 目录原样给出 | 目录原样给出（本批把理由原样带进报错） | 一致 ✅（本批对齐） |
| 批量粒度 | 一次派 1 个；「一次派多个」= 同一回合多次调用 | 一次显式派 N 个 Worker | **路径固有差异（保留）** |
| 单项无效对同批其它项的影响 | 一次调用失败不影响其它调用 | 一个无效项被剔除，同批其它 Worker 照常派发 | 语义一致 ✅（效果等价） |
| 失败结果的**位置** | 每次调用各自一个结果位（成功一个、失败一个） | 批量单次调用 → 一个错误帧，逐项点名被拒 Worker | **路径固有差异（保留）**：回执结构冻结（`contract/**` 不许动），错误只能走错误通道；被拒项逐项点名，其余项已落账且在看板可见 |
| 失败后是否落账 | 不落（无子代理记录） | 角色不成立 → **零落账**；但 spawn 失败（宿主起不来）仍诚实落账 `interrupted` | **路径固有差异（保留）**：spawn 失败是「已发生的事实」，角色不成立是「没发生」 |
| 事件序列 / 账本口径 | 子会话账本 + 会话图 | 派工账本（看板）+ `dot.board.*` 事件 | **路径固有差异（保留）** |

> 结论：除「角色注入方式」「批量粒度」「结果位形态」「spawn 失败落账口径」这四项**路径固有差异**外，
> 角色识别语义（是否成立 / 是否回退 / 失败是否落账 / 理由形态）两条路径**完全一致**。

## 3 现状与缺陷

### 3.1 现状结构

- 判据（一份）：`backend/tool/registry/child_sessions.go:260` `checkSubagentRole` →
  `backend/engine/agentprofile` `Registry.ResolveForDispatch`（目录里「真实存在且可派发」）。
- 工具路径：`child_sessions.go:296` `resolveStrictSubagentRole` + `:329` `scopedSessionSpawn`
  → 不成立即拒绝（**已落地**）。
- hub 路径（本批之前）：`application/hub/server/dot_dispatch_rpc.go:63`
  `resolveDispatchWorkerRole` —— 拿到 fault 后**回退 `general-purpose`**，只写一行日志，
  那一单照常落账、Worker 照常开工。

### 3.2 编号缺陷表

| # | 现象 | 根因（文件:行） | 能证明它的红测 |
|---|---|---|---|
| D1 | 点名了不存在的 role，hub 仍回退 `general-purpose` 照常派发（角色识别语义与工具路径漂移） | `application/hub/server/dot_dispatch_rpc.go:63-73`（旧 `resolveDispatchWorkerRole` 回退）、`:102-108`（调用点把 fault 只当日志） | `boot/hubapp.TestHubDispatchRejectsWorkerWithUnknownRole`；`application/hub/server.TestDotDispatchCreateRejectsInvalidRoleWorkerWithoutBlockingBatch` |
| D2 | 角色不成立的 Worker 仍建会话、仍进派工账本（看板里出现一个没点名的工种） | 同 D1（`planDispatchWorkers` 之前没有「派发前剔除」这一步） | 同上（断言账本行数 = 2、绑定工作区集合不含被拒项） |
| D3 | 报错不点名 Worker / role，或「不存在」与「不可派发」不可区分 | 同 D1（fault 未进返回值，只进日志） | `boot/hubapp.TestHubRoleResolverDistinguishesMissingFromNotDispatchable`；`application/hub/server.TestPlanDispatchWorkersDistinguishesMissingFromNotDispatchable` |
| D4 | dot 侧客户端仍在解释旧口径（「已回退通用子代理并完成派发」） | `boot/dotsessiondapp/sessiond_dot_dispatch.go:166-195`（`dotDispatchWorkersReply`） | **已修复**：`dotDispatchWorkersReply` 去掉旧文案；回执 Worker 数与请求数不等（hub 已剔除并报错）时不做按位对齐、原样交回。证据：`go test ./boot/dotsessiondapp/ -count=1` 绿；旧文案 grep 零命中 |
| D5 | hub 服务端端口注释仍写「未知/非法角色回退通用子代理」 | `application/hub/server/server.go:196-200`（`Options.ResolveSubagentRole` 注释） | **已修复**：注释改为「fault 非空 = 角色不成立，调用点据此在派发前拒绝（不回退、不落账）」。证据：`go vet ./application/hub/server/` 无输出 |

> D1–D3 由本批修复并各有会红的用例；D4–D5 是**消费者/注释的陈述漂移**，也已在本批定点修复：
> D5 只改端口注释，D4 只改 dot 客户端回执解释（不改变协议回执结构，也不新增第二份角色判据）。

## 4 里程碑与测试

### 4.1 里程碑（每步带验收门）

| 里程碑 | 内容 | 验收门 |
|---|---|---|
| M0 | 红测：app 层三条策略用例 + 一条端到端用例；boot/hubapp 层三条判据用例 + 一条真实判据端到端用例 | 红测**确实失败**且失败原因 = 旧口径（回退照常派发），不是编译错误或夹具问题（§6） |
| M1 | 判据复用 + 策略落地：`planDispatchWorkers` / `dispatchRoleRejectionError` / `handleDotDispatchCreate` 改造；删旧 `resolveDispatchWorkerRole` | 绿测通过；旧符号零引用（反孤立门禁）；账本/回执结构逐字不变 |
| M2 | 文档同步：`backend/tool/registry/README.md` 定点替换 hub 路径那一段 | 该段不再出现「回退 `general-purpose` … 照常落账」；其余段落零改动 |
| M3 | 验证：build / vet / 目标包测试 / gofmt / diff --check | 见 §5 |

### 4.2 新增测试设置

| 用例 | 层次 | 断言要点 |
|---|---|---|
| `application/hub/server.TestPlanDispatchWorkersRejectsUnknownRoleButKeepsBatch` | 策略（纯函数） | 同批 3 项（1 成立 / 1 不存在 / 1 未点名）→ 2 个计划 + 1 条拒绝；成立角色原样；未点名 → `general-purpose`；拒绝项带序号/角色/理由 |
| `application/hub/server.TestPlanDispatchWorkersDistinguishesMissingFromNotDispatchable` | 策略 | 「不存在」与「不可派发」两条理由不同且各含目录给出的关键词 |
| `application/hub/server.TestPlanDispatchWorkersWithoutResolverKeepsRequest` | 策略 | 端口未装配（nil）→ 不拒绝、不编造角色 |
| `application/hub/server.TestDotDispatchCreateRejectsInvalidRoleWorkerWithoutBlockingBatch` | 端到端（协议帧） | 回执是**错误**且点名 Worker/角色/两类理由；账本只有 2 个 Worker；被拒项零会话（绑定集合）；有效项建会话 + 拉宿主 |
| `boot/hubapp.TestHubRoleResolverReportsFaultForUnknownRole` | 判据端口 | 存在的角色原样通过；未知/语法非法给出点名理由 |
| `boot/hubapp.TestHubRoleResolverDistinguishesMissingFromNotDispatchable` | 判据端口（真实目录） | `no-such-role` 与 `main-agent`（kind=main，不可派发）理由可区分 |
| `boot/hubapp.TestHubRoleResolverUnspecifiedRoleUsesGeneralPurpose` | 判据端口 | 未点名 → `general-purpose` 且无 fault |
| `boot/hubapp.TestHubDispatchRejectsWorkerWithUnknownRole` | 端到端（真实判据 + 真实账本 + 真帧） | 同 app 层端到端断言，但判据与账本都是**生产实现** |

### 4.3 旧测试翻新清单

| 文件 | 处置 |
|---|---|
| `application/hub/server/dot_dispatch_role_test.go` | **删**：`TestResolveDispatchWorkerRoleUsesInjectedResolver`（旧口径「未知角色回退 general-purpose」的判据）；**改写**：文件改为三条策略用例 + 一条端到端用例 |
| `boot/hubapp/hub_roles_test.go` | **改名 + 改写**：`TestHubRoleResolverRewritesUnknownRoleToGeneralPurpose` → `TestHubRoleResolverReportsFaultForUnknownRole`（端口契约不是「改写角色」而是「报 fault」；hub 调用点据此拒绝）；**新增**三条用例 |
| `backend/tool/registry/child_sessions_test.go` | 不动（工具路径用例，属另一批） |

## 5 验证与保障

### 5.1 lint 与结构门禁

- `gofmt -l application/hub/server/dot_dispatch_rpc.go application/hub/server/dot_dispatch_role_test.go
  application/hub/server/server.go boot/hubapp/hub_roles_test.go boot/dotsessiondapp/session_dot_dispatch.go` → 无输出。
- `go vet ./application/hub/server/ ./boot/hubapp/ ./boot/dotsessiondapp/` → 无输出。
- `go build ./...` → 通过。
- `git diff --check -- <本批文件>` → 无输出（无行尾空白 / 冲突标记）。
- 结构门禁：**无新增 import**（`application/hub/server` 仍不 import `backend/**`，判据只经端口到达）；
  `planDispatchWorkers` 只被同文件与同包测试引用；`resolveDispatchWorkerRole` 零引用。

### 5.2 性能

- `planDispatchWorkers` 是每批 O(N) 的纯计算；每个 Worker 一次端口调用 = 一次 Agent Profile 目录
  扫描（与改前同量级：改前也是逐 Worker 调端口）。
- 目录端口按调用打开、不缓存（`boot/hubapp/hub_roles.go` 的既有语义），本批未改。

### 5.3 锁竞争

- 本批未新增任何锁 / goroutine / 后台任务；账本端口调用仍走既有 `board.Create` / `board.List` 路径。

### 5.4 数据竞争

- 本批改动是纯函数 + 单次 RPC 处理内的局部变量，**未引入共享可变状态**。
- Windows 本地 `CGO_ENABLED=0`，**未执行** `-race`（不声称已跑）；Linux CI 的
  `-race -covermode=atomic -coverpkg=./...` 覆盖本批代码。

### 5.5 上游接入口（谁消费它、用例证明消费发生）

- 上游消费方：`boot/dotsessiondapp` 的 `dot_dispatch_workers` 工具（经 `stewardBoardLink` 调
  `dot.dispatch.create`）与 `dotLedgerChildSessions.Spawn`（dot 侧 `session_spawn` 走同一条 RPC）。
- 消费证明：
  - `boot/hubapp.TestHubDispatchRejectsWorkerWithUnknownRole` —— 真协议帧走完 hub → 账本 → 宿主。
  - `go test ./boot/dotsessiondapp/... -count=1` —— 客户端包回归绿（客户端仍能正常派发未点名角色的
    Worker：`Spawn` 不带 role_id → `general-purpose`）。
- 反孤立门禁：新符号（`planDispatchWorkers` / `dispatchRoleRejectionError` / `dispatchWorkerPlan` /
  `dispatchWorkerRejection`）均有引用（handler + 同包用例）；被删符号 `resolveDispatchWorkerRole`
  零引用（grep 为证）。

### 5.6 反孤立门禁与词表纪律

- hub 侧**没有**任何角色名表 / 正则 / 字符串匹配：判定全部来自注入端口返回的 `fault`（§1.4）。
- 「不存在 / 不可派发」的理由由 `backend/engine/agentprofile` 的两条哨兵错误给出，hub 侧**原样透传**、
  不二次翻译、不二次归类（分类只发生在目录端口那一侧）。

## 6 红测复跑

### 6.1 首次失败（M0，红）

判据口径的端到端红测（`boot/hubapp`，**行为红**：旧实现回退照常派发，不报���）：

```text
$ go test ./boot/hubapp/ -run 'TestHubDispatchRejectsWorkerWithUnknownRole|TestHubRoleResolver' -count=1 -timeout 180s
--- FAIL: TestHubDispatchRejectsWorkerWithUnknownRole (0.18s)
    hub_roles_test.go:284: 角色不成立的 Worker 必须直接报错（不得回退 general-purpose 照常派发）
FAIL
FAIL	github.com/RedHuang-0622/seelex/boot/hubapp	0.569s
FAIL
```

策略层红测（`application/hub/server`，**结构红**：新判据尚不存在）：

```text
$ go test ./application/hub/server/ -run 'TestPlanDispatchWorkers|TestDotDispatchCreateRejectsInvalidRole' -count=1 -timeout 180s
application\hub\server\dot_dispatch_role_test.go:57:28: undefined: planDispatchWorkers
application\hub\server\dot_dispatch_role_test.go:93:24: undefined: planDispatchWorkers
application\hub\server\dot_dispatch_role_test.go:118:28: undefined: planDispatchWorkers
FAIL	github.com/RedHuang-0622/seelex/application/hub/server [build failed]
```

### 6.2 复跑命令与判定标准

```text
$ go build ./...
$ go test ./boot/hubapp/... ./application/hub/... -count=1 -timeout 600s
$ go test ./boot/dotsessiondapp/... -count=1 -timeout 600s
$ gofmt -l application/hub/server/dot_dispatch_rpc.go application/hub/server/dot_dispatch_role_test.go boot/hubapp/hub_roles_test.go
$ git diff --check -- application/hub/server/dot_dispatch_rpc.go application/hub/server/dot_dispatch_role_test.go boot/hubapp/hub_roles_test.go backend/tool/registry/README.md
```

判定标准：**行为变正确**（角色不成立 → 报错 + 零落账 + 同批其它项照常派发），不是「断言被放宽」——
用例断言的是账本行数、会话绑定集合、报错文本三件事，任一被放宽都应判红。
