# 权限体系改造：跨仓三阶段总览（P1 机制 → P2 默认体系 → P3 下游应用）

状态：**部分实施**（P1/P2 上游已落地；下游 S0/S1/S2 已实施；S3a 主体层 / 位运算 / 向量层已删除（2026-11-22）；S3b 规则表层 / TierVector / Checker 壳 / 提权归属读面已删除（2026-11-22）；S3c 角色权限面板（权限向量）全链已删除（2026-11-22）；S4/S5 未开始）　决策日期：2026-11-22
触发：用户裁决「这个破坏性更新是**上游首先支持权限设计体系插件化**，然后才是做出**默认的权限设置体系内容**，然后才是**下游应用的改动**，这是一个庞大任务的里程碑」。

涉及仓库：

| 代号 | 仓库 | 路径 | 角色 |
|---|---|---|---|
| **上游** | `github.com/RedHuang-0622/Seele` | `G:/Program/go/Seele` | 机制 + 默认体系 |
| **下游** | `github.com/RedHuang-0622/seelex` | `G:/Program/go/seelex` | 应用面改造与旧层删除 |

细节文档：

- P1：[`seele-permission-pluggable.md`](seele-permission-pluggable.md)（上游提案全文）
- P2/P3：[`permission-model-v2.md`](permission-model-v2.md)（两旋钮 + 工具声明 + 路由重构 + 删旧 + 前端）

---

## 0. 跨仓工程纪律

1. **顺序不可倒置**：P1 未发版不动 P2；P2 未发版不动 P3 的删除；下游任何阶段都不得在自己仓库里"再造一份机制"。
2. **上游只做加法**：P1/P2 全部为兼容新增；既有 API 与默认行为逐字不变（旧测试一行不改必须绿）。
3. **下游只在 P3 删自己的层**：P3 之前，下游继续用现有实现跑，不半途切换。
4. **版本即契约**：每一次跨阶段推进对应一次上游 minor 发版，下游 `go.mod` 的版本号就是"当前处于哪个阶段"的证据。
5. **每个阶段独立可回滚**：上游 minor 可退到上一版；下游 P3 用分层删除 + checkpoint commit（见 `permission-model-v2.md` §0.8）。
6. **先红后绿**：每阶段的每个能力先写会失败的用例；合规套件（conformance）在 P1 就要产出，P2 的实现必须过它。
7. **不带病跨阶段**：上一阶段的验收门未全绿，不启动下一阶段的第一张任务。

---

## 1. 三阶段总览

```mermaid
flowchart LR
    subgraph P1["P1 上游机制（Seele）"]
        U0["U0 文档+红测"]
        U1["U1 契约<br/>Policy/Call/Decision/Chain"]
        U2["U2 接线<br/>Gate.Policy + lift(AlwaysAsk)"]
        U3["U3 合规套件+示例"]
        U4["U4 弃用台账 + v0.4.0"]
    end
    subgraph P2["P2 默认体系（Seele）"]
        D0["D0 词表<br/>Sandbox×Approval×Risk×Effect"]
        D1["D1 Judge 纯函数"]
        D2["D2 四模式预设 + 旧档映射"]
        D3["D3 默认沙箱能力表"]
        D4["D4 过 conformance + v0.5.0"]
    end
    subgraph P3["P3 下游应用（Seelex）"]
        S0["S0 升依赖+切契约"]
        S1["S1 工具自带声明"]
        S2["S2 删旧层（主体/位/向量/档位/规则/提权）"]
        S3["S3 前端<br/>模式芯片 / 删角色面板"]
        S4["S4 迁移与文档"]
        S5["S5 真机验证"]
    end
    U0 --> U1 --> U2 --> U3 --> U4
    U4 --> D0 --> D1 --> D2 --> D3 --> D4
    D4 --> S0 --> S1 --> S2 --> S3 --> S4 --> S5
```

| 阶段 | 一句话 | 产物 | 退出门（全绿才进下一阶段） |
|---|---|---|---|
| **P1** | 上游把"补丁式接管"换成"策略插件契约" | `Policy/Call/Decision/Chain/AlwaysAsk` + conformance + `v0.4.0` | 兼容矩阵六种装配全绿；既有 `tools/permission` 测试**一行不改**全绿；`AlwaysAsk` 抬升不可绕过；conformance 能判出违规实现 |
| **P2** | 上游给出一套**可用的默认体系**（两旋钮 + Effect/Risk + 四模式） | `tools/permission/defaultpolicy` + 词表 + 迁移映射 + `v0.5.0` | 4 模式 × 6 类动作矩阵全绿；默认策略过 conformance；benchmark ≤1µs/0 alloc；`-race` 干净 |
| **P3** | 下游把自研的那套删掉，换成"声明 + 两旋钮 + mandate" | 工具声明、路由重构、删旧层、前端模式芯片、迁移告警 | 10 条缺陷红测转绿（D8 允许部分绿）；反孤立台账；前端全绿；真机切模式行为变化 |

---

## 2. 各阶段交付物与验收门

### 2.1 P1 上游机制（详见 `seele-permission-pluggable.md` §4.1）

| 里程碑 | 交付 | 验收门 |
|---|---|---|
| U0 | 文档落 `Seele/docs/`；六枚红测（U-D1…U-D6） | 红，且失败原因是"能力不存在" |
| U1 | `policy.go`（`Call/Decision/ActionPass/Policy/Chain`）+ `ToolMeta.AlwaysAsk` | 契约单测绿；`go vet` 干净 |
| U2 | `Gate.Policy` + `evaluate` 新顺序 + `lift` 统一抬升 | 兼容矩阵六装配绿；旧测试不改全绿 |
| U3 | `permission/conformance` + `example_Implement/12_custom_policy` | 套件能判违规；示例可 `go run` |
| U4 | `BitEnforcer` 适配层 + `PermissionConfig.*` 标 `Deprecated` + README/CHANGELOG + `v0.4.0` | 弃用台账齐；下游升级后行为不变 |

### 2.2 P2 默认体系（在 `seele-permission-pluggable.md` 基础上追加 D 系列）

| 里程碑 | 交付 | 验收门 |
|---|---|---|
| D0 | 词表：`SandboxMode`（read_only/workspace_write/full_access）、`ApprovalPolicy`（never/high/all）、`Risk`（Routine/Dangerous/Irreversible）、`Effect`（FSRead/FSWrite/Proc/Net/Desktop）；每个 Effect 位在"沙箱档 → 允许集"表里有定义 | 词表封闭（未知值拒绝）；位与允许表一一覆盖 |
| D1 | `defaultpolicy.Judge`：唯一纯函数，含 `deny > ask > allow` 与 `AlwaysAsk` 抬升 | 4×6 矩阵全绿；`grep -c "func Judge" == 1` |
| D2 | 四模式预设（变更前确认 / 自主编辑 / 计划模式 / 完全访问）+ 旧 `manual/edit/auto/full` 映射表 | 映射逐条断言；四个模式的组合与文档表一致 |
| D3 | 默认沙箱能力表：`strict` 与 `cwd_gate` 各自允许哪些 Effect；`cwd_gate` 下的"破坏性 + 逃逸构造"两张封闭清单 | 同一命令在两种沙箱档下判定不同（用例）；清单封闭可枚举 |
| D4 | conformance 通过 + 示例（一个宿主最小接线）+ `v0.5.0` | 套件全绿；示例进 CI 编译；benchmark/race 达标 |

> D 系列落在上游的理由：两旋钮 + Effect/Risk 是**通用**的，不是 Seelex 特有；上游提供默认体系后，任何宿主（TUI / headless / 未来产品）都不用再猜一遍。Seelex 特有只保留"工具声明内容 + 前端 + mandate 语义"。

### 2.3 P3 下游应用（详见 `permission-model-v2.md` §4.1 的 S 系列）

| 里程碑 | 交付 | 验收门 |
|---|---|---|
| S0 | `go.mod` 升到 `v0.5.0`；删掉自研词表（改用上游 `defaultpolicy` 的类型）；`judgeAdapter` → `Policy`（一行接口） | 行为与 P2 默认体系一致；旧测试按计划翻新后全绿 |
| S1 | 85 个 `RegisterTool` 点按包聚合补 `Decl`（Effect/Risk/AlwaysAsk/PathArgs）；未声明工具**启动期报错**；删中央 Match 表与例外表 | `TestEveryRegisteredToolHasDecl`；`TestUndeclaredToolFailsAtStartup`；三 tag 构建绿 |
| S2 | 判定接线：`Gate.Policy = defaultpolicy.Judge`；`Enforcer` 置 nil；被委派面 ask→deny | 4×6 矩阵全绿；被委派面零审批卡 |
| S3 | 删旧层（三层）：**S3a** 主体 / 位 / 向量；**S3b** 规则表 / Checker 壳 / TierVector / 提权归属；**S3c** 角色权限面板全链 | 每层 `go build ./...`；符号反查活引用 0；删除台账齐 |
| S4 | 档位→四模式（**S4a** Go 端：契约/存储/应用/装配/调度器/驱动/桥 + proto 升版；**S4b** 前端：四模式芯片 + "允许操作电脑"收窄开关 + 计划模式入口 + 6 组图标） | `node --test` 全绿；wiring 守卫绿；旧档位读时映射正确 |
| S5 | 迁移与文档：旧配置键忽略 + 告警一次；旧档位值写回；README/release notes 破坏性说明；真机复跑 | 旧配置启动一次确认忽略 + 一条告警；`SEELEX_DOT_IM_DEMO=1` 端到端 PASS |

> 实施进度（2026-11-22）：按 `permission-model-v2.md` §4.1 的 S 编号，S0（依赖切换）、
> S1（工具声明 + 启动期校验）、S2（判定切到 `defaultpolicy.Judge`）、S3a（主体层 / 位运算 /
> 向量层）、S3b（规则表 / Checker 壳 / TierVector / 提权归属读面）、S3c（角色权限面板全链）
> 已完成并复验：160 个 Go 包 ok（仅 2 条既有 onlyoffice 红）、`go vet` 干净、`node --test`
> 1242 绿。档位层（`DefaultPermissionTiers` / `SetPermissionTier` 写面 / 前端芯片）按计划
> **留到 S4 与四模式入口同批替换**——在此之前它仍是 `modeFor` 的唯一模式来源，单独删除会让
> 会话失去权限来源。S3c 已先行移除前端档位芯片，因此 S4b 必须尽快补上四模式入口。
> 矩阵与实测记录见该文件 §4.3.1。

---

## 3. 跨仓版本与回滚

| 时点 | 上游版本 | 下游 `go.mod` | 下游行为 |
|---|---|---|---|
| 现在 | `v0.3.6` | `v0.3.6` | 现状（主体×组×位 + 档位） |
| P1 完成 | `v0.4.0`（纯加法） | 可选升/不升 | 不升也完全正常 |
| P2 完成 | `v0.5.0`（新增默认策略） | 升到 `v0.5.0`（S0） | 仍可继续用旧模型（新包并存） |
| P3 完成 | `v0.5.x` | `v0.5.x` | 旧层已删，只用默认体系 + 声明 |

回滚：
- 上游：每个 minor 都是加法，退版本不需要改代码。
- 下游：S0 之前零风险；S1–S2 有 checkpoint commit；S3 前后端可分别回退（桥面与面板同批）。

### 3.1 临时 `replace` 删除台账（S0，2026-11-22）

| 项 | 内容 |
|---|---|
| 位置 | `go.mod` 末尾：`replace github.com/RedHuang-0622/Seele => G:/Program/go/Seele` |
| 原因 | 上游 P1（`Policy` / `Call` / `Decision` / `Chain` / `AlwaysAsk`）与 P2（`tools/permission/defaultpolicy`：`Decl` / `Judge` / 四模式预设 / `Effect`×`Risk` 词表）已落地但未提交发版，最新 tag 仍是 `v0.3.6`；下游无法 `go get v0.5.0` |
| 校验命令 | `go list -m github.com/RedHuang-0622/Seele` → 当前输出 `github.com/RedHuang-0622/Seele v0.3.6 => G:/Program/go/Seele` |
| 删除条件 | **上游发布 `v0.5.0` 之后**（D4 完成）：删除该 `replace` 行，把 `require github.com/RedHuang-0622/Seele` 升到真实版本号，跑 `go mod tidy`；再跑校验命令，输出必须**只含版本号、不带 `=>`** |
| 删除后回归 | 三 tag 构建（`go build ./...` / `-tags im` / `-tags "gui,desktop,production"`）+ `go test ./backend/limit/policy/ ./backend/tool/registry/ ./boot/sessiondapp/ ./contract/... -count=1` |
| 风险 | 本地路径依赖只在开发机成立；发布/CI 在没有该路径的机器上会**立即构建失败**（有意的 fail fast，防止临时依赖被带进 release）。因此**不得在删除本行前打 tag 或发布** |

---

## 4. 规模与成本（沿用实测标定）

基准：2026-11-22 四个下游子代理批次实测 **104M token / 693 次调用 / 1.7 小时**。

| 阶段 | 预估 |
|---|---|
| P1 机制 | 30–50M |
| P2 默认体系 | 40–70M |
| P3 下游（含路由重构、删旧、前端、迁移） | 160–280M |
| **合计** | **≈230–400M（中位 ~310M）**，串行约 5–8 小时 |

省钱三条：上游按包聚合、下游按层删除并每层只编译、合规套件只写一次（P2 与 P3 复用）。

---

## 5. 阶段间接口（谁给谁什么）

| 边界 | 上游给下游 | 下游不得自己做 |
|---|---|---|
| P1→P2 | `Policy` 接口、`Chain`、`AlwaysAsk` 不变量、conformance | 不得在 Seelex 里再写一套"策略聚合" |
| P2→P3 | `defaultpolicy.Judge`、四模式预设、Effect/Risk 词表、沙箱允许表 | 不得自己定义 Risk 词表或模式预设（只能选/展示） |
| P3 内部 | —— | 工具声明内容、mandate 语义、前端交互、旧层删除 |

一句话：**上游定形状与默认值，下游只填"每个工具是什么"以及"界面怎么呈现"。**
