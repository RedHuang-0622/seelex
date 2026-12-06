# 任务：图标与品牌资源外置 + 路径可替换

> 定时运行用。本文件是自足指令。

## 已核实现状

- gui/icons/：icon.rc(497B)、seelex-logo.png(183,666B，品牌源图，README 称"入库的唯一事实源")、
  seelex.ico(47,916B，多尺寸 16/24/32/48/64/128/256，入库)。
- scripts/make-icon.sh：品牌图 → 多尺寸 .ico + 前端品牌图，再 windres 生成三处 .syso
  （根目录 / 旧路径转发壳 / split 启动项）；缺 Pillow/windres 时降级跳过、不挡构建。
- gui/assets.go:11 `//go:embed frontend/dist/*.js frontend/dist/*.html frontend/dist/*.css
  frontend/dist/assets frontend/dist/themes frontend/dist/vendor/pico.min.css`
  —— 前端资源（含 themes、assets、vendor）**编译进二进制**。
- gui/tray_systray.go:10,75 `systray.SetIcon(icon.Data)` —— 托盘图标来自第三方内嵌
  github.com/energye/systray/icon，**运行期不可替换**。
- build-linux-gui.sh:75,94：BRAND_LOGO="$ROOT/gui/icons/seelex-logo.png"，每个交付文件夹各备份一份。
- test/icon_resource_test.go 已存在（图标资源门禁）。
- kernel/prompt/assets 与 internal/bootseed 也是 //go:embed（**不在本任务范围**，别顺手改）。

## 硬约束：exe 自身图标无法运行期替换

Windows exe 的图标只能通过资源（.rc/.syso）在**链接期**注入，运行期改不了。必须把两类分开：
- A 类（链接期，不可运行期换）：exe 图标。保持 .syso 链不变，只要求"改图标 = 改
  gui/icons/seelex-logo.png 后跑 scripts/make-icon.sh 重新生成"，并把这条写进文档。
- B 类（运行期，必须外置可替换）：托盘图标、窗口/任务栏运行时图标、前端品牌图与主题资源、
  工具/按钮图标。目标：外置目录 + 路径解析 + 缺失降级（缺了就用内置兜底，不许白屏/崩）。
不要把 A 类当成"可外置"去改，那会做成不可能的目标。

## 目标

1. 定义图标资源的外置布局与解析口径（责任链与既有约定一致：显式配置 > 环境变量 > exe 同目录 >
  exe 上级目录 > 内置兜底；参考 internal/startup 的 PluginRoots 责任链写法，但**不要**复制第二份实现，
  能复用就复用，AGENTS.md §8）。
2. B 类图标全部走外置路径；内置兜底保留（外置缺失/损坏时显式降级并出声，不静默白屏）。
3. 托盘图标脱离 github.com/energye/systray/icon 的内嵌数据（当前运行期不可替换）。
4. 前端品牌图/主题资源（gui/assets.go 的 embed）给出外置覆盖口径：外置优先、内置兜底。
5. 文档：README / gui/README / scripts/README 同步"怎么换图标"。

## 必须先读

scripts/make-icon.sh、gui/icons/icon.rc、gui/assets.go、gui/tray_systray.go、
test/icon_resource_test.go、build-linux-gui.sh、scripts/build-dev.sh、
internal/startup（PluginRoots 责任链，参考口径）、README.md（图标资源链段落）、
docs/gui/FRONTEND-CONSTITUTION.md。

## 不变式

- 缺资源不许崩、不许白屏：必须显式降级 + 出声（终端一行/启动通知），与插件树缺件口径一致。
- 不许把真实账号配置/密钥随图标资源一起外置或复制（config/accounts.yaml 等禁入任何产物）。
- 打包/发布链不得因此把用户数据卷进 clean 范围（dist 内可能有 .seelex 会话与配置副本）。
- 路径解析必须经既有责任链，不许新增第二套"找资源"逻辑。
- 用户可见的 GUI 视觉/动效/加载态改动必须满足 docs/gui/FRONTEND-CONSTITUTION.md。

## 设计门禁

涉及资源加载口径与可能的新配置键/环境变量 → 先写设计文档
（docs/2026-12-05-icon-resource-externalization/plan.md，AGENTS.md §12 七章），明确：外置布局、
解析责任链、缺失降级语义、是否新增配置键/环境变量（新增就要同步 README、示例与 test/release_test.go 契约）。

## 验证命令

```text
gofmt -l .
go build ./... && go build -tags "gui,desktop,production" ./...
go vet ./...
go test ./gui/ ./test/ -run 'Icon|icon' -count=1 -v
go test ./e2e/ -run 'TestFileNames|TestSessiond' -count=1
bash scripts/hooks-selftest.sh
```
红测取证：外置目录缺失 / 图标文件损坏 / 路径指向不存在 → 必须有显式降级与出声，不许 panic 或白屏。
禁止 commit / push / clean / rebuild-gui / release（dist 可能含用户数据）。

## 交付格式

1 红测证据（-v 原文）→ 修改后结果
2 外置布局与解析责任链（谁先谁后、缺失怎么降级）
3 A 类 / B 类图标清单与各自可替换性结论
4 删除/合并清单（文件:行 → 新唯一位置）
5 未触碰文件清单
