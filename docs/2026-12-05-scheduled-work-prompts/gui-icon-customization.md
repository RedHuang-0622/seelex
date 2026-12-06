# 任务：GUI 图标全面客制化（Google Icon 替换 + 设置面）

> 定时运行用。本文件是自足指令。**依赖"图标资源外置"那条线的加载口径**，先做那条。

## 已核实现状

- 图标目前**散落在前端各视图**（"icon" 出现次数）：styles.css 98 / index.html 81 / dot-view.js 68 /
  team-board-view.js 63 / components.js 40 / identicon.js 33 / app.js 27 / workbench-summary.js 19 /
  goal-board-view.js 17 / trajectory.js 13 / tool-permission-icon.js 7。
- 形态是属性式引用：gui/bridge_test.go:2088-2089 断言 `data-icon="command"` / `data-icon="send"`
  （"primary GUI actions must use icon controls"）——已有一套"图标名"词汇，但没有集中注册表。
- 托盘图标走 gui/tray_systray.go 的 systray.SetIcon(icon.Data)（第三方内嵌）。
- contract/protocol 里**没有** theme / skin / appearance / icon 字段 → 设置面通道要新增，
  属于 wire 变更，必须契约先行 + 兼容（旧驱动发旧 op 显式失败，不许静默降级）。
- 前端主题资源在 gui/frontend/dist/themes（当前被 gui/assets.go embed 进二进制）。

## 目标

1. 建立**集中图标注册表**：把散落的 data-icon 词汇收敛成唯一映射（语义名 → 渲染方式），
   禁止各视图再各自拼图标字面量（同一判据只许一处，AGENTS.md §8.3）。
2. 支持三档来源并明确优先级：用户自定义（逐项覆盖） > 用户选择的图标集（Google Material
   Symbols/Icons 口径） > 内置默认。
3. 设置面：可整体切换图标集 + 逐项覆盖"工具图标"与"按钮图标"；改动即时生效或有明确生效口径
   （写清是即时、热重载还是需重启，不许含糊）。
4. 载体必须明确并写进设计文档：内联 SVG / 本地字体文件 / 外链 CDN——**默认必须离线可用**
   （不引入运行时外链依赖），若提供外链选项必须显式开关且失败可降级。
5. wire 契约：新增字段走 contract/protocol + 前端 reducer 同步（AGENTS.md §6 Review 清单里的
   Snapshot/Event revision、seq、增量与 resync 语义）。

## 必须先读

docs/gui/FRONTEND-CONSTITUTION.md（GUI 视觉/动效/加载态/可访问性的权威宪法，优先满足）、
docs/gui/（协议、Schema、模块登记、API、recipes、ADR）、gui/bridge_test.go:2080-2100、
gui/frontend/dist/{index.html,styles.css,components.js,app.js,identicon.js,tool-permission-icon.js}、
gui/frontend/dist/themes/、contract/protocol/state.go、gui/driver_switches.go（设置/开关写面）、
以及"图标资源外置"那条线产出的图标加载口径。

## 不变式

- 可访问性不得降低：图标必须有可读名称（aria-label / 文本兜底）、对比度与 focus 可见性按宪法；
  纯图标按钮不得变成"无字可读"。
- 不许把图标名写死进后端；图标是表现层，语义名跨端共享时放契约层，渲染留前端。
- 缺图标集/加载失败必须显式降级到内置默认并出声，不许空白或错位。
- 用户自定义图标是用户数据：不得被 clean/release 覆盖或删除；写盘位置必须在用户数据根内。

## 设计门禁

wire 变更 + 前端 reducer 变更 → 先写设计文档（docs/2026-12-05-gui-icon-customization/plan.md，
AGENTS.md §12 七章），必须包含：图标语义名词表与唯一注册表、三档来源优先级、离线口径、
失败降级语义、新增 JSON 字段与兼容策略（破坏性变更要写迁移映射、旧值忽略与告警、release notes 口径）。

## 验证命令

```text
gofmt -l .
go build ./... && go build -tags "gui,desktop,production" ./...
go vet ./...
go test ./gui/ -count=1 -timeout=300s
node --test gui/frontend/dist/*.test.mjs
go test ./e2e/ -run 'TestGUI|TestFileNames' -count=1 -v
```
红测取证：图标集缺失 / 自定义图标指向不存在 / 旧驱动发旧 op → 各自必须有显式降级或显式失败。

## 交付格式

1 红测证据（-v 原文）→ 修改后结果
2 图标语义名词表 + 唯一注册表位置（文件:行）
3 新增/变更的 JSON 字段与兼容策略
4 删除/合并清单（散落 data-icon 字面量 → 注册表）
5 未触碰文件清单
禁止 commit / push。
