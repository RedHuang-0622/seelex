# 任务：sessiond 角色拆分 + 按角色裁剪 runtime

> 定时运行用。本文件是自足指令，运行时不依赖任何历史会话。
> 批次：1 需求矩阵+设计文档 → 2 策略接口+装配表 → 3 dot 侧裁剪 → 4 WorkerAgent 侧裁剪 → 5 门禁同步+归零。
> 每次运行只执行被点名的那一批。

## 0. 已实测基线（直接用，不要重测）

- 产物（`-ldflags "-s -w"`）：seelex-sessiond.exe 26.65 MB、seelex-dot-sessiond.exe 26.65 MB
  （未剥离 37.29 MB，符号 34978 / 34975）——两者字节级相同，因为共用同一套装配。
- 用 `go tool nm -size` 按 **T（text）** 口径拆解。两个坑：nm 的段级符号
  （runtime.pclntab / runtime.types / runtime.rodata / type:*）会重复计数；
  `crypto/internal/fips140/drbg.memory` 32 MB 是 BSS 不占文件，不要算进体积。
- text 合计 12.20 MB / 27023 符号；本仓库 seelex 4.906 MB / 8901 符号；其余 7.29 MB 是第三方与标准库。
- 非代码部分（pclntab 7.59 + types 3.04 + go:func 1.50 + go:string 0.57 + rodata）≈12.7 MB，
  与代码量成正比，放大系数约 ×2.1。
- 工程工具子集 backend/tool/{io/fs,computer,worktree,fork,io/media,node} 的 text 仅 0.190 MB / 384 符号
  （占 stripped 0.7%）；那 513 个"工程工具符号"大部分是非 T 类型。
- grpc+protobuf text 1.012 MB，引入链：Seele/agent → Seele/tools/microhub → microHub（5 包）。
- 两份 YAML（gopkg.in/yaml%2ev3 + go.yaml.in/yaml/v3）text 0.393 MB。
- 本仓库按域（text）：backend/engine 0.728 · kernel 0.691 · application(其余) 0.661 · internal 0.548 ·
  backend/tool 0.502 · boot 0.415 · store 0.372 · application/assembly 0.294 ·
  backend/multiagent 0.269 · contract 0.136 · backend/limit 0.069 · middle 0.018。
- 对照：seelex-hub text 3.40 MB（seelex 1.14 MB）。

结论先行：裁几个工程工具只值 0.7%；真正的大头是共享 runtime 装配（≈4.1 MB text，stripped ≈8.6 MB / 32%）。

## 1. 目标

1. `boot/sessiondapp` 变成共享内核（宿主主循环、连板/注册/投递、回合基座、空闲休眠、记录、读面），
   角色差异收敛到策略接口 + 装配表。
2. `infra/dot-sessiond`（--role=dot-session）与 `infra/sessiond`（--role=session 宿主 +
   --role=subsession 的 subagent/teammate，即 WorkerAgent 侧）各自只链接真需要的 runtime。
3. **裁剪必须到链接级**：`go list -deps` 的 Seelex 包数与符号数要真的下降。现在
   `applyDotStewardToolWhitelist`（sessiond_dot_tools.go:540）只是注册表级拔手
   （RetainInlineTools + UnregisterToolProvider），代码仍在二进制里——"运行期不可见"不算裁剪。

## 2. 必须先读

boot/sessiondapp/README.md、sessiond.go、sessiond_assembly.go（SessionAssembly + RunSessionAssembly）、
tools.go、sessiond_host.go；角色/种类常量 boot/shared/sessiond.go；
Dot 侧 sessiond_dot_tools.go（白名单 dotStewardToolWhitelist 499-525、applyDotStewardToolWhitelist）、
sessiond_dot_persona.go / _dispatch.go / _summon.go / _roster.go / _pending.go、dream_wiring.go（--scope=dot）；
WorkerAgent 侧 subsession_spawn.go / _readback.go / _progress.go / _parentwatch.go、
sessiond_record.go、sessiond_teammate.go；入口 infra/sessiond/main.go、infra/dot-sessiond/main.go；
门禁 e2e/sessiond_binary_boundary_test.go（闭包 allowlist 180 条 + 上限常量 180、测试专用包名单、
退役符号台账）、e2e/semantic_file_naming_gate_test.go、
store/testdata/root_store_import_allowlist.json、e2e/facade_boundary_test.go。

## 3. 批次定义

### 批次 1：需求矩阵 + 设计文档（不改代码）
对每个装配项/工具面/host 调用面/存储域，列出"谁在用"的证据（注册点、调用点、测试）。必须核实的疑点：
- sessiond.go:241 `attachSubsessionSpawner(...)` 无条件装配，但 Dot 派发 Worker 走 hub `dot.dispatch.*` RPC
  （sessiond_dot_dispatch.go），本地 spawner 对 dot 可能是死重量；
- sessiond_assembly.go:311/372/383 `InitPluginSystem` + `ActivateDefaultPlugin` + `ConfigureTeamwork`
  对三种角色一视同仁——dot 是否需要插件系统（它只要身份包给系统提示词人设）与 teamwork 后端？
- sessiond.go:392-398 P1/P1B/P2/P3/P4/P5/P6 invocations 全注册——dot 是否需要 P4（workspace 写）/
  P5（account 写）/P6（session fork/delete）？
- store 域 board / project / teamwork / workunit / dot / chatsession / memory / dream 各自被谁用；
- dream_wiring.go 的 `--scope=dot` 与 WorkerAgent 侧 dream 是否可分。
产出：`docs/2026-12-05-sessiond-role-split/plan.md`，按 AGENTS.md §12 固定七章
（0 工程纪律 / 1 灵感+模型 / 2 调研依据与架构 / 3 现状与缺陷 / 4 里程碑与测试 / 5 验证与保障 / 6 红测复跑）。
第 3 章每条缺陷必须给会失败的用例名；第 5 章必须列上游接入口与反孤立门禁；图必须 mermaid。

### 批次 2：策略接口与装配表（内核语义不动）
按批次 1 的设计文档落地接口与装配表。接口放零依赖契约层或内核包，实现放各自角色包，
在 composition root 注入。实现里禁止 `if role == ...` / `if kind == ...` 分支。

### 批次 3：dot 侧裁剪
按矩阵结论裁 dot 的链接面。必须给前后对比（Seelex 闭包包数、stripped 体积、text、工程工具符号数）。

### 批次 4：WorkerAgent 侧裁剪
同上。注意与批次 3 共享单车道文件，必须串行。

### 批次 5：门禁同步 + 归零验证
同步下调 e2e/testdata/sessiond_binary_closure_allowlist.json（180 条 + 上限常量）、
store/testdata/root_store_import_allowlist.json、e2e/facade_boundary_test.go 的 facadeClosureAllowList；
新文件名不得含里程碑编号（e2e/semantic_file_naming_gate_test.go）。

## 4. 领域不变式（破坏即退回）

一会话一进程；spawn/lease/idle/parentwatch 生命周期语义不许漂；本进程永不因空闲退出（只休眠）。
Dot 是物理拔手：白名单外工具在注册表里连定义都不存在，禁运清单 100% 不含
（read_file/write_file/edit_file/bash 族/glob/grep_search/computer_*/fork_subagents/工程运维面），
且必须卸载 provider seele_jobs、seelex-task-terminal。
未知名插件显式拒绝、重复声明显式拒绝、插件激活失败完整回滚 Tool/Skill/MCP。
权限不随插件走；插件面与权限面相交后只收窄。
boot/hostspec 是 spec 形状唯一事实源，sessiondapp 只留同身份 alias + 一层转发。
跨会话操作（派发 Worker、传唤其它 Dot）一律经 tool calling → hub 路由，本进程不直接写其它会话磁盘。

## 5. 架构约束（对"基类+继承"提法的纠正）

Go 无继承，且 AGENTS.md §8.5 明确"装配优先于继承"：落成 共享内核 + 策略接口 + 装配表。
禁止"包一层算拆分"（§10.2.9）：只做 return lower.New(...)、类型 alias、getter 或同义转发不算完成。
同一件事不许有第二份实现（§8）：宿主主循环只有一份，不许为 dot 复制一份 host loop。
拆包后若 sessiondapp 只做转发，必须给出删除里程碑与归零验证。

## 6. 独占文件 / 禁止触碰

单车道（同一文件同时只允许一个执行者）：sessiond.go / sessiond_host.go / tools.go /
application.go / sessiond_assembly.go / sessiond_teammate.go / subsession_spawn.go。
禁止触碰：plugins/（已出库）、dist/、.seelex/、config/*.yaml、store/ 领域包、
application/assembly/service*.go（除非设计文档证明必须）。
禁止操作：commit / push / clean / reset / rebuild-gui / release / 删除或移动用户数据。

## 7. 验证命令（每批都跑，贴 -v 原文）

```text
gofmt -l .
go build ./...
go build -tags "gui,desktop,production" ./...
go vet ./...
go test ./boot/sessiondapp/... ./infra/... -count=1 -timeout=300s
go test ./e2e/ -run 'TestSessiond|TestFileNames' -count=1 -v
golangci-lint run ./boot/sessiondapp/... ./infra/sessiond/... ./infra/dot-sessiond/...
```
裁剪证据（必须前后对比）：`go list -deps ./infra/dot-sessiond` 的 Seelex 包数；
`go build -ldflags "-s -w" -o <tmp>/dot.exe ./infra/dot-sessiond`；
`go build -o <tmp>/raw-dot.exe ./infra/dot-sessiond`（未剥离，供 go tool nm -size 用）。

## 8. 交付格式（每批）

1 首次失败证据（红测 -v 原文）→ 修改后结果
2 删除/合并清单（文件:行 → 新唯一位置）
3 指标变化：两个二进制的 stripped 体积、text 体积、Seelex 闭包包数、工程工具符号数（前后对比）
4 阻塞与未决语义（遇到未决语义立即停并上报，不许用新增适配层/复制实现绕过）
5 未触碰文件清单

## 9. 明确不要做

不要为了"dot 更小"改 Dot 的能力语义（白名单、禁运清单、物理拔手是产品决策）。
不要用 build tag 把整个 runtime 藏起来却让 dot 运行期缺能力——裁剪必须与需求矩阵一致，缺什么显式报什么。
不要新增万能接口或双向端口（§9.3）；不要把跨领域写序塞进 store。
不要顺手重构无关文件；不要改测试去迁就实现。
