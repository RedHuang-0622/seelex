# internal/brandicons

## 生态位

`internal/brandicons` 是**运行期品牌图标资源**的 owner：托盘图标的外置目录解析、
完整性校验与内置兜底。

主要调用方：`gui/tray_systray.go`（GUI 自带托盘）与 `boot/hubapp/tray.go`（hub 常驻托盘，
split 形态下用户真正看到的那一个）。两处共用同一份解析。

## 职责与非职责

- 做：按责任链找外置托盘图标；校验 ICO/PNG 容器头；缺失/损坏时显式降级到内嵌图标并出声。
- **不做**：不碰 A 类（exe 自身图标，那条链是 `scripts/make-icon.sh` + `windres` 的链接期资源，
  资产仍在 `gui/icons/`）；不写用户数据（外置目录只读）；不查 CWD；不产生"根读数"（那是插件根链的职责）。

## 目录结构

| 文件 | 职责 |
|---|---|
| `brandicons.go` | 责任链、解析、校验、兜底、出声 |
| `brandicons_test.go` | 链序 / 外置优先 / 缺失降级 / 损坏降级 / 兜底字节同一性 |
| `seelex.ico` | `gui/icons/seelex.ico` 的**生成副本**（`scripts/make-icon.sh` 写出），供 `//go:embed` 内置兜底 |

## 核心实现

- `RootChain(explicit, env, exePath)`：显式 > `$SEELEX_ICON_DIR` > `<exe>/icons` > `<exe>/../icons`。
  刻意**不查 CWD**（CWD 可能是用户项目目录），刻意**不去重**（本链产物是"第一个可用文件"，
  插件根链去重是因为它要按根计数出读数——判据不同故不并）。
- `Roots(explicit)`：用真实环境解析责任链。
- `Tray{Data, Source, Degraded, Reason}` + `ResolveTray(explicit)`：**任何分支都返回可用字节**。
- `isIconBytes`：只认 ICO（`00 00 01 00`）与 PNG（`\x89PNG\r\n\x1a\n`）容器头，其余按损坏处理。

## 数据流与生命周期

托盘 `onReady` 调一次 `ResolveTray` → 链上逐根 `stat`、逐文件读 → 命中即返回外置字节；
全不可用则返回内嵌图标并写一行 `icon: …`。解析只发生在进程启动的托盘就位时刻，
无缓存、无 goroutine、无共享可变状态。

## 依赖方向

只 import 标准库（`bytes` / `embed` / `fmt` / `log` / `os` / `path/filepath` / `strings`）。
**零仓库内依赖**——这是它能同时被 `gui` 与 `boot/hubapp` 依赖的前提：

- `infra/hub` 禁依赖任何 `gui/*`（`TestHubHasNoFrontendOrEngineDependencies` + `hubForbiddenDeps`），
  所以本包**不能**放在 `gui/icons`；
- `gui` 的生产闭包被 `TestGUIClosureIsContractOnly` 钉在允许集内，本包作为零依赖叶子登记其中
  （理由与删除条件见 `docs/2026-12-05-icon-resource-externalization/plan.md` §5.1）。

禁止：反向依赖 `gui` / `boot` / `internal/startup`。

## 并发、存储、安全与错误语义

- 无锁、无共享状态；`Data` 是只读切片，交给 `systray.SetIcon` 后不再改。
- 只读用户可能放的 `<exe>/icons/tray.ico` 与 `tray.png`；不写盘、不复制任何配置。
- 错误语义：**降级不是失败**。外置缺失/损坏 → 内置兜底 + 终端一行；只有内嵌读取失败
  （构建产物被破坏）才返回空 `Data` 并再写一行。

## 扩展方式

新增一种运行期图标（如窗口图标）：在 `RootChain` 保持不变的前提下加一个消费函数
（复用 `Roots` 与 `isIconBytes`），**不要**再写一条链。新增外置文件名只改 `ResolveTray` 的
候选名表，并同步本文与根 README 的"怎么换图标"。

## Review 指南

1. 托盘图标判据是否仍只有这一处？（`test/icon_resource_external_test.go` 钉住两处托盘都不再引用
   `github.com/energye/systray/icon` 且都调 `brandicons.ResolveTray`。）
2. `seelex.ico` 副本是否仍与 `gui/icons/seelex.ico` 逐字节相同？
   （`TestEmbeddedFallbackIsTheRepositoryIcon`；漂了就跑 `scripts/make-icon.sh`。）
3. 是否有人偷偷加了 CWD 查找或第二条链？
4. 内嵌是否仍只 embed `seelex.ico`（不把 183 KB 的源图塞进二进制）？

## 测试与验证

```text
go test ./internal/brandicons/ -count=1 -v
go test ./test/ -run 'Icon|icon' -count=1 -v
```

关键用例：`TestTrayIconChainOrder`、`TestTrayIconPrefersExternalRoot`、
`TestTrayIconFallsBackWhenRootMissing`、`TestTrayIconRejectsCorruptFile`、
`TestEmbeddedFallbackIsTheRepositoryIcon`。

## 文件与函数索引

> 由源码 doc 注释自动提取（首行摘要）；描述源码行为，与实现保持同步。
> 刷新方式：`python scripts/gen_core_readme_index.py`。

### brandicons.go

- `func RootChain(explicit, env, exePath string) []string` — RootChain 返回运行期图标根的候选（按优先级）：
- `func Roots(explicit string) []string` — Roots 用真实环境（宿主显式值 / $SEELEX_ICON_DIR / 可执行文件位置）解析责任链。
- `func ResolveTray(explicit string) Tray` — ResolveTray 解析托盘图标：**任何分支都返回可用字节**，因为托盘起不来会把
- `func isIconBytes(data []byte) bool` — isIconBytes 校验图标容器头：只认 ICO 与 PNG，其余一律按损坏处理。

### brandicons_test.go

- `func captureLog(t *testing.T, run func()) string` — captureLog 收下解析过程写进终端的那几行（"出声"是本契约的一部分，不是可选日志）。
- `func writeIcon(t *testing.T, root, name string, data []byte) string` — writeIcon 在 root 下放一个名字为 name 的图标文件。
- `func minimalICO() []byte` — minimalICO 是一个 magic 合法的小 ICO（解析只校验容器头，不校验图像数据）。
- `func minimalPNG() []byte` — minimalPNG 是一个 magic 合法的小 PNG。
- `func TestTrayIconChainOrder(t *testing.T)` — TestTrayIconChainOrder —— 链序：显式 > 环境变量 > <exe>/icons > <exe>/../icons。
- `func TestTrayIconPrefersExternalRoot(t *testing.T)` — TestTrayIconPrefersExternalRoot —— D1：外置 tray.ico 胜出（运行期可替换）。
- `func TestTrayIconPrefersExplicitOverEnv(t *testing.T)` — TestTrayIconPrefersExplicitOverEnv —— 显式 rung 高于环境变量。
- `func TestTrayIconFallsBackToPNGInSameRoot(t *testing.T)` — TestTrayIconFallsBackToPNGInSameRoot —— 同一根内 tray.ico 优先，其次 tray.png。
- `func TestTrayIconFallsBackWhenRootMissing(t *testing.T)` — TestTrayIconFallsBackWhenRootMissing —— D5：路径指向不存在 → 降级 + 出声。
- `func TestTrayIconRejectsCorruptFile(t *testing.T)` — TestTrayIconRejectsCorruptFile —— D5：文件损坏 → 不许把垃圾字节交给托盘，降级 + 出声。
- `func TestTrayIconNeverEmpty(t *testing.T)` — TestTrayIconNeverEmpty —— 根是文件不是目录、空根等边界：永远有可用字节。
- `func TestEmbeddedFallbackIsTheRepositoryIcon(t *testing.T)` — TestEmbeddedFallbackIsTheRepositoryIcon —— 内置兜底必须与入库的
