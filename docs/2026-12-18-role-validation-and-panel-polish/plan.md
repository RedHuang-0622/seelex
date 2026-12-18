# 子代理 Role 校验 / Role 面板重排 / 横向溢出审查

> 一次性工作包（AGENTS.md §2「一次性工作包」）。本文件是**设计与验收清单**，不是长期事实来源；
> 已实现的最终事实以 `backend/tool/registry/child_sessions.go`、
> `gui/frontend/dist/roles-view.js`、`gui/frontend/dist/styles.css` 与三份新用例为准。

本工作包含三件互不耦合的事，分三节：① §A 子代理 role 存在性校验（Go）；② §B role 查看面板重排（前端）；
③ §C 全局横向滚动条审查（前端 CSS）。

## 0 工程纪律

- **契约先行**：① 只改 `session_spawn` 的**派发语义**与错误文案，不改 JSON 字段、不改 Snapshot/Event/
  持久化格式、不改 wire；②③ 只改渲染层 class / attribute 与 CSS 声明，不改协议面。
- **先红后绿**：三件事各先写会失败的用例并贴首次失败原文，再实现，再贴通过原文。
  - §A 红测：`backend/tool/registry/child_sessions_test.go`（新增/改写 4 个用例）。
  - §B 红测：`gui/frontend/dist/role-panel-layout.test.mjs`（新建）。
  - §C 红测：`gui/frontend/dist/horizontal-overflow-gate.test.mjs`（新建）。
- **单一实现**：
  - §A「角色是否真实存在且可派发」的判据**只有一份**：Agent Profile 目录端口
    `Deps.ResolveSubagentProfile`（装配处接的是 `agentprofile.Registry.ResolveForDispatch`——
    与 hub 拉起下级同一份判据）。registry 不写角色名单、不按错误文案猜存在性。
  - §B 分组抬头**只有一份**：`gui/frontend/dist/section-head.js` 的 `sectionHeadHtml`；
    图标**只有一份**：`gui/frontend/dist/icon-registry.js`（经 `components.js` 的 `icon()` 转发口）。
  - §C 溢出契约**只有一份**：末尾新增的「横向溢出契约」区块；不在别处再写第二套 ellipsis 规则。
- **删除顺序**：§A 旧路径「查不到 role → 回退 general-purpose → 派发后再把错误塞进回执」
  被**整体删除**（工具路径），不留兼容分支；hub 批量派发路径的同一条回退**不在本工作包范围**
  （见 §A.5 与 §7 遗留风险），保持原样、不被本工作包改动。
- **编译门槛**：`go build ./...`；`node --check gui/frontend/dist/roles-view.js`；
  `gofmt -l backend/tool/registry/child_sessions.go backend/tool/registry/child_sessions_test.go`（须无输出）。
- **备份与用户数据**：本工作包不读写 `.seelex/`、`config/*.yaml`、`dist/` 产物，
  不触发 `make clean/release/rebuild-gui/publish-rebuild-gui`。
- **commit 边界**：一个 commit = 一个主题。**本次不 commit/push**，由根 Agent 收口。
- **兼容与告警口径**：§A 的 `session_spawn` 工具描述与 schema 文案同步改写（模型可见文案变更）；
  不改任何持久化格式，因此无迁移映射与旧值告警面。

## 1 灵感 + 模型

### 1.1 外部灵感来源

| 来源 | 抄哪一条 |
|---|---|
| Kubernetes Pod phase | Pod 的 phase 由**对象自身状态**派生；引用一个不存在的对象应当**当场失败**（`NotFound`），而不是换一个默认对象继续跑。 |
| Terraform 未知 provider | 写错 provider 名直接报错并列出可用值；不回退到默认 provider 继续 apply。 |
| zcode role 面板 | 详情区按语义分块（标识 / 能力 / 提示词），块头是「图标 + 标题」一行；元信息用图标表达并挂在最小元素上，hover 出完整文案。 |
| VS Code 设置面板 | 窄栏里长值用「尾部省略号 + hover tooltip 承载全文」，而不是让面板横向长出滚动条。 |

### 1.2 目标领域模型（愿景）

**§A（role 校验）**：`session_spawn` 的 `profile` 是「调用方点名要哪个工种」。

- **未指定**（省略 / 空串）= 合法缺省 → 落 `general-purpose`（保留「不会裸跑」这条路径）。
- **显式指定但目录里查不到 / 不可派发 / 语法非法** = 「点名了不存在的工种」→ **当场拒绝**：
  不创建子代理、不落一条"失败但仍派发"的记录，错误精确点名角色与原因，让调用方直接改。
- 判据仍然只有一份（Agent Profile 目录端口），拒绝与放行都读它。

**§B（Role 面板）**：Role 详情是**三块语义**而不是一串字段：标识（id / 名称 / 分类）、
能力与策略（沙箱 / 插件 / 技能）、提示词（职责 / 系统提示词）。块头用既有 `sectionHeadHtml`；
元信息（来源、沙箱档、挂载类型）用**已注册图标**表达并把完整文案放进 `aria-label`/`title`；
按钮按主/次/危险分层并收进两组。

**§C（横向溢出）**：应用外壳的滚动容器**只滚纵向**；横向由**自适应**承担——
空间不足时用尾部省略号截断，完整文案由 `title`/详情页承载。

### 1.3 需要达到的效果（可验收）

§A：

1. `session_spawn` 带一个不存在的 `profile` → 返回错误，**Spawn 端口调用次数 = 0**。
2. 错误文案点名角色（`no-such-role`）、点名"未派发"、并保留目录端口给出的**原始理由**
   （不存在 / 不可派发由目录端口自己区分，registry 原样透传，不自建第二份词表）。
3. `profile` 省略或空串 → 仍落 `general-purpose` 并正常派发，回执**不带**异常。
4. 语法非法的 `profile`（含空白 / 路径分隔符 / 非 ASCII）→ 同样**拒绝且不派发**。
5. 同一个角色目录端口，**判据只有一份**：`backend/engine/agentprofile` 的
   `ResolveForDispatch`；registry 侧不出现任何角色名单或存在性字符串匹配。

§B：

6. Role 详情出现**三块**分组抬头，且抬头 markup 与 `section-head.js` 的输出**逐字一致**。
7. 来源 / 沙箱档等元信息改为**图标**，图标名全部来自 `icon-registry.js` 已注册名；
   每枚图标都有可访问名称（`aria-label` 或 `title`）。
8. 按钮收进「模板行」与「底部动作行」两组，主/次/危险用既有 class（`primary`/`secondary`/
   `danger-button`），不新造按钮体系。
9. 左栏 Role 行与管理面板都**不产生横向滚动条**，长 id/长名走尾部省略号且 hover 有全文。

§C：

10. `styles.css` 里凡是"外壳滚动容器"的 `overflow-x` 都显式声明且**不是** `auto|scroll`。
11. `overflow-x: auto|scroll` 只允许出现在**白名单**（代码块 / 页签行 / 宽表）里，且新增即红。
12. 关键列表行具备 `min-width: 0` + `overflow: hidden` + `text-overflow: ellipsis` + `white-space: nowrap` 契约。

### 1.4 伪代码（判定 / 调用链的关键分支）

```text
# §A 派发期角色校验（唯一判据 + 调用点策略）
checkSubagentRole(role, resolve):          # backend/tool/registry/child_sessions.go
    if role == "":        return (general-purpose, "")      # 未指定 = 合法缺省
    if not syntaxOK(role): return ("", "语法非法（…）")       # 进不了目录的形状
    if resolve != nil and resolve(role) fails:
                          return ("", "目录判定该角色不成立：<端口原话>")
    return (role, "")

ResolveSubagentRole(role, resolve):        # 既有导出契约（hub 批量派发路径在用）
    (profile, reason) = checkSubagentRole(role, resolve)
    if reason != "":  return (general-purpose, reason)      # 旧口径：回退 + 点名（本次不改）
    return (profile, "")

scopedSessionSpawn(...):                   # 工具路径：显式点名不存在 → 当场拒绝
    (profile, reason) = checkSubagentRole(role, resolve)
    if reason != "":  return error("角色 %q 不成立，未派发任何子代理：%s")   # Spawn 之前返回
    …正常派发（不再有"派发后再塞 fault"的分支）…

# §B 详情面板
renderRoleManagementPane(role):
    header  = 头像 + 名称 + 图标化元信息（来源 / 沙箱档）
    组1 标识      = sectionHeadHtml("source", "标识")
    组2 能力与策略 = sectionHeadHtml("shield", "能力与策略")
    组3 提示词     = sectionHeadHtml("prompt", "提示词")
    底部动作行 = 次要(恢复预置默认 / 删除 Role) + 主(保存配置)

# §C 溢出契约（styles.css 末尾唯一区块）
外壳滚动容器 { overflow-x: hidden; }        # 不再横向滚
列表行      { min-width: 0; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
```

### 1.5 采用的设计模式

| 模式 | 解决什么问题 |
|---|---|
| 端口 + 策略分离（Dependency Inversion） | §A：判据（目录端口）只有一份，"不成立时怎么办"是调用点策略，tool 路径拒绝、hub 路径回退，互不污染。 |
| Fail fast | §A：点名不存在的工种是调用方的错，当场报错比事后回执里藏错误更可纠正。 |
| 单一渲染口（Single Source of Truth） | §B：分组抬头复用 `sectionHeadHtml`，图标复用 `icon()`，不写第二套。 |
| 最小元素承载状态 | §B：元信息图标挂在它描述的那一行/那一枚 chip 上，不另起说明小字。 |
| 契约式门禁（Structure Gate） | §C：把"只滚纵向 + 尾部省略号"写成可被测试读到的结构约定，防回潮。 |

### 1.6 需要改动的文件（分层清单）

| 层 | 文件 | 改动 |
|---|---|---|
| Go 领域 | `backend/tool/registry/child_sessions.go` | 抽唯一判据 `checkSubagentRole`；工具路径改"拒绝且不派发"；删"派发后塞 fault"分支；改工具描述与 schema 文案。 |
| Go 用例 | `backend/tool/registry/child_sessions_test.go` | 改写 4 个角色用例 + 新增 1 个"理由区分"用例。 |
| Go 文档 | `backend/tool/registry/README.md` | 定点替换 `session_spawn` 行的行为描述。 |
| 前端视图 | `gui/frontend/dist/roles-view.js` | `renderRoleList` / `renderRoleManagementPane` 重排：分组、图标化、按钮分层。 |
| 前端样式 | `gui/frontend/dist/styles.css` | **仅末尾追加**「横向溢出契约 + Role 面板重排」区块。 |
| 前端用例 | `gui/frontend/dist/role-panel-layout.test.mjs`（新） | §B 红测。 |
| 前端用例 | `gui/frontend/dist/horizontal-overflow-gate.test.mjs`（新） | §C 红测。 |
| 前端文档 | `gui/frontend/README.md` | 定点替换 Role 面板与溢出契约的描述。 |
| 设计 | `docs/2026-12-18-role-validation-and-panel-polish/plan.md` | 本文件。 |

**不在本工作包范围（被其它 Agent 拥有 / 需根 Agent 裁决）**：`components.js`、`conversation-view.js`、
`chat-view.js`、`client-state.js`、`tool-presenters.js`、`interaction-card.js`、`panel-signatures.js`、
`app.js`、`index.html`、`page-workbench.js`、`goal-board-view.js`、`workbench-summary.js`、
`section-head.js`、`backend/limit/**`、`backend/tool/registry/permission_judge*.go`、
`boot/sessiondapp/permission*`、`contract/**`、`docs/gui/CHANGELOG.md`。

## 2 调研依据与架构

### 2.1 外部条款摘要

- CSS Overflow 3：`overflow-x` 与 `overflow-y` 中若一个是 `visible`、另一个不是 `visible`，
  则 `visible` 计算成 `auto`——**只写 `overflow-y: auto` 的容器默认也会横向滚**。
- CSS Sizing 3：网格/弹性项的 `min-width: auto` 解析为**最小内容尺寸**，
  长 id / 长标题会把轨道撑宽——这正是"内容越界"的经典成因。
- Text Overflow 3：`text-overflow: ellipsis` 需与 `overflow: hidden` + `white-space: nowrap` 配套。

### 2.2 包级架构图

```mermaid
graph TD
  subgraph tool["backend/tool/registry（工具层）"]
    CS["child_sessions.go<br/>checkSubagentRole（唯一判据调用点）"]
    RT["router.go<br/>Deps.ResolveSubagentProfile（端口声明）"]
  end
  subgraph engine["backend/engine"]
    AP["agentprofile.Registry<br/>ResolveForDispatch（存在且可派发的唯一判据）"]
    AS["engine/assemble<br/>装配处把目录接成端口"]
  end
  subgraph hub["hub 批量派发路径（本次不改）"]
    HR["boot/hubapp/hub_roles.go"]
    DR["application/hub/server/dot_dispatch_rpc.go"]
  end
  CS --> RT
  RT -.注入.-> AS
  AS --> AP
  HR --> AP
  HR --> CS
  DR --> HR
```

> 说明：工具层**不得** import 引擎层（`contract/architecture_test.go` 的
> `backendEdgeBudget` 是**冻结边台账**，`backend/tool/registry -> backend/engine/agentprofile`
> 不在台账内，新增会直接让 `TestBM001DependencyBudgetIsFrozen` 失败，而 `contract/**` 不在本工作包
> 可改范围）。因此"不存在 / 不可派发"的原因由目录端口给出、registry **原样透传**，
> registry 不自建第二份词表或名单。

### 2.3 数据流 / 时序图

```mermaid
sequenceDiagram
  participant M as 模型（调用方）
  participant R as Router.scopedSessionSpawn
  participant J as checkSubagentRole（唯一判据）
  participant D as 目录端口 ResolveSubagentProfile
  participant S as ChildSessions.Spawn
  M->>R: session_spawn{profile:"no-such-role"}
  R->>J: 角色判定
  J->>D: resolve("no-such-role")
  D-->>J: error: profile not found
  J-->>R: ("", "目录判定该角色不成立：profile not found")
  R-->>M: 错误：角色 "no-such-role" 不成立，未派发任何子代理
  Note over R,S: Spawn **未被调用**（无子代理、无落账记录）
```

## 3 现状与缺陷

### 3.1 §A 现状结构

`backend/tool/registry/child_sessions.go:242-270` 的 `ResolveSubagentRole` 把三种情况归到两个出口：

| 输入 | 现状行为 |
|---|---|
| `""`（未指定） | → `general-purpose`，fault 空，正常派发 ✅（有意保留） |
| 语法非法 | → `general-purpose` + fault，**照常派发**，错误在派发后才从回执里冒出来 ❌ |
| 目录查不到 / 不可派发 | → `general-purpose` + fault，**照常派发**，错误在派发后才从回执里冒出来 ❌ |

派发侧 `child_sessions.go:296-300` 与 `child_sessions.go:334-343`：fault 非空时**先 Spawn 再返回错误**。

### 3.2 §B 现状结构

- `roles-view.js:202-233` `renderRoleList`：左栏每行 = 头像 + 名称 + id + **文字**策略 chip（"只读"/"读写"）。
- `roles-view.js:235-330` `renderRoleManagementPane`：右栏把 8 个字段**逐行铺开**，
  抬头用 `.eyebrow` + `h2` + 说明段；按钮散在模板行、提示词行、底部动作行三处。

### 3.3 §C 现状结构（溢出源清单）

| # | 位置 | 现象 | 根因 |
|---|---|---|---|
| 1 | `styles.css:10943` `.contacts-scroll` | **左栏 Role/联系人列表底部出现横向滚动条**（用户红框处） | 只声明 `overflow-y: auto` → `overflow-x` 计算成 `auto`；内容一旦比容器宽就出滚动条 |
| 2 | `styles.css:4071-4091` `.role-entry` / `.role-entry-copy` | 长 role id 把行撑宽（配合 #1 出滚动条） | `.role-entry` 是 `.stack-list` 的网格项，`min-width: auto` → 最小内容尺寸把轨道撑宽 |
| 3 | `styles.css:720` `.stack-list` + `.stack-button{width:100%}` | 其它左栏列表同源风险 | 网格项没有 `min-width: 0` 契约 |
| 4 | `styles.css` 内 28 处"只写 `overflow-y: auto`"的滚动容器 | 任何一处内容超宽都会长出横向滚动条 | 同 #1 的计算规则 |

### 3.4 编号缺陷表（每条给出**会红的用例名**）

| # | 现象 | 根因（文件:行） | 会红的用例 |
|---|---|---|---|
| A1 | 指定不存在的 role 仍会派出一个 general-purpose 子代理，且错误藏在回执里 | `child_sessions.go:258-269`、`296-300`、`334-343` | `TestSessionSpawnUnknownRoleIsRejectedWithoutDispatch` |
| A2 | 语法非法的 role 同样照常派发 | `child_sessions.go:262-265` | `TestSessionSpawnMalformedRoleIsRejectedWithoutDispatch` |
| A3 | 一个坏角色会让同批其它子代理一起"失败但已派发" | `child_sessions.go:334-343` | `TestSessionSpawnRoleRejectionDoesNotBlockOtherChildren` |
| A4 | 目录端口给出的"不存在 / 不可派发"两种理由被抹平成同一句 | `child_sessions.go:268` | `TestSessionSpawnRoleRejectionKeepsDirectoryReason` |
| A5 | 没有角色目录时（Dot 纯管家）语法非法的角色仍被回退派发 | `child_sessions.go:258-269` | `TestSessionSpawnWithoutProfileDirectoryKeepsValidRole` |
| B1 | 详情面板没有语义分组，字段逐行铺开 | `roles-view.js:235-330` | `role-panel-layout.test.mjs` → "Role 详情按标识/能力与策略/提示词三块分组" |
| B2 | 元信息用文字 chip 表达，冗余小字多 | `roles-view.js:219-231`、`268-271` | 同上 → "元信息改为已注册图标并保留可访问名称" |
| B3 | 按钮散在三处，主/次/危险不分层 | `roles-view.js:295-330` | 同上 → "按钮收进模板行与底部动作行并按主次危险分层" |
| B4 | 分组头是本视图自己写的第二套抬头 | `roles-view.js:241-247` | 同上 → "分组头复用 section-head.js 的 sectionHeadHtml" |
| C1 | 左栏 Role/联系人列表底部有横向滚动条 | `styles.css:10943` | `horizontal-overflow-gate.test.mjs` → "外壳滚动容器不再产生横向滚动条" |
| C2 | 长 role id 撑宽行（内容越界） | `styles.css:4071-4091` | 同上 → "列表行具备省略号契约" |
| C3 | 新增 `overflow-x: auto` 无人把关（回潮） | `styles.css` 全局 | 同上 → "overflow-x: auto|scroll 只允许出现在白名单" |

## 4 里程碑与测试

| 里程碑 | 内容 | 验收门 |
|---|---|---|
| M1 | §A 红测（4 改 1 增） | `go test ./backend/tool/registry/ -run "Role" -count=1` 至少 4 红 |
| M2 | §A 实现 | 同上全绿 + `go build ./...` + `gofmt -l` 无输出 |
| M3 | §B 红测（新建 `role-panel-layout.test.mjs`） | `node --test gui/frontend/dist/role-panel-layout.test.mjs` 全红或部分红 |
| M4 | §B 实现（roles-view.js + styles.css 末尾区块） | 同上全绿 + `node --check roles-view.js` |
| M5 | §C 红测（新建 `horizontal-overflow-gate.test.mjs`） | `node --test gui/frontend/dist/horizontal-overflow-gate.test.mjs` 红 |
| M6 | §C 实现（styles.css 末尾契约区块） | 同上全绿 |
| M7 | 回归 | 前端全量 `node --test (Get-ChildItem gui/frontend/dist/*.test.mjs ...)`；`go test ./backend/tool/registry/... -count=1`；`go build ./...` |

### 4.1 新增测试设置

- §A：假端口 `fakeChildSessions` 计数（`spawnCount()`）是"没有派发副作用"的证据；
  目录端口桩返回两种**形状不同**的理由（not-found / not-dispatchable），断言 registry **原样透传**。
- §B：直接调用 `renderRoleManagementPane` / `renderRoleList` 取 HTML 断言（与 `roles-view.test.mjs` 同款）；
  图标名对照 `icon-registry.js` 的 `ICON_NAMES` 校验"已注册"。
- §C：读**真实** `styles.css`（用 `css-constitution-gates.mjs` 的 `cssRules` 解析），
  断言关键容器的 `overflow-x` 声明与列表行的省略号契约；**不自造 DOM**。

### 4.2 旧测试翻新清单

| 文件 | 处理 |
|---|---|
| `backend/tool/registry/child_sessions_test.go` | 改写 `TestSessionSpawnUnknownRoleFallsBackToGeneralPurpose`→`…IsRejectedWithoutDispatch`；改写 `TestSessionSpawnMalformedRoleIsRejectedBySyntaxCheck`；改写 `TestSessionSpawnRoleFaultDoesNotBlockOtherChildren`→`…RoleRejectionDoesNotBlockOtherChildren`；改写 `TestSessionSpawnWithoutProfileDirectoryKeepsValidRole`；新增 `TestSessionSpawnRoleRejectionKeepsDirectoryReason`。**保留** `TestSessionSpawnWithoutProfileFallsBackToGeneralPurpose`（未指定仍回退，这条口径不变）。 |
| `boot/hubapp/hub_roles_test.go` | **保留不动**（hub 路径口径本次不改，见 §7）。 |
| `gui/frontend/dist/roles-view.test.mjs` | **保留不动**（"只读"文本仍在 aria-label 里，见 §4.3）。 |
| `gui/frontend/dist/dot-board-header.test.mjs` | **保留不动**（`#role-edit-prompt` 与 `data-optimize-prompt="subagent_role"` 两个契约继续存在）。 |

### 4.3 兼容口径（逐字保留的行为）

- `session_spawn` **未指定 profile** → 仍落 `general-purpose`，回执**不带**异常（`TestSessionSpawnWithoutProfileFallsBackToGeneralPurpose` 钉住）。
- `profile` 参数名、`tools_policy` 闭集、`milestone` 闸门语义**逐字不变**。
- Role 详情里 `#role-edit-id` / `#role-edit-name` / `#role-edit-category` / `#role-edit-policy` /
  `#role-edit-plugin` / `#role-edit-skills` / `#role-edit-desc` / `#role-edit-prompt` /
  `#role-preset-select` / `#role-apply-preset` / `#role-save-btn` / `#role-delete-btn` /
  `#role-reset-btn` / `#role-editor-form` 的 **id 与 name 全部不变**（`app.js` 依赖它们）。
- 左栏 Role 行的 `data-role-id` / `aria-pressed` / `class="stack-button role-entry"` 不变。

## 5 验证与保障

### 5.1 lint 与结构门禁清单

- `gofmt -l backend/tool/registry/child_sessions.go backend/tool/registry/child_sessions_test.go` → 无输出。
- `go vet ./backend/tool/registry/...`。
- `node --check gui/frontend/dist/roles-view.js`。
- `node --test gui/frontend/dist/role-panel-layout.test.mjs gui/frontend/dist/horizontal-overflow-gate.test.mjs`。
- 前端全量 `node --test (Get-ChildItem gui/frontend/dist/*.test.mjs | ForEach-Object { $_.FullName })`。

### 5.2 性能

- §A：新增判定是**一次端口调用**（与现状同量级），不增加 IO；拒绝路径更短（不派发）。
- §B：渲染节点数增加（3 个分组头 + 若干图标），量级 ~ +12 节点/面板；无逐帧动画、无布局抖动。
- §C：只改 `overflow-x` 与 `min-width`，不引入新层叠上下文，不影响合成层数量。

### 5.3 锁竞争 / 数据竞争

- §A：判定发生在调用 Spawn **之前**，无新增锁、无 goroutine。
- §B/§C：纯渲染与样式，无并发面。

### 5.4 上游接入口

- §A 的新语义由 `session_spawn` 工具面直接消费（`scopedSessionSpawn`）→ 模型从错误文案纠正角色名。
- §B 的新面板由 `app.js:3303-3320` 的 `renderRoleManagement` 消费（`#role-list` + `#role-management-pane`）。
- §C 的溢出契约由 `.contacts-scroll` / `.role-entry` 等真实容器消费。

### 5.5 反孤立门禁

- §A：`ResolveSubagentRole`（既有导出）仍被 `boot/hubapp/hub_roles.go` 消费；新判据 `checkSubagentRole`
  被工具路径与既有导出**同时**消费——**不是孤立实现**。
- §B：`sectionHeadHtml` 被 `roles-view.js` 真实 import 并渲染（不是只引用不调用）。
- §C：新增 CSS 区块里的每条选择器都能在真实 DOM 找到对应 class（`#role-list` / `.role-entry` 等）。

## 6 红测复跑

| 缺陷 | 红测用例名 | 期望结果 | 未转绿时的归属 |
|---|---|---|---|
| A1 | `TestSessionSpawnUnknownRoleIsRejectedWithoutDispatch` | 报错 + Spawn 次数 = 0 | §A 实现 |
| A2 | `TestSessionSpawnMalformedRoleIsRejectedWithoutDispatch` | 报错 + Spawn 次数 = 0 | §A 实现 |
| A3 | `TestSessionSpawnRoleRejectionDoesNotBlockOtherChildren` | 坏角色 0 次、好角色 1 次 | §A 实现 |
| A4 | `TestSessionSpawnRoleRejectionKeepsDirectoryReason` | 两种理由原样透传 | §A 实现 |
| A5 | `TestSessionSpawnWithoutProfileDirectoryKeepsValidRole` | 合法角色透传、非法角色拒绝不派发 | §A 实现 |
| B1-B4 | `role-panel-layout.test.mjs` 四个用例 | 分组/图标/按钮/复用抬头 | §B 实现 |
| C1-C3 | `horizontal-overflow-gate.test.mjs` 三个用例 | 容器不横向滚 + 省略号契约 + 白名单 | §C 实现 |

复跑命令：

```powershell
go test ./backend/tool/registry/... -count=1
node --test gui/frontend/dist/role-panel-layout.test.mjs gui/frontend/dist/horizontal-overflow-gate.test.mjs
node --test (Get-ChildItem gui/frontend/dist/*.test.mjs | ForEach-Object { $_.FullName })
```

判定标准是"行为变正确"，不是"断言被放宽"：§A 的红测要求 `Spawn` 端口**调用次数为 0**（原来为 1），
§C 的红测要求 CSS 声明**实际缺失**（原来没有 `overflow-x: hidden` / 没有 `min-width: 0`）。

### 6.1 实跑证据（2026-12-18）

**§A 首次失败**（`go test ./backend/tool/registry/ -run "Role" -count=1`）：

```
--- FAIL: TestSessionSpawnUnknownRoleIsRejectedWithoutDispatch (0.00s)
    child_sessions_test.go:613: 异常必须点名角色并说明未派发（缺 "未派发"）: session_spawn: 子代理「调研模块 B」的角色 "no-such-role" 不存在或不可派发（agentprofile: profile not found: "no-such-role"）；已改用通用子代理 "general-purpose" 完成派发（句柄 child-77，同批其它子代理不受影响）
--- FAIL: TestSessionSpawnRoleRejectionDoesNotBlockOtherChildren (0.00s)
    child_sessions_test.go:634: 角色不存在的子代理不得派发，Spawn 调用次数 = 1，want 0
--- FAIL: TestSessionSpawnMalformedRoleIsRejectedWithoutDispatch (0.00s)
    child_sessions_test.go:671: 语法非法的角色 "../evil" 不得派发子代理，Spawn 调用次数 = 1，want 0
--- FAIL: TestSessionSpawnWithoutProfileDirectoryKeepsValidRole (0.00s)
    child_sessions_test.go:729: 语法非法的角色不得派发子代理，Spawn 调用次数 = 1，want 0
--- FAIL: TestSessionSpawnRoleRejectionKeepsDirectoryReason (0.00s)
    --- FAIL: TestSessionSpawnRoleRejectionKeepsDirectoryReason/不存在 (0.00s)
        child_sessions_test.go:776: 角色不成立时不得派发，Spawn 调用次数 = 1，want 0
    --- FAIL: TestSessionSpawnRoleRejectionKeepsDirectoryReason/不可派发 (0.00s)
        child_sessions_test.go:776: 角色不成立时不得派发，Spawn 调用次数 = 1，want 0
FAIL
```

**§B 首次失败**（`node --test gui/frontend/dist/role-panel-layout.test.mjs`）：6 个用例里 **5 红 1 绿**
（绿的是"既有表单契约不破"——它本来就该绿）。红的是：分组头、元信息图标化、行徽标图标化、按钮分层。

**§C 首次失败**（把末尾新增区块临时摘掉后跑 `node --test gui/frontend/dist/horizontal-overflow-gate.test.mjs`）：
**3 红 1 绿**（绿的是白名单那条，它管的是"新增即红"，本来就该绿）。红的是：

```
✖ 外壳滚动容器不再产生横向滚动条（overflow-x 显式且不是 auto|scroll）
  .contacts-scroll：有效 overflow-x = auto（内容会撑出横向滚动条）
  .left-page-section：有效 overflow-x = auto（内容会撑出横向滚动条）
  .plugin-management：有效 overflow-x = auto（内容会撑出横向滚动条）
  …（其余 14 个容器同因）
✖ Role 面板自身不产生横向溢出：表单控件与工具条都可收缩
✖ 列表行具备省略号契约：min-width: 0 + 尾部省略号
```

**量测证据**（headless Chrome 1500×1040，复刻 `index.html` 的真实类名与祖先链，读的是真实 `styles.css`）：

| 容器 | 改前 | 改后 |
|---|---|---|
| `#contacts-scroll`（左栏 Role / 联系人列表） | client 224 / scroll 279，`overflow-x=auto`，**有横向滚动条** | client 239 / scroll 239，`overflow-x=hidden`，无横向滚动条 |
| `#role-list` | client 222 / scroll 279（内容越界） | client 237 / scroll 237 |
| `.role-entry` | client 275（不收缩，撑宽轨道） | client 233 / scroll 233，`overflow-x=hidden` |
| `#plugin-management`（Role 面板宿主） | client 287 / scroll 395，**有横向滚动条** | client 287 / scroll 287 |
| `#role-management-pane` | client 231 / scroll 367 | client 231 / scroll 231 |
| `.role-preset-toolbar`（元凶：`<select>` 宽度） | client 231 / scroll 367 | client 231 / scroll 231 |
| `.role-entry-id`（长 id） | client 197 | client 121 + `text-overflow: ellipsis`（全文在 `title` 里） |

**转绿**：

```
go test ./backend/tool/registry/... -count=1     → ok  github.com/RedHuang-0622/seelex/backend/tool/registry
go test ./contract/... ./boot/hubapp/...        → ok（冻结边台账与 hub 旧口径都未被打破）
node --test gui/frontend/dist/role-panel-layout.test.mjs gui/frontend/dist/horizontal-overflow-gate.test.mjs
                                                 → tests 10 / pass 10 / fail 0
node --test (Get-ChildItem gui/frontend/dist/*.test.mjs | ForEach-Object { $_.FullName })
                                                 → tests 1851 / pass 1851 / fail 0
gofmt -l backend/tool/registry/child_sessions.go backend/tool/registry/child_sessions_test.go → 无输出
node --check gui/frontend/dist/roles-view.js     → 无输出
```

### 6.2 已知未闭环项（需根 Agent 裁决）

hub 批量派发路径（`dot.dispatch.create`）**仍保留旧的回退口径**：角色不成立 → 回退
`general-purpose` + 写 fault 日志，那一单照常落账。原因是那条路径的契约定在
`application/hub/server/dot_dispatch_rpc.go`（`resolveDispatchWorkerRole`：`effective` 为空时
"按请求原样落账"）与 `boot/hubapp/hub_roles_test.go`（钉住"未知角色必须回退 general-purpose"），
两处都不在本工作包的独占文件里。**若要一并对齐**，需要同时改这两个文件：
`resolveDispatchWorkerRole` 在 fault 非空时**跳过该 Worker**（不建会话、不落账），
`boot/hubapp/hub_roles.go` 的调用点改走"拒绝"口径。本工作包**没有**动它们，
`boot/hubapp` 的用例仍然全绿（旧的回退契约保持逐字不变）。
