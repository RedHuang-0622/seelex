# Dots 存储域与管辖权：dot 自己的对话 / 指针索引 / 独占记忆

状态：**已实施（T1–T5 完成，2026-11-24）**　决策日期：2026-11-22
触发：用户裁决——"复用的会话引擎；共享指针但要所有权 KV 表；客场不能删会话，只能继续或中止；dot memory 与 project memory 隔离"。

---

## 0. 工程纪律

1. **单一事实源**：Dot 的对话只在 `dots/<dot_id>/dots_message/`；任务会话只在 `sessions-json/`；指针只在一处（`dots_pointer.jsonl` + 所有权 KV）。任何"顺手再存一份"都是缺陷。
2. **复用会话引擎**（用户裁决）：`dots_message/` 用现有 `store` 的会话引擎（metadata/guide.json、message 事件分片、big_tool_result、压缩水位），不新写一套消息存储。
3. **管辖权是结构性的**：越权不是"问用户"，是直接拒绝（错误码 `not_in_jurisdiction`），不产生审批卡、不挂起。
4. **先红后绿**：第 3 章每条缺陷先写会失败的用例；第 6 章复跑。
5. **写者唯一**：`dots/` 下所有文件与 `sessions-json/` 的派发写入都由 hub 单实例完成；数据根单写者锁不放松。
6. **迁移不删用户数据**：旧 `dot/dots.json` 与旧 master 会话保留只读；迁移是导入 + 打标，不是搬走。
7. **协议破坏性变更要给版本**：新增 `dot.session.*` 与指针读面 → v29；旧方法不删（本批只加）。
8. **文档与实现冲突**：先改本文再改代码。

---

## 1. 灵感与目标模型

### 1.1 灵感来源

- **Git worktree + refs**：会话是"工作树"，指针是"ref"——ref 记录"谁拥有这条工作树"，工作树本身不因 ref 消失而销毁。
- **Kubernetes OwnerReference**：对象带 owner 与 `blockOwnerDeletion`；guest 只能操作被授权字段，不能 `DELETE`。
- **Docker volume 与 container**：容器（按会话引擎实现的 dot 对话）与卷（任务会话）分开生命周期。
- **ZCode/Codex 的会话树**：会话归属明确，跨会话操作需要显式授权。

### 1.2 愿景

Dot 是一个**常驻实体**：它有自己与人的对话（`dots_message/`），有一份只有它自己看得见的记忆（`dots_memory/`），并通过指针**管辖**它在 `sessions-json/` 里派发出去的任务会话。Dot 不是会话，也不是项目；它是高于项目、平行于会话体系的一层。

效果：

1. IM 消息进 Dot 对话，不再"借用"一条任务会话；
2. Dot 能开启 / 继续 / 结束 / 删除**自己派发的**会话；
3. 别的 Dot 被分享后只能继续 / 中止，**不能删除**；
4. 任何 Dot 都不能碰指针之外的会话；
5. Dot 记忆只在对应 Dot 的对话里可见，任务会话读不到；项目记忆对 Dot 也不可见。

### 1.3 伪代码（判定链）

```text
# 会话操作入口（hub）
func authorizeDotSessionOp(caller dotID, sessionID sessionID, op Op) error:
    ptr := pointerIndex.Find(sessionID)
    if ptr == nil:                       return refuse("not_in_jurisdiction")
    if ptr.State != Active && op != End: return refuse("pointer_not_active")
    switch op:
      case Start, Continue, End:
          if ptr.Owner == caller:                  return allow
          if ptr.Grants.Has(caller, op):           return allow  # 分享：可 continue/end
          return refuse("not_in_jurisdiction")
      case Delete:
          if ptr.Owner != caller:                  return refuse("guest_cannot_delete")
          return allow
      case Share, Revoke:
          if ptr.Owner != caller:                  return refuse("not_in_jurisdiction")
          return allow
```

```text
# 记忆作用域解析（工具入口）
func resolveMemoryScope(ctx) Scope:
    if conversation.kind == DotConversation:
        return ScopeDot(conversation.dotID)   # 只允许 dot scope；project/global 显式拒绝
    return ScopeProjectOrGlobal()             # dot scope 显式拒绝
```

### 1.4 设计模式

| 模式 | 解决什么 |
|---|---|
| 端口-适配器（consumer-defined port） | `store` 暴露窄的 dot-conversation 端口；hub 只持接口 |
| 聚合根 | `Dot`（身份）与 `Pointer`（管辖关系）各自聚合；Pointer 不塞进 Dot 结构体 |
| 追加式账本 + 折叠 | 指针与审计都 append-only；当前状态 = fold，崩溃残尾容忍 |
| OwnerReference + capability | 所有权与授权位分离，guest 能力是数据不是分支 |
| 策略在装配处 | 记忆作用域、jurisdiction 判定各只有一份实现，调用点注入 |

### 1.5 需要改动的文件

**新增**

| 文件 | 职责 |
|---|---|
| `store/dot/pointer.go` | Pointer 行、PointerState、Grants、fold/校验与唯一管辖权判定链 `AuthorizePointerOp` |
| `store/dot/pointer_store.go`、`pointer_io.go` | `dots/<owner>/dots_pointer.jsonl` 追加 + `dots_pointer_owner.json` 原子 KV 与崩溃重建 |
| `store/dot/migrate.go` | 旧 `dot/dots.json`（只读）幂等导入 `dots/<id>/dot.json` 与 `LegacyImportMark` |
| `store/root/dot_conversation.go`、`contract/dto/dot_conversation.go` | 保留 `dot:<dot_id>` 路径 seam 与确定性 Dot 对话会话 ID |
| `boot/hubapp/hub_dot_sessions.go`、`application/hub/server/dot_sessions_rpc.go` | `dot.session.*` / `dot.share` / `dot.revoke` 实现 + jurisdiction 判定接线 |
| `boot/hubapp/hub_dot_migrate.go` | 旧 master 会话一次性幂等导入 `dots/<id>/dots_message/` |
| `backend/tool/memory/scope_dot.go` | `ResolveMemoryScope` / `WithDotConversation` / `ErrMemoryScopeIsolated` 双向隔离 |
| `docs/arch/dots-storage-jurisdiction.md` | 本文 |

**修改**

| 文件 | 改动 |
|---|---|
| `store/sessionstore.go`、`store/internal/layout/layout.go` | 抽出目录解析 seam（`SessionRoot` 识别 `dot:<id>` 落 `dots/<id>/dots_message/`），不改会话语义 |
| `store/workspace/workspace.go` | Dot 保留绑定解析为虚拟工作区（不进真实项目列表） |
| `store/memory/memory.go`、`boot/sessiondapp/tools.go` | 增加 `ScopeDot`、`DotDirName="dots_memory"` 与 `DotBaseDir` 实例化 |
| `boot/hubapp/hub_dots.go`、`application/hub/dots.go` | 启动/停止改为打开稳定 Dot 对话；消费方窄端口 `DotSessionPointers` |
| `contract/hub/dot.go`、`methods.go`、`version.go` | `dot.session.list/continue/end/delete`、`dot.share/revoke`；协议升至 v29 |
| `contract/dto/dot.go` | `DotPointerView`、`DotConversationRef` |
| `im/driver.go` | 入站投递目标优先走 `ConversationRef`（legacy `MasterSessionRef` 只读兜底） |
| `gui/bridge_dots.go`、`gui/driver_dots.go`、`gui/frontend/dist/dot-view.js` | 指针列表、分享状态、客场地删除置灰、单色 SVG 图标与右栏三大子页重构 |
| `store/dot/README.md`、`store/memory/README.md`、`backend/tool/memory/README.md` | 生态位、索引与数据流同步 |

---

## 2. 调研依据与架构

### 2.1 现状条款（读代码得到的硬事实）

- Dot 注册表在 `<数据根>/dot/{dots.json,dot-events.jsonl}`（`store/dot/dot.go:122`）。
- 会话在 `<数据根>/sessions-json/project-<hash>/session-<hash>/`（`store/sessionstore.go:1540-1545`），v8 布局以 `metadata/guide.json` 判定（`store/json_layout.go:4`）。
- Dot 的 master 是普通会话：`Dot.MasterSessionID` 只存 ID（`boot/hubapp/hub_dots.go:190-215`）。
- 记忆只有 project/global 两级（`store/memory/memory.go:7-10`、`ScopeProject/ScopeGlobal`）。
- 数据根单写者锁（`store/root/data_root_lock.go`）；"没有第二个可配置数据根"（`store/lease_epoch.go:30`）。

### 2.2 包级架构（目标）

```mermaid
flowchart TB
    subgraph Hub["boot/hubapp（唯一写者）"]
        HD[hub_dots.go<br/>身份/启停]
        HS[hub_dot_sessions.go<br/>jurisdiction]
    end
    subgraph App["application/hub"]
        AD[dots.go<br/>dot.list/edit 用例]
    end
    subgraph Store["store（机制层）"]
        SD[store/dot<br/>Dot + Pointer 聚合]
        DC[dot_conversation.go<br/>会话引擎布局分支]
        SM[store/memory<br/>project/global/dot 三作用域]
    end
    subgraph SJ["sessions-json"]
        S1[project-hash/session-hash]
    end
    subgraph DR["dots/&lt;id&gt;"]
        C1[dots_message/]
        P1[dots_pointer.jsonl]
        O1[dots_pointer_owner.json]
        M1[dots_memory/]
    end
    HD --> AD
    HS --> SD
    HS --> DC
    HS --> S1
    SD --> P1
    SD --> O1
    DC --> C1
    SM --> M1
    AD --> SD
```

依赖方向：`boot/hubapp → application/hub → store/dot`；`store` 根只提供机制（布局/原子写/锁），`store/dot` 不 import 根 `store`。

### 2.3 时序：IM 入站与任务派发

```mermaid
sequenceDiagram
    participant IM as im/driver
    participant HUB as hub
    participant DOT as store/dot
    participant CONV as dots/&lt;id&gt;/dots_message
    participant SESS as sessions-json
    IM->>HUB: inbound(dot_id, chat_id, text)
    HUB->>DOT: Load(dot_id)
    HUB->>CONV: AppendMessage(role=user)
    HUB-->>IM: ack
    Note over HUB,CONV: Dot 对话自己拥有上下文；不再是 master 会话
    HUB->>SESS: 派发任务（new task session）
    HUB->>DOT: AppendPointer(ptr{session, owner=dot})
    SESS-->>HUB: session_id
    HUB->>CONV: 记录"已派发 <session_id>"（引用，不复制正文）
```

### 2.4 数据布局

```text
<数据根>/
├─ dots/
│  └─ <dot_id>/
│     ├─ dot.json                 # 身份（从 dots.json 行迁入）
│     ├─ dots_event.jsonl         # 审计（从 dot-events.jsonl 迁入）
│     ├─ dots_message/            # 对话，复用会话引擎布局
│     │  ├─ metadata/guide.json
│     │  ├─ metadata/{message,event,...}.json
│     │  └─ big_tool_result/
│     ├─ dots_pointer.jsonl       # 追加式指针账本
│     ├─ dots_pointer_owner.json  # 所有权 KV（ptr_id → owner + grants）
│     └─ dots_memory/             # 记忆账本（dot scope）
├─ dot/                           # legacy 注册表（迁移后只读）
└─ sessions-json/                 # 任务会话（不变）
```

指针行：

```json
{"id":"ptr-xxxx","session_id":"s-1","workspace_id":"ws-1","owner":"dot-a",
 "grants":{"dot-b":["continue","end"]},"state":"active",
 "created_at":"...","updated_at":"..."}
```

不变式：
- `state ∈ {active,end,orphan,session_gone}`；`end` 后不可 continue；`orphan`（owner 被删）只读；`session_gone` 是墓碑。
- 同一 `session_id` 至多一条 active 指针；重复派发命中幂等返回原指针。
- `grants` 只允许 `continue|end`，**不允许 delete**（结构性，不是默认值）。
- 指针 KV 与 jsonl 同一写者、同一批：先追加 jsonl 再替换 KV；崩溃时以 jsonl fold 为准重建 KV。

---

## 3. 现状与缺陷

| 编号 | 现象 | 根因（文件:行） | 红测（先写） |
|---|---|---|---|
| **D1** | Dot 的对话就是一条普通会话，挂在某个项目下 | `Dot.MasterSessionID` + `bindMaster`（`boot/hubapp/hub_dots.go:198-205`） | `TestDotConversationIsNotUnderSessionsJSON` |
| **D2** | 任何知道 session id 的 Dot 路径都能操作会话，无管辖权 | 无 pointer 概念；会话 API 只按 session id | `TestDotCannotOperateForeignSession` |
| **D3** | 分享无载体，"共享任务"只能靠人传 session id | 无 grants 模型 | `TestSharedPointerGuestCanContinueButNotDelete` |
| **D4** | Dot 读不到专属记忆；项目记忆对 Dot 敞开 | `store/memory` 只有 project/global | `TestDotMemoryIsolatedFromProject` |
| **D5** | 任务会话被删除后没有任何归属痕迹 | 无指针墓碑 | `TestPointerTombstonesWhenSessionDeleted` |
| **D6** | 旧 master 会话与新布局并存时无迁移口径 | 无迁移路径 | `TestLegacyMasterImportedOnce` |

---

## 4. 里程碑与测试

| 里程碑 | 内容 | 验收门 |
|---|---|---|
| **T1 对话搬家** | `store` 抽出目录 seam；新增 `dots/<id>/dots_message/` 布局分支；hub 启停改为打开 dot 对话；旧 `MasterSessionID` 保留只读 | `TestDotConversationIsNotUnderSessionsJSON` 绿；同引擎复用证据（压缩/工具结果用例在 dot 对话上跑通）；三 tag 构建 |
| **T2 指针与管辖权** | Pointer 聚合 + `dots_pointer.jsonl` + `dots_pointer_owner.json`；`dot.session.list/continue/end/delete` + `dot.share/revoke`；hub 判定链 | D2/D3/D5 红测转绿；越权返回 `not_in_jurisdiction` 且零审批卡；并发派发同一 session 只产生一条指针 |
| **T3 记忆隔离** | `ScopeDot`；对话种类决定可用 scope；跨 scope 显式拒绝 | D4 两条红测绿；dot 对话读不到 project/global；任务会话读不到 dot |
| **T4 读面与协议** | 协议 v29；`dot.session.list` 回执；GUI 指针列表 + 客场地动作置灰；im 入站切到 dot 对话 | hello.implemented 含新方法；`node --test` 绿；GUI wiring 守卫绿 |
| **T5 迁移与灰度** | 旧 `dot/dots.json` 导入到 `dots/<id>/dot.json`；旧 master 会话导入对话并打 `legacy_import`；保留只读；release notes | `TestLegacyMasterImportedOnce` 绿；旧数据重复启动不重复导入；文档与索引同步 |

### 4.1 新增测试设置

- 结构断言：`dots/` 下每个文件只有一个写者（grep 写入口）；`grants` 词表封闭；pointer 状态机封闭。
- 行为矩阵：owner × guest × 无指针 × 4 动作（continue/end/delete/share）共 12 格。
- 崩溃恢复：jsonl 残尾、KV 与 jsonl 不一致时以 fold 为准。
- 迁移：旧注册表 + 旧 master 会话一次性导入；重复运行幂等。

### 4.2 旧测试翻新

| 文件 | 处理 |
|---|---|
| `store/dot/dot_test.go` | 保留注册表断言；新增指针/所有权用例 |
| `boot/hubapp/*dot*_test.go` | 绑定断言改为"打开 dot 对话 + 写指针" |
| `im/driver_test.go` | `MasterSessionRef.SessionID` 断言改为 dot 对话引用 |
| `gui/dot_*_test.go`、`gui/frontend/dist` 相关 mjs | 读面字段改 `dots_message`/pointer；wiring 守卫同步 |
| `test/*dot*` | 端到端加"客场地不能删"一条 |

---

## 5. 验证与保障

- **lint/结构**：`gofmt -l`、`go vet`；新增文件不超过 500 行预算；`store` 根不得新增业务判据（AGENTS §10）。
- **锁竞争**：pointer 写入与对话写入各持自己的锁；不得在持数据根锁时做长 I/O；并发派发用例 100 goroutine 只产生 1 条 active 指针。
- **数据竞争**：`go test -race ./store/dot/... ./boot/hubapp/... ./im/...`。
- **崩溃一致**：append jsonl → 替换 KV 的写序；断电模拟（截断 jsonl）后 fold 可重建。
- **上游/下游接入口**：`dot.session.*` 出现在 `hello.implemented`；GUI 真实调用点（反孤立）；im 驱动真实投递到 dot 对话。
- **反孤立门禁**：`ScopeDot` 必须有真实调用方（memory 工具）；`grants` 必须有 share/revoke 用例；旧字段 `MasterSessionID` 迁移后零写引用。

## 6. 红测复跑

| 缺陷 | 复跑命令 | 期望 |
|---|---|---|
| D1 | `go test ./boot/hubapp/ -run TestDotConversationIsNotUnderSessionsJSON -count=1` | PASS |
| D2 | `go test ./boot/hubapp/ -run TestDotCannotOperateForeignSession -count=1` | PASS（返回 not_in_jurisdiction） |
| D3 | `go test ./boot/hubapp/ -run TestSharedPointerGuestCanContinueButNotDelete -count=1` | PASS |
| D4 | `go test ./backend/tool/memory/ ./store/memory/ -run 'TestDotMemoryIsolatedFromProject|TestProjectMemoryInvisibleToDot' -count=1` | PASS |
| D5 | `go test ./store/dot/ -run TestPointerTombstonesWhenSessionDeleted -count=1` | PASS |
| D6 | `go test ./boot/hubapp/ -run TestLegacyMasterImportedOnce -count=1` | PASS |

判定标准：行为变正确，不是断言被放宽；任何一条红都不得用"跳过"或改测试迁就。
