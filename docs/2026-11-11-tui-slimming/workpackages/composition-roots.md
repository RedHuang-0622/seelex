# 工作包 M3a：infra/tui + infra/mono 组合根（纯增量，不删根）

批次: docs/2026-11-11-tui-slimming/（方案 plan.md M3 节前半）
前置: M2 ServeTUI 已冻结验收
执行器: opencode 单车道一波流 | token 预算 ~150k | 领域: infra/ 新增两个组合根

## 目标

新建 `infra/tui`（TUI 产品组合根）与 `infra/mono`（承接根包 main 的全形态通用组合根）。**本波不删根包 main**（根退役属 M3b，与脚本切换同波保证仓库终态一致）；本波结束时根包与两个新组合根并存，全部可构建。

## 文件车道（独占，只许新增这些）

| 文件 | 来源 |
|---|---|
| infra/tui/main.go | 镜像 infra/gui/main.go：五步入口（BindFlags → Parse → pprof → 版本/诊断 → ServeTUI），ServeGUI 换 ServeTUI，注释里 DefaultFrontend=gui 语义换 tui |
| infra/tui/main_pprof.go + main_pprof_stub.go | 复制 infra/gui 同名文件（逐字，含 -tags pprof 语义） |
| infra/tui/README.md | 模块 README 十项（AGENTS §3），镜像 infra/gui/README.md 结构 |
| infra/mono/main.go | **整体承接根 main.go**：逐字迁移（拓扑分流/诊断/版本/bootstrap.Run），只改包头注释（mono 产品组合根生态位 + SEELEX_MONO_BUILD_PACKAGE 回滚说明），import 与函数身份不变 |
| infra/mono/main_pprof.go + main_pprof_stub.go | 复制根包同名文件（逐字） |
| infra/mono/README.md | 模块 README 十项；写明"全形态通用产物：mono（headless/backend 装配表唯一所在）+ split-headless；不承载 split-tui/split-gui（指路对应产物）" |

## 禁止触碰

- 根 main.go / main_pprof.go / main_pprof_stub.go（M3b 删）
- boot/、tui/、scripts/、Makefile、ci.yml、test/、根 README.md
- git commit / push 一律禁止

## 结构要求

1. **五步入口纪律**（AGENTS §1）：入口只做 BindFlags → Parse → pprof → 版本/诊断 → Serve/Shutdown，业务规则不进入口——两个新 main 都不得新增任何业务判据。
2. infra/tui 的诊断/版本行为与根入口逐字同源（shared.WriteVersion / supervisorapp.Diagnose / ServeTUI——ServeTUI 是 M2 产物）。
3. infra/mono 的路由语义逐字保留：`ResolveTopology` 分流在装配**之前**、split → `supervisorapp.SplitServe`、mono → `monoapp.Run`。注意 mono 产物 split 形态下 frontend=tui 会被 entry 的 headless-only wired 拒绝（M1 已落地）——这是**预期产品语义**，在 README 里写明，不改代码。
4. 两个 README 必须包含：生态位、调用方（build 脚本/CI）、构建命令示例（`go build -tags tui ./infra/tui`；`go build ./infra/mono`）、回滚变量说明（脚本侧接线在 M3b）。

## 非显然事实

- infra/gui/main.go 无 build 标签——gui 语义由构建时 `-tags gui,desktop,production` + entry 的 gui 标签文件族决定；infra/tui 同理，tui 语义由 `-tags tui` 决定（脚本接线在 M3b）。
- ServeTUI/ServeGUI 对空 frontend 的缺省处理在函数体内（`frontend == "" → 缺省`），不依赖 ldflags。
- pprof 钩子是 `-tags pprof` 构建钩子，两个组合根都要带 stub 对（无 pprof 标签时零开销）。
- 版本面判据：四产物 --version 都是「Version 一行 + proto vN 一行」（boot/shared.WriteVersion）。

## 验证命令（交付证据必附）

```bash
gofmt -l infra/ && go vet ./infra/... && go build ./infra/... && go build -tags tui ./infra/tui && go build -tags pprof ./infra/...
go run ./infra/mono --version && go run ./infra/tui --version   # 与 go run . --version 输出逐字同构（旧根入口同 helper）
go test ./boot/... -count=1
```

## 交付格式（写回 docs/2026-11-11-tui-slimming/agent-logs/composition-roots/output.md）

1. 验证命令输出（含两个 --version 实测输出）
2. 新增文件清单（应恰好 8 个新文件）+ 未触碰声明
3. infra/mono/main.go 与根 main.go 的 diff 说明（应只有包头注释差异）
4. 阻塞与未决语义（如有）

## 红线

- 不 commit、不删任何文件、不碰车道外文件
- 逐字迁移，不借机"顺手优化"根入口逻辑
- 遇未决语义停止上报
