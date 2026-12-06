# GUI 图标全面客制化：集中注册表 + 三档来源 + 设置面

> 日期：2026-12-05 · 触发：定时任务 `docs/2026-12-05-scheduled-work-prompts/gui-icon-customization.md`
> 状态：**已实现**（M1–M7 全部落地并验收，未提交）。
> 上游依赖：**已实现**（未提交）的「图标资源外置」口径 —— `docs/2026-12-05-icon-resource-externalization/plan.md`：
> 托盘/品牌图走 `internal/brandicons` 责任链，前端资源走 `gui/assets_overlay.go` 的 overlay
> （`vendor/`、`assets/`、`themes/` 外置优先 + 内嵌兜底）。本变更**不新增第二套找资源逻辑**，
> 图标路径数据仍随 `gui/frontend/dist/*.js` 内嵌（离线可用），只在**语义槽位 → 渲染方式**这一层新增注册表。

## 0 工程纪律

本变更的硬约束（违反即退回，不以"测试全绿"放行）：

1. **契约先行**：先定语义名词表、三档来源优先级、JSON 字段、失败语义，再写实现（§1/§2）。
2. **先红后绿**：第 3 章每条缺陷都必须有会失败的用例，先跑出红并保留原文，再实现转绿；
   不许改测试迁就实现。
3. **单一实现**（AGENTS.md §8）：
   - 图标路径数据（语义名 → SVG）只许**一处**：`gui/frontend/dist/icon-registry.js`。
     今天的两张表（`components.js` 的 `ICONS` 与 `MATERIAL_ICONS`）、`team-board-view.js`
     的两枚内联 SVG 必须并入并删除。
   - "这个名字该渲染成什么"只许一处判定：`resolveIcon()`。`icon()` / `hydrateIcons()`
     只是它的转发口，**不保留第二套回退判据**。
   - `materialIcon()` 这条**第二渲染路径**整体删除（三个视图改用 `icon()`），不留兼容转发。
   - 图标偏好的**落盘路径**复用 `internal/startup` 既有配置责任链（与 `GUIAppearancePath` 并成一份内核），
     不新增第二套"找配置"逻辑。
4. **删除顺序与编译门槛**：删 `materialIcon` 与内联 SVG 必须与注册表同批完成，中间态不允许
   "两张表并存但只有一张生效"。编译门槛 = `go build ./...` +
   `go build -tags "gui,desktop,production" ./...` + `go vet ./...` + `node --test` 全绿。
5. **备份与危险操作**：本变更**不触碰** `dist/`、`.seelex/`、`config/`；不执行
   `make clean/release`、`rebuild-gui`、`git clean/reset`。用户自定义图标落在
   **用户数据根**（图标偏好文件同目录的 `icons/`），clean/release 链不改，因此不会被覆盖或删除。
6. **commit 边界**：本次不 commit / 不 push（任务明令）。改动按"图标注册表 + 设置面"一个主题收口。
7. **迁移与告警义务**：新增 wire 字段（§2.3）是**纯增量**，无持久化格式破坏；旧前端/旧宿主
   读到缺字段一律按"内置默认"处理并出声一行，不静默降级成空白。release notes 口径见 §5.6。
8. **秘密与用户数据**：图标偏好文件与自定义 SVG 只读写用户数据根内的路径；路径必须经
   slug 校验 + `filepath.Clean` 逃逸检查；**不得**把 `config/accounts.yaml` 等真实配置带进任何产物。
9. **可访问性不得降低**：所有图标 SVG 继续带 `aria-hidden="true"`，可读名称由宿主元素的
   `aria-label` / `title` / 文本兜底承担（现状不变）；纯图标按钮不得变成"无字可读"。

## 1 灵感 + 模型

### 1.1 外部灵感来源（抄哪一条）

| 来源 | 抄的那一条 | 本仓库怎么落地 |
|---|---|---|
| VS Code 的 **Icon Theme**（`workbench.iconTheme`） | 图标是"语义槽位"，整套可换主题，且支持单文件/单类型覆盖 | 语义名 → 渲染方式的唯一注册表；整套图标集 + 逐项覆盖两档都支持 |
| Material Symbols（Google，Apache-2.0） | 统一的 24px 网格、`viewBox="0 -960 960 960"`、`currentColor` 填充 | 沿用仓库既有离线路径子集口径，扩到覆盖全部语义名 |
| Lucide（ISC） | 描边图标统一 24 viewBox + `currentColor` stroke | 内置默认档的描边形状保持现状（零视觉回归） |
| 本仓库 `theme.js` 的两轴换肤 | "选哪套 token"与"产出颜色"分层；清单归一 + 缺失回落 + 出声 | 图标集选择与图标渲染分层：注册表只做选择与降级，不产出路径 |
| 本仓库 `assets_overlay.go` 的 overlay | 外置优先 + 内嵌兜底，逐文件回落 | 自定义图标：用户数据根优先，缺失/不安全 → 显式降级到下一档 |

### 1.2 目标领域模型的愿景描述

图标是**语义槽位（semantic slot）**，不是散落的字面量。领域只有三件事：

1. **词表**：有哪些语义名（`send`、`terminal`、`lock`……）。词表是表现层事实，**不进后端**；
   后端只存"哪个槽位被覆盖成什么"，不解释槽位含义。
2. **来源与优先级**：用户自定义（逐项覆盖） > 用户选择的图标集 > 内置默认。
3. **降级**：任何一档取不到，都**显式落到下一档并出声**，绝不空白、绝不静默换成一个语义错的图形。

渲染细节（viewBox、stroke/fill、尺寸、class）由注册表按"形状来源"决定，视图层只提供
语义名与尺寸。

### 1.3 需要达到的效果（可验收）

1. 仓库里**只有一处**定义图标路径数据；任何视图都拿不到"自己拼一个 SVG"的机会。
2. 设置面可整体切换图标集（内置默认 ⇄ Google Material Symbols），并对**工具图标**与
   **按钮图标**逐项覆盖；改动**即时生效**（口径见 §1.4）。
3. 默认**完全离线**：不引 CDN、不引外链字体；Material Symbols 路径随包内嵌。
4. 缺图标集 / 自定义图标指向不存在 / 自定义 SVG 不安全 → 显式降级到内置默认并在设置面与终端出声。
5. 未知图标集 id、畸形覆盖语法 → **写操作显式失败**（返回错误、不落盘），不静默降级。
6. 现有视觉**零回归**：默认档下每个语义名渲染出的 SVG 与今天逐字一致。

### 1.4 生效口径（不许含糊）

| 变更 | 生效时机 | 说明 |
|---|---|---|
| 切换图标集 / 逐项覆盖 | **即时** | 注册表换档后立即重注水全文档已挂载的 `[data-icon]` 节点；模板里内联的 `icon()` 调用在**下一次渲染**时生效（不重放入场动画，符合宪法 §1.4「内容替换不重播入场」） |
| 落盘 | 立即 | 经 `Bridge.SetIconPreferences` 写用户数据根；写失败按原样返回，前端只记不弹（与 `SetWindowAppearance` 同口径） |
| 重启后 | 启动期读回 | 前端启动时 `invoke("IconPreferences")` 取权威读面，再套用注册表 |

**不需要重启**（窗口材质那种"建窗期决定"的例外不适用于图标）。

### 1.5 伪代码（判定/调用链的关键分支）

```text
# 唯一注册表（icon-registry.js）
resolve(name):
    slot = canonical(name)                 # 别名归一；未知 → 记 note，用 fallback 槽位
    if prefs.overrides[slot]:               # 第 1 档：用户自定义
        r = resolveOverride(prefs.overrides[slot])
        if r.ok: return r                   # builtin:<n> / material-symbols:<n> / custom:<svg>
        note("覆盖不可用，降级：" + r.reason)   # 显式降级 + 出声
    if prefs.set == "material-symbols":     # 第 2 档：用户选择的图标集
        if ENTRIES[slot].material: return material(slot)
        note("图标集缺 " + slot + "，降级到内置默认")
    if ENTRIES[slot].builtin: return builtin(slot)   # 第 3 档：内置默认
    note("未知语义名 " + name + "，用 fallback 槽位")
    return builtin(FALLBACK_SLOT)

# 覆盖语法（前后端同一份词法，判据各归其位）
parseSpec("material-symbols:rocket_launch") -> {source, name}
parseSpec("custom:my-logo")                -> {source: custom, name: my-logo}
parseSpec("rocket_launch")                 -> 语法错 → 写操作显式失败

# 宿主侧（gui/icon_preferences.go）
SetIconPreferences(set, overrides):
    set, err := protocol.NormalizeIconSet(set)      # 未知 → error，不落盘
    for slot, spec := range overrides:
        src, name, err := protocol.ParseIconOverrideSpec(spec)   # 语法错 → error
        if src == custom: 校验 slug（禁 .. / 绝对路径 / 分隔符）→ 非法即 error
    write(path, {set, overrides})                  # 用户数据根
    return resolve(path)                           # 读面：custom 文件缺失/不安全 → status + note

resolve(path):
    for slot, spec := range overrides:
        if src != custom: status = ok
        else: data = read(dir(path)/icons/<slug>.svg)
              缺失      -> status = missing, note = "自定义图标不存在: <slug>.svg"
              不安全/非 SVG -> status = invalid, note = "自定义图标不是安全 SVG: <slug>.svg"
              ok        -> status = ok, svg = data
    log.Printf("icon: ...")                        # 每次降级一行，不弹模态框
```

### 1.6 采用的设计模式（每条注明解决什么问题）

| 模式 | 解决什么问题 |
|---|---|
| **注册表（Registry）+ 单一事实源** | 语义名 → 形状的映射只在一处；视图无法自带路径数据 |
| **责任链 / 档位回落（Tiered Fallback）** | 自定义 > 图标集 > 内置默认，每档失败都有明确下一档 |
| **空对象兜底（Null Object）** | 未知语义名也有可渲染的 fallback 槽位，界面不空白 |
| **策略（Strategy）按形状来源** | stroke（24 viewBox）与 material（0 -960 960 960）两套渲染参数只在校验通过后选择，不散落 |
| **适配 + 转发口（Facade）** | `components.js` 的 `icon()` / `hydrateIcons()` 保持签名不变，内部只转发注册表 |

### 1.7 需要改动的文件（分层清单）

| 层 | 文件 | 动作 |
|---|---|---|
| 契约层（零依赖） | `contract/protocol/icon_preferences.go` | 新增：图标集词表、覆盖语法、读面 DTO、归一化与显式错误 |
| 契约层用例 | `contract/protocol/icon_preferences_test.go` | 新增 |
| 宿主读面/写面 | `gui/icon_preferences.go` | 新增：落盘读写 + custom SVG 解析与安全校验 + 降级出声 |
| 宿主用例 | `gui/icon_preferences_test.go` | 新增 |
| 桥面 | `gui/bridge.go` | 改：`Options.IconPreferencesPath` + `IconPreferences()` / `SetIconPreferences()` |
| 装配 | `boot/frontendapp/entry/split_frontend_gui.go` | 改：传入 `startup.GUIIconPreferencesPath()` |
| 配置责任链 | `internal/startup/paths.go` + `README.md` | 改：`GUIAppearancePath` 与新增 `GUIIconPreferencesPath` 并用同一内核 |
| 前端注册表 | `gui/frontend/dist/icon-registry.js` | 新增：**唯一**图标路径数据 + 三档解析 + 降级 note + 订阅 |
| 前端渲染口 | `gui/frontend/dist/components.js` | 改：删 `ICONS`/`MATERIAL_ICONS`/`materialIcon()`，`icon()`/`hydrateIcons()` 转发注册表 |
| 前端工具图标 | `gui/frontend/dist/tool-permission-icon.js` | 改：权限组 → **语义名**（不再混用 material 键） |
| 前端视图 | `team-board-view.js`、`goal-board-view.js`、`workbench-summary.js` | 改：`materialIcon(...)` → `icon(语义名)`；删内联 `LINK_ICON`/`INFO_ICON` |
| 前端设置面 | `gui/frontend/dist/icon-settings.js` + `index.html` + `app.js` | 新增/改：图标集切换 + 工具/按钮图标逐项覆盖 + 降级状态行 |
| 前端用例 | `gui/frontend/dist/icon-registry.test.mjs`、`icon-settings.test.mjs` | 新增 |
| 旧测试翻新 | `gui/frontend/dist/components.test.mjs` | 改：`materialIcon` 断言改为注册表 Material 档断言 + 补 import 重写 |

**刻意不改**：`gui/tray_systray.go`、`boot/hubapp/tray.go`、`internal/brandicons`、
`gui/assets_overlay.go`（P3 链）、`gui/appearance.go`（窗口材质）、`gui/icons/*`（A 类 exe 图标）、
`gui/frontend/dist/identicon.js`（头像是身份几何，不是图标词表）、`gui/frontend/dist/themes/*`。

## 2 调研依据与架构

### 2.1 外部条款摘要（已核）

1. **Material Symbols 路径可离线内嵌**：`google/material-design-icons` 的
   `symbols/web/<name>/materialsymbolsrounded/<name>_24px.svg` 为 Apache-2.0，
   `viewBox="0 -960 960 960"`、`fill="currentColor"`，与仓库既有 `MATERIAL_ICONS` 同源同形
   （已实测抓取 `search`，HTTP 200）。
2. **运行期不得引外链**：GUI 宪法要求加载/降级暴露可读状态、不得静默空白；本变更默认**零外链**，
   不提供 CDN 开关（避免"离线可用"被一个开关破坏）。
3. **Wails v2 桥面返回值 ≤2**（`gui/bridge_wails_arity_test.go` 钉住）：新增桥方法必须是
   `(值, error)`，多份读数收进一个 DTO。
4. **图标是表现层**：语义名不写死进后端；后端只持久化"槽位 → 覆盖规格"，不解释槽位含义。

### 2.2 包级架构图

```mermaid
flowchart TB
    subgraph Contract["契约层（零依赖）"]
        DTO["contract/protocol/icon_preferences.go<br/>IconSet 词表 · 覆盖语法 · IconPreferences 读面<br/>NormalizeIconSet / ParseIconOverrideSpec（未知即 error）"]
    end

    subgraph Host["宿主（gui）"]
        FILE["gui/icon_preferences.go<br/>落盘读写 + custom SVG 解析/安全校验 + 降级出声"]
        BRIDGE["gui/bridge.go<br/>IconPreferences() / SetIconPreferences()"]
        PATH["internal/startup/paths.go<br/>GUIIconPreferencesPath()（与 GUIAppearancePath 同一内核）"]
    end

    subgraph UserData["用户数据根（clean/release 不触碰）"]
        PREFS["gui-icon-preferences.json"]
        CUST["icons/&lt;slug&gt;.svg（用户自定义）"]
    end

    subgraph Frontend["前端（gui/frontend/dist）"]
        REG["icon-registry.js<br/>唯一路径数据 + 三档解析 + 降级 note + 订阅"]
        COMP["components.js<br/>icon() / hydrateIcons() 转发口"]
        TPI["tool-permission-icon.js<br/>权限组 → 语义名"]
        VIEWS["team-board / goal-board / workbench-summary<br/>只引用语义名"]
        SET["icon-settings.js<br/>图标集切换 + 逐项覆盖 + 状态行"]
    end

    PATH --> BRIDGE
    BRIDGE --> FILE
    FILE --> PREFS
    FILE --> CUST
    DTO --> FILE
    DTO --> SET
    REG --> COMP
    COMP --> VIEWS
    TPI --> COMP
    SET --> REG
    SET --> BRIDGE
```

### 2.3 数据流 / 时序图（跨包边界与判定发生点）

```mermaid
sequenceDiagram
    autonumber
    participant UI as 设置面（icon-settings.js）
    participant Reg as icon-registry.js
    participant Br as Bridge（gui）
    participant File as gui/icon_preferences.go
    participant FS as 用户数据根

    UI->>Br: SetIconPreferences(set, overrides)
    Br->>File: 校验 set / 覆盖语法 / custom slug
    alt 未知图标集 / 畸形语法 / slug 逃逸
        File-->>Br: error（显式失败，不落盘）
        Br-->>UI: 错误 → 设置面显示原因，界面保持原档
    else 校验通过
        File->>FS: 写 gui-icon-preferences.json
        File->>FS: 读 icons/<slug>.svg（custom 覆盖）
        alt 文件缺失 / 非安全 SVG
            File->>File: status=missing|invalid + log.Printf 出声
        end
        File-->>Br: IconPreferences{set, overrides[{spec,status,note,svg}]}
        Br-->>UI: 权威读面
        UI->>Reg: setIconPreferences(读面)
        Reg->>Reg: resolve()：自定义 > 图标集 > 内置默认（逐档降级记 note）
        Reg-->>UI: 订阅者回调 → 全文档 [data-icon] 重注水（即时生效）
    end
```

```mermaid
flowchart LR
    A["语义名 name"] --> B{"别名归一"}
    B -->|未知| N1["note + fallback 槽位"]
    B -->|已知 slot| C{"有逐项覆盖?"}
    C -->|有且可用| T1["第 1 档：用户自定义"]
    C -->|有但不可用| N2["note + 落下一档"]
    C -->|无| D{"图标集 = material-symbols?"}
    D -->|是且有该名| T2["第 2 档：Material Symbols"]
    D -->|是但缺该名| N3["note + 落下一档"]
    D -->|否| T3["第 3 档：内置默认"]
    N2 --> D
    N3 --> T3
```

### 2.4 新增 JSON 字段与兼容策略

**读面（`contract/protocol.IconPreferences`，随 `Bridge.IconPreferences()` 返回）**

| 字段 | 类型 | 语义 | 缺省 |
|---|---|---|---|
| `set` | string | `"builtin"` \| `"material-symbols"` | `"builtin"` |
| `overrides` | object\<slot, IconOverride\> | 逐项覆盖（slot 是**不透明**的语义名，后端不解释） | 空 |
| `overrides[].spec` | string | `<source>:<name>`，source ∈ `builtin` \| `material-symbols` \| `custom` | — |
| `overrides[].status` | string | `ok` \| `missing` \| `invalid` | — |
| `overrides[].note` | string | 降级原因（人可读） | 空 |
| `overrides[].svg` | string | 仅 `custom` 且 `ok`：已校验的内联 SVG 正文 | 空 |

**写面**：`Bridge.SetIconPreferences(set string, overrides map[string]string) (IconPreferences, error)`
（覆盖值是原始 spec 字符串，读面把它展开成结构体）。

**落盘正文**（用户数据根 `gui-icon-preferences.json`）：`{"set": "...", "overrides": {"<slot>": "<spec>"}}`。

**兼容策略（非破坏性）**

- **新增面，无迁移映射**：旧宿主没有这两个桥方法 → 前端 `invoke` 抛"桥未就绪"，图标保持内置默认并出声一行；
  旧前端不调这两个方法 → 宿主行为与今天完全一致。
- **旧值忽略与告警**：落盘文件里未知 `set` / 畸形 `spec` 在**读**路径上被忽略并 `log.Printf` 一行
  （读面回落 `builtin` + 空覆盖），**不**让启动失败；在**写**路径上则显式失败（不落盘）。
  这条不对称是刻意的：读要宽容（不能让一份坏设置挡住启动），写要严格（不能把坏值写进盘）。
- **无 Snapshot/Event 变更**：图标偏好是**表现层偏好**，不是会话事实，刻意**不进** Snapshot——
  放进快照会让每次换图标集推进 revision、触发整份重拉，并把它绑进 `delivery_seq` / `resync`
  语义；本变更走独立读写口，前端在 reducer 侧只维护一个 `iconPreferences` 状态片，
  与 Snapshot/Event 的 revision/seq/增量/resync **互不影响**（§5.5 有接入口用例）。
- **release notes 口径**："图标改为集中注册表渲染；新增设置项「图标」，可切换 Google Material
  Symbols 图标集并逐项覆盖工具/按钮图标；默认内置图标不变，全部离线可用。"

## 3 现状与缺陷

### 3.1 现状结构（变更前）

- `gui/frontend/dist/components.js:5-77`：`const ICONS`（描边 24 viewBox，约 60 键）；
  `:82-99`：`const MATERIAL_ICONS`（Material Symbols 离线子集，18 键）；
  `:101` `icon(name,size)` 未命中回退 `ICONS.source`；`:106` `materialIcon(name,size)`
  未命中回退 `MATERIAL_ICONS.account_tree`；`:111` `hydrateIcons(root)` 注水 `[data-icon]`。
- `gui/frontend/dist/index.html`：148 处 `data-icon="..."`（29 个不同名字）。
- `gui/frontend/dist/tool-permission-icon.js:16-25`：`GROUP_ICONS` 权限组 → 图标键，
  其中 `sched: "calendar_month"` 是 **material 键**却被 `icon()` 消费。
- `gui/frontend/dist/team-board-view.js:62-63`：`LINK_ICON` / `INFO_ICON` 两枚内联 SVG
  （注释自陈"注册表没有 link / info 键，materialIcon 会静默回退"）。
- `workbench-summary.js`、`goal-board-view.js`、`team-board-view.js` 共 24 处 `materialIcon(...)`。
- `contract/protocol`：**无** theme/skin/appearance/icon 字段；`gui/driver_switches.go` 是
  会话策略旋钮写面，与图标无关。
- 设置面：`index.html:716-790` 五个分类；`appearance` 面板只有深浅/皮肤/背景，**无图标入口**。

### 3.2 编号缺陷表

| 编号 | 现象 | 根因（`文件:行`） | 能证明它的红测 |
|---|---|---|---|
| **D1** | 图标路径数据有**两张表**、两条渲染路径、两个静默回退判据 | `components.js:5`、`:82`、`:101`、`:106` | `icon-registry.test.mjs::图标路径数据只在注册表一处` |
| **D2** | `ICONS` 里 `grip` **重复定义两次**（后者覆盖前者，无人知道哪份生效） | `components.js:35` 与 `:47` | `icon-registry.test.mjs::注册表无重复键` |
| **D3** | 同一形状两套名字：`chevron-left` / `chevron_left`（右同） | `components.js:44-45` 与 `:76-77` | `icon-registry.test.mjs::旧别名归一到唯一语义名` |
| **D4** | `icon("prompt")` 键不存在 → 静默渲染成 `source`（语义错） | `prompt-optimizer-card.js:100` + `components.js:102` | `icon-registry.test.mjs::未知语义名显式降级并记 note` |
| **D5** | 定时任务权限组图标 `calendar_month` 是 material 键却交给描边表 → 静默渲染成 `source` | `tool-permission-icon.js:24` + `components.js:102` | `icon-registry.test.mjs::工具组图标是语义名而非 material 键` |
| **D6** | `materialIcon` 未注册键静默回退 `account_tree`（"看起来有图标其实语义错"，注释自陈） | `components.js:107`、`team-board-view.js:59-61` | `icon-registry.test.mjs::material 档缺名显式降级并记 note` |
| **D7** | 视图自带图标路径数据，绕开注册表 | `team-board-view.js:62-63` | `icon-registry.test.mjs::视图文件不得含图标路径数据` |
| **D8** | 没有任何图标客制化通道：无契约字段、无设置入口、无落盘位置 | `contract/protocol/state.go`（无字段）、`index.html:728-790`（无入口） | `gui/icon_preferences_test.go::TestSetIconPreferencesRejectsUnknownSet` 等 |
| **D9** | 图标集缺失 / 自定义图标指向不存在 / SVG 不安全 时**没有**降级口径也没有出声 | 无实现（能力缺失） | `gui/icon_preferences_test.go::TestCustomIconMissingFileDegrades`、`::TestCustomIconRejectsUnsafeSVG` |
| **D10** | 未知图标集 / 畸形覆盖语法没有"显式失败"口径（易被静默降级吞掉） | 无实现（能力缺失） | `gui/icon_preferences_test.go::TestSetIconPreferencesRejectsMalformedOverride` |

缺陷与用例对应关系：D1–D7 由前端用例钉（纯函数 + 源码扫描，不需要浏览器）；
D8–D10 由 Go 用例钉（临时目录，不依赖窗口/托盘）。

## 4 里程碑与测试

### 4.1 里程碑（每步带验收门，不通过不进下一步）

| 里程碑 | 内容 | 验收门 |
|---|---|---|
| **M1 红测** | 写 `contract/protocol/icon_preferences_test.go`、`gui/icon_preferences_test.go`、`icon-registry.test.mjs` | 红：三条命令必须失败（编译失败或断言失败），保留 `-v` 原文 |
| **M2 契约层** | `contract/protocol/icon_preferences.go`：词表、覆盖语法、DTO、归一化与显式错误 | `go test ./contract/protocol/ -run Icon -count=1 -v` 全绿 |
| **M3 宿主读写面** | `gui/icon_preferences.go` + `Options.IconPreferencesPath` + 两个桥方法 + `startup.GUIIconPreferencesPath()` | `go test ./gui/ -run Icon -count=1 -v` 全绿；`go build`（含 gui 标签）与 `go vet` 全绿；`TestBridgeMethodsHaveWailsSafeArity` 保持绿 |
| **M4 前端注册表** | `icon-registry.js`：唯一路径数据（内置默认 + 离线 Material Symbols 全覆盖）+ 三档解析 + note + 订阅 | `node --test icon-registry.test.mjs` 全绿；默认档渲染与今天逐字一致（回归断言） |
| **M5 视图收敛** | `components.js` 删两表与 `materialIcon`；三个视图改语义名；删内联 SVG；`tool-permission-icon.js` 改语义名 | `node --test gui/frontend/dist/*.test.mjs` 全绿（含 `components.test.mjs` 翻新后）；D1–D7 全绿 |
| **M6 设置面** | `icon-settings.js` + `index.html` 挂点 + `app.js` 接线（读回、写入、即时重注水） | `node --test icon-settings.test.mjs` 全绿；`gui/bridge_test.go` 图标门禁保持绿 |
| **M7 文档** | 本计划、`contract/protocol/README.md`、`gui/README.md`、`internal/startup/README.md` 同步 | `python scripts/check_readme_refs.py` 不新增红 |

### 4.2 新增测试设置

| 用例 | 层 | 设置 | 断言 |
|---|---|---|---|
| `TestNormalizeIconSetRejectsUnknown` | 契约 | 纯函数 | `"cdn"` / `""` / `"MATERIAL"` 之外的未知词返回 error；`material-symbols` 归一 |
| `TestParseIconOverrideSpec` | 契约 | 纯函数 | `builtin:star` / `material-symbols:rocket_launch` / `custom:my-logo` 解析成功；缺 source、未知 source、空 name 返回 error |
| `TestIconPreferencesDefaultsToBuiltin` | gui | 空临时目录 | 读面 `set=builtin`、无覆盖、无错误 |
| `TestSetIconPreferencesRejectsUnknownSet` | gui | 桥 + 临时路径 | 返回 error 且**未落盘** |
| `TestSetIconPreferencesRejectsMalformedOverride` | gui | 桥 | `"rocket_launch"` / `"cdn:x"` → error 且未落盘 |
| `TestSetIconPreferencesRejectsCustomPathEscape` | gui | 桥 | `"custom:../evil"` / `"custom:a/b"` → error 且未落盘 |
| `TestCustomIconMissingFileDegrades` | gui | 写 `custom:ghost` 但无文件 | 读面 `status=missing` + `note` 点名文件；日志有一行；`set` 仍生效 |
| `TestCustomIconRejectsUnsafeSVG` | gui | `icons/x.svg` 含 `<script>` / `onload=` / `href=` | `status=invalid`，`svg` 为空 |
| `TestCustomIconServesSafeSVG` | gui | 合法单根 SVG | `status=ok` 且 `svg` 原样返回 |
| `TestIconPreferencesRoundTrip` | gui | 写 → 读 | 落盘正文是自解释 JSON，读回一致 |
| `TestBridgeIconPreferencesWithoutPathIsDefault` | gui | 不给路径 | 读面 `builtin`，写为 no-op 且不报错 |
| `图标路径数据只在注册表一处` | node | 扫 `gui/frontend/dist/*.js` | 除 `icon-registry.js` 外无 `<path d="` 图标表、无 `const .*_ICON = '<svg` |
| `注册表无重复键` | node | 解析注册表 | 键唯一（`grip` 重复即红） |
| `旧别名归一到唯一语义名` | node | `chevron_left` | 归一到 `chevron-left` 且渲染一致 |
| `三档优先级` | node | 注入覆盖 + 切图标集 | 覆盖 > 图标集 > 内置默认 |
| `material 档缺名显式降级并记 note` | node | 注入缺名表 | 落内置默认 + note 非空 |
| `未知语义名显式降级并记 note` | node | `renderIcon("nope")` | 用 fallback 槽位 + note 非空 |
| `未知图标集显式失败` | node | `setIconPreferences({set:"cdn"})` | 抛错，档位不变 |
| `离线不变式` | node | 扫全部路径数据 | 无 `http://` / `https://` / `@import` / `url(` |
| `可访问性不退化` | node | 渲染任意语义名 | `aria-hidden="true"` + `class="icon"` + 尺寸生效 |
| `默认档零回归` | node | 抽样今天在用的名字 | 默认档 SVG 与变更前逐字一致 |
| `设置面读写` | node | 注入 invoke 桩 | 切换图标集/逐项覆盖 → 调 `SetIconPreferences`；降级 note 显示在状态行 |

### 4.3 旧测试翻新清单（逐个文件：删 / 改写 / 保留）

| 文件 | 处置 | 理由 |
|---|---|---|
| `gui/frontend/dist/components.test.mjs` | **改写两处**：① import 重写补 `"./icon-registry.js"` → 文件 URL（data: URL 模块解析不了相对路径）；② `materialIcon uses the offline Google Material Symbols path pipeline` 改为对注册表 Material 档的等价断言 | `materialIcon` 第二渲染路径按 §8.3 删除；"Material 路径离线、无外链、无 emoji"这条判据**保留** |
| `gui/frontend/dist/team-board-view.test.mjs` | **保留（逐字不动）** | `class="icon material-icon"` 在默认档下仍成立（这些语义名的内置默认就是 Material 形状），头像断言不受影响 |
| `gui/frontend/dist/session-pin-ui.test.mjs` | **保留（逐字不动）** | 它钉 `app.js` 模板里 `icon("star", 13)` 的字面文本，本变更不改这些调用点 |
| `gui/bridge_test.go`（`data-icon="command"` / `"send"` 门禁） | **保留（逐字不动）** | `index.html` 的 `data-icon` 属性不动 |
| `gui/appearance_test.go` | **保留（逐字不动）** | 窗口材质与图标无关 |
| `test/icon_resource_external_test.go`、`internal/brandicons/*` | **保留（逐字不动）** | P3 的 A/B 类图标链不动 |

## 5 验证与保障

### 5.1 lint 与结构门禁清单

```text
gofmt -l gui boot internal contract test e2e
go build ./...
go build -tags "gui,desktop,production" ./...
go vet ./...
go test ./contract/protocol/ ./gui/ -run 'Icon|icon' -count=1 -v
go test ./gui/ -count=1 -timeout=300s
node --test gui/frontend/dist/*.test.mjs
go test ./e2e/ -run 'TestGUI|TestFileNames' -count=1 -v
```

### 5.2 性能

图标解析在渲染路径上：`resolve()` 是**纯查表**（一次别名映射 + 最多三档查表），无 IO、无正则、
无 DOM 查询；目标值：单次 `< 0.05ms`，全文档重注水（148 个 `[data-icon]`）`< 5ms`。
注册表数据是模块级常量，不重复构建。

### 5.3 锁竞争

前端注册表状态是**单线程模块状态**（无并发）；宿主侧 `IconPreferences` 读是无锁纯读，
`SetIconPreferences` 是一次性写文件（与 `writeWindowAppearance` 同口径，不新增锁）。
用户数据根的 `icons/` 只读，不与任何写路径争用。

### 5.4 数据竞争

`-race` 范围：`go test -race ./contract/protocol/ ./gui/ -count=1`（Windows 本机 `CGO_ENABLED=0`
时**不得**声称 race 已执行，只报未跑）。竞态面：桥方法在 Wails 调用 goroutine 内执行，
读面返回的 map 由调用方独占（`Clone` 后返回，不共享内部状态）。

### 5.5 上游接入口（证明新能力被链路真正消费）

| 新能力 | 谁消费 | 哪条用例证明消费发生 |
|---|---|---|
| `icon-registry.resolve` | `components.js::icon` / `hydrateIcons` | `icon-registry.test.mjs::三档优先级` + `components.test.mjs` 翻新断言 |
| 语义名收敛 | `tool-permission-icon.js`、三个视图 | `图标路径数据只在注册表一处`（源码扫描） |
| `Bridge.SetIconPreferences` | `icon-settings.js`（设置面） | `icon-settings.test.mjs::设置面读写` |
| `Bridge.IconPreferences` | `app.js` 启动期读回 | `icon-settings.test.mjs` + 源码接线断言 |
| `startup.GUIIconPreferencesPath` | `boot/frontendapp/entry/split_frontend_gui.go` | `gui/icon_preferences_test.go` + 装配源码断言 |

### 5.6 反孤立门禁

- 新词表项必须有消费者：图标集 id（`builtin` / `material-symbols`）与覆盖 source
  （`builtin` / `material-symbols` / `custom`）分别由契约层用例、宿主用例与前端用例消费。
- 被删符号必须零引用：`materialIcon`、`MATERIAL_ICONS`、`ICONS`、`LINK_ICON`、`INFO_ICON`
  由 `图标路径数据只在注册表一处` 钉成"零引用"。
- 离线不变式：全部路径数据不得含外链（`离线不变式` 用例）。
- 降级必须出声：宿主 `log.Printf`（终端一行，不弹模态框，与 `gui/startup_warning_test.go` 口径一致）
  + 设置面状态行；前端 `iconNotes()` 供设置面展示。
- 兼容与告警：无破坏性变更 → 无迁移映射；旧值忽略与告警口径见 §2.4。

## 6 红测复跑

| 缺陷 | 红测 | 期望（红） | 转绿判据 | 未转绿时的归属 |
|---|---|---|---|---|
| D1 | `图标路径数据只在注册表一处` | 断言失败：`components.js` / `team-board-view.js` 含路径数据 | 除注册表外零命中 | 注册表未落地或视图未收敛 |
| D2 | `注册表无重复键` | 断言失败：`grip` 出现两次 | 键唯一 | 迁移时把重复键一起搬了 |
| D3 | `旧别名归一到唯一语义名` | 断言失败：`chevron_left` 查不到 | 归一且渲染一致 | 别名表漏登 |
| D4 | `未知语义名显式降级并记 note` | 断言失败：`prompt` 静默渲染 `source` 且无 note | 显式 fallback + note | 注册表缺 `prompt` 槽位 |
| D5 | `工具组图标是语义名而非 material 键` | 断言失败：`sched` 组渲染成 `source` | `sched` 渲染日历语义 | `tool-permission-icon.js` 未改 |
| D6 | `material 档缺名显式降级并记 note` | 断言失败：缺名静默渲染 `account_tree` | 落内置默认 + note | 注册表回退判据仍静默 |
| D7 | `图标路径数据只在注册表一处` | 断言失败：`team-board-view.js` 含内联 SVG | 内联删除 | 视图未收敛 |
| D8 | `TestSetIconPreferencesRejectsUnknownSet` | 编译失败（`SetIconPreferences` 不存在） | 返回 error 且未落盘 | 桥方法未实现 |
| D9 | `TestCustomIconMissingFileDegrades`、`TestCustomIconRejectsUnsafeSVG` | 编译失败或断言失败 | `status` + `note` + 日志一行 | 缺降级/缺安全校验 |
| D10 | `TestSetIconPreferencesRejectsMalformedOverride` | 编译失败或断言失败 | 显式 error 且未落盘 | 写路径误用宽容读口径 |

复跑命令：

```text
go test ./contract/protocol/ ./gui/ -run 'Icon|icon' -count=1 -v
node --test gui/frontend/dist/icon-registry.test.mjs gui/frontend/dist/icon-settings.test.mjs
```

判定标准是"**行为变正确**"而不是"断言被放宽"：转绿后必须复核断言仍指向
"一处注册表 / 三档优先级 / 显式降级与出声 / 未知词显式失败 / 默认档零回归 / 离线"
这六件事；任何为了让用例变绿而删断言或放宽判据的改动都算未完成。
