# 工作包 M3b：构建切换 + 根包退役

批次: docs/2026-11-11-tui-slimming/（方案 plan.md M3 节后半）
前置: M3a 两个组合根已冻结验收
执行器: opencode 单车道一波流 | token 预算 ~150k | 领域: 构建脚本/CI/Makefile + 根包退役

## 目标

构建指向切到新组合根（带回滚变量），**删除根包 main 三件套**（本波内先切脚本后删根，保证波末仓库终态一致），同步文档与测试引用。

## 文件车道（独占）

| 文件 | 操作 |
|---|---|
| scripts/build-dev.sh | 修改（见下） |
| scripts/build-jobs.sh | 修改（part↔包映射注释 + 受影响面逻辑如引用根包则同步） |
| .github/workflows/ci.yml | 修改 |
| Makefile | 修改 |
| main.go、main_pprof.go、main_pprof_stub.go（根） | **删除**（在脚本切换验证通过之后执行） |
| 根 README.md | 修改（入口导航：根包退役说明 + 三产物表） |
| test/four_artifact_build_test.go | 修改（仅限：根包路径引用改 infra/mono / infra/tui；**不得回退该文件既有未提交改动**——前批遗留） |
| test/icon_resource_test.go | 修改（同上纪律） |
| boot/version_surface_test.go | 修改（M2 上报的预存红 TestBuildScriptBuildsFourArtifactsFromThreeEntries:164 断言 build-dev.sh 的产物-入口映射——随本波脚本切换同步改断言：seelex→infra/mono、seelex_tui→infra/tui 且带 -tags tui；该测试名里的"三入口"语义保持） |
| test/runtime_topology_baseline_test.go | 修改（M3a 上报项①：TestTUIProductEntryHasNoSiblingFrontends 两处口径对齐——(a) 求解闭包改带 `-tags tui`（镜像 GUI 版 TestGUIProductEntryHasNoSiblingFrontends 的标签口径，GUI 版带 gui,desktop,production）；(b) 禁区表对齐 plan.md：monoapp/hubapp/sessiondapp/headless/gui 五亲属，**不含 application/backend/store**——internal/startup 静态携带 backend/engine/plugin、backend/engine/skill、backend/limit/overlay、store/root 是入选口依赖（GUI 产物同构，非本批回归），只许在 baseline.md 登记为已知偏差+后续批指针，不许在本批扩门禁）；**断言语义只许按上述两点修正，不许放宽其它断言** |
| docs/2026-11-11-tui-slimming/baseline.md | 修改（记账更新：根包退役后的产物-组合根表、infra/tui tui 标签闭包终态清单（含 internal/startup 携带 backend 四包的已知偏差）、M3b 后 seelex_tui.exe 实测体积） |
| boot/README.md | 修改（M2 上报项②残留：`### split_tui_dependencies.go` 等指 boot 根的过时节收口；`frontend_gui.go` 节 startTUI 的"不带 gui 标签"过时表述改 tui 标签产物；若索引声明由生成器重建则按其声明执行） |

## 禁止触碰

- infra/、boot/、tui/、根 main 三件套以外的根文件、.claude/、internal/、scripts/ 其它文件（build-layout.ps1 等**只读核对**，引用根包则上报不擅改——它属前批未提交改动面）
- git commit / push / clean / reset 一律禁止

## 具体改动

1. **build-dev.sh**：
   - `build_stage "seelex" ... .` → `${SEELEX_MONO_BUILD_PACKAGE:-./infra/mono}`
   - `build_stage "seelex_tui" ... .` → `-tags tui ${SEELEX_TUI_BUILD_PACKAGE:-./infra/tui}`（**必须补 -tags tui**：矩阵化后 tui entry 文件不再被 no-tags 编译，这是与 GUI 侧同构的关键差异——现状靠 `!gui` 隐式包含）
   - 头注释（:7 附近 "默认 build tag，`!gui`"、:23 产物表）同步新语义
2. **ci.yml**：tui 行（:102 附近 `{ part: tui, pkg: ".", tags: "" }`）→ `pkg: ./infra/tui, tags: "tui"`；其余 `pkg: "."` 的行（mono/seelex）→ `./infra/mono`；ci 若有 test 命令矩阵，`-tags tui` 的 test 命令补入（决策 5：split_frontend_process_test 等随 tui 标签跑）
3. **Makefile**：`build` 目标PLATFORMS 循环里 `-o "$$out" .` → `./infra/mono`（变量化 `SEELEX_MONO_BUILD_PACKAGE ?= ./infra/mono`，风格对齐文件现状）；核对 release/package 布局四产物引用
4. **build-jobs.sh**：:14 附近 part↔产物↔包注释表同步（mono/seelex → ./infra/mono，tui → ./infra/tui + tags tui）；affected-parts 路径映射如含根包路径则同步
5. **根包退役**：上述全部改完且验证通过后，删根 main 三件套；根 README.md 入口导航同步（产物表：seelex.exe←infra/mono、seelex_tui.exe←infra/tui、seelex_gui.exe←infra/gui；"仓库根不再有 main"说明）
6. **测试引用**：跑 `go test ./test/ -count=1`，凡因根包退役失败的测试按"路径引用修正"最小改动（four_artifact/icon_resource 两文件在车道内；其它文件只上报不擅改）

## 非显然事实

- dist 转发壳（stage_launcher seelex_tui → dist/dev/seelex.exe 旧路径）不受影响——壳指向产物名，不指向包路径。
- infra/startup-launcher（seelex_gui_split/seelex_tui_split）独立于本波，不动。
- `.claude/build-convention.md` 与 scripts/build-layout.ps1、build-dev-selftest.sh、make-icon.sh 均有**前批未提交改动**——只读，发现需要改时上报。
- M0 门禁 `TestTUIProductEntryHasNoSiblingFrontends` 应在本波转绿（infra/tui 已存在且闭包干净）；`TestTUIClosureIsContractOnly` 仍红（M4 转）属预期。
- version-surface 判据：四产物 --version「Version 一行 + proto vN 一行」逐字比对（boot/shared.WriteVersion 不变）。

## 验证命令（交付证据必附）

```bash
# 根退役后全仓构建（三标签）
go build ./... && go build -tags tui ./... && go build -tags "gui,desktop,production" ./...
gofmt -l . && go vet ./...
# 版本面
go run ./infra/mono --version && go build -tags tui -o /tmp/seelex_tui_check.exe ./infra/tui && /tmp/seelex_tui_check.exe --version
# 门禁
go test ./test/ -run "TestTUIProductEntryHasNoSiblingFrontends|TestRuntimeTopologyBaseline" -count=1
go test ./test/ -count=1 -timeout=300s   # 全量（真 API 族自查环境变量后 skip）
bash scripts/build-dev.sh tui 2>&1 | tail -5   # 钩子级构建冒烟（产物落 dist/bin）
ls -l dist/bin/seelex_tui.exe   # 体积记账入 baseline.md
```

## 交付格式（写回 docs/2026-11-11-tui-slimming/agent-logs/build-switch-root-retire/output.md）

1. 三标签构建 + 版本面输出
2. TestTUIProductEntryHasNoSiblingFrontends 转绿输出；TestTUIClosureIsContractOnly 仍红声明
3. build-dev.sh tui 冒烟输出 + seelex_tui.exe 实测体积
4. 删除文件清单（应恰好根 3 件套）+ 改动文件清单 + 未触碰声明
5. 阻塞与未决语义（如有）

## 红线

- 不 commit；删根三件套必须在脚本切换验证通过**之后**，且只删这 3 个文件
- 不得回退 scripts/、test/ 相关文件的既有未提交改动
- 遇未决语义停止上报
