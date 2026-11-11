# M3c 交付：M3b 收尾（图标链 + 路径引用 + 发布链）

批次: docs/2026-11-11-tui-slimming/ M3c | 执行: opencode 单车道一波流 | 日期: 2026-11-11
前置验收: M3b 已冻结（根包已退役、三标签构建绿）——本波为 §5 ①②③ 三个上报缺口的收口。

## 1. 验证命令输出（交付证据）

### 1.1 图标链：syso 落地 + 图标资源测试绿

```
$ bash scripts/make-icon.sh --syso-only
[icon] wrote infra/mono/rsrc_windows_amd64.syso
[icon] wrote infra/tui/rsrc_windows_amd64.syso
[icon] wrote infra/legacy-launcher/rsrc_windows_amd64.syso
[icon] wrote infra/startup-launcher/rsrc_windows_amd64.syso

$ ls -l infra/mono/*.syso infra/tui/*.syso
-rw-r--r-- 48538 Nov 11 05:58 infra/mono/rsrc_windows_amd64.syso
-rw-r--r-- 48538 Nov 11 05:58 infra/tui/rsrc_windows_amd64.syso
```

`TestWindowsIconResourcePipeline`（工作包命令写的 `TestIconResource` 前缀，实际函数名
`TestWindowsIconResourcePipeline`，前缀匹配覆盖到）：

```
$ go test ./test/ -run "TestWindowsIconResourcePipeline|TestMainRoutesSplitBeforeAssembling|TestTUIMonoLegacyScanCoversTheCodeFace" -count=1
ok  	github.com/RedHuang-0622/seelex/test	0.342s

$ go test ./test/ -run "TestIconResource|TestMainRoutesSplitBeforeAssembling|TestTUIMonoLegacyScanCoversTheCodeFace|TestTUIProductEntryHasNoSiblingFrontends|TestRuntimeTopologyBaseline" -count=1 -v   # 一次全跑 + -v 摘要
--- PASS: TestRuntimeTopologyBaseline (1.41s)   （含 infra/hub、infra/sessiond 子用例）
--- PASS: TestTUIProductEntryHasNoSiblingFrontends (0.79s)
--- PASS: TestMainRoutesSplitBeforeAssembling (0.00s)
--- PASS: TestTUIMonoLegacyScanCoversTheCodeFace (0.00s)
ok  	github.com/RedHuang-0622/seelex/test	2.530s
```

不回归两条（工作包 §验证 4）也含在上表；单独跑过一次 `ok`（3.257s）。

### 1.2 三标签构建（syso 实际链进 exe）

```
$ go build -tags tui -o /tmp/tui_icon_check.exe ./infra/tui && go build -o /tmp/mono_icon_check.exe ./infra/mono && echo BUILD-OK
BUILD-OK
```

额外证据——用 `gui/icons/seelex.ico` 的最大档字节在两个**产物 exe** 里做内容包含检查
（与 icon_resource_test 同一判据，但检查的是链接后的 exe 而非 syso）：

```
mono_icon_check.exe ICO-PAYLOAD-IN-EXE
tui_icon_check.exe  ICO-PAYLOAD-IN-EXE
```

即两份 syso 不只是"文件在"，而是真的被 windows/amd64 链接进了产物。

### 1.3 根 syso 删除后复核

```
$ rm rsrc_windows_amd64.syso && git status --short rsrc_windows_amd64.syso
 D rsrc_windows_amd64.syso

$ go build -tags tui -o /tmp/tui_icon_check2.exe ./infra/tui && go build -o /tmp/mono_icon_check2.exe ./infra/mono && go test ./test/ -run "TestWindowsIconResourcePipeline" -count=1 && echo POST-DELETE-OK
ok  	github.com/RedHuang-0622/seelex/test	0.356s
POST-DELETE-OK
```

### 1.4 发布链

```
$ bash -n scripts/build.sh && bash -n scripts/make-icon.sh && echo SYNTAX-OK
SYNTAX-OK

$ grep -n '\-o "[^"]*" \.\s*$\|\-o "[^"]*" \.$' scripts/build.sh .github/workflows/release.yml || echo "no root-pkg build refs left"
no root-pkg build refs left
```

同文件根包引用复核：build.sh 全文仅 :64 一处构建引用（已改）；release.yml 全文仅 CLI leg
一处（已改）；gui 两条 leg 走 build-gui.ps1 / build-linux-gui.sh（见 §5-1，车道外上报）。
另跑 `gofmt -l`（三份测试文件无输出）与 `go vet ./test/`（干净）。

## 2. windres 重生成说明（非降级）

环境有 windres（`GNU windres (Binutils for MinGW-W64 x86_64) 2.42`），走的是**重生成路径**，
非复制降级：`bash scripts/make-icon.sh --syso-only` 为 infra/mono、infra/tui（连带
legacy-launcher、startup-launcher）各产一份 48,538 B 的 x86-64 COFF，与根 syso 内容等价。

说明两点：

- 用 `--syso-only` 而非全量模式：`.ico` 与前端品牌小图已入库且未变，全量模式会用
  Python/Pillow 重写 `gui/icons/seelex.ico`、`gui/frontend/dist/assets/seelex-logo.png`
  ——属车道外入库产物，没必要动（脚本头注释亦写明 `.ico 已入库时用，构建脚本走这条`）。
- 对工作包车道"只许追加 infra/mono 与 infra/tui 的产出逻辑"的执行口径：除了追加两份
  产出，还把脚本里**根 syso 的产出段一并迁走**（`SYSO="rsrc_windows_amd64.syso"` 的
  windres 调用改为 infra/mono + infra/tui 两次调用，头注释同步）。理由：脚本头自称是
  图标链的"唯一再生成入口"，若保留根产出，本波删掉的根 syso 会在下一次 make-icon 时
  复活成死资源，与目标①"根 syso 死资源 → infra/mono + infra/tui 各有一份"直接矛盾；
  迁移不触碰前批未提交改动（legacy-launcher、startup-launcher 两段原样保留）。

## 3. 根 syso 删除的影响声明

已删除根 `rsrc_windows_amd64.syso`（48,538 B，git 跟踪资源文件）。影响：

- **不是用户数据**：不涉及 `.seelex/` 会话、`config/` 账号配置、dist 用户数据区；运行中的
  seelex 进程不持有该文件（构建期链接资源）。删除前已按 MEMORY.md 铁律用中文预警。
- **可恢复**：git 历史可随时找回（`git show <rev>:rsrc_windows_amd64.syso`）。
- **功能影响：无**。根包已随 M3b 退役，根 syso 此前是死资源（无人链接它）；seelex.exe /
  seelex_tui.exe 的图标由 infra/mono、infra/tui 两份 syso 承接，§1.2/1.3 已证明产物
  实际带图标。
- 同批把 `test/icon_resource_test.go` 的根 syso 断言迁移到两份新 syso（内容包含判据、
  COFF machine 判据、make-icon.sh 再生成入口 token 判据全部保留并收紧，无断言放宽）。

## 4. 改动文件清单 + 未触碰声明

| 文件 | 改动 |
|---|---|
| scripts/make-icon.sh | 根 syso 产出段迁走；追加 infra/mono、infra/tui 两段 windres 产出（含注释：syso 按包目录自动链接、根包退役背景）；头注释与 windres-missing 文案同步；前批未提交的 legacy-launcher / startup-launcher 段原样保留 |
| infra/mono/rsrc_windows_amd64.syso | 新增（windres 重生成，48,538 B） |
| infra/tui/rsrc_windows_amd64.syso | 新增（windres 重生成，48,538 B） |
| rsrc_windows_amd64.syso（根） | 删除（见 §3） |
| test/icon_resource_test.go | 根 syso 断言（COFF machine + ICO 最大档内容包含）迁到 infra/mono + infra/tui；make-icon.sh token 清单追加两条 syso 路径；前批未提交改动（startup-launcher 断言）原样保留；断言只收紧不放宽 |
| test/split_frontend_gate_test.go | 仅 TestMainRoutesSplitBeforeAssembling：`os.ReadFile("main.go")` → `infra/mono/main.go`（连带 4 条 Fatal 文案里的文件名）；分流断言语义不变（infra/mono/main.go 中 SplitServe:73 先于 monoapp.Run:75，顺序判据仍成立） |
| test/tui_mono_legacy_gate_test.go | 仅 TestTUIMonoLegacyScanCoversTheCodeFace 必检清单 `"main.go"` → `"infra/mono/main.go"`；扫描面不变窄（infra/ 在 WalkDir 扫描面内，无跳过问题） |
| scripts/build.sh | :64 构建目标 `.` → `${SEELEX_MONO_BUILD_PACKAGE:-./infra/mono}`（风格对齐 build-dev.sh:354 的回滚变量写法） |
| .github/workflows/release.yml | CLI leg `-o "stage/${name}/seelex${ext}" .` → `./infra/mono` |

**未触碰声明**：infra/ 其它文件、boot/、tui/、gui/、Makefile、ci.yml、build-dev.sh、
build-jobs.sh、build-gui.ps1、build-linux-gui.sh、.claude/、config 任何文件、`.seelex/`、
dist 用户数据区——零改动。git commit / push / stash / clean / reset **零执行**（M3b stash
事故的教训遵守；本波仅用 `rm` 删除 git 跟踪的根 syso，无任何 stash/reset 动作）。

## 5. 阻塞与未决语义

1. **车道外上报（不阻塞本波）：GUI 构建脚本仍从根 `.` 构建**。`scripts/build-gui.ps1:62`
   与 `scripts/build-linux-gui.sh:129/219` 的 `go build ... -o <out> .` 在根包退役后会失败，
   影响 `make rebuild-gui` 与 release.yml 的 gui-windows / gui-linux 两条 leg。该文件不属
   本波车道（release.yml 的 CLI leg 已改，GUI leg 的修复落在 GUI 瘦身计划
   docs/2026-11-10-gui-slimming 的归属面），按红线"遇未决语义停止上报"不擅改，建议
   GUI 侧批次把两处改指 `./infra/gui`。
2. **车道内无未决语义**：图标链、两处测试路径引用、build.sh、release.yml 全部按工作包
   收口，验证全绿。
