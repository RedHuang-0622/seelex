# 工作包 M2：supervisorapp ServeTUI

批次: docs/2026-11-11-tui-slimming/（方案 plan.md M2 节）
前置: M1 标签矩阵已冻结验收（entry tui 标签集已存在）
执行器: opencode 单车道一波流 | token 预算 ~100k（小波） | 领域: boot/supervisorapp

## 目标

`boot/supervisorapp/tui.go` 新增 `ServeTUI`，**逐字镜像** `boot/supervisorapp/gui.go` 的 ServeGUI 结构：只做产品校验（前端必须是 tui、拓扑必须是 split），装配与拉起全部复用 `SplitServe`——不复制任何装配知识。mono 产物不经它（mono 走 bootstrap.Run，M3 承接）。

## 文件车道（独占）

| 文件 | 操作 |
|---|---|
| boot/supervisorapp/tui.go | 新增 |
| boot/supervisorapp/tui_test.go | 新增（ServeTUI 拒绝路径单测） |
| boot/supervisorapp/README.md | 修改（登记 ServeTUI） |
| boot/split_headless_test.go | 修改（M1 上报项：标签 `!gui` → `!gui && !tui` + 头注释一行说明——headless 真板 rig 只属无标签产物侧；修后 `go test -tags tui ./boot -run TestSplitServe` 必须编译通过且绿，含 `boot/split_frontend_test.go` 对 tui 集拒绝文案的断言） |
| boot/README.md | 修改（M1 上报项：索引去掉已退役的 boot/frontend_tui.go、登记 frontendapp_compat_tui.go 改名与 ServeTUI） |

## 禁止触碰

- boot/supervisorapp 其它文件（gui.go / split.go / dependencies.go 等只读参照）
- boot/ 其它文件（split_frontend_test.go 只读——若它在 tui 标签下断言失败，上报不擅改）
- entry、tui/、infra/、根 main*.go、scripts/、test/、根 README.md
- git commit / push 一律禁止

## 结构要求（照抄 gui.go:19-49，替换 gui→tui）

1. 空 flags 校验 → 前端缺省 tui、显式给别的形态 = 明确拒绝（D7：拿到什么、该用什么命令）→ `shared.ResolveTopology` 校验、非 split 拒绝（mono 装配表不在本产物闭包）→ `flags.FrontendMode/Topology` 归位 → `SplitServe`。
2. 头注释写明生态位：infra/tui 的唯一装配路径（M3 接线）；"通用 seelex 入口（infra/mono 产物）继续服务 headless/backend"。
3. 单测覆盖两条拒绝路径（前端非 tui；拓扑非 split）+ 一条 flags 归位断言；文件头注释说明为什么只测校验面（装配在 SplitServe，那里已有行为判据）。
4. README 登记 ServeTUI 的定位、调用方（infra/tui，M3 接线）、与 ServeGUI 的对称关系。

## 非显然事实

- `ResolveTopology` 的缺省规则：tui 缺省 split；backend/headless 缺省 mono（见根 main.go :63-66 注释，本包不复制这段知识）。
- gui.go 的拒绝文案句式是 D7 权威范本（"本产物只包含…（拿到 %q）；%s 请用…"）。

## 验证命令（交付证据必附）

```bash
go build ./... && go build -tags tui ./... && go vet ./boot/... && gofmt -l boot/
go test ./boot/... -count=1 && go test -tags tui ./boot/... -count=1   # M1 上报项修复判据：tui 车道 boot 全编译全绿
go test ./boot/supervisorapp/ -count=1
go test -tags tui ./test/ -run "TestSupervisorappHasNoImplementationClosure" -count=1   # 保持绿
```

## 交付格式（写回 docs/2026-11-11-tui-slimming/agent-logs/serve-tui/output.md）

1. 验证命令输出
2. 新增文件清单 + 未触碰声明
3. ServeTUI 与 ServeGUI 的结构对照说明（哪几行逐字镜像、哪里换成 tui 语义）
4. 阻塞与未决语义（如有）

## 红线

- 不 commit、不碰车道外文件、不复制装配知识进 tui.go
- 遇未决语义停止上报
