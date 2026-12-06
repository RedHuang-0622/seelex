# 图标资源外置：外置目录 + 路径解析 + 缺失降级

> 日期：2026-12-05 · 触发：定时任务 `docs/2026-12-05-scheduled-work-prompts/icon-resource-externalization.md`
> 状态：设计已定案并已实现。**A 类（exe 自身图标）不可运行期替换**，本文不把它当可外置目标。
> 下游消费者：`docs/2026-12-05-scheduled-work-prompts/gui-icon-customization.md`（图标集/设置面那条线），
> 它明确"依赖本条的加载口径，先做这条"。
>
> **修订记录（2026-12-06，实现期发现）**：共享解析包原定落在 `gui/icons`（可就地 `//go:embed`
> `seelex.ico`，零副本）。实现时被 `test/runtime_topology_baseline_test.go` 的
> `TestHubHasNoFrontendOrEngineDependencies` / `hubForbiddenDeps` 打红——
> **`infra/hub` 禁止依赖任何 `gui/*` 包**（台账为空，零容忍），而 hub 托盘必须与 GUI 托盘
> 共用同一份解析。因此落点改为中性包 `internal/brandicons`，内置兜底改为
> 「`scripts/make-icon.sh` 写出的生成副本 + 字节同一性门禁」。A 类资产位置与 `.syso` 链**未动**。

## 0 工程纪律

本变更的硬约束（违反即退回，不以"测试全绿"放行）：

1. **契约先行**：先定外置布局、解析责任链、缺失降级语义、是否新增配置键/环境变量，再写实现。
2. **先红后绿**：第 3 章每条缺陷都必须有会失败的用例，先跑出红，再实现转绿；不许改测试迁就实现。
3. **单一实现**（AGENTS.md §8）：
   - 托盘图标解析只许**一处**实现。仓库有**两处**托盘（`gui/tray_systray.go`、`boot/hubapp/tray.go`）
     都直接吃 `github.com/energye/systray/icon` 的内嵌字节——同一判据两处即缺陷，必须并成一份。
   - 前端资源"找目录"只许**一处**实现：扩 `gui/assets_overlay.go` 既有链，**不新增第二套找资源逻辑**。
   - **不复用** `internal/startup.PluginRootChain`：见 §1.5「为什么像却不并」。
4. **删除顺序与编译门槛**：删 `energye/systray/icon` 的 import 必须与新实现同批完成，
   中间态不允许"两处图标来源并存但只有一处生效"。编译门槛 = `go build ./...` +
   `go build -tags "gui,desktop,production" ./...` + `go vet ./...` 全绿。
5. **备份与危险操作**：本变更**不触碰** `dist/`、`.seelex/`、`config/`；不执行
   `make clean/release`、`rebuild-gui`、`git clean/reset`。外置目录是**可选覆盖**，缺失只降级，
   因此不需要也不允许改动打包/清理链（避免把用户数据卷进 clean 范围）。
   本轮唯一删除动作是移除**本轮自己新建**的三份 `gui/icons` 包文件（经可恢复回收站）。
6. **commit 边界**：本次不 commit / 不 push（任务明令）。改动按"图标资源链"一个主题收口。
7. **迁移与告警义务**：外置目录是**新增可选面**，无持久化格式变更、无 JSON/wire 变更；
   因此没有迁移映射，但**必须**有降级告警（出声）与 release notes 口径（§5.6）。
8. **秘密与用户数据**：外置图标目录只读品牌/图标文件；**不得**把 `config/accounts.yaml` 等真实配置
   随图标资源外置或复制；不得把用户自定义图标写进会被 clean 覆盖的目录（本条不做写盘，只做读取覆盖）。

## 1 灵感 + 模型

### 1.1 外部灵感来源（抄哪一条）

| 来源 | 抄的那一条 | 本仓库怎么落地 |
|---|---|---|
| VS Code / Electron 的 `resources/` 目录 | 资源目录可被用户就地替换，程序不重新编译 | `<exe>/icons/tray.ico` 外置覆盖 |
| Electron / Chromium 的资源 fallback | 外置缺失不崩，回落打包内置并留一条日志 | `ResolveTray` 永不返回空字节 + `log.Printf("icon: …")` |
| 本仓库 `internal/startup.PluginRootChain` | 责任链写法：显式 > 环境变量 > `<exe>` > `<exe>/..` | `brandicons.RootChain` 采用同一**链形**（不复用实现，见 §1.5） |
| 本仓库 `bootseed.Resolve` 的"存在即读" | 链上第一份存在的就是答案，全缺才用内置 | 图标链 first-usable-wins，全缺回落内嵌 |

### 1.2 目标领域模型的愿景描述

图标分两类，**边界由平台事实决定，不由愿望决定**：

- **A 类（链接期，运行期不可换）**：exe 自身图标。Windows 只能经 `.rc`/`.syso` 在链接期注入。
  换法固定为：改 `gui/icons/seelex-logo.png` → 跑 `scripts/make-icon.sh` 重新生成 `.ico` 与三处 `.syso`。
  本变更**不动**这条链，只把它写进文档。
- **B 类（运行期，必须外置可替换）**：托盘图标（GUI 托盘 **与** hub 托盘）、前端品牌图与主题资源。
  目标是"放一个文件就换掉"，外置缺失/损坏时**显式降级到内置并出声**，绝不崩、绝不白屏。

B 类的解析归**一个**领域：**运行期品牌资源解析**。它有两个消费面（宿主托盘、前端资源根），
但"去哪里找、找不到怎么办"只有一份判据。

### 1.3 需要达到的效果（可验收）

1. 在 `<exe>/icons/tray.ico` 放一个文件，重启后托盘图标即变（GUI 托盘与 hub 托盘**都**变）。
2. `$SEELEX_ICON_DIR` 指向任意目录时优先于 `<exe>/icons`；显式宿主注入优先于环境变量。
3. 外置目录不存在 / 文件损坏 / 路径指向不存在 → 托盘照常起来（用内置图标），终端有一行说明。
4. 前端外置根里放 `assets/seelex-logo.png` 或 `themes/*` 即覆盖内嵌同名文件；外置只放一部分时，
   其余文件仍走内嵌（**不许因为外置只有一张图就整目录变空**）。
5. 仓库内**零**处引用 `github.com/energye/systray/icon`（两处托盘都脱离第三方内嵌数据）。

### 1.4 伪代码（判定/调用链的关键分支）

```text
# 托盘图标（internal/brandicons）
RootChain(explicit, env, exePath):
    out = []
    if explicit != "": out += explicit
    if env != "":      out += env
    if exePath != "":
        dir = dirname(exePath)
        out += dir/icons
        out += dir/../icons
    return out                       # 不去重：见 §1.5

ResolveTray(explicit):
    roots = Roots(explicit)          # 真实环境
    notes = []
    for root in roots:
        if !isDir(root):            # 显式/环境变量指定的根不可用 → 出声，继续
            if root 是 explicit 或 env: notes += "指定的图标根不可用: root"
            continue
        for name in [tray.ico, tray.png]:
            data = read(root/name)
            if data == nil: continue
            if !isIconBytes(data):   # ICO/PNG magic 校验
                notes += "图标文件损坏: root/name"; continue
            if len(notes) > 0: log("icon: " + notes)
            return Tray{data, "external:"+root/name, degraded=false}
    log("icon: " + (notes 或 "责任链上没有可用图标") + "；使用内置图标")
    return Tray{embeddedICO, "embedded", degraded=true, reason=...}   # 永不为空

# 前端资源（gui/assets_overlay.go，扩既有链，不新增链）
frontendResourceRoots():             # 既有链，原样保留
    env SEELEX_FRONTEND_DIR → <exe>/frontend/dist → <exe>/frontend
    → 逐级祖先 gui/frontend/dist → cwd 两处
locateFrontendVendor(): 第一个含 vendor/mermaid/mermaid.min.js 的根     # 行为不变
locateFrontendBrand():  第一个含 assets/ 或 themes/ 的根                # 新增消费面

overlay.Open/ReadFile/Stat(name):
    if name ∈ {vendor/*, assets/*, themes/*}:
        for ext in externals: if hit → return ext          # 外置优先
    return base                                          # 内置兜底（逐文件）
overlay.ReadDir(name):
    if name ∈ 覆盖目录: return union(externals…, base)     # 外置优先 + 内置补齐
    return base
```

### 1.5 采用的设计模式（每条注明解决什么问题）

| 模式 | 解决什么问题 |
|---|---|
| **责任链（Chain of Responsibility）** | 图标根与前端根都按"显式 > 环境变量 > `<exe>` > `<exe>/..`"找，链形统一、优先级可判读 |
| **兜底对象（Fallback / Null Object）** | `ResolveTray` 永不返回空字节：托盘起不来会把"关窗=隐藏"变成"关不掉也退不出" |
| **叠加文件系统（Overlay FS）** | 前端外置逐文件覆盖 + 逐文件回落，既能换图又不会因外置不全而白屏 |
| **单一实现（Single Source of Truth）** | 两处托盘共用 `internal/brandicons` 一份解析；前端资源只有一条找根链 |

**为什么像却不并（AGENTS.md §8.2 要求写清，防后人误并）**：

- `brandicons.RootChain` **不**复用 `startup.PluginRootChain` / `DedupRoots`。两条链语义不同：
  插件链的产物是"多根 first-wins + 逐根计数读数"，所以必须去重（否则读数出现两个 `=0`）；
  图标链的产物是"第一个可用文件"，链上重复项对结果无影响，**没有读数要计数**，因此不去重。
  更关键的是**结构上不能复用**：`internal/startup` 静态携带 `backend/engine/plugin`、`store/root`、
  `kernel/prompt/assets`，`gui` import 它会直接把 `TestGUIClosureIsContractOnly` 打红并把引擎实现拖进 GUI 产物。
- `brandicons.RootChain` **不**复用 `gui/assets_overlay.go` 的前端根链：两者探测物不同
  （`vendor/mermaid/mermaid.min.js` vs `tray.ico`），根目录不同（`frontend/` vs `icons/`），
  且前端链带"逐级祖先 + CWD"两个开发期 rung、图标链刻意**不查 CWD**
  （CWD 可能是用户项目目录，图标不是项目资源）。判据不同、语义不同 → 不并。

**为什么落在 `internal/brandicons`（实现期修订）**：

1. **不能放 `gui/icons`**：`infra/hub` 的闭包门禁（`hubForbiddenDeps`）禁止依赖任何 `gui/*` 包，
   台账为空（零容忍）；hub 托盘必须与 GUI 托盘共用同一份解析，所以包必须在 `gui/` 之外。
2. **不能放 `internal/startup`**：见上一条（gui 闭包）。
3. **为什么有一份 `seelex.ico` 副本**：`//go:embed` 不能跨目录引用 `gui/icons/seelex.ico`，
   而 A 类资产位置不能动（任务硬约束：改图标就是改 `gui/icons/seelex-logo.png`）。
   因此 `internal/brandicons/seelex.ico` 是**`scripts/make-icon.sh`（唯一生成入口）写出的生成副本**，
   并由 `TestEmbeddedFallbackIsTheRepositoryIcon` 钉成与 `gui/icons/seelex.ico` 逐字节相同。
   这是"生成物副本 + 字节同一性门禁"，不是第二份实现：判据只有一份（`brandicons`），漂移必红。

### 1.6 需要改动的文件（分层清单）

| 层 | 文件 | 动作 |
|---|---|---|
| 品牌资源包（新，零依赖叶子） | `internal/brandicons/brandicons.go` | 新增：`//go:embed seelex.ico` + 责任链 + 校验 + 兜底 + 出声 |
| 品牌资源包用例 | `internal/brandicons/brandicons_test.go` | 新增：链序 / 外置优先 / 缺失降级 / 损坏降级 / 兜底字节同一性 |
| 品牌资源包文档 | `internal/brandicons/README.md` | 新增（AGENTS.md §3 十项 + 索引） |
| 内置兜底副本 | `internal/brandicons/seelex.ico` | 新增：由 `scripts/make-icon.sh` 从 `gui/icons/seelex.ico` 复制 |
| 图标生成器 | `scripts/make-icon.sh` | 改：多写一份内置兜底副本（`.syso` 链与 A 类资产逐字不变） |
| GUI 托盘 | `gui/tray_systray.go` | 改：`SetIcon(brandicons.ResolveTray(root).Data)`，删第三方 icon import |
| GUI 宿主 | `gui/bridge.go` | 改：`Options.IconRoot`（显式 rung 的注入位） |
| GUI 启动 | `gui/run_wails.go` | 改：`newSystrayTray(menu, config.IconRoot)` |
| hub 托盘 | `boot/hubapp/tray.go` | 改：同一份 `brandicons.ResolveTray`，删第三方 icon import |
| 前端资源 | `gui/assets_overlay.go` | 改：抽出单一根链；新增品牌根消费面；覆盖范围扩到 `assets/`、`themes/`；目录列举改并集 |
| 前端资源用例 | `gui/assets_overlay_test.go` | 改：构造改多外置根；新增品牌覆盖 / 回落 / 并集用例 |
| 仓库级门禁 | `test/icon_resource_external_test.go` | 新增：B 类外置契约（两处托盘脱钩、文档口径） |
| 结构门禁 | `test/runtime_topology_baseline_test.go` | 改：`guiClosureAllowlist` 登记 `internal/brandicons`（零依赖叶子，理由见 §5.1） |
| 文档 | `README.md`、`gui/README.md`、`scripts/README.md` | 改：新增/同步"怎么换图标"与 A/B 分界 |

**刻意不改**：`gui/icons/icon.rc`、`gui/icons/seelex.ico`、`gui/icons/seelex-logo.png`、
`infra/**/rsrc_windows_amd64.syso`、`test/icon_resource_test.go`、`build-linux-gui.sh`、
`scripts/build-dev.sh`、`kernel/prompt/assets`、`internal/bootseed`
（A 类链与打包链保持逐字不变）。

## 2 调研依据与架构

### 2.1 外部条款摘要（已核）

1. **Windows exe 图标只能链接期注入**：资源经 `.rc` → `windres` → `.syso`，Go 在 `windows/amd64`
   构建时按**包目录**自动链接。运行期无法替换 exe 自身图标（快捷方式/任务栏/资源管理器取它）。
   → A 类只做文档化，不做外置。
2. **`energye/systray` 的图标入口是字节**：`SetIcon(iconBytes []byte)`，注释明确
   "iconBytes should be the content of .ico for windows and .ico/.jpg/.png for other platforms"；
   Windows 实现把字节写临时文件后 `setIcon`。→ 外置文件与内嵌字节走同一入口，可替换。
3. **该库自带的 `icon.Data` 是第三方内嵌常量**，运行期不可替换 → 必须脱离（两处）。
4. **GUI 宪法**（`docs/gui/FRONTEND-CONSTITUTION.md`）：加载/降级必须暴露可读状态，
   不得静默空白；`A12` 要求"读取未知结构数据"用状态文字而非伪造骨架。
   本变更不改任何视觉/动效，只保证"外置缺失 → 内置兜底"，不新增加载态。

### 2.2 包级架构图

```mermaid
flowchart TB
    subgraph Assets["品牌资产（唯一事实源，位置不动）"]
        PNG["gui/icons/seelex-logo.png<br/>品牌源图（人工改这里）"]
        ICO["gui/icons/seelex.ico<br/>make-icon.sh 生成，入库"]
        RC["gui/icons/icon.rc"]
        COPY["internal/brandicons/seelex.ico<br/>同一份 .ico 的生成副本"]
    end

    subgraph AClass["A 类：链接期（不可运行期替换）"]
        SYSO["infra/tui · infra/legacy-launcher<br/>infra/startup-launcher 的 .syso"]
    end

    subgraph BClass["B 类：运行期（外置可替换）"]
        PKG["internal/brandicons（零依赖叶子）<br/>embed 副本 + 责任链 + 校验 + 兜底 + 出声"]
        EXT["外置根（可选）<br/>explicit / $SEELEX_ICON_DIR<br/>&lt;exe&gt;/icons /&lt;exe&gt;/../icons"]
        OVER["gui/assets_overlay.go<br/>前端根链 + Overlay FS"]
        FEXT["外置前端根（可选）<br/>$SEELEX_FRONTEND_DIR /&lt;exe&gt;/frontend…"]
    end

    subgraph Consumers["消费面（两处托盘 + 一处前端）"]
        GUITRAY["gui/tray_systray.go<br/>GUI 自带托盘"]
        HUBTRAY["boot/hubapp/tray.go<br/>hub 常驻托盘（split 形态）"]
        FRONT["gui/run_wails.go → AssetServer"]
    end

    PNG -->|scripts/make-icon.sh| ICO
    ICO -->|windres| SYSO
    ICO -->|同一脚本复制| COPY
    COPY -->|go:embed| PKG
    EXT -->|tray.ico / tray.png 优先| PKG
    PKG --> GUITRAY
    PKG --> HUBTRAY
    FEXT --> OVER
    OVER --> FRONT
```

### 2.3 数据流 / 时序图（跨包边界与判定发生点）

```mermaid
sequenceDiagram
    autonumber
    participant Host as 宿主进程（GUI 或 hub）
    participant Icons as internal/brandicons
    participant FS as 文件系统
    participant Sys as energye/systray

    Host->>Icons: ResolveTray(explicit)
    Icons->>Icons: RootChain(explicit, $SEELEX_ICON_DIR, os.Executable())
    loop 链上每个根
        Icons->>FS: stat / read tray.ico, tray.png
        alt 文件存在且 magic 合法
            Icons-->>Host: Tray{Data=外置字节, Degraded=false}
        else 缺失或损坏
            Icons->>Icons: 记一条 note（显式/环境变量根不可用要出声）
        end
    end
    alt 链上全不可用
        Icons->>Icons: log.Printf("icon: …使用内置图标")
        Icons-->>Host: Tray{Data=内嵌副本, Degraded=true}
    end
    Host->>Sys: SetIcon(Data)
    note over Host,Sys: 任何分支都不会让托盘起不来
```

```mermaid
flowchart LR
    subgraph Frontend["前端资源解析（单一链）"]
        R["frontendResourceRoots()"]
        V["locateFrontendVendor()<br/>探针 vendor/mermaid/mermaid.min.js"]
        B["locateFrontendBrand()<br/>探针 assets/ 或 themes/ 目录"]
        O["frontendOverlayFS<br/>base=内嵌 + externals=[]"]
    end
    R --> V --> O
    R --> B --> O
    O -->|vendor/assets/themes: 外置优先| HIT["命中外置"]
    O -->|逐文件回落| BASE["内嵌 frontend/dist"]
    O -->|ReadDir: 外置优先 + 内嵌补齐| UNION["并集列举"]
```

## 3 现状与缺陷

### 3.1 现状结构（变更前）

- `gui/icons/`：`icon.rc`（`1 ICON "seelex.ico"`）、`seelex-logo.png`（品牌源图）、
  `seelex.ico`（16/24/32/48/64/128/256 多档，入库）。目录内**没有 Go 文件**，不是包。
- `scripts/make-icon.sh`：源图 → `.ico` + `gui/frontend/dist/assets/seelex-logo.png`，
  再 `windres` 出三处 `.syso`（`infra/tui`、`infra/legacy-launcher`、`infra/startup-launcher`）；
  缺 Pillow/windres 时降级跳过。
- `gui/assets.go:11`：`//go:embed frontend/dist/*.js … frontend/dist/assets frontend/dist/themes …`
  —— 前端品牌图与主题**编译进二进制**。
- `gui/assets_overlay.go`：`frontendAssets()` = 内嵌 base + 可选外部 vendor；
  `locateFrontendVendor()` 已是一条链（`$SEELEX_FRONTEND_DIR` → `<exe>/frontend/dist` →
  `<exe>/frontend` → 逐级祖先 `gui/frontend/dist` → CWD 两处），探针是
  `vendor/mermaid/mermaid.min.js`；`frontendOverlayFS` 只对 `vendor/` 走外置。
- `gui/tray_systray.go:10,75` 与 `boot/hubapp/tray.go:13,77`：两处都
  `systray.SetIcon(icon.Data)`，`icon` 来自 `github.com/energye/systray/icon`。
- `test/icon_resource_test.go`：只钉 A 类（`.rc` → `.ico` → `.syso` 内容包含关系）。
- 文档：`README.md` **没有**任何图标段落（grep `图标|icon.rc|seelex.ico|seelex-logo|syso|windres`
  零命中）；`scripts/README.md:42-44,62` 有品牌图与 `make-icon.sh` 说明；
  `gui/README.md` 只讲前端两层布局。

### 3.2 编号缺陷表

| 编号 | 现象 | 根因（`文件:行`） | 能证明它的红测 |
|---|---|---|---|
| **D1** | GUI 托盘图标运行期不可替换 | `gui/tray_systray.go:10`（import 第三方 icon）、`:75`（`SetIcon(icon.Data)`） | `internal/brandicons/brandicons_test.go::TestTrayIconPrefersExternalRoot` |
| **D2** | **第二处**托盘同一判据（任务书的"已核实现状"漏了它）：split 形态下用户真正看到的常驻托盘由 hub 持有，同样吃第三方内嵌字节 | `boot/hubapp/tray.go:13,77` | `test/icon_resource_external_test.go::TestNoThirdPartyEmbeddedTrayIcon` |
| **D3** | 前端品牌图/主题只能改源码重编译 | `gui/assets.go:11`（`assets`/`themes` 全量 embed）+ `gui/assets_overlay.go:22-27`（只在外置 vendor 命中时才建 overlay） | `gui/assets_overlay_test.go::TestFrontendOverlayPrefersExternalBrandAssets` |
| **D4** | 外置前端根只认 `vendor/`，只放品牌图的外置根**根本不会被发现**；且目录列举是"外置独占"，外置只有一张图时会把内嵌同目录文件整体隐藏（白屏风险） | `gui/assets_overlay.go:36-63`（`isVendorAsset`）、`:83-87`（`ReadDir` 外置独占） | `gui/assets_overlay_test.go::TestFrontendOverlayFallsBackToEmbeddedBrand`、`::TestFrontendOverlayDirListingUnionsExternalAndEmbedded` |
| **D5** | 外置缺失/损坏/路径指向不存在时**没有**降级口径也没有出声 | `gui/tray_systray.go:75`（无校验、无兜底、无日志） | `internal/brandicons/brandicons_test.go::TestTrayIconFallsBackWhenRootMissing`、`::TestTrayIconRejectsCorruptFile`、`::TestTrayIconChainOrder` |
| **D6** | 没人知道"怎么换图标"，也没人知道 A 类不可运行期替换 | `README.md`（无图标段落）；`scripts/README.md:42-44,62`（只说品牌图是事实源，没说换法与 A/B 分界） | `test/icon_resource_external_test.go::TestIconReplacementIsDocumented` |

缺陷与用例对应关系：D1/D5 由 `internal/brandicons` 包用例钉（纯函数 + 临时目录，不依赖窗口/托盘）；
D2/D6 由仓库级门禁钉（源码与文档事实）；D3/D4 由 `gui` 包用例钉（`fstest.MapFS`，不需要真实发行树）。

## 4 里程碑与测试

### 4.1 里程碑（每步带验收门，不通过不进下一步）

| 里程碑 | 内容 | 验收门 |
|---|---|---|
| **M1 红测** | 先写 `internal/brandicons` 用例、`gui/assets_overlay_test.go` 新用例、`test/icon_resource_external_test.go` | 红：三条命令必须失败（编译失败或断言失败），并保留原文 |
| **M2 品牌资源包** | `internal/brandicons`：`//go:embed seelex.ico`、`RootChain`/`Roots`、`Tray`/`ResolveTray`、magic 校验、内置兜底、`log` 出声 | `go test ./internal/brandicons/ -count=1 -v` 全绿；`gofmt -l` 空 |
| **M3 两处托盘接线** | `gui/tray_systray.go` + `boot/hubapp/tray.go` 改用 `brandicons.ResolveTray`；`gui/bridge.go` 增 `Options.IconRoot`；`run_wails.go` 传参；`guiClosureAllowlist` 登记 `internal/brandicons` | `go build ./...`、`go build -tags "gui,desktop,production" ./...`、`go vet ./...` 全绿；`TestNoThirdPartyEmbeddedTrayIcon` 转绿；**`TestHubHasNoFrontendOrEngineDependencies` 与 `TestRuntimeTopologyBaseline` 必须保持绿**（落点不能进 `gui/*`） |
| **M4 前端覆盖口径** | `gui/assets_overlay.go`：抽 `frontendResourceRoots()` 单一链、新增 `locateFrontendBrand()`、覆盖范围扩 `assets/`+`themes/`、`ReadDir` 改并集 | `go test -tags gui ./gui/ -run 'Frontend' -count=1 -v` 全绿（含既有两条不红） |
| **M5 文档与索引** | `README.md` 新增图标章节、`gui/README.md`、`scripts/README.md`、`internal/brandicons/README.md`；手工同步 `gui/README.md` 索引（生成器不托管 `gui` 树） | `TestIconReplacementIsDocumented` 转绿；`python scripts/check_readme_refs.py` 不新增红 |

### 4.2 新增测试设置

| 用例 | 层 | 设置 | 断言 |
|---|---|---|---|
| `TestTrayIconChainOrder` | 包 | 纯函数 `RootChain(explicit, env, exePath)` | 顺序 = 显式 > 环境变量 > `<exe>/icons` > `<exe>/../icons`；空项不产生空根 |
| `TestTrayIconPrefersExternalRoot` | 包 | `t.TempDir()` 放合法 `tray.ico` | 返回外置字节、`Degraded=false`、`Source` 指向该文件 |
| `TestTrayIconPrefersExplicitOverEnv` | 包 | 显式根与环境变量根各放不同文件 | 显式胜出 |
| `TestTrayIconFallsBackToPNGInSameRoot` | 包 | 只放 `tray.png` | 命中 png |
| `TestTrayIconFallsBackWhenRootMissing` | 包 | 环境变量指向不存在目录 | 返回内嵌字节、`Degraded=true`、**日志里有点名该目录的一行** |
| `TestTrayIconRejectsCorruptFile` | 包 | `tray.ico` 写 3 字节垃圾 | 不返回垃圾字节；回落内嵌 + 出声点名该文件 |
| `TestTrayIconNeverEmpty` | 包 | 链为空 / 根是文件不是目录 | `len(Data) > 0` 且 magic 合法 |
| `TestEmbeddedFallbackIsTheRepositoryIcon` | 包 | 读 `../../gui/icons/seelex.ico` | 与内嵌兜底**逐字节相同**（副本漂移必红） |
| `TestFrontendOverlayPrefersExternalBrandAssets` | 包（`gui` 标签） | `fstest.MapFS` 外置含 `assets/seelex-logo.png`、`themes/x.css` | 外置字节胜出 |
| `TestFrontendOverlayFallsBackToEmbeddedBrand` | 包 | 外置只有 `assets/`，缺 `themes/x.css` | 缺的走内嵌，不报错 |
| `TestFrontendOverlayDirListingUnionsExternalAndEmbedded` | 包 | 外置 `assets/a.png`，内嵌 `assets/a.png`+`assets/b.png` | 列举含 `a`（外置）与 `b`（内嵌），不重复 |
| `TestLocateFrontendBrandHonorsExplicitRoot` | 包 | `$SEELEX_FRONTEND_DIR` 指向只有 `assets/` 的目录 | 命中该根 |
| `TestNoThirdPartyEmbeddedTrayIcon` | 仓库级 | 扫 `gui/tray_systray.go`、`boot/hubapp/tray.go` | 两文件都不含 `energye/systray/icon`，且都调 `brandicons.ResolveTray` |
| `TestIconReplacementIsDocumented` | 仓库级 | 读三份 README | 都写明 A 类换法与 B 类外置目录/环境变量 |

### 4.3 旧测试翻新清单（逐个文件：删 / 改写 / 保留）

| 文件 | 处置 | 理由 |
|---|---|---|
| `test/icon_resource_test.go` | **保留（逐字不动）** | 它钉的是 A 类链（`.rc` → `.ico` → `.syso`），本变更不动 A 类 |
| `gui/assets_overlay_test.go::TestFrontendOverlayPrefersExternalVendor` | **改写构造**（`external fs.FS` → `externals []fs.FS`），**断言保留** | 覆盖层从"一个外置根"变成"多个外置根"；判据（外置 vendor 胜出）不变 |
| `gui/assets_overlay_test.go::TestLocateFrontendVendorHonorsPackagedLayout` | **保留（逐字不动）** | `locateFrontendVendor` 行为与探针不变（只是改成消费共享链） |
| `gui/tray_test.go` | **保留（逐字不动）** | 它钉关窗/退出语义，与图标字节无关 |
| `gui/startup_warning_test.go` | **保留（逐字不动）** | 启动告警不得用阻塞模态框的口径不变；本变更的"出声"走终端一行，不弹框 |
| `test/runtime_topology_baseline_test.go` | **改写一行**（允许集 +`internal/brandicons`） | 新增零依赖叶子包必须登记，否则 `TestGUIClosureIsContractOnly` 红；理由写在注释与本文 §5.1 |

## 5 验证与保障

### 5.1 lint 与结构门禁清单

```text
gofmt -l gui boot internal test e2e        # 收窄到源码树（.tmp/go 构建缓存不参与）
go build ./...
go build -tags "gui,desktop,production" ./...
go vet ./...
go test ./internal/brandicons/ ./test/ -run 'Icon|icon' -count=1 -v
go test -tags gui ./gui/ -run 'Frontend|Tray' -count=1 -v
go test ./test/ -run 'Closure|Topology|Frontend|GUI|Tui|Supervisor' -count=1
go test ./e2e/ -run 'TestFileNames|TestSessiond' -count=1
python scripts/check_readme_refs.py
```

**`guiClosureAllowlist` 扩表说明（该门禁注释要求"扩表必须先修订方案并说明理由"）**：
新增唯一一项 `github.com/RedHuang-0622/seelex/internal/brandicons`。理由：

1. 它是**零依赖叶子**（只 import 标准库），不引入任何 owner/engine 实现，闭包体积与 M4 瘦身目标不冲突；
2. 它**不能**放在 `gui/icons`：`infra/hub` 禁依赖任何 `gui/*`（`hubForbiddenDeps` + 零容忍台账），
   而 hub 托盘必须与 GUI 托盘共用同一份解析；
3. 删除条件：若将来 hub 侧不再需要托盘图标、或品牌资产改由独立中性包持有，则把该包迁走并同步删除
   本条目与两处 import。

**已知既有红（不是本变更引入，未修）**：`TestGUIClosureIsContractOnly` 当前报 18 个允许集之外的包
（`backend` ×5、`kernel` ×5、`middle` ×1、`store` ×7），全部与图标无关，且 `internal/brandicons`
已登记在允许集内、不在违禁清单里。修它属于 `docs/2026-11-10-gui-slimming/plan.md` 的收口范围。

### 5.2 性能

图标解析**不在热路径**：`ResolveTray` 每个进程只调一次（托盘 `onReady`），前端根解析只在
`frontendAssets()` 建 AssetServer 时一次。目标值：链长 ≤ 4，每次最多 2 次 `stat` + 1 次读，
单次解析 < 5 ms（本地盘）；不做缓存（无重复调用），不引入 goroutine。

### 5.3 锁竞争

`ResolveTray` 与 `frontendAssets` 都是**无共享可变状态**的纯读取路径，不新增锁。
Overlay FS 的 `ReadDir` 只读本地 `fs.FS`，不持锁。

### 5.4 数据竞争

`-race` 范围：`go test -race ./internal/brandicons/ ./gui/ -count=1`（Windows 本机 `CGO_ENABLED=0` 时
**不得**声称 race 已执行，只报未跑）。竞态面：`ResolveTray` 返回的 `Data` 是只读切片，
`systray.SetIcon` 在托盘 goroutine 内消费，不与其它 goroutine 共享写。

### 5.5 上游接入口（证明新能力被链路真正消费）

| 新能力 | 谁消费 | 哪条用例证明消费发生 |
|---|---|---|
| `brandicons.ResolveTray` | `gui/tray_systray.go::onReady`、`boot/hubapp/tray.go::onReady` | `TestNoThirdPartyEmbeddedTrayIcon`（两处都调用它）+ 包级 `TestTrayIconPrefersExternalRoot` |
| `brandicons.RootChain` 显式 rung | `gui.Options.IconRoot` → `newSystrayTray` | `TestTrayIconChainOrder`；`run_wails.go` 传参由源码断言钉住 |
| `locateFrontendBrand` | `frontendAssets()` 构造 overlay | `TestFrontendOverlayPrefersExternalBrandAssets` |
| Overlay `assets/`+`themes/` 覆盖 | Wails `AssetServer` | `TestFrontendOverlayFallsBackToEmbeddedBrand`、`::TestFrontendOverlayDirListingUnionsExternalAndEmbedded` |

### 5.6 反孤立门禁

- 新词表项必须有消费者：`tray.ico` / `tray.png` / `$SEELEX_ICON_DIR` / `internal/brandicons`
  ——分别由包级用例、两处托盘、README 文档与仓库级门禁消费（§5.5）。
- 被删符号必须零引用：`github.com/energye/systray/icon` 的 import 由
  `TestNoThirdPartyEmbeddedTrayIcon` 钉成"零引用"。
- 副本不漂移：`internal/brandicons/seelex.ico` 与 `gui/icons/seelex.ico` 的字节同一性由
  `TestEmbeddedFallbackIsTheRepositoryIcon` 钉住。
- 兼容与告警：无 wire / 持久化 / JSON 变更 → 无迁移映射。旧行为完全保留（无外置目录时与今天
  视觉一致，只是托盘图标从第三方通用图标换成品牌图标）。release notes 口径：
  "托盘图标与前端品牌图/主题支持外置覆盖；未放置外置文件时使用内置品牌图标。"
- 出声口径：全部走 `log.Printf` 终端一行，**不弹原生模态框**（与
  `gui/startup_warning_test.go` 的"启动告警不阻塞"口径一致）。

## 6 红测复跑

| 缺陷 | 红测 | 期望（红） | 转绿判据 | 未转绿时的归属 |
|---|---|---|---|---|
| D1 | `TestTrayIconPrefersExternalRoot` | 编译失败：`undefined: ResolveTray`（包不存在） | 返回外置字节 | `internal/brandicons` 未实现或链序错 |
| D2 | `TestNoThirdPartyEmbeddedTrayIcon` | 断言失败：两文件仍含 `energye/systray/icon` | 两文件零引用且都调 `brandicons.ResolveTray` | 漏改 `boot/hubapp/tray.go`（最易漏，任务书现状核查就漏了它） |
| D3 | `TestFrontendOverlayPrefersExternalBrandAssets` | 编译失败（`externals` 字段不存在）或断言失败 | 外置 `assets/`、`themes/` 胜出 | `frontendOverlayFS` 覆盖范围未扩 |
| D4 | `TestFrontendOverlayFallsBackToEmbeddedBrand`、`TestFrontendOverlayDirListingUnionsExternalAndEmbedded` | 断言失败：外置独占列举 / 缺文件不回落 | 逐文件回落 + 并集列举 | overlay 语义仍按 vendor 独占 |
| D5 | `TestTrayIconFallsBackWhenRootMissing`、`TestTrayIconRejectsCorruptFile`、`TestTrayIconChainOrder` | 编译失败或断言失败 | 降级 + 出声 + 链序正确 | 缺 magic 校验 / 缺日志 / 链序错 |
| D6 | `TestIconReplacementIsDocumented` | 断言失败：README 无图标换法 | 三份文档都写明 A/B 分界与换法 | 文档漏改 |

复跑命令：

```text
go test ./internal/brandicons/ ./test/ -run 'Icon|icon' -count=1 -v
go test -tags gui ./gui/ -run 'Frontend' -count=1 -v
```

判定标准是"**行为变正确**"而不是"断言被放宽"：转绿后必须复核断言仍指向外置优先、
缺失降级、出声与链序这四件事；任何为了让用例变绿而删断言/放宽判据的改动都算未完成。
