# UI/UX 重塑 · 交付记录

> 日期：2026-10-30　性质：一次性工作包（实现记录 + 验收证据）
> 上游：[`../../docs/gui/FRONTEND-CONSTITUTION.md`](../../gui/FRONTEND-CONSTITUTION.md)、[`analysis.md`](analysis.md)
> 结论先行：**改造落在三处真实存在的界面上**（Timeline / Team / Activity），零后端改动，
> 前端全量用例 1029 通过；任务书里描述的"项目工作区 + 五个页签"在本仓库不存在，未伪造。

---

## 1. 修改文件清单

| 文件 | 类型 | 改动 |
|---|---|---|
| `gui/frontend/dist/identicon.js` | **新增** | 稳定身份几何头像（252 行）：SHA-256 + 5×5 对称网格 + 5 形状 + 校验 + 有界缓存 |
| `gui/frontend/dist/identicon.test.mjs` | **新增** | 15 条算法不变量（181 行），含与 `node:crypto` 的逐字节交叉校验 |
| `gui/frontend/dist/team-board-view.js` | 改 | 任务条 / 成员行 / 动态时间线重写 + `TEAM_BOARD_CSS` 重写（+489/−224 行区间） |
| `gui/frontend/dist/team-board-view.test.mjs` | 改 | 同步 7 处旧断言、重写 (f) 色板用例、新增 8 条不变量（+218 行） |
| `gui/frontend/dist/styles.css` | 改 | 新增身份色族 `--role-0..5`（浅色 `:root` 6 行 + 深色基座 6 行，附注 7 行） |
| `gui/frontend/dist/team-board-preview.html` | 改 | 静态预览跟随：图例改读 `--role-*`，删掉两条已退场的读法（回绕斜纹 / 里程碑淡色） |
| `gui/frontend/README.md` | 改 | 文件索引：`team-board-view.js` 一行改述 + 新增 `identicon.js` 一行 |
| `docs/gui/CHANGELOG.md` | 改 | 2026-10-30 `### Changed`：本次重塑的六条与边界 |
| `docs/2026-10-30-ui-revamp/{analysis.md,design-tokens.md,delivery.md}` | 新增 | 分析 / token 规范 / 本记录 |
| `docs/2026-10-30-ui-revamp/evidence/*.png` | 新增 | 改造前后 × 明暗四张截图（headless 生成，无窗口） |

**未触碰**：`application/`、`backend/`、`store/`、`contract/`、`middle/`、`kernel/`、
左栏导航、对话区、轨迹、文件预览、定时任务、设置、插件页、`app.js` 的渲染逻辑
（`app.js` 一行未改：新增入口全部复用它已有的 `data-*` 钩子）。

> 注：`plugins/default/README.md` 与 `plugins/default/cli-anything-wps/` 在本次开工前
> 就已是未提交状态，与本工作无关，未触碰。

---

## 2. 主要组件改造说明

### 2.1 任务条（Timeline）

| 维度 | 改造前 | 改造后 |
|---|---|---|
| DOM | `-bar-fill`（`inset:0`）+ `-bar-label` | `-bar-progress`（`width: calc(var(--progress)*100%)`）+ `-bar-content > -bar-state + -bar-percent` |
| 进度 | 无（`-bar-fill` 恒满宽） | 独立覆盖层，宽度只由 `itemProgress()` 的真实分数给值 |
| 不透明 | 底层有 1 层 `opacity: .1` | `opacity: 1`（显式），全条子树无 `<1` 的 opacity |
| 形状 | 1px 状态描边 + 3px 归属左沿，底色 14% 混色 | 同上 + `--bar-edge` 压暗（状态色 82% + 文字色 18%，实测 ≥4.2:1） |
| 文字 | 9.5px/700 | `--text-xs`（11px），对比度 light 9.3–13.6 / dark 4.8–10.0 |
| 归属色 | 22 个自造 hex（浅深各一套） | `--role-0..5`（token 层唯一供源） |
| 悬停 | 无 | `title` 全文 + `-plot:hover` 描边增强（不缩放） |

`itemProgress` 的判据（唯一一处）：

```js
done → {kind:"exact", value:1}      // 终态事实
pending/"" → {kind:"exact", value:0} // 未开工事实
running/review/failed → {kind:"none"} // 无进度事实 → 不填、不写百分数
```

### 2.2 团队成员（Team）

- 一位一张卡（`1px 描边 + 8px 圆角 + 9px 内边距`，实测行高 69–73px）→ **紧凑行**（40–41px，
  行间一条发丝分隔，无卡片壳）。
- 头像：通用 `person` 图标（5 位成员**全站同一张**）→ 身份几何图（实测 5 位 5 张不同图案）。
- 类型：新增 `memberKindOf(role)`，判据只有契约常量 `role === "user"`；Agent / Human
  **同一套行**，标题行报 `Agent n · Human m`，不拆两套组件体系。
- 权责 / 工作区：彩色 chip → 等宽次级文字 + 图标。
- 入口保留：`data-team-member-open`（详情页）、`data-team-role-open` +
  `data-team-role-session` + `data-team-item`（当前会话），一个没少。

### 2.3 动态（Activity）

- 每行一枚彩色 `.chip`（4/4 行，且只有 `milestone` 有色）→ **时间线**：竖轨 + 事件图标
  （12 个权威 kind 各自的图标）+「谁 · 动作 · 对象」一行 +「时间 · detail」一行。
- 对象可点：`work_item` → 工作项详情页，`milestone` → 里程碑详情页（复用既有
  `data-team-page-open` + 详情页栈）。实测 4 条里 3 条有可点对象，`plan` 无对象则不造假链接。
- 异常类（`fail` / `retire`）才用强调色；普通事件零彩色背景。
- `AUDIT_LIMIT` 4 → 6：时间线一行更矮，同样的竖向空间能多放两条。

---

## 3. Design Tokens 说明

看`design-tokens.md`。要点：

1. **不新建一套体系**：沿用 `styles.css` 既有的两轴换肤（深浅 `[data-theme]` × 皮肤 `themes/*.css`）。
2. **新增一族**：`--role-0..5`，语义是"这是谁"（身份通道），与"好不好"（`--status-*`）
   严格分开；浅色 `:root` 与 `:root[data-theme="dark"]` 各定义一次，看板不再写第二套 hex。
3. **看板 CSS 的成绩单**：

| 指标 | 改造前 | 改造后 |
|---|---:|---:|
| 自造 hex | 22 | **0** |
| 裸像素 `font-size` | 27 | **0** |
| `!important` | 0 | 0 |
| `opacity` 声明 | 1（`.1`） | 2（都是 `1`） |
| 裸像素 `border-radius` | 23 | 13（全在详情页 / chip，见 §8 遗留） |

---

## 4. 甘特图透明度问题的修复说明

### 4.1 先纠正一处事实

任务书推测的"`opacity: 0.5` 表示未开始 / `0.6` 表示等待 / 用透明度区分 Agent 与 Human"
**在本组件里并不存在**。实测（headless Chrome，`getComputedStyle` 逐级求积）：

```
任务条 opacity 链：.team-gantt-bar 1 × -item-plot 1 × -item-row 1 × -group 1 × … × html 1 = 1.0
```

全链路恒为 1 —— 没有任何祖先用透明度压暗任务条。真实病根是另外两件事：

1. **条体本身与纸面几乎同色**：底色 = `color-mix(状态色 14%, panel-solid)`，
   实测对比度 **light 1.08–1.16 : 1 / dark 1.31–1.40 : 1** —— 形状几乎看不见；
2. **`.team-gantt-bar-fill` 是纯装饰**：`inset: 0`（恒满宽，与状态/进度无关）+ `opacity: .1`，
   它既不是进度（宽度恒定），也不承载状态（状态由 `--row-line` 单独给），
   只是把条再洗淡一层 —— 这正是"用透明度制造层次"的典型，且是**唯一**的 opacity 来源。

### 4.2 修法

| 项 | 做法 | 理由 |
|---|---|---|
| 删除装饰层 | 移除 `.team-gantt-bar-fill` 与 `opacity: .1` | 无信息的透明层一律不留 |
| 状态语义 | 1px 描边 = `--row-line`（唯一映射，五态各一条）；`pending` 另加虚线 | 颜色 + 线型表达状态 |
| 形状对比 | `--bar-edge = 状态色 82% + 文字色 18%` | 单用状态色时 `done`(#1f9c63) 在暖白纸上只有 2.9:1；压暗后 light **4.2:1** / dark **8.5:1** |
| 进度表达 | 独立层 `.team-gantt-bar-progress`，`width: calc(var(--progress)*100%)`，`--progress` 只来自 `itemProgress` | 进度是"宽度"这件事，不是"透明度"这件事 |
| 文字层 | `.team-gantt-bar-content { z-index: 1 }`，11px，压在进度层之上 | 填充永不影响文字；两档填充下文字都 ≥4.8:1 |
| 层级 | 底（12% 混色）↔ 填充（45% 混色）= **1.5–2.0:1** 的台阶 | 读得出"填了多少"，又不抢文字 |

### 4.3 验收读数（同一夹具、同一尺寸、同一探针）

| 指标 | light 760px | dark 760px |
|---|---|---|
| 条上 `opacity<1` 的元素数 | **0**（改造前链路含 1 个 `.1`） | **0** |
| 文字 vs 表面 | 9.28 – 13.63 : 1 | 4.77 – 9.99 : 1 |
| 描边 vs 纸面 | **4.2 : 1** | **8.5 : 1** |
| 进度层宽度（done / pending / 无分数） | 126px / 0px / 层不存在 | 同左 |
| 条高 | 24px（五态一致） | 24px |
| 字号 | 11px | 11px |

如实说明两处**没有**做到任务书字面要求的地方：

- **条体底色 vs 纸面仍只有 1.02–1.09 : 1**。低饱和状态色在暖白纸上做不出 ≥3:1 的浅底
  （`#1f9c63` 满饱和也只有 2.9:1）。取舍：**形状由描边承载（≥4.2:1），文本对比度优先**
  （9.3–13.6:1），而不是把任务条染成满饱和色块——那正是任务书禁止的"颜色滥用"。
- **工作项进度不是 68% 这类分数**。DTO 没有 progress 字段，只有 done/pending 两个端点
  是事实；`running` 的"做到几成"不存在，因此**不填**。真实分数照实在里程碑
  `done/total · %` 与成员 `done/owned · %` 上显示。

---

## 5. Identicon 算法说明

```
seed   = SHA256("<namespace>:<entityID>")        // namespace ∈ agent | user | project | runtime
digest = 32 字节
  · bit  0..14 → 5×5 网格左半（3 列 × 5 行），右半镜像 ⇒ 中心对称
  · byte 16    → 形状（square / circle / diamond / triangle / roundrect）
  · byte 17    → 旋转 0..3（只对 triangle 生效，其余形状 90° 自重合）
  · byte 18    → 主色槽 var(--role-N)
  · byte 19    → 底片色槽 var(--role-M)，以 fill-opacity .14 作淡底
```

- **同步实现**：SHA-256 用约 60 行纯 JS（渲染件是 `innerHTML` 同步拼装，`crypto.subtle`
  是 Promise，为一个头像引入异步边界不划算）；正确性由 `node:crypto` 逐字节交叉校验
  （含 55/56/63/64/65/119/120 字节的补位边界与 CJK/emoji 多字节输入）。
- **稳定**：只用 `namespace + entityID`，不吃随机数、不吃会话号、不吃列表次序。
  `roleSlotOf()` 因此从"首次进入渲染的登记序"改为哈希（同一 role 跨刷新、跨增减成员不变色）。
- **可区分**：200 个 ID 实测唯一率 ≥95%，6 个色槽全部用到，5 种形状都有分布。
- **深浅主题**：颜色写成 `style="fill: var(--role-N, #回退色)"` —— 内联样式的 `var()`
  跟随 `<html data-theme>`，所以深色不需要第二套色值；`#回退色` 保证脱离 app shell
  （静态预览、导出）仍能渲染。
- **退化保护**（确定性）：启用格 <4 时按 digest 位补中心列（仍不足则点亮正中心）；
  >21 时清四角 —— 不会出现空白图或实心方块。
- **安全**：namespace / entityID 校验（非空、≤200 字符、拒绝控制字符）；`aria-label`
  与 `data-identicon` 全部过 `escapeHtml`；测试用 `evil"><script>…` 验证不逃逸。
- **缓存**：`(namespace:id:size:label)` → SVG 字符串，上限 400 条 FIFO，
  `clearIdenticonCache()` 供测试清空。
- **尺寸**：24 / 28 / 32 / 40 四档只改 `width`/`height`，`viewBox` 固定 `0 0 5 5`，
  图案与坐标逐字节不变（有用例钉住）。

模块位置说明：任务书建议 `internal/identicon/{generator,palette,geometry,svg}.go`，
但头像的**消费面在浏览器渲染件里**（纯字符串拼装）。若放 Go 侧就要为每个头像加一次
RPC 或预生成全部成员的 SVG，且前端仍要处理缓存与尺寸 —— 因此按"实际目录以现有工程结构
为准"落在 `gui/frontend/dist/identicon.js`，仍是独立模块 + 独立用例。

---

## 6. 新增和修改的测试

| 文件 | 变化 |
|---|---|
| `dist/identicon.test.mjs` | **新增 15 条**：SHA-256 与 `node:crypto` 一致（18 组输入）、seed 形状、连渲 20 次一致、清缓存一致、调用顺序无关、四命名空间隔离、200 ID 唯一率、中心对称、退化保护、词表内取值、SVG 结构、尺寸只改宽高、输入校验、转义、装饰态、缓存 |
| `dist/team-board-view.test.mjs` | **新增 9 条**：任务条恒不透明（opacity 声明只有两条 `1`）、`itemProgress` 判据、进度层与文字层分离、悬停全文、成员行结构（无卡片壳 + 身份图）、头像稳定与唯一、成员类型判据（Agent/Human 同一列表）、动态时间线（零 chip + 可点对象 + 未知 kind 不猜）、未指派任务条的左沿是中性色<br>**改 7 处旧断言**：`team-member-card` → `team-roster-row`、"当前会话" → "会话"、审计条数 4 → 6、`[data-theme="dark"]` 私有色板断言 → "一个 hex 都不许有"、`9.5px` 字号断言 → "不许有裸像素字号" |
| 全量 | 基线 **1007 → 1030**（+15 identicon，+8 net team-board），`fail 0` |

关键守门用例（防回归）：

- `assert.deepEqual(opacityDecls, ["1","1"])` —— 谁再给任务条加一层 `opacity` 立刻红。
- `assert.equal(/font-size:\s*[0-9.]+px/.test(TEAM_BOARD_CSS), false)` —— 看板不许再写裸字号。
- `assert.deepEqual(offenders, [])`（hex）—— 看板不许再自造色值。
- `assert.equal(styles.split("--role-N:").length - 1, 2)` —— 身份色必须浅/深各一处。
- `decode(sha256Hex(x)) === node:crypto` —— 摘要有外部真值比对，不是自己验自己。

---

## 7. 构建与测试结果

| 检查 | 命令 | 结果 |
|---|---|---|
| 前端全量 | `node --test gui/frontend/dist/*.test.mjs` | **1030 pass / 0 fail**（基线 1007/0） |
| 看板单件 | `node --test …/team-board-view.test.mjs` | 76 pass / 0 fail |
| 头像单件 | `node --test …/identicon.test.mjs` | 15 pass / 0 fail |
| Go 构建 | `go build ./...` | **exit 0** |
| Go 静态检查 | `go vet ./gui/...` | **exit 0** |
| store 包（补充） | `go test ./store/... -timeout=300s` | 未得结论：`store/workspace` 跑到 307s 被我给的 300s 上限掐断（`store/workunit` ok）；该包本身较慢，不构成结论 |
| 仓库集成 | `go test ./test/ -count=1` | ❗ `TestStorageConcurrentSessionLockProfile` 失败（见下）；其余通过 |

**关于那条 Go 失败（如实说明）**：

```
session storage: publish message head: rename …\message.json.<tmp> …\message.json: Access is denied.
--- FAIL: TestStorageConcurrentSessionLockProfile (45.81s / 35.75s，两次一致)
```

- 这是 `store/` 的**并发压力用例**：多 goroutine 抢同一条 session 的 `message.json`，
  Windows 在 `os.Rename` 撞上另一个未释放的句柄时返回 `Access is denied`（POSIX 上该
  rename 是原子的，所以这条用例在 Linux CI 上不暴露）。
- **与本次改动无关的结构性证据**：本次 diff 不含任何 Go 文件 ——
  `git diff --stat HEAD` 只有 `gui/frontend/dist/*`、`gui/frontend/README.md`、
  `docs/gui/CHANGELOG.md` 与 `docs/2026-10-30-ui-revamp/*`；该用例不读 `dist`。
- 表现：单独跑（600s 上限）**2 次都失败**，所以它不是偶发抖动，而是这台 Windows 上
  可稳定复现的既有问题；第一次跑整套 `./test/` 时它更早地被我给的 `-timeout=180s`
  撑爆（196s 的 goroutine dump）。
- 结论：**未因本次改动引入 Go 侧回归**；该用例在 Windows 下的 rename 争用属既有问题，
  建议由 `store/` 负责方另立条目（不在本次范围）。

---

## 8. 改造前后的截图对比

`docs/2026-10-30-ui-revamp/evidence/`：

| 文件 | 说明 |
|---|---|
| `before-light.png` / `after-light.png` | 同一夹具、790×1250、浅色 |
| `before-dark.png` / `after-dark.png` | 同一夹具、790×1250、深色 |

生成方式：改造前的渲染件从 `git show HEAD:…` 取到临时目录，改造后取当前 `dist`，
用同一个 harness 页（同一 plan / 同一成员 / 同一事件）headless 截图。
客观校验：两图在版心区（y 87–899）**23.1% / 23.2%** 像素不同，唯一色数
4858 → 3934（浅）/ 4142 → 3192（深）——与"去掉装饰性淡色、收敛色板"一致。

---

## 9. 保留 / 仅视觉 / 交互变化 / 受原代码限制

### 9.1 完全保留（行为逐字不变）

- 依赖槽位甘特图的**几何与语义**：一格 = 一层依赖，横轴不是时间；槽位算式
  （`slotOf` / `orderMilestones` / `orderWorkItems`）一行未改。
- 里程碑屏障、锁状态、`done/total` 汇总、空里程碑"尚未排活"。
- 详情页三种（里程碑 / 工作项 / teammate）与返回栈；`app.js` 一行未改。
- 全部数据入口：`runtime.teamwork_board` 字段、事件词表、作业行、装配读数。
- 任务行 / 里程碑名 / 成员名 / 会话 chip 的**所有既有跳转**。

### 9.2 只是视觉调整

- 任务条配色、描边、圆角、字号、悬停阴影；里程碑块去掉 7% 装饰底色。
- 成员卡 → 紧凑行（信息项与顺序不变，只是排版变紧）。
- 动态行 → 时间线（信息项不变：kind / 对象 / 时间 / detail）。
- 计数 chip → 等宽文字 + 细框。

### 9.3 交互行为变化（3 处，均为新增或等价）

1. **新增**：动态条目的工作项 / 里程碑对象可点击进入详情页（改造前整行不可点）。
2. **等价替换**："当前会话"chip 文案改为"会话"，钩子与落点不变。
3. **等价替换**：里程碑屏障由胶囊改为图标 + 文字，`title` 说明保留。

### 9.4 因原代码限制暂未实现（不做假）

| 任务书要求 | 现状与原因 |
|---|---|
| 左栏 `Workspace/Overview/Projects/My Work/Inbox/Settings` | 现左栏三项是真实业务（聊天 / 定时任务 / 插件）。替换等于删功能，保留原样。 |
| 中栏项目头部 + `Board / Timeline / Backlog / Docs / Activity` 五页签 | 仓库里不存在该工作区（`Backlog` 0 次、`My Work` 0 次、`Inbox` 0 次）。新建整套项目工作区属重写前端，不做；`Board/Backlog/Docs` 未实现，不伪造。本次改造落在真实存在的三节：Timeline / Team / Activity。 |
| 任务条百分比（如 68%） | DTO 无 progress 字段，只有 done/pending 端点是事实。 |
| Activity 的 `-52% / +68%` 前后对比 | 事件只有 `detail` 字符串，无结构化 diff；前端不编造，原样展示 detail。 |
| Today 竖线 / 周末底色 | 横轴是依赖槽位而非时间，加时间标记会伪造语义。 |
| 依赖连接线 | 上一版边线几何已被有意删除并写进注释（"没有 y 轴"）。恢复要重做 y 轴测量 = 推倒重建甘特图视觉，超出边界；依赖信息仍由槽位顺序 + `等 M1 + M2` + 悬停全文承载。 |
| 骨架屏 | 看板数据是快照整帧替换（无分页流），现有加载语义是"无计划即整块退场"；按宪法 §2 不伪造骨架结构。 |

### 9.5 遗留（下一批）

1. 看板 CSS 仍有 **13 处**裸像素圆角，全在**详情页**（`.team-page-*` / `.team-wi*` /
   `.team-assembly-*` / `.team-status` / `.team-badge`）——本轮只重塑三节，详情页留给下一批。
2. `.chip` 在 `styles.css` 有两处**形状冲突**的定义（无边框 10px mono vs 999px 胶囊），
   属全局存量；本轮让看板不再依赖它做状态，但没动全局（别处依赖后者）。
3. `gate` / `next` 两个真实字段仍未进 `app.js` 的搬运与任务条提示（值得下一批补上，
   能让"卡在哪一步"直接可读）。
