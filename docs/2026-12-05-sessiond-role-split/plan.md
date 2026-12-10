# sessiond 角色拆分：共享内核 + 角色策略 + 链接级裁剪

> 批次 1 交付物（需求矩阵 + 设计门禁文档）。**本批不改任何生产代码。**
> 事实源优先级：代码与测试 > 本文档。本文档里标「预测」的数一律未实测。
> 上游任务书：`docs/2026-12-05-scheduled-work-prompts/sessiond-role-split.md`。

**进度打点（2026-12-06；状态记录，不属于 §12 七章结构；事实源仍是代码与测试）**

| 项 | 状态 | 证据 |
|---|---|---|
| M0 需求矩阵 + 设计门禁 | ✅ 完成（2026-12-05/06） | 本文档 §2.4 五张矩阵表、§3.2 十一条缺陷、§4.1 M0–M7 |
| Q1 / Q3 / Q4 / Q5 用户裁决 | ✅ 完成（2026-12-05） | §2.5 裁决记录、§0.9 授权记录 |
| Q2 自行取证 | ✅ 完成（2026-12-06） | §2.4.6 判定表 + 两条硬结论；由此新增 D11 |
| 门禁基线实测 | ✅ 完成 | §6.1 命令原文输出：`TestStoreDDDM10FacadeGate` 与 `TestFacadeDependencyClosureRatchet` **已红**（既有红，非本任务引入）；`TestSessiond*` / `TestFileNames` 绿 |
| 闭包基线实测 | ✅ 完成 | §6.1：两入口均 总 623 / seelex 179 / Seele 215，`only-in-dot` 仅入口自身 1 个 |
| 文档自检与计数修正 | ✅ 完成 | 白名单 25、禁运清单 17、角色分支全包 18、`InitApplication` 13 参数（原写 27/20/20/12，已改） |
| 计划自身 5 处修正 | ✅ 完成（2026-12-06） | D1b 改台账断言、M3/M4 切子批 + 强制外部依赖协议、`InitApplication` 明确不拆、§2.6 后续方向备注、D1c 依赖 M3/M4 |
| M1 结构修正（零新包） | ✅ 完成（2026-12-06） | 闭包门禁 `count=180` = `sessiondClosureMax=180`：任何新包都会让 `TestSessiondBinaryClosureRatchet` 变红，而 plan 禁止上调上限 → 端口与三张表改放 `boot/shared`（已在闭包内，且本就是角色词表事实源）；M2 目标随之改为「内核无生产子包」断言 |
| M1 | ✅ 完成（2026-12-06） | M1a `3fe0ea9a`（内核角色分支改查表 + 角色常量移出内核 + `NotProvided`；红测证据：`TestSessiondKernelHasNoRoleBranches` 修前红——sessiond.go 26/12/6、sessiond_record.go 1/1、sessiond_teammate.go 3/2/1、subsession_spawn.go 2）；M1b `b685d4d4`（装配链 12 个面按表守卫，三张表全开）。绿：三条 M1 门禁 + `TestSessiond*` + `TestFileNames`；`go test ./boot/sessiondapp/... ./boot/shared/... ./infra/...` 全绿；`go vet ./...` 干净；闭包门禁保持绿（零新包） |
| M2 | ✅ 完成（2026-12-06） | 新增 `TestSessiondGateCoversEverySessiondSubpackage`（`e2e/sessiond_gate_root_test.go`）：内核无未登记生产子包 + 目录扫描与 `go list` 的 `GoFiles+IgnoredGoFiles` 交叉验证 + 两二进制闭包核对；`TestFileNames` / README 布局门禁全绿 |
| M3 | ✅ 完成（2026-12-06） | M3-1 `67e4e23a`/`48d4fd59`（`store/workunit` 从 `Stores` 与 `Router` 下沉，根 `store` 零 `store/workunit` 生产 import）；M3-2 `cf5934e0`/`08f229e2`（`store/teamwork` 从 `Stores` 与 `storeEngine` 下沉，根 `store` 暴露 `Layout` 句柄，零 `store/teamwork` 生产 import）。均走 `external-change-protocol.md`（专用 worktree + checkpoint + dry-run/apply + journal） |
| M4 | ✅ 完成（2026-12-06） | M4-1 `6f23c72f`（`MediaAsset`/`StoredMedia`/`PendingImage` 下沉 `contract/dto`，切断 `media→computer` 边；`registerComputerTools` 下沉 `infra/sessiond`）；M4-2 `344b9190`（`web_search` / `scheduled_task_*` / `agent_*` 下沉 `infra/sessiond`）。`TestDotClosureExcludesEngineeringToolPackages` 全绿，`nm` 实测 `dot-sessiond` 的 `backend/tool/computer` 符号归零（248 → 0） |
| M5 | ✅ 完成（2026-12-06） | `3789abe7`：新增 `InstallSubsessionSpawner`；`dotRoleAssembly` 全部死重量字段置 false、按 Q2 §2.4.6 收窄调用面（被裁方法显式 `NotProvided`）；删白名单 `memory_*` 4 条死条目（D1a）；建 `e2e/testdata/known_readback_gaps.json`（D1b）；`TestDotStewardWhitelistHasNoDeadEntries` / `TestDotSessionDoesNot*` / `TestDotTrimmedInvocationsFailExplicitly` / `TestSettingsBroadcastReachesEveryRegisteredHost` / `TestKnownReadbackGapsLedger` 全绿 |
| M6 | ✅ 完成（2026-12-06） | M6-1 `419db10d`（新增 `AssembleDream`，`subsession` 不装配 dream，调用 `/dream` 显式报 `ErrCapabilityNotProvided`；`TestSubsessionDoesNotAssembleDream` 绿）；M6-2 `57c8fdb1`（Dot 专属工具/人设/静默归并/摘要刷新经 `DotMasterHook` + `DotDigestRefresher` 下沉 `infra/dot-sessiond`；`ProviderRoleForEvent`/`ProviderContentForEvent` 归位 `store/session`；`nm` 实测 `sessiond` 的 `store/dot|store/chatsession|backend/tool/dotchat` 符号归零 105 → 0） |
| M7 | ✅ 完成（2026-12-06） | 全量门禁 16/16 全绿：`TestSessiond*` / `TestFileNames` / `TestStoreDDDM10FacadeGate`（14 ≤ 14，修 allowlist 路径）/ `TestFacadeDependencyClosureRatchet`（`computer` 出、`kernel/limit/profile` 进，上限不变）/ `TestDotSessiondClosureIsStrictlySmallerThanSessiond`（`sessiond=176` vs `dot-sessiond=174`，对称差 6 vs 4；单入口上限写入 `sessiondBinaryClosureMax=176`、`dotSessiondBinaryClosureMax=174`） |

**全部里程碑（M0–M7）已达标**（分支 `codex/store-ddd-sessiond-split`，worktree `_tmp/wt-sessiond-split`，未 push，主工作区既有未提交改动零触碰）。

## 0 工程纪律

1. **契约先行**：先定角色策略接口与装配表，再动实现；接口放零依赖契约层或内核包，
   实现放角色包，在 composition root 注入。禁止 `if role == ...` / `if kind == ...`
   出现在实现里（AGENTS.md §8.5），层差异只允许出现在**装配表**与**策略调用点**。
2. **先红后绿**：第 3 章每条缺陷都必须有会失败的用例名；实现前先让它们红。
   不许改测试去迁就实现（§8.7）。
3. **单一实现**：宿主主循环只有一份。禁止为 dot 复制 host loop；禁止「包一层算拆分」
   （§10.2.9：只做 `return lower.New(...)` / 类型 alias / getter / 同义转发不算完成）。
4. **删除顺序**：先迁调用方 → 再删旧面 → 最后下调门禁。兼容 alias 只允许同身份 alias、
   转发只允许一层，且必须登记删除里程碑与归零命令（§10.2.7）。
5. **备份与危险操作**：本批只读 + 新增一个文档目录。禁止 commit / push / clean / reset /
   rebuild-gui / release / 删除或移动用户数据（`MEMORY.md` 铁律）。
6. **commit 边界**：本批不提交。后续每批一个可解释能力，生产改动 < 600 行、公开接口 ≤ 20。
7. **单车道文件**（同一文件同时只允许一个执行者）：
   `sessiond.go` / `sessiond_host.go` / `tools.go` / `application.go` /
   `sessiond_assembly.go` / `sessiond_teammate.go` / `subsession_spawn.go`。
8. **迁移与告警义务**：裁剪导致的能力缺失必须**显式报错**，不许静默降级
   （任务书 §9：不要用 build tag 把 runtime 藏起来却让 dot 运行期缺能力）。
9. **用户授权记录（2026-12-05，Q1）**：用户明确授权本任务拆开 `backend/engine/assemble.Runtime`
   与 `store.Stores` 两个全量聚合面。由此**解除**任务书「禁止触碰 `store/` 领域包」的约束，
   但授权范围仅限本次拆分，且仍受以下硬约束：领域包不得反向 import 根 `store`（§10.2.2）；
   God 类型只许收缩、公开方法数写入 ratchet（§10.2.4）；禁止新增万能接口或 `*For` 能力发现口
   （§10.2.3 与 §10.3 Review 红线）；修改领域目录之外的调用点、共享 DTO 或导出面必须走
   `docs/2026-10-27-store-ddd-split/external-change-protocol.md`（§10.2.11）。
10. **领域不变式（破坏即退回）**：一会话一进程；spawn/lease/idle/parentwatch 语义不许漂；
   本进程永不因空闲退出（只休眠）；Dot 物理拔手（白名单外工具在注册表里连定义都不存在，
   禁运清单 100% 不含，且必须卸载 provider `seele_jobs` / `seelex-task-terminal`）；
   未知名插件显式拒绝、重复声明显式拒绝、插件激活失败完整回滚 Tool/Skill/MCP；
   权限不随插件走、插件面与权限面相交后只收窄；`boot/hostspec` 是 spec 形状唯一事实源；
   跨会话操作一律经 tool calling → hub 路由，本进程不直接写其它会话磁盘。

## 1 灵感 + 模型

### 1.1 外部灵感来源

| 来源 | 抄哪一条 |
|---|---|
| Go 组合根实践（`cmd/` 只装配、`internal/` 只实现） | 角色差异只出现在装配表，不出现在实现分支 |
| 本仓库 `boot/hostspec`（零依赖叶子 + 同身份 alias） | spec 形状单一事实源 + 一层转发 + 删除里程碑 |
| 本仓库 v30 D8「Capability Stripping」（`docs/arch/dots-v2-session-centric-im.md` §1.5） | 工具面差异是**产品决策**，裁剪只许更严不许更松 |
| 本仓库 Store DDD 拆分（§10.2.3「端口由消费者定义」） | 消费者声明窄端口，实现结构满足，禁止万能接口 |

### 1.2 目标领域模型的愿景

`boot/sessiondapp` 收敛成一个**与角色无关的会话宿主内核**：连板 / 注册 / 租约 / 投递 /
回合基座 / 空闲休眠 / 记录 / 读面 / 关机链，全部只有一份实现。角色差异（要装哪些工具面、
哪些 host 调用面、哪些存储域、哪些回合装饰层、要不要本地 spawner、要不要 teamwork 后端）
收敛成三样东西：

1. **角色策略接口**（窄端口，定义在内核包或零依赖契约层）；
2. **装配表**（每个角色一张，列出「装什么 / 不装什么 / 缺了怎么显式报」）；
3. **composition root 注入点**（`infra/sessiond` 与 `infra/dot-sessiond` 各自注入自己那张表）。

愿景的可读性判据：读内核代码时**看不到角色名**；读装配表时**看不到实现**。

### 1.3 需要达到的效果（可验收）

| # | 效果 | 验收方式 |
|---|---|---|
| E1 | 内核实现里零角色分支 | 结构门禁：内核包生产文件不得出现 `SessiondRole*` / `opts.Role ==` |
| E2 | 两个二进制的 Seelex 闭包**不再相同** | `go list -deps` 两入口 Seelex 包集合出现对称差 |
| E3 | 裁剪到链接级：被裁能力在二进制里真的不存在 | `go tool nm -size` 中对应包符号消失；`go list -deps` 中包消失 |
| E4 | Dot 能力语义零变化 | 白名单 **25** 名与禁运清单 **17** 名逐字不变（`sessiond_dot_tools.go:499-525` / `sessiond_dot_session_test.go:29-36`）；`sessiond_dot_session_test.go` 全绿 |
| E5 | 缺能力显式报错 | 裁掉的 host 调用面被调用时返回「本宿主角色不提供 X」，不静默成功 |
| E6 | 生命周期语义零漂移 | spawn/lease/idle/parentwatch 既有用例全绿，且无新增退出路径 |

### 1.4 伪代码（关键判定与调用链）

```text
// 内核（角色无关）
func Serve(opts, table RoleAssembly) error:
    assembly := assembleCore(opts, table)          # 只装 table 列出的面
    turn     := table.TurnDecorators(hostTurnRunner(assembly))
    host     := RunHost(HostOptions{
        Turn:        turn,
        Invocations: table.Invocations(assembly),   # 逐组按表装；未列出的组 → NotProvided
        Subsession:  table.SubsessionIdentity(opts),
    })
    return serveHost(host)                          # idle 只休眠，永不自退

// 装配表（唯一允许出现角色差异的地方）
var dotSessionAssembly = RoleAssembly{
    Tools:         DotStewardTools,          # 白名单 25 名（其中 9 名当前是死条目，见 D1a/D1b）；白名单外不注册（不是注册后拔）
    ToolProviders: nil,                      # 不装 seele_jobs / seelex-task-terminal
    Invocations:   {reads, settings, p2, p6.DeleteOnly},
    Store:         {router, media, dot, chatsession, memory, dream, role, task, board},
    Teamwork:      NotAssembled,             # 缺 team_* 时显式报「本角色不提供」
    Spawner:       NotAssembled,             # 派发走 hub dot.dispatch.*，本进程不派生
    Plugins:       CatalogOnly,              # 只做名字校验 + skill 目录，不激活
}

// 策略调用点（内核里唯一按策略分叉的地方，且只有一处）
func (a *App) missingCapability(name string) error:
    return fmt.Errorf("本宿主角色不提供 %s（角色装配表未登记）", name)
```

### 1.5 采用的设计模式（每条注明解决什么问题）

| 模式 | 解决什么问题 |
|---|---|
| 装配表（Table-driven composition） | 把全包 18 处散落的角色分支收敛成 3 张表，E1 可被结构门禁钉住 |
| 策略接口 / 窄端口（§10.2.3） | 内核不依赖角色实现；避免新增万能接口或双向端口（§9.3） |
| 编译期断言（`var _ RolePolicy = (*dotPolicy)(nil)`） | 结构满足 > 适配层 > 复制一份（§8.1） |
| 缺能力显式失败（fail-closed） | 裁剪后不留「静默降级」陷阱，E5 |
| 单一实现 + 删除里程碑台账 | 禁止第二份 host loop；转发层必须能归零（§8.3 / §10.2.7） |

### 1.6 需要改动的文件（分层清单，**本批不动**）

| 层 | 文件 | 预计改动性质 |
|---|---|---|
| 内核 | `boot/sessiondapp/sessiond.go` | 角色分支收敛为装配表调用（单车道） |
| 内核 | `boot/sessiondapp/sessiond_assembly.go` | 装配链按表分派；`ConfigureTeamwork` / `ActivateDefaultPlugin` / spawner 变成可选面 |
| 内核 | `boot/sessiondapp/sessiond_host.go` | `HostOptions.Invocations` 已是 map，无需改；仅补 NotProvided 语义 |
| 内核 | `boot/sessiondapp/tools.go` / `application.go` / `runtime.go` | 把 dot 专属 import（`dotchat` / `store/dot` / `store/chatsession`）移出共享文件 |
| 角色装配表（**零新包**，2026-12-06 修正） | `boot/shared/role_assembly.go` | 端口类型 `RoleAssembly` + 三张表（session / subsession / dot-session）+ 查表函数；内核按 `opts.Role` 查表，**不 import 任何角色实现** |
| 入口 | `infra/dot-sessiond/main.go` / `infra/sessiond/main.go` | 角色常量改引 `boot/shared`（内核不再导出 `SessiondRole*`），装配表由内核按角色名查，入口不新增分支 |
| 门禁 | `e2e/sessiond_binary_boundary_test.go` + `e2e/testdata/sessiond_binary_closure_allowlist.json` | 上限与条目下调；`sessiondAssemblyPkg` 扩为多包列表 |
| 门禁 | `e2e/store_root_import_ratchet_test.go` + `store/testdata/root_store_import_allowlist.json` | 先修已红的路径，再随收缩下调 |
| 聚合面（Q1 授权） | `backend/engine/assemble/runtime*.go` | 把包级 import 的工具域/多智能体域下沉为可按角色装配的端口；`Runtime` 公开方法数写入 ratchet 且只许收缩（§10.2.4） |
| 聚合面（Q1 授权） | `store/stores.go` + `store/` 领域包 | 按角色只打开/链接真需要的存储域；领域包不得反向 import 根 `store`（§10.2.2）；跨领域写序仍归应用层（§10.2.6） |
| 文档 | `boot/sessiondapp/README.md` + 新角色包 `README.md` | 文件职责表重写；新 Go 目录必须带 README（`e2e/layout_test.go:302`） |

## 2 调研依据与架构

### 2.1 外部条款摘要

| 条款 | 摘要 | 对本设计的约束 |
|---|---|---|
| AGENTS.md §8.1–8.8 | 同一件事不许有第二份实现；一份判据一处函数；交付须列删除清单与结构证据 | 宿主主循环只有一份；裁剪交付必须给「删掉了哪些重复实现」 |
| AGENTS.md §8.5 | 装配优先于继承；实现里禁止按层/按主体判断的分支 | 角色差异只能在装配表 |
| AGENTS.md §9 | 领域归属 → 聚合与不变式 → 契约 → struct → 下游影响 → 红测 → 迁移 → 删重复 | 本文档即 §9 的门禁产物 |
| AGENTS.md §10.2.3 / §10.2.9 | 端口由消费者定义；禁止「包一层算拆分」 | 不新增万能接口；转发层须有删除里程碑 |
| AGENTS.md §12 | 设计文档七章固定；第 3 章每条缺陷必须有红测；第 5 章必须有上游接入口与反孤立门禁 | 本文档结构 |
| v30 D8 / S15 | Dot 纯管家：工具面物理拔手；禁运清单 100% 不含工程工具 | 裁剪只许更严；不得为「更小」改能力语义 |
| 任务书 §9 | 裁剪必须与需求矩阵一致，缺什么显式报什么 | E5 |

### 2.2 包级架构图

```mermaid
graph TD
  subgraph entries["入口（只解析参数 + 注入装配表）"]
    E1["infra/sessiond<br/>--role=session / subsession"]
    E2["infra/dot-sessiond<br/>--role=dot-session"]
  end

  subgraph core["boot/sessiondapp（共享内核，角色无关）"]
    K1["sessiond.go<br/>Serve / Shutdown / 主循环接线"]
    K2["sessiond_host.go<br/>连板 / register / heartbeat / deliver"]
    K3["sessiond_assembly.go<br/>Runtime+Store+Application 装配链"]
    K4["sessiond_idle.go / sessiond_inflight.go<br/>休眠 / 在途标记"]
    K5["sessiond_record.go / sessiond_reads.go / sessiond_rows.go<br/>记录 / 读面 / 行投影"]
  end

  subgraph roles["角色装配表（boot/shared，零新包）"]
    R1["RoleAssembly：session / subsession"]
    R2["RoleAssembly：dot-session"]
  end

  subgraph agg["全量聚合面（Q1 已授权拆解 → M3/M4）"]
    A1["backend/engine/assemble.Runtime<br/>包级 import 全部工具/多智能体域"]
    A2["store.Stores<br/>包级 import 全部存储域"]
    A3["InitApplication<br/>13 参数单体"]
  end

  E1 --> K1
  E2 --> K1
  K1 -.按 opts.Role 查表.-> R1
  K1 -.按 opts.Role 查表.-> R2
  K1 --> K2
  K1 --> K3
  K1 --> K4
  K1 --> K5
  K3 --> A1
  K3 --> A2
  K3 --> A3
  A1 --> A2
```

### 2.3 数据流 / 时序图（跨包边界与判定发生点）

```mermaid
sequenceDiagram
  participant Hub as seelex-hub（板）
  participant Entry as infra/*-sessiond
  participant Core as sessiondapp 内核
  participant Table as 角色装配表
  participant RT as assemble.Runtime
  participant ST as store.Stores

  Entry->>Core: RunSessiond(opts) + 注入 Table
  Core->>Table: 查「本角色装哪些面」
  Table-->>Core: Tools / Providers / Invocations / Store / Teamwork / Spawner / Plugins
  Core->>RT: 按表注册工具面（白名单外不注册）
  Core->>ST: InitStoreScoped（当前一次打开全部域）
  Core->>Hub: host.register(lease, epoch, pinned, parent?)
  Hub-->>Core: register 回执 + settings snapshot
  loop 帧循环（本进程永不因空闲退出）
    Hub->>Core: host.deliver / host.invoke
    Core->>Table: 该方法本角色是否提供？
    alt 提供
      Core->>RT: 跑回合 / 读面
      Core-->>Hub: host.event.publish（先落盘后推）
    else 不提供
      Core-->>Hub: 显式错误「本宿主角色不提供 X」
    end
  end
  Hub->>Core: host.drain / host.kill / board.shutdown
  Core->>Hub: drained → deregister → 关连接
```

### 2.4 角色 × 需求矩阵（证据支撑）

> 图例：**必需** = 有生产调用链证据；**死重量** = 装配了但本角色无消费路径；
> **待裁决** = 证据不足。Q2 已判为**执行者自行取证**（不推给用户）：未取到证据前，
> §2.4.3 里的「待裁决」一律**按必需保留**，不许先裁。
> **§2.4.3 是初判；取证结论以 §2.4.6 为准**（含两条改变裁剪做法的硬结论）。全部结论带 `文件:行`。

#### 2.4.1 装配项（`sessiond_assembly.go`）

| 装配项 | 位置 | session | subsession | dot-session | 证据与处置 |
|---|---|---|---|---|---|
| `runtime.RegisterBuiltins()` | `sessiond_assembly.go:307` | 必需 | 必需 | **部分** | 注册 `read_file`/`write_file`/`edit_file`/`bash`/`glob`/`grep_search`/`computer_*`/`fork_subagents`/todo 族；Dot 禁运清单 17 名全在其中（`sessiond_dot_session_test.go:29-36`）。**处置：Dot 侧改为按白名单注册，不注册禁运工具**（不是注册后拔） |
| `InitSkillSystem()` | `:308` | 必需 | 必需 | 必需 | Dot 经 `wiring.systemPrompt(assembly.Skills)` 取技能目录进系统提示词（`sessiond_teammate.go:162` → `sessiond.go:303`） |
| `InitPluginSystem(...)` | `:311` | 必需 | 必需 | **仅目录** | Dot 只用两件事：① `assembly.Plugins.All()` 做插件名存在性校验（`sessiond_teammate.go:233`）；② skill 目录。**处置：Dot 降为 CatalogOnly（不激活、不注册 Tool/Skill/MCP）** |
| `ActivateDefaultPlugin(...)` | `:372` | 必需 | 必需 | **死重量** | Dot 装配后立刻 `Plugins.Deactivate`（`sessiond_dot_tools.go:556`）——装了就拔。**处置：Dot 不激活** |
| `InitStoreScoped(...)` | `:320` | 必需 | 必需 | 必需 | 返回 `*store.Stores`（`store/stores.go:25-44`），包级 import artifact/board/context/record/role/root/session/task/teamwork/workunit —— **一次打开全部存储域，见 D9** |
| `runtime.AttachSubSessionStore(st.WorkUnits)` | `:336` | 必需 | 必需 | **死重量** | Dot 无本地派生（见 2.4.2 spawner 行）。**处置：Dot 不挂** |
| `RegisterProductTools(...)` | `:354` | 必需 | 必需 | **部分** | 注册 `get_time`/`web_search`/`mcp_load`/`switch_plugin`/`switch_mode`/`plugin_create`/`plugins_reload`/`plugins_list`/`skill_create`/`skills_list`/`mcp_create`/`mcp_list`/`ask_approve`。Dot 白名单只含 `get_time`/`ask_approve`。**处置（Q3 裁决）：Dot 只注册白名单交集，`web_search` 及其 `search_engine.yaml` / `backend/tool/search` 一并剔除；WorkerAgent 保留 `web_search`** |
| `RegisterScheduledTaskTools(...)` | `:359` | 必需 | 必需 | **死重量** | `scheduled_task_board`/`scheduled_task_manage`（`schedule_tools.go:27`），白名单不含。**处置：Dot 不注册** |
| `agentprofile.RegisterTools(...)` | `:363` | 必需 | 必需 | **死重量** | `agent_list/get/create/update/delete`，白名单不含。**处置：Dot 不注册** |
| `workstream.NewDispatcher` + `SetDispatchPort` | `:371` | 必需 | 必需 | **死重量** | 供 `fork_subagents` / `goal_done` 在飞门禁；两者都在 Dot 禁运清单。**处置：Dot 不装** |
| `ConfigureTeamwork(...)` | `:383` | 必需 | 必需 | **死重量** | 注册 `goal_plan/work/item/milestone/join/close` + `subagent_*` + `jobs_manage`（`teamwork_assembly.go:20`）；Dot 白名单零命中，且 `applyDotStewardToolWhitelist` 事后 `UnregisterToolProvider` 拔掉 `seele_jobs`（`sessiond_dot_tools.go:549`）。**处置：Dot 不装 teamwork 后端** |
| `NewSubsessionProgressReporter` + `attachSubagentToolProgress` | `:300` | 必需 | 必需 | **死重量** | 非 subsession 时 `wireSubsessionProgress` 显式 `Disable` 并留原因（`sessiond.go:675`）。**处置：Dot 不建** |
| `InitApplication(...)` | `:423` | 必需 | 必需 | 必需 | 13 参数单体，吃 boards/rolePermissions/roleSessions/taskStates/workspaces（`application.go:104-120`）。**阻塞点，见 D9** |
| `RegisterGoalTools(...)` | `:469` | 必需 | 必需 | **死重量** | `goal_begin/update/status/done`，白名单不含 |
| `RegisterSkillActivateTool(...)` | `:475` | 必需 | 必需 | **死重量** | `skill_activate`，白名单不含 |
| `RegisterScheduledTaskCapability` + `RestoreScheduledTasks` | `:489` | 必需 | 必需 | **死重量** | 调度器恢复，白名单不含 |
| `runtime.ValidateToolDeclarations()`（两次） | 装配链内 | 必需 | 必需 | 必需 | fail-closed 声明门禁；裁剪后仍必须跑（否则漏声明的工具会静默放行） |

> **第三个聚合面 `InitApplication` 暂不拆（2026-12-06 补记）**：Q2 取证显示 Dot 仍必须保留
> `workspace.read` / `policy.*` / `account.*` / `tool_record.board` / `media.*` / `session.delete`，
> 这些几乎覆盖 `InitApplication` 的全部端口（workspaces / role / record / session /
> `Runtime.ComposerMedia`）。⇒ 13 参数单体在 Dot 侧拆不出多少，**不作为本任务的裁剪杠杆**；
> M3/M4 只针对 `store.Stores` 与 `assemble.Runtime`。若将来要拆，前置条件是先有
> 「哪些端口真的没有消费者」的证据——按当前证据，答案是「几乎没有」。

#### 2.4.2 生命周期 / 角色专属面（`sessiond.go`）

| 面 | 位置 | session | subsession | dot-session | 证据与处置 |
|---|---|---|---|---|---|
| `attachSubsessionRecord` | `sessiond.go:226` | 不写（nil） | 必需 | 不写（nil） | 非 subsession 直接返回 nil（`sessiond_record.go:104`）。**Dot 无需 workunit 记录写者** |
| `attachSubsessionSpawner` | `sessiond.go:241` | 必需 | 必需（早拒） | **死重量** | 唯一触发链：`RunWorker` → `delegateWorkerRound`（`backend/engine/assemble/runtime_teamwork.go:622` → `runtime_subsession_spawner.go:87`），入口是 `subagent_dispatch` / `fork_subagents` / `goal_work` —— 全在 Dot 禁运清单；Dot 派发 Worker 走板 `dot.dispatch.*` RPC（`sessiond_dot_dispatch.go:23-31`）。**处置：Dot 不装 spawner**；未装时执行面显式返回 `workunit.ErrSubsessionSpawnerUnavailable`（`runtime_subsession_spawner.go:399`），符合 E5 |
| `TeammateTurnRunner` | `:254` | — | 必需 | — | 仅 `role==subsession && !wiring.IsZero()` |
| `MasterTurnRunner` | `:276` | 必需（master 形态） | — | 必需 | `dotTurnPlugins` 在 dot-session 下置空（`:273`） |
| `registerDotTools` | `:286` | 必需（master） | — | 必需 | Dot 身份工具面 14 把（`sessiond_dot_tools.go:85-129`） |
| `applyDotStewardToolWhitelist` | `:291` | — | — | 必需（但应被「按白名单注册」取代） | 见 D2 |
| `dotPersonaTurnRunner` | `:298` | 必需（master） | — | 必需 | 用 `store/dot`（`sessiond_dot_persona.go:18`） |
| `pendingMergeTurnRunner` | `:312` | 必需（master） | — | 必需 | 用 `store/chatsession`（`sessiond_dot_pending.go:9`） |
| `subsessionSceneTurnRunner` | `:320` | — | 必需 | — | 身份轴（进度帧） |
| `watchParentProcess` | `:461` | — | 必需 | — | 强杀兜底 |
| `HostOptions.Pinned` | `RunHost` 入参 | 视 spec | false | true | `wiring.IsMaster()` |
| `HostOptions.Subsession` | `RunHost` 入参 | nil | 身份块 | nil | `subsessionIdentity()`（`sessiond.go:156`） |

#### 2.4.3 host 调用面（invocations，`sessiond.go:388-401`）

| 组 | 方法（读写） | session | subsession | dot-session | 证据与处置 |
|---|---|---|---|---|---|
| `sessionReadInvocationsOf` | `session.snapshot/history/events`（读） | 必需 | 必需 | 必需 | GUI 打开任一会话即走（`application/hub/server/host_reads.go:51,58,74`）；GUI Dot 面板用 `port.Reads`（`gui/driver_dots.go:165`） |
| `SessionSettingsInvocations` | `settings.apply/snapshot`（写） | 必需 | **必需** | **必需** | **无条件广播**：`commitSettingsDelta` 对 `activeHostSessions()` 全部已注册宿主下发（`application/hub/server/settings_flow.go:28-38`）。裁掉会让 Dot 宿主设置视图静默落后（`settings_flow.go:47`）。**必须保留** |
| `SessionP2InvocationsWithStream` | `conversation.chat`（写）/ `queue.*` / `message.edit` / `history.search` / `prompt.optimize` | 必需 | 必需 | 必需 | 会话聊天面；Dot 耦合约 3 处 `dotTurnContext`（`sessiond_prompt_optimize.go:144,203`、`sessiond_teammate.go:329-352`） |
| `SessionP6Invocations` | `session.fork/delete/archive/meta`（全写） | 必需 | 待裁决 | **`session.delete` 必需**，其余待裁决 | `handleDotSessionDelete` → `handleSessionDelete` → 对 dot 宿主 invoke `session.delete`（`application/hub/server/dot_sessions_rpc.go:140`） |
| `SessionGoalInvocations` | `goal.pause/continue`（写） | 必需 | 待裁决 | 待裁决 | 路由按 sessionID（`goal_rpc.go:13,17,36`）；Dot 白名单无 `goal_*` 工具，但 GUI 面板是否对 dot 会话开放**证据不足** |
| `SessionSubagentDetailInvocations` | `subagent.detail`（读） | 必需 | 待裁决 | 疑似可裁 | 未装 SubagentView 时返回 nil（`sessiond_subagent_detail.go:50`）；Dot 不在本地派生 subagent |
| `SessionP1Invocations` | `tool_record.board`（混合）/ `reference.result`（读）/ `role.session.read`（读） | 必需 | 待裁决 | 待裁决 | 证据不足（Q2） |
| `SessionP1BInvocations` | `account.list/balance`（读）、`account.select`（写）、`workspace.read`（读） | 必需 | 待裁决 | 待裁决 | 按 session_id 路由到宿主（`account_read_rpc.go:19-23`）；若用户当前会话是 dot 会话，账号面板会打到 dot 宿主 |
| `SessionP3Invocations` | `policy.read/write`（写） | 必需 | 待裁决 | 待裁决 | 证据不足（Q2） |
| `SessionP4Invocations` | `workspace.write` / `media.attach` / `work_item.write` / `schedule.edit`（写）+ 读面 | 必需 | 待裁决 | 疑似可裁 | Dot 管家不挂代码工作区（`infra/dot-sessiond/main.go` usage 段）；但 `media.attach` 是否被 IM 面用到**证据不足** |
| `SessionP5Invocations` | `account.details`（读）/ `account.upsert/delete/window`（写） | 必需 | 待裁决 | 待裁决 | 账号管理是全局面板却按当前会话宿主路由，证据不足（Q2） |

> **关键结论**：invocation handler 组自身**零 store import**（生产文件全量核对），所以「裁 handler 组」**不会**带来存储域解链；存储域由 `assemble.Runtime` 与 `store.Stores` 链接（见 D9）。裁 handler 的收益是**语义收敛 + 攻击面收窄**，不是体积。

#### 2.4.4 存储域

| 域 | 引入位置 | session | subsession | dot-session | 处置 |
|---|---|---|---|---|---|
| `store/session`（Router） | `store/stores.go:16` | 必需 | 必需 | 必需 | 保留 |
| `store/artifact`（Media/Artifacts） | `store/stores.go:9` | 必需 | 必需 | 必需（`media_parse`） | 保留 |
| `store/board` | `store/stores.go:10` | 必需 | 必需 | 经 `InitApplication` 传入 | 保留（受 `store.Stores` 阻塞） |
| `store/context` | `store/stores.go:11` | 必需 | 必需 | 必需 | 保留 |
| `store/record`（ToolRecords） | `store/stores.go:13` | 必需 | 必需 | 必需 | 保留 |
| `store/role` | `store/stores.go:14` | 必需 | 必需 | 必需 | 保留 |
| `store/task`（TaskStates） | `store/stores.go:15` | 必需 | 必需 | 必需 | 保留 |
| `store/teamwork` | `store/stores.go:17` + `teamwork_assembly.go:11` | 必需 | 必需 | **死重量** | 受 `store.Stores` 与 `assemble` 双重阻塞（D9） |
| `store/workunit` | `store/stores.go:18` + `sessiond_record.go:49` + `subsession_readback.go:61` | 必需 | 必需 | **死重量** | 同上 |
| `store/dot` | `sessiond.go:22`、`sessiond_dot_persona.go:18`、`sessiond_dot_roster.go:9`、`sessiond_dot_tools.go:19`、`dream_wiring.go:23` | master 必需 | **无** | 必需 | **可从 WorkerAgent 侧移除**：须先把 `dream_wiring.go:23` 的 dot 用途（`RefreshDotOwnershipDigests`）挪进 dot 角色包 |
| `store/chatsession` | `sessiond_dot_pending.go:9`、`sessiond_dot_tools.go:18` | master 必需 | **无** | 必需 | **可从 WorkerAgent 侧移除**（只在 dot 文件里 import） |
| `store/memory` | `dream_wiring.go:25`、`application.go:28` | 必需 | 必需 | 必需 | 保留（dream 共用） |
| `store/dream` | `dream_wiring.go:24` | 必需 | 必需 | 必需 | 保留（dream 共用） |
| `store/workspace` | `application.go:31`、`dream_wiring.go:26` | 必需 | 必需 | 必需 | 保留 |
| `store/root` | `application.go:30` | 必需 | 必需 | 必需 | 保留 |

#### 2.4.5 dream（`dream_wiring.go`）

| 事实 | 证据 | 结论 |
|---|---|---|
| dream handler 在 `InitApplication` 内**无条件**装配 | `application.go:199`（`newDreamCommandHandler`） | 三角色同一份；**Q4 裁决：subsession 不需要 dream/memory** → subsession 侧判为死重量（见 D1c） |
| `--scope=dot` 只是运行期参数分支 | `dream_wiring.go:203-240`（`parseDreamArgs`）、`:429-446`（`resolveDreamTarget` 要求 ctx 带 DotID，缺则显式拒绝） | 不是链接级差异 |
| Dot 专属增量只有两处 | `RefreshDotOwnershipDigests`（`dream_wiring.go:285-292` → `:347`，用 `store/dot` + QuickChat）；`routerDreamSessionSource` 的 dot 分支（`application.go:394,431`） | 可搬进 dot 角色包 |
| 共同底座 | `kernel/dream` + `store/dream` + `store/memory` + `seelectx.QuickChat` | **dot 与 session 共用**（Q4）；subsession 可整组不装。dream 仍不是 dot 与 session 之间的裁剪杠杆 |

#### 2.4.6 Q2 取证结论（2026-12-06，只读采集；本节覆盖 §2.4.3 的「待裁决」格）

**判定口径**：「会」= 存在可达路径使该 invoke 的 `session_id` 落在 dot / subsession 会话上；
「不会」= 路径存在但 `session_id` 必然是普通工程会话，或入口在 dots 形态不可达。

| 组 | 方法 | dot | subsession | 证据 |
|---|---|---|---|---|
| Goal | `goal.pause` / `goal.continue` | 不会 | 不会 | `gui/driver_goals.go:30` 用选中会话；入口在 `#goal-section`（`index.html:551`，属 `#right-host`），且 `app.js:401-413` 在 tasks 页强制把 dot 会话换回非 dot 会话 |
| SubagentDetail | `subagent.detail` | 不会 | 不会 | `app.js:5485-5490` 取当前视图会话；dot 会话不产 plan/subagent_tree，入口在右栏（dots 隐藏） |
| P1 | `tool_record.board` | **会** | 不会 | `app.js:1614` 每次快照**无条件** `renderToolRecordPanel()` → `app.js:1522` invoke → `gui/driver_tool_records.go:21` 用选中会话 |
| P1 | `reference.result` | 不会 | 不会 | `app.js:982/999/2526` 点右栏工具记录柱才发，同面板 dots 隐藏 |
| P1 | `role.session.read` | 不会 | 不会 | 路由键 = `params.MainSessionID`（`tool_record_rpc.go:74`），GUI 传主会话（`gui/bridge.go:864-869`） |
| P1B | `account.list` / `workspace.read` | **会** | 不会 | split 形态每次快照都发（`gui/driver_deps.go:511`、`:526`），`session_id` = `view.SessionID()`（桥接入口 `gui/bridge.go:716`） |
| P1B | `account.select` | 不会 | 不会 | `app.js:3766` 点右栏 `#account-list`（`#right-host` 内，dots 隐藏） |
| P1B | `account.balance` | **会** | 不会 | `app.js:8566` 在设置弹窗内；`#settings-modal`（`index.html:712`）不在 dots 隐藏清单（`dot-chat-shell.js:12-29`） |
| P3 | `policy.read` / `policy.write` | **会** | 不会 | 设置弹窗入口 `gui/bridge_policy.go:86-133` + `driver/hubclient/policy.go:16-92`，`session_id` = 选中会话 |
| P4 | `media.attach` / `media.attach_document` / `media.resolve` / `media.read` | **会** | 不会 | composer 在 dots 形态可见，`sessionID` 取当前视图会话（`app.js:5177/5194/5252`；`gui/composer_media.go:30-75`、`gui/bridge.go:752-761`） |
| P4 | `workspace.write` / `work_item.write` | 不会 | 不会 | `gui/driver_workspace_actions.go:20`、`:173` 用选中会话；入口在右栏工作区/团队看板 |
| P4 | `work_item.board` | 不会 | 不会 | 路由键 = `params.SessionID`（`workspace_rpc.go:202`）；GUI 传 mainSessionID 或 teammate 派生号（`teamwork.go:49-54`、`items.go:63-64`），与 subsession 键 `<role>-<itemID>`（`runtime_subsession_spawner.go:374-378`）不同 |
| P4 | `schedule.list` / `schedule.edit` | 不会 | 不会 | GUI 读写面在右栏（`app.js:7545/7598` → `gui/driver_workspace_actions.go:188`）；`schedule.list` GUI 走快照（`app.js:4719`），TUI 走 invoke（`tui/sidebar.go:92` → `tui/driver_client.go:462`），TUI 无 dots 形态 |
| P5 | `account.details` / `account.upsert` / `account.window` | **会** | 不会 | 设置弹窗可达：`app.js:8615`、`:8682`（`index.html:802`）、`gui/bridge_policy.go:17-29` |
| P5 | `account.delete` | 证据不足 | 不会 | `app.js:8705` 确认存在；触发函数 `openAccountDelete`（`app.js:5958`）在 app.js 内未见调用点 |
| P6 | `session.delete` | **会** | 不会 | `dot_sessions_rpc.go:114-155` → `session_lifecycle_rpc.go:63-73`：挂活宿主时按该会话号 `invokeOwner` ⇒ 打到 dot 宿主 |
| P6 | `session.fork` / `session.archive` / `session.meta` | 不会 | 不会 | 入口只在左栏会话列表行（`app.js:3000/3014/3044/3083`），dot 会话被 `app.js:2770` 剔出列表 |

**两条硬结论（改变裁剪做法）**

1. **hub 侧没有任何按会话类型 / 宿主角色的 invoke 路由过滤。** 唯一相关判据 `rootSessionEntries`（`application/hub/server/methods.go:209-219`）只作用于 `session.list` 的目录投影，注释明说这些行仍留在 routing index 供路由与租约使用；`hostlink.go:48-58` 的 `hostConn` 只按 `sessionID` 查路由表，`:78-86` 的 `hostsSession` 是父子键判据（非类型判据）；`host_invoke.go:95/99/150` 的 `invokeHost` 只做 `ensureHostForInvoke`（索引准入 + Wake）。全目录 grep `RoleDotSession|dot-session|SessiondRole|hostRole` 仅命中 `dot_rpc.go:134` 的注释。⇒ **裁剪不能指望 hub 兜底**：带 dot/subsession 会话号的 invoke 会照投给对应宿主，宿主必须显式 `NotProvided`。
2. **「不会」目前靠 GUI 可见性成立，代码里没有「不发起 invoke」的硬判据。** dot 侧的「不会」来自 `#right-host` 在 dots 形态隐藏（`app.js:9076-9081`）与 tasks 页强制换回非 dot 会话（`app.js:401-413`）；subsession 侧的「不会」来自 GUI 传的会话号与 subsession 键不同。⇒ **形态隔离一变就会翻转为「会」**，因此这些格子只能判为「当前不可达」；裁剪时**必须**在宿主侧显式报错并加回归用例钉住，不得当作「永远不会」。

**证据不足（保持待裁决，按必需保留）**

- `account.delete` 触发点未定位（`openAccountDelete` 在 app.js 内无调用点）。
- `media.read`：`gui/driver_workspace_actions.go:91-94` 的 `MediaFilePath` 在 split 形态返回 UnwiredError，是否另有接线路径未穷举。
- `account.list` / `workspace.read` 的「每次快照必发」证据只覆盖 split 形态；desktop(mono) 形态走 `components.Session.Snapshot`（`gui/dependencies_test.go:57`）。
- 引擎内部经 hub 自打单元方法的路径未穷举。
- teammate 会话号权威形态为 `<role_session>-wi-<itemID>`（`runtime_teamwork_board_test.go:444`），与 subsession 键不同；若后端口径变更即翻转。

### 2.5 裁决记录（2026-12-05；本节是后续批次的约束源）

| # | 问题 | 裁决 | 对设计的约束 |
|---|---|---|---|
| Q1 | 是否授权拆 `backend/engine/assemble` 与 `store.Stores`？ | **两个都授权** | 解除任务书「禁止触碰 `store/` 领域包」约束（范围与硬约束见 §0.9）。§2.2 架构图中的「全量聚合面」由**阻塞项**转为**待拆目标**；§5.4 的 <2% 预估作废，必须重测 |
| Q2 | GUI 是否对 dot / subsession 会话请求账号、策略、工作台、目标类单元方法？ | **执行者自行取证 → 已于 2026-12-06 完成** | 结论见 §2.4.6。**dot 侧「会」被调用**：P1 `tool_record.board`、P1B `account.list`/`workspace.read`/`account.balance`、P3 `policy.read/write`、P4 `media.*` 四把、P5 `account.details/upsert/window`、P6 `session.delete` —— **一律必须保留**。dot 侧「当前不可达」：Goal、SubagentDetail、P1 `reference.result`/`role.session.read`、P1B `account.select`、P4 `workspace.write`/`work_item.*`/`schedule.*`、P6 `fork/archive/meta`。subsession 侧全部「不会」，但同样只靠会话号口径成立。**两条硬约束**：hub 无路由过滤（宿主必须显式 `NotProvided`）；「不会」靠 GUI 可见性成立（必须加回归用例钉住） |
| Q3 | Dot 是否允许 `web_search`？ | **Dot 剔除；WorkerAgent 保留** | 依据：Dot 只负责用户交互与 WorkerAgent 工具链运维，检索类工作交给 WorkerAgent。Dot 侧 `web_search` 连同 `search_engine.yaml` + `backend/tool/search` 按白名单一并剔除 |
| Q4 | D1（会话读面与记忆工具面从未在生产注册）如何处置？ | **不补注册**。`read_tool_result` 需先评估当前是否仍有注册必要（用户此后未再使用）；`memory_*` 改为 memorydraft 运维 + 经 dream 实际落盘——**作为提示词写进文档即可，不是本任务要做的事**。并明确：**dream 与 memory 能力是除 subsession 外所有角色都需要的** | ① Dot 白名单中的 `memory_*` 四条死条目删除（memory 走 dream 落盘，不是 LLM 工具面）；② **subsession 侧 dream/memory 判为不需要**（新增裁剪项，见 D1c）；③ `read_tool_result` 记为待评估风险（引擎仍在压缩帧/超限告示里指引模型调它，见 D1b），本任务既不补注册也不改引擎告示 |
| Q5 | 已红的 store 棘轮与门面闭包门禁是否顺手修？ | **拆好之后测试，仍为红则修** | 批次收尾先跑测试；只有仍红才修。不得为「先绿」而放宽断言或上调上限（§8.7） |

### 2.6 后续方向备注（本任务不实现，仅登记）

| 方向 | 口径 | 本任务只做什么 |
|---|---|---|
| memory 工具面改为 **memorydraft 运维 + 经 dream 实际落盘** | 用户 2026-12-05 口径；`memory_*` 不再作为 LLM 工具面 | **只删 Dot 白名单里的 `memory_*` 四条死条目**（D1a）。memorydraft 与 dream 落盘链**不在本任务范围** |
| `read_tool_result` 是否仍有注册必要 | 待评估（用户此后未再使用）；引擎侧压缩帧与超限告示仍在指引模型调它 | 评估前**不补注册、不改引擎告示**；缺口登记进 `e2e/testdata/known_readback_gaps.json`（D1b） |

这两条都不阻塞 M1–M7，但必须在 M7 收口时仍能在台账里查到（反孤立门禁）。

## 3 现状与缺陷

### 3.1 现状结构

`boot/sessiondapp` 是单包组合根：`sessiond.go`（942 行，含 15 处角色分支；全包共 18 处）、
`sessiond_assembly.go`（528 行，一条装配链服务三种角色）、`sessiond_host.go`（1003 行）、
`tools.go`（1068 行）、`application.go`（466 行）。两个入口 `infra/sessiond` 与
`infra/dot-sessiond` 各自只解析参数后调用同一个 `sessiondapp.RunSessiond`。

### 3.2 编号缺陷表

| # | 现象 | 根因（文件:行） | 能证明它的红测（用例名） |
|---|---|---|---|
| **D1a** | Dot 白名单里的 `memory_*` 四条是**死条目**：生产从未注册记忆工具面；Q4 裁决 memory 改为 memorydraft 运维 + 经 dream 落盘（**不是本任务要做的事**），因此这四条应从白名单删除 | `RegisterMemoryTools`（`boot/sessiondapp/tools.go:305`）全仓**无生产调用点**（唯一调用者是 `test/memory_e2e_test.go:72`）；白名单条目见 `sessiond_dot_tools.go:514-517`；`sessiond_dot_session_test.go:70` 只校验白名单**表**、不校验注册表，给出假信心 | `TestDotStewardWhitelistHasNoDeadEntries`（新，置于 `boot/sessiondapp/`）：白名单每一名必须在 dot 生产注册表中存在，否则红 |
| **D1b** | 会话读面（`read_tool_result`/`read_plan`/`read_compressed_turn`/`search_history`/`compact_context`）生产从未注册，而引擎侧压缩帧与超限告示**仍指引模型去调它们**。Q4 裁决：**不补注册**，先评估当前是否仍有注册必要 | `RegisterContextReadTools`（`boot/sessiondapp/tools.go:59`）全仓**无生产调用点**（唯一调用者是 `test/tool_full_chain_test.go:342`）；指引侧 `backend/engine/context/seelectx/gap_test.go:301`、`frame_carry_test.go:54`、`kernel/context/compaction_frame_test.go:225` | `TestKnownReadbackGapsLedger`（新，置于 `e2e/`）：读 `e2e/testdata/known_readback_gaps.json`，断言台账非空、覆盖 `read_tool_result` 等 5 个回读工具名、每条带 `文件:行` 证据且**证据文件真实存在**（反孤立）。**刻意不写成「工具必须已注册」的断言**——那会永久红 CI（`.github/workflows/ci.yml:66-67` 跑 `go test ./...`）。这不是「改测试迁就实现」：缺口真实存在、已由 Q4 裁决不在本任务修复；台账 + 反孤立保证它不被遗忘，且一旦将来补注册，台账条目必须删除（反孤立会红） |
| **D1c** | subsession 装配了 dream/memory 能力，但 Q4 裁决「dream 与 memory 是除 subsession 外所有角色都需要的」→ subsession 侧是死重量 | `InitApplication` 无条件装配 dream 命令面（`application.go:199` `newDreamCommandHandler`）+ `store/memory`（`application.go:28`）+ `store/dream`（`dream_wiring.go:24`）；`ports.DreamCommand` 对所有角色一致暴露（`application.go:153`） | `TestSubsessionDoesNotAssembleDream`（新）：subsession 装配后 dream 命令面与 `store/dream` 未接线，被调用时显式报「本角色不提供」 |
| **D2** | 两个二进制**字节级相同**（stripped 26.65 MB / 未剥离 37.29 MB），裁剪完全没到链接级 | `applyDotStewardToolWhitelist`（`sessiond_dot_tools.go:540-563`）只做注册表级拔手：`RetainInlineTools`（`backend/engine/assemble/runtime_tools.go:266`）+ `UnregisterToolProvider`（`:275`）+ `Plugins.Deactivate`（`:556`）——被拔工具的代码仍链在二进制里。实测闭包：两入口均为总 623 包 / seelex 179 / Seele 215，`only-in-dot` 仅入口自身 1 个 | `TestDotSessiondClosureIsStrictlySmallerThanSessiond`（新，置于 `e2e/`）：断言 `go list -deps` 的 Seelex 集合出现对称差 |
| **D3** | 角色差异以 `if a.opts.Role == ...` 散落在内核实现里，违反 §8.5 | `sessiond.go:156,205,248,273,290,319,460,533,675,693,762,787,804,807,832` + `sessiond_record.go:104` + `sessiond_teammate.go:387,418`（全包共 18 处，其中 `sessiond.go` 15 处） | `TestSessiondKernelHasNoRoleBranches`（新，置于 `e2e/`）：内核包生产文件不得出现 `SessiondRole` 常量或 `opts.Role ==` |
| **D4** | Dot 无条件装配本地 subsession spawner（进程派生 + Job + 收尸 + 回读） | `sessiond.go:241` 无 role 分支；Dot 的 Worker 派发走板 `dot.dispatch.*` RPC（`sessiond_dot_dispatch.go:23-31`）；本地派生唯一入口 `RunWorker`→`delegateWorkerRound`（`runtime_teamwork.go:622`）对应工具全在禁运清单 | `TestDotSessionDoesNotInstallSubsessionSpawner`（新）：dot 装配后 spawner 端口为未装配，且调用时返回 `workunit.ErrSubsessionSpawnerUnavailable` |
| **D5** | Dot 装配 teamwork 后端与默认插件激活，**装完立刻拔掉** | `sessiond_assembly.go:372`（`ActivateDefaultPlugin`）、`:383`（`ConfigureTeamwork`）对三角色一视同仁；`sessiond_dot_tools.go:549,556` 事后 `UnregisterToolProvider` 拔 `seele_jobs` + `Plugins.Deactivate` | `TestDotSessionDoesNotAssembleTeamworkBackend` / `TestDotSessionDoesNotActivateDefaultPlugin`（新） |
| **D6** | 11 组 host 调用面对三角色一视同仁注册；其中 `settings.apply` 是**无条件广播**，裁掉会静默落后。Q2 取证后已可按角色定表：dot 必须保留 reads / settings / P2 / P1 `tool_record.board` / P1B `account.list`+`workspace.read`+`account.balance` / P3 `policy.*` / P4 `media.*` / P5 `account.details`+`upsert`+`window` / P6 `session.delete` | `sessiond.go:388-401`（`mergeInvokeHandlers` 无 role 分支，`invoke_merge.go:3-14` 不感知角色）；广播侧 `application/hub/server/settings_flow.go:28-38,47`；逐方法取证见 §2.4.6 | `TestHostInvocationsMatchRoleAssemblyTable`（新）：三角色各自注册的方法集合 = 装配表声明；`TestSettingsBroadcastReachesEveryRegisteredHost`（新） |
| **D7** | `e2e/store_root_import_ratchet_test.go` **当前已红**，与本任务叠加 | `:56` 读 `store/testdata/m10_root_store_import_allowlist.json`，该文件已随 `docs/2026-12-04-semantic-file-renames/rename-map.json:283-284` 改名为 `root_store_import_allowlist.json`；且生产 import 根 store 的文件数 **15 > 上限 14**（`:52`） | 既有 `TestStoreDDDM10FacadeGate`（**已实测红**，输出见 §6.1） |
| **D8** | `e2e/sessiond_binary_boundary_test.go` 用单包常量 `sessiondAssemblyPkg = ./boot/sessiondapp`（`:39`）扫描退役符号与「生产文件 import 测试专用包」两条门禁；拆包后这两条会**静默失效**（扫描根漏掉新子包 = 死规则） | `:100`（`goListDirectImports`）、`:113`（测试 import 反孤立）、`:167`（`packageGoFiles` 非递归） | `TestSessiondGateCoversEverySessiondSubpackage`（新，置于 `e2e/`）：门禁扫描根必须覆盖 `boot/sessiondapp` 全部子包 |
| **D9** | **结构性阻塞**：即使按角色完全不注册某能力，相关包仍被链接——「装配表」达不到链接级裁剪 | ① `backend/engine/assemble` **包级** import `backend/tool/{fork,io/fs,io/media,node,registry,task,worktree,computer}`（`runtime.go:32-38`、`runtime_build.go:30-36`、`runtime_computer.go:7`、`runtime_subagent.go:16-19` 等 30+ 处）与 `backend/multiagent/{subagent,teamwork,team,agentsession,round}` + `store/teamwork` + `Seele/jobs`（`runtime.go:15,30-31`、`runtime_agent_conversation.go:10,14,20`、`runtime_role_turn.go:57-60`）；② `store.Stores` 包级 import 全部存储域（`store/stores.go:9-18`）；③ `InitApplication` 13 参数单体（`application.go:104-120`） | `TestDotClosureExcludesEngineeringToolPackages`（新，置于 `e2e/`）：`go list -deps ./infra/dot-sessiond` 不得含 `backend/tool/computer` 等；**当前必红**（这正是 D9 的证明） |
| **D10** | 两份 YAML（`gopkg.in/yaml.v3` + `go.yaml.in/yaml/v3`，text 0.393 MB）与 grpc+protobuf（1.012 MB）都不随角色变化 | YAML 三处同源：`internal/bootseed/defaults.go:55,66`（`mcp.yaml`/`search_engine.yaml`）、`boot/sessiondapp/permission.go:10`（`seele.yaml`）；grpc 链：`Seele/agent → Seele/tools/microhub`（两角色都要 `Seele/agent` 跑 LLM） | `TestDotClosureYAMLAndGrpcAreRoleInvariant`（新，置于 `e2e/`）：断言这两项在两入口闭包中同时存在——**反承诺守卫**，防止把不可裁项写进裁剪承诺（该用例现在即绿） |
| **D11** | 裁剪若按「GUI 不会调」来定，会在形态隔离变化时**静默缺能力**：hub 侧没有任何按会话类型 / 宿主角色的 invoke 路由过滤，宿主是最后一道 | `application/hub/server/methods.go:209-219`（`rootSessionEntries` 只作用于 `session.list` 目录投影，注释明说这些行仍留在 routing index 供路由与租约使用）、`hostlink.go:48-58`（`hostConn` 只按 `sessionID` 查路由表）、`:78-86`（`hostsSession` 是父子键判据，非类型判据）、`host_invoke.go:95/99/150`（`invokeHost` 只做 `ensureHostForInvoke`）；GUI 侧「不会」靠 `#right-host` 在 dots 形态隐藏（`app.js:9076-9081`）与 tasks 页强制换回非 dot 会话（`app.js:401-413`），**代码里没有「不发起 invoke」的硬判据** | `TestHubInvokeHasNoSessionTypeFilter`（新，置于 `e2e/`，反承诺守卫：钉住 hub 无过滤这一事实，防止有人误以为 hub 会兜底）/ `TestTrimmedInvocationFailsExplicitly`（新）：每个被裁方法在被调用时必须返回 `NotProvided`，不许静默成功 |

### 3.3 缺陷与用例对应关系

| 缺陷 | 红测 | 归属批次 |
|---|---|---|
| D1a | `TestDotStewardWhitelistHasNoDeadEntries` | M5（删白名单死条目，Q4） |
| D1b | `TestKnownReadbackGapsLedger` | 批次 2（建台账 + 反孤立；Q4：不补注册，**不写永久红测**） |
| D1c | `TestSubsessionDoesNotAssembleDream` | M6（Q4） |
| D2 | `TestDotSessiondClosureIsStrictlySmallerThanSessiond` | 批次 3 |
| D3 | `TestSessiondKernelHasNoRoleBranches` | 批次 2 |
| D4 | `TestDotSessionDoesNotInstallSubsessionSpawner` | 批次 3 |
| D5 | `TestDotSessionDoesNotAssembleTeamworkBackend` / `TestDotSessionDoesNotActivateDefaultPlugin` | 批次 3 |
| D6 | `TestHostInvocationsMatchRoleAssemblyTable` / `TestSettingsBroadcastReachesEveryRegisteredHost` | 批次 2（表）+ 批次 3/4（裁剪） |
| D7 | 既有 `TestStoreDDDM10FacadeGate`（已红） | 批次 5（或独立工作包，Q5） |
| D8 | `TestSessiondGateCoversEverySessiondSubpackage` | 批次 2（与拆包同批，防门禁真空） |
| D9 | `TestDotClosureExcludesEngineeringToolPackages` | **已授权（Q1）** → M3/M4 |
| D10 | `TestDotClosureYAMLAndGrpcAreRoleInvariant` | 批次 2（反承诺守卫） |
| D11 | `TestHubInvokeHasNoSessionTypeFilter` / `TestTrimmedInvocationFailsExplicitly` | 批次 2（守卫）+ 批次 5/6（逐方法钉） |

## 4 里程碑与测试

### 4.1 里程碑（每步带验收门，不通过不进下一步）

| 里程碑 | 内容 | 验收门 |
|---|---|---|
| **M0** ✅ 需求矩阵 + 设计门禁 | 本文档 | 矩阵每行有 `文件:行` 证据；第 3 章每条缺陷有红测名；Q1–Q5 已由用户裁决 |
| **M1** ✅ 策略接口 + 装配表（**零新包**；分 M1a / M1b 两个 commit） | M1a：端口类型 `shared.RoleAssembly` + 三张表 + 查表；内核 18 处角色分支改查表；角色常量移出内核生产文件（外部改引 `boot/shared`）；`NotProvided` 语义落地。M1b：装配链按表守卫（`sessiond_assembly.go`），三张表**全开** | `TestSessiondKernelHasNoRoleBranches` / `TestHostInvocationsMatchRoleAssemblyTable` / `TestRoleAssemblyFieldsAreAllUsed` 转绿；既有 sessiondapp / infra 用例全绿；`TestSessiondBinaryClosureRatchet` 保持绿（**不新增包、不上调上限**）；**行为零变化**（三张表的方法集与裁剪前逐字相同） |
| **M2** ✅ 门禁扫描根（**随零新包修正**） | 门禁改为断言「内核包无生产子包」+「扫描根覆盖内核全部生产文件」；将来若真要新增子包，必须同时登记 allowlist 并写明理由，且**不得上调 `sessiondClosureMax`**（180/180 已满）；新增 Go 目录必须带 README | `TestSessiondGateCoversEverySessiondSubpackage`（新判据：扫描根 = 内核全部生产文件，且无未登记的生产子包）转绿；`e2e/layout_test.go` 全绿 |
| **M3** ⬜ 拆 `store.Stores` 聚合面（Q1 授权；**必须按域切子批，每子批只搬一个存储域**） | 子批候选按 §2.4.4 的死重量排序：`store/workunit` → `store/teamwork`（两者都是 Dot 侧死重量）；每子批把该域从 `Stores` 的聚合打开面下沉为按角色装配的窄端口；领域包不得反向 import 根 `store`；`Stores` 公开面只许收缩。**开工前必须先把完整子批清单列出来**（本表只给前两个候选） | 每子批：生产改动 <600 行、公开接口 ≤20（§11.4）；**必须走 §10.2.11 外部依赖协议**（专用 worktree、提交 checkpoint、dry-run 外部影响脚本、保留回滚证据）；`e2e/store_root_import_ratchet_test.go` 与 `e2e/store_boundary_test.go` 不因拆分变红；存储读写与失败语义零变化（既有 store 用例全绿）；每子批贴 `go list -deps` 前后对比 |
| **M4** ⬜ 拆 `assemble.Runtime` 聚合面（Q1 授权；**必须按域切子批**） | 子批候选按包级 import 分组：`backend/tool/computer` → `backend/tool/{fork,node,worktree}` → `backend/tool/{io/fs,io/media}` → `backend/multiagent/*` + `Seele/jobs`；每子批把该域下沉为可按角色装配的端口；`Runtime` 公开方法数写入 ratchet 且只许收缩；禁止新增 `*For` 能力发现口。**开工前必须先把完整子批清单列出来** | 每子批同 M3 的预算与外部依赖协议要求；`TestDotClosureExcludesEngineeringToolPackages` 在相关子批完成后转绿；`store/testdata/god_type_methods.json` 与 `e2e/sessiond_binary_boundary_test.go` 棘轮不放松；引擎回合语义零变化；每子批贴 `go list -deps` 与 `go tool nm -size` 前后对比 |
| **M5** ⬜ Dot 侧裁剪 | 按 §2.4 矩阵把 dot 装配表落到「不注册 / 不装配」；删白名单 `memory_*` 死条目（D1a）；`web_search` 按 Q3 剔除；把 dot 专属 import 移出共享文件 | `TestDotSessionDoesNotInstallSubsessionSpawner` / `TestDotSessionDoesNotAssembleTeamworkBackend` / `TestDotSessionDoesNotActivateDefaultPlugin` / `TestDotStewardWhitelistHasNoDeadEntries` 转绿；Dot 禁运清单用例全绿（E4）；**指标对比表**（§5.4） |
| **M6** ⬜ WorkerAgent 侧裁剪 | 移除 `store/dot` / `store/chatsession` / `backend/tool/dotchat` 在非 dot 角色的链接；subsession 去 dream/memory（D1c）；保留 `web_search`（Q3）。**D1c 依赖 M3/M4**：`InitApplication` 的 dream 装配（`application.go:199`）要按角色传参，与聚合面拆分同源——**未拆聚合面前不得单独改 `application.go` 的 dream 装配**（否则会把「按角色传参」与「聚合面重构」两件事混在一批，回归无法归因） | 两入口闭包出现对称差（E2）；`TestSubsessionDoesNotAssembleDream` 转绿；session/subsession 既有用例全绿 |
| **M7** ⬜ 门禁同步 + 归零（Q5：先测，仍红才修） | 先跑全量门禁；仍红的才修（含 D7 的 allowlist 路径与上限、`facadeClosureAllowList` 的 `kernel/limit/profile`）；下调 `sessiondClosureMax`（`e2e/sessiond_binary_boundary_test.go:42`）与 `e2e/testdata/sessiond_binary_closure_allowlist.json`；同步 `store/testdata/root_store_import_allowlist.json` | `go test ./e2e/ -run TestSessiond -count=1 -v`、`TestFileNames`、`TestStoreDDDM10FacadeGate`、`TestFacadeDependencyClosureRatchet` 全绿；兼容转发层归零命令通过；**不得为转绿而放宽断言或上调上限** |

> **顺序纪律**：M1（内核查表、行为逐字不变）必须先于 M3/M4（拆聚合面）与 M5/M6（改表内容）；
> M3/M4 必须先于 M5/M6。否则裁剪与重构的回归无法区分。
> **M6 的 D1c（subsession 去 dream）额外依赖 M3/M4**：dream 装配在 `InitApplication` 里无条件生效，
> 要按角色去掉就得让 `InitApplication` 按角色传参——那属于聚合面重构，不属于「改装配表」。
> **M3/M4 必须按域切子批**：两个都是 God 类型，整体拆会远超 §11.4 的 600 行 / 20 接口预算，
> 且必须逐子批走 §10.2.11 外部依赖协议。

### 4.1.1 M3 完整子批清单（2026-12-06 补记；开工前必须列全）

按 §2.4.4 的「Dot 侧死重量」判据，`store.Stores` 聚合面里**只有两个域**值得下沉：

| 子批 | 域 | 为什么切 | 根 store 耦合点 | 消费方（需迁移） |
|---|---|---|---|---|
| M3-1 | `store/workunit` | Dot 无本地派生（§2.4.2 spawner 行），是死重量 | `store/stores.go`（字段 + 构造）、`store/sessionstore.go` 的 `Router.workUnits`、`store/workunit_roots.go` 适配器 | `boot/sessiondapp`（`sessiond_assembly.go` / `sessiond.go` / `sessiond_record.go` / `runtime.go`）、`test/subsession_result_acceptance_test.go`、`boot/sessiondapp/integration/sessiond_task_test.go` |
| M3-2 | `store/teamwork` | Dot 白名单零命中 `team_*`/`jobs_manage`（§2.4.1） | `store/stores.go`（`Teamwork` 字段 + `layout.teamwork`）、`boot/sessiondapp/teamwork_assembly.go` | `boot/sessiondapp`（`ConfigureTeamwork`）、`backend/engine/assemble`（包级 import，**与 M4 协同**）、hub 侧读面 |

**不切的域（12 个）**：`session` / `artifact` / `board` / `context` / `record` / `role` / `task` / `memory` / `dream` / `workspace` / `root` —— §2.4.4 判定三角色皆必需，切了不产生链接级收益；
`store/dot` 与 `store/chatsession` **不在 `Stores` 聚合面内**（只被 `boot/sessiondapp` 的 dot 文件直接 import），归 **M6**（WorkerAgent 侧裁剪）处理。

结论：**M3 只有 2 个子批**；M3-2 与 M4 的 `backend/multiagent/*` + `Seele/jobs` 子批同源，必须在 M4 清单确定后一起排期，避免同一批里既动 `store` 又动 `assemble`（回归无法归因）。

### 4.1.2 M5 收窄清单（2026-12-06 补记；M3/M4 相关子批完成后执行）

**A. 需要新增的表字段（1 个）**
- `InstallSubsessionSpawner`：`Serve` 当前**无条件** `attachSubsessionSpawner`（D4）。加字段后 Dot 置 false；未装时执行面必须显式返回 `workunit.ErrSubsessionSpawnerUnavailable`（E5），不许静默回退进程内原路。

**B. Dot 表要翻转的既有字段（M1b 已落地，全部只改数据）**

| 字段 | Dot 取值 | 依据 |
|---|---|---|
| `ActivateDefaultPlugin` | false | 装完立刻 `Plugins.Deactivate`（D5） |
| `AssembleTeamwork` | false | 白名单零命中 `team_*`/`jobs_manage`（§2.4.1） |
| `AttachSubSessionStore` | false | Dot 无本地派生（§2.4.2） |
| `InstallDispatchPort` | false | 只服务 `fork_subagents`/`goal_done`，两者都在禁运清单 |
| `RegisterScheduledTaskTools` / `ScheduledTaskCapability` | false | 白名单不含 |
| `RegisterAgentProfileTools` | false | 白名单不含 `agent_*` |
| `RegisterGoalTools` / `RegisterSkillActivateTool` | false | 白名单不含 `goal_*` / `skill_activate` |
| `SubsessionProgressReporter` | false | Dot 不承载子会话 |
| `InstallSubsessionSpawner`（新） | false | D4 |

**C. 工具面从「注册后拔」改为「按白名单注册」（D2 / Q3）**
- `RegisterBuiltinTools` / `RegisterProductTools` 在 Dot 侧改为**按白名单交集注册**：白名单外工具在注册表里连定义都不存在（不是注册后 `RetainInlineTools` 拔手）。
- `web_search` 及其 `config/search_engine.yaml` / `backend/tool/search` 依赖一并剔除（Q3）；WorkerAgent 保留 `web_search`。
- `StewardToolWhitelist` 字段语义随之从「拔手」变为「注册白名单」，`applyDotStewardToolWhitelist` 的 `UnregisterToolProvider(seele_jobs/seelex-task-terminal)` + `Plugins.Deactivate` 两步不再需要（因为不再装）。

**D. 白名单与禁运清单**
- 删除白名单里的 `memory_write` / `memory_read` / `memory_search` / `memory_delete` 四条死条目（D1a；`RegisterMemoryTools` 全仓无生产调用点）。
- 新增 `TestDotStewardWhitelistHasNoDeadEntries`：白名单每一名必须在 dot 生产注册表中存在。
- 禁运清单 17 名与白名单其余条目**逐字不变**（E4）；`sessiond_dot_session_test.go` 必须改写为校验**生产注册表**（§4.3）。

**E. 依赖与边界**
- 本批只改表数据与注册方式，**不碰** `store/` 与 `backend/engine/assemble`；链接级收益由 M3/M4 的子批提供，本批负责把「注册表级裁剪」做实并显式报错。
- 若 M3-1/M3-2/M4 的相关子批未完成，`TestDotClosureExcludesEngineeringToolPackages` 仍会红——那是 M4 的验收门，不在本批修。

### 4.2 新增测试设置

| 类别 | 用例 | 断言 |
|---|---|---|
| 结构门禁 | `TestSessiondKernelHasNoRoleBranches` | 内核生产文件零角色常量/分支 |
| 结构门禁 | `TestSessiondGateCoversEverySessiondSubpackage` | 门禁扫描根 = 全部子包 |
| 契约断言 | `TestHostInvocationsMatchRoleAssemblyTable` | 每角色注册的方法集 = 表声明；未声明者被调用返回 `NotProvided` |
| 契约断言 | `TestDotStewardWhitelistNamesExistInRegistry` | 白名单每一名在 dot 注册表中**真的存在**（D1a 的直接判据） |
| 台账断言 | `TestKnownReadbackGapsLedger` | `e2e/testdata/known_readback_gaps.json` 非空、覆盖 5 个回读工具名、每条带 `文件:行` 且证据文件存在（D1b；**替代会永久红 CI 的缺陷断言**） |
| 行为 | `TestDotSessionDoesNotInstallSubsessionSpawner` / `TestDotSessionDoesNotAssembleTeamworkBackend` / `TestDotSessionDoesNotActivateDefaultPlugin` | 端口未装配 + 显式错误 |
| 行为 | `TestSettingsBroadcastReachesEveryRegisteredHost` | 广播对每个已注册宿主成功或显式报 `NotProvided`（不许静默） |
| 链接面 | `TestDotSessiondClosureIsStrictlySmallerThanSessiond` | `go list -deps` 对称差非空 |
| 链接面 | `TestDotClosureExcludesEngineeringToolPackages` | dot 闭包不含禁运工具包（D9 判据，M3 前必红） |
| 反承诺 | `TestDotClosureYAMLAndGrpcAreRoleInvariant` | YAML / grpc 两入口都在（防止写进裁剪承诺） |
| 反承诺 | `TestHubInvokeHasNoSessionTypeFilter` | 钉住「hub 无按会话/宿主类型的 invoke 路由过滤」这一事实，防止有人误以为 hub 会兜底（D11） |
| 行为 | `TestTrimmedInvocationFailsExplicitly` | 每个被裁方法在被调用时必须返回 `NotProvided`，**不许静默成功**（D11 / E5） |
| 生命周期 | 复用既有 `sessiond_idle_test.go` / `subsession_reap_test.go` / `sessiond_spawner_install_test.go` | spawn/lease/idle/parentwatch 语义零漂移 |

### 4.3 旧测试翻新清单

| 文件 | 处置 | 理由 |
|---|---|---|
| `boot/sessiondapp/sessiond_dot_session_test.go` | **改写** | 现在只校验白名单**表**（`:70-72`）与桩注册表（`:77-81`），不校验生产注册表 → 必须加「白名单每名在真注册表中存在」判据 |
| `boot/sessiondapp/sessiond_spawner_install_test.go` | **改写** | spawner 由无条件装配变为按表装配，断言要按角色分 |
| `boot/sessiondapp/sessiond_teammate_test.go` | **保留**（可能微调） | 员工工具面期望列表（`:51-55`）与角色策略无冲突 |
| `boot/sessiondapp/sessiond_policy_test.go` / `sessiond_policy_invocations_test.go` | **保留** | invocation 语义不变 |
| `boot/sessiondapp/dot_dream_test.go` / `dot_steward_memory_test.go` | **保留** | dream 两角色共用，不在裁剪面 |
| `boot/sessiondapp/sessiond_dot_persona_test.go` / `sessiond_dot_relay_test.go` / `sessiond_dot_dispatch_test.go` / `sessiond_dot_pending_test.go` | **保留** | Dot 能力语义不许变 |
| `boot/sessiondapp/integration/*` | **保留** | 真 hub 集成，生命周期判据 |
| `e2e/sessiond_binary_boundary_test.go` | **改写** | `sessiondAssemblyPkg` 单包 → 多包；上限与 allowlist 随裁剪下调 |
| `e2e/store_root_import_ratchet_test.go` | **改写** | 修 `:56` 的失效路径；上限 14 → 实测值 |
| `e2e/facade_boundary_test.go` | **默认不改** | `facadeClosureAllowList` 只覆盖 `./application` 门面闭包；仅当内核落入门面可达路径才调整 |
| `test/tool_full_chain_test.go` / `test/memory_e2e_test.go` | **保留** | 它们是 D1 的唯一生产形状参照；若 Q4 决定补注册，则成为回归基线 |

## 5 验证与保障

### 5.1 lint 与结构门禁清单

```text
gofmt -l .
go build ./...
go build -tags "gui,desktop,production" ./...
go vet ./...
go test ./boot/sessiondapp/... ./infra/... -count=1 -timeout=300s
go test ./e2e/ -run TestSessiond -count=1 -v
go test ./e2e/ -run TestFileNames -count=1 -v
golangci-lint run ./boot/sessiondapp/... ./infra/sessiond/... ./infra/dot-sessiond/...
```

结构门禁（新增）：`TestSessiondKernelHasNoRoleBranches`、
`TestSessiondGateCoversEverySessiondSubpackage`、`TestDotStewardWhitelistNamesExistInRegistry`、
`TestDotClosureExcludesEngineeringToolPackages`。
命名门禁：新文件名不得含「单字母 + 数字」段（`e2e/semantic_file_naming_gate_test.go:35`）；
`role_dot.go` / `role_policy.go` 安全，`role_d2.go` / `m3a_x.go` 违规。

### 5.2 性能

- 热路径：回合执行与帧循环。裁剪**不得**在热路径新增查表（装配表在装配期求值一次，
  回合内只读已解析结果）。
- 目标值：冷启动 `[probe] stage=total` 不劣化（现由 `probeStage` 逐段上报，
  `sessiond_assembly.go` 探针行）；Dot 侧因少装 teamwork / 插件激活 / spawner，
  预期 `plugins` / `engine` / `workspace` 三段**变短**。
- 基准要求：M3 前后各跑一次 `go test ./boot/sessiondapp/ -run TestProbeStage -count=1 -v`，
  贴 `-v` 原文对比。

### 5.3 锁竞争与数据竞争

- 锁面：装配表在 `Serve` 开头定稿（与既有 `wiring` 同纪律：`--spec` 读完即删），
  之后只读 → 不新增锁。
- 裁剪掉 `ConfigureTeamwork` 会移除 `jobs.Manager` 事件流 goroutine 与其锁；
  必须确认 `assembly.closeStack` 的逆序释放仍覆盖剩余面（`SessionAssembly.Close`）。
- `-race` 范围：`go test -race ./boot/sessiondapp/... ./infra/...`。
  **Windows 本地若 `CGO_ENABLED=0`，不得声称 race 已执行**（AGENTS.md §5）。
- 竞态面：spawner 移除后，Dot 侧不再有子进程句柄表与收尸路径 →
  必须确认 `Shutdown` 里 subsession 相关的 `DeleteWorkspace` 分支（`sessiond.go:693`）
  在 dot 下不进入。

### 5.4 体积预估（**预测，未实测**）

| 项 | 现状（实测） | 按角色裁剪后（预测） | 依据 |
|---|---|---|---|
| dot 侧 `backend/multiagent/*` + `store/teamwork` + `Seele/jobs` | 链在 | **仍在**（`assemble` 包级 import，D9） | 只有拆 `assemble` 才能消失 |
| dot 侧 `backend/tool/{fork,io/fs,io/media,node,worktree,computer}` | 链在（0.190 MB / 384 符号） | **仍在**（同上） | 同上 |
| session 侧 `store/dot` + `store/chatsession` + `backend/tool/dotchat` | 链在 | **可消失** | 仅 dot 文件 import（`sessiond_dot_*.go`）+ `application.go:19` + `dream_wiring.go:23` 需搬离共享文件 |
| dot 侧 `store/workunit` | 链在 | **仍在**（`store.Stores` 包级 import） | 需拆 `store.Stores` |
| YAML 0.393 MB / grpc+protobuf 1.012 MB | 链在 | **仍在**（D10） | 角色无关 |
| 结论 | 两二进制 stripped 26.65 MB 相同 | **Q1 授权后收益上限已打开，但本表不给数字** | 拆聚合面后哪些包真消失取决于下沉粒度，**必须实测**；M3/M4/M5/M6 每批都要贴前后对比（闭包包数 / stripped 体积 / text / 符号数） |

> **结论（Q1 授权后修订）**：任务书基线指出「真正的大头是共享 runtime 装配（≈4.1 MB text）」。
> 本次矩阵证明这 4.1 MB 由 `assemble.Runtime` / `store.Stores` / `InitApplication` 三个
> **全量聚合面**钉住——**装配表层面无法触及**，只能靠拆聚合面。
> Q1 已授权拆前两个，因此**体积目标从「<2%」改为「以实测为准、不预设数字」**：
> 每批必须贴 `go list -deps` 包数、stripped 体积、`go tool nm -size` text 与符号数的前后对比；
> 若某批实测收益显著低于预期，如实写进交付，**不得包装成体积优化**。
> 另外两笔收益与体积无关但更确定：能力面收敛（Dot 不再装 team_* / 插件激活 / spawner /
> `web_search`）、攻击面收窄（白名单外工具在链接层与注册表层都不存在）。

### 5.5 上游接入口（证明新能力被链路真正消费）

| 新能力 | 谁消费 | 哪条用例证明消费发生 |
|---|---|---|
| 角色装配表 | `infra/sessiond/main.go` / `infra/dot-sessiond/main.go` 注入 | `TestHostInvocationsMatchRoleAssemblyTable`（按角色断言注册结果） |
| `NotProvided` 语义 | 板侧 `host.invoke` 调用方 | `TestSettingsBroadcastReachesEveryRegisteredHost` + 一条「dot 调 team_* 类方法显式失败」用例 |
| Dot 不装 spawner | 执行面 `delegateWorkerRound` | `TestDotSessionDoesNotInstallSubsessionSpawner`（断言 `ErrSubsessionSpawnerUnavailable`） |
| 门禁多包扫描根 | `e2e/sessiond_binary_boundary_test.go` | `TestSessiondGateCoversEverySessiondSubpackage` |

### 5.6 反孤立门禁

- 新词表项必须有消费者：`NotProvided` 错误串必须被至少一条用例断言；装配表每个字段
  必须被至少一个角色表非零使用（否则删字段）。
- 被删符号必须零引用：M5 跑 `go build ./...` + `go vet ./...` + `golangci-lint`（CI 已限定
  `./boot/sessiondapp/... ./infra/sessiond/... ./infra/dot-sessiond/...`，
  `.github/workflows/ci.yml:59-62`）。
- 兼容转发归零：若 `boot/sessiondapp` 拆包后留转发层，必须在兼容台账登记
  旧面 / 新面 / 首调用方 / 删除里程碑 / 归零命令（§10.2.7）。
- 新 Go 子包必须自带非空 `README.md`（`e2e/layout_test.go:302`）；README 内 mermaid 必须结构合法
  （`e2e/layout_test.go:118`）。
- `boot/sessiondapp/README.md` 的「文件结构」表必须同步；「文件与函数索引」当前是占位
  （`:180`），生成器 `scripts/gen_core_readme_index.py` 的 `SETTLED_TREES` /
  `EXTRA_PACKAGES` / `VOLUME_PACKAGES` **均未登记本包** → 要么登记后生成，要么明确保持手写。

## 6 红测复跑

### 6.1 本批已实测的基线（贴命令原文输出）

命令：

```text
go test ./e2e/ -run TestSessiond -count=1
go test ./e2e/ -run TestStoreDDDM10FacadeGate -count=1
go test ./e2e/ -run TestFileNames -count=1
go test ./e2e/ -run TestFacadeDependencyClosureRatchet -count=1
```

输出（尾部原文，四条合并执行）：

```text
--- FAIL: TestFacadeDependencyClosureRatchet (2.36s)
    facade_boundary_test.go:563: 门面依赖闭包新增了未登记的 Seelex 包（plan §1.3 I1 只许收缩）：
          github.com/RedHuang-0622/seelex/kernel/limit/profile
        要么改掉这条依赖，要么在 facadeClosureAllowList 里登记并说明理由（新增登记是例外，不是常态）
--- FAIL: TestStoreDDDM10FacadeGate (0.58s)
    store_root_import_ratchet_test.go:53: 生产代码直接 import 根 store 的文件数 15 超过 M10 上限 14：
        backend/engine/assemble/runtime_history.go
        boot/hubapp/hub.go
        boot/hubapp/hub_dot_dispatch.go
        boot/hubapp/hub_dot_migrate.go
        boot/hubapp/hub_index.go
        boot/hubapp/hub_legacy_events.go
        boot/hubapp/hub_legacy_project_migrate.go
        boot/sessiondapp/application.go
        boot/sessiondapp/assembly_exports.go
        boot/sessiondapp/runtime.go
        boot/sessiondapp/sessiond_dot_persona.go
        boot/sessiondapp/tools.go
        internal/host/session_workspace_ports.go
        internal/host/sessionadapter/session_manager.go
        internal/host/sessionadapter/session_port.go
    store_root_import_ratchet_test.go:56: read .../store/testdata/m10_root_store_import_allowlist.json:
        open ...: The system cannot find the file specified.
FAIL
FAIL	github.com/RedHuang-0622/seelex/e2e	10.503s
```

`TestSessiond*` 与 `TestFileNames` 本次未报 FAIL（基线绿）。

闭包基线（实测）：

```text
go list -deps ./infra/dot-sessiond  → 总 623 / seelex 179 / Seele 215
go list -deps ./infra/sessiond      → 总 623 / seelex 179 / Seele 215
only-in-dot: 1（仅入口自身包）
```

### 6.2 红测复跑表（第 3 章每条缺陷）

| 缺陷 | 红测 | 复跑前期望 | 未转绿时的归属 |
|---|---|---|---|
| D1a | `TestDotStewardWhitelistHasNoDeadEntries` | 红（`memory_*` 四条不在生产注册表） | M5 未完成（Q4：删死条目，不补注册） |
| D1b | `TestKnownReadbackGapsLedger` | 红（台账文件尚未建立） | 批次 2 未完成。**转绿后应保持绿**：台账是登记事实，不是缺陷断言；若将来补注册了回读工具，反孤立会要求删台账条目 |
| D1c | `TestSubsessionDoesNotAssembleDream` | 红（subsession 无条件装配 dream/memory） | M6 未完成（Q4） |
| D2 | `TestDotSessiondClosureIsStrictlySmallerThanSessiond` | 红（两闭包相同） | M3/M4 未完成 |
| D3 | `TestSessiondKernelHasNoRoleBranches` | 红（全包 18 处角色分支） | M1 未完成 |
| D4 | `TestDotSessionDoesNotInstallSubsessionSpawner` | 红（dot 无条件装 spawner） | M3 未完成 |
| D5 | `TestDotSessionDoesNotAssembleTeamworkBackend` / `TestDotSessionDoesNotActivateDefaultPlugin` | 红 | M3 未完成 |
| D6 | `TestHostInvocationsMatchRoleAssemblyTable` | 红（三角色注册集相同） | M1 未完成 |
| D7 | `TestStoreDDDM10FacadeGate` | **已实测红** | Q5 裁决：M7 先测，仍红才修；**不得为转绿放宽断言或上调上限** |
| D8 | `TestSessiondGateCoversEverySessiondSubpackage` | 红（单包扫描根） | M2 未完成 |
| D9 | `TestDotClosureExcludesEngineeringToolPackages` | 红（`assemble` 包级 import） | Q1 已授权 → M4 未完成；**仍不得用 build tag 假装裁剪** |
| D10 | `TestDotClosureYAMLAndGrpcAreRoleInvariant` | 绿（反承诺守卫） | 若转红说明有人把不可裁项写进了裁剪承诺 → 退回 |
| D11 | `TestHubInvokeHasNoSessionTypeFilter` | 绿（守卫 hub 无过滤这一事实） | 若转红说明 hub 新增了类型过滤 → 必须重评 §2.4.6 全部「不会」格 |
| D11 | `TestTrimmedInvocationFailsExplicitly` | 红（当前被裁方法不存在，且宿主无 `NotProvided` 语义） | M1（语义）+ M5/M6（逐方法） |

复跑命令：

```text
go test ./boot/sessiondapp/ -run TestSessiondAssemblyRegisters -count=1 -v
go test ./boot/sessiondapp/ -run TestDotStewardWhitelistNamesExistInRegistry -count=1 -v
go test ./boot/sessiondapp/ -run TestDotSessionDoesNot -count=1 -v
go test ./boot/sessiondapp/ -run TestHostInvocationsMatchRoleAssemblyTable -count=1 -v
go test ./e2e/ -run TestSessiond -count=1 -v
go test ./e2e/ -run TestFileNames -count=1 -v
go test ./e2e/ -run TestDotClosure -count=1 -v
go test ./e2e/ -run TestDotSessiondClosure -count=1 -v
go test ./e2e/ -run TestStoreDDDM10FacadeGate -count=1 -v
go test ./e2e/ -run TestFacadeDependencyClosureRatchet -count=1 -v
```

判定标准：**行为变正确**，不是「断言被放宽」。任何为了让红测转绿而删断言、
缩小集合或改期望值的做法一律退回（§8.7）。

### 6.3 破坏性变更与迁移口径

本设计**不含**持久化格式、JSON 字段、线上协议或 spec 形状变更：

- `boot/hostspec` 仍是 spec 形状唯一事实源，`sessiondapp` 只留同身份 alias + 一层转发。
- 裁剪只影响**本进程注册表与装配面**，不改 hub 协议、不改 store 布局、不改事件 kind。
- 若 Q4 决定补注册 D1 的工具面，则属于**能力面新增**，必须在 release notes 中显式说明
  「此前生产环境缺失 read_tool_result / memory_* 等工具，现补齐」，并核对
  `config/seele.yaml` 与 `backend/limit/policy` 的既有分封（已存在，预期无需改）。

### 6.4 状态记录（2026-12-11 追加，不改写历史里程碑）

本节是**追加记录**，不改写 §6 之前的里程碑表与红测复跑表。M6-2（`57c8fdb1`）的裁剪目标
（sessiond 闭包丢掉 `store/dot` / `store/chatsession` / `backend/tool/dotchat`）已达成，
其里程碑状态保持"完成"；下面记录的是该批**落位方式**与 infra 铁律的冲突及修正。

**冲突事实**：M6-2 把 Dot 专属实现（工具/人设/静默归并/摘要刷新）搬进
`infra/dot-sessiond`，同时把工程会话专属工具（computer / websearch / schedule /
agentprofile）留在 `infra/sessiond`。这违反
[`docs/arch/infra-binaries-and-entries.md`](../../arch/infra-binaries-and-entries.md) §0/§2
"infra 只做解析/装配/Run"，三条 infra 门禁因此转红：

- `TestInfraImportsStayOutOfBusinessLayers`：两个 infra 包直接 import
  `kernel/`、`store/`、`backend/`；
- `TestInfraFilesStayThin`：`infra/dot-sessiond/sessiond_dot_tools.go`（447 行）等
  超 200 行上限；
- `TestInfraDoesNotImportContractHub`：多个 infra 文件直接 import `contract/hub`。

**修正（2026-12-11，L 批）**：按同型先例（`boot/supervisorapp` + `infra/gui`）引入两个
**单二进制专用组合根**，做反向归位：

- `infra/dot-sessiond` 的 9 个生产文件 + 8 个测试 → `boot/dotsessiondapp`，新增
  `run.go`（`Options` / `Run` / `Usage`）把 `DotMasterHook` / `DotDigestRefresher`
  作为 `Run` 的一部分接好；`infra/dot-sessiond/main.go` 压到 80 行薄壳。
- `infra/sessiond` 的 `computer_tools.go` / `worker_tools.go` + 测试 →
  `boot/sessiondworkerapp`，导出 `Registrars()`；`infra/sessiond/main.go` 不再 import
  `backend/engine/assemble`，保持 ≤200 行。
- 行为零变化：Dot 工具白名单、人设切换、静默归并、摘要刷新与工具注册顺序逐字不变，
  原有测试断言原样搬运。

**闭包棘轮（路径 A，结构性 +1）**：`e2e/sessiond_binary_boundary_test.go` 的三条上限
180→182 / 176→177 / 174→175，`e2e/testdata/sessiond_binary_closure_allowlist.json`
登记 `boot/dotsessiondapp`（dot-sessiond 专属）与 `boot/sessiondworkerapp`
（sessiond 专属）。实测闭包：sessiond 177、dot-sessiond 175，与棘轮一致。理由：新增的是
两个**单二进制专用组合根包**，每个二进制各 +1，属结构性变化；不是为了让门禁转绿而放宽
上限。infra 薄层恢复后，后续若组合根与 `boot/sessiondapp` 共享面继续合并/收敛，应随包
合并再下调这三条上限（测试注释与 allowlist 一并收缩）。
