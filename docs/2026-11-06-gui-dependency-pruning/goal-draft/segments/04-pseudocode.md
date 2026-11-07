## 4. 关键伪代码、改动文件、接口契约

### 4.1 M0 门禁测试骨架

```go
// test/gui_dependency_budget_test.go
func TestGuiDependencyBudget(t *testing.T) {
    if os.Getenv("SEELEX_DEP_GATE") != "1" { t.Skip("dep gate: SEELEX_DEP_GATE=1 才执行") }
    out, _ := exec.Command("go", "list", "-deps", "-tags", "gui,desktop,production", ".").Output()
    pkgs := lines(string(out))
    for _, p := range pkgs {
        if matchPrefix(p, forbiddenPrefixes)   // plan §6 M0 的 9 条名单
            t.Errorf("GUI 闭包含禁止包: %s", p) }
    // application 白名单例外
    if overWhitelist(p, []string{"seelex/application/input", "seelex/application/observability"}) ...
    // ratchet（数值实现后在常量表写死）
    assertLE(t, repoPkgs, ratchet.repoPkgs)
}
```

### 4.2 M0 变异自证（双向日志）

```text
① 变异：在 gui/driver_deps.go 临时加 `import _ "github.com/.../backend/engine/plugin"`
   → SEELEX_DEP_GATE=1 go test → 必须 FAIL（日志留档）
② 恢复：git checkout -- gui/driver_deps.go
   → SEELEX_DEP_GATE=1 go test → 必须 PASS（日志留档）
```

### 4.3 M1 startup 拆包伪代码

```go
// internal/startup/flags/flags.go —— flags 成为新 owner
type Flags = flagspkg.Flags             // 旧根 alias（单层）
func BindFlags(fs *flag.FlagSet) *startupflags.Flags   // 旧根转发 → startupflags.BindFlags
// internal/startup/pluginconfig、enginepaths 按归属划分搬文件，函数体不变
// 判据：config-加载面（账号档、搜索、Store 资料）不允许进入 flags/launch
```

### 4.4 M4 import 映射伪代码（E 代理唯一允许的编辑形状）

```go
// gui/bridge.go
- "github.com/RedHuang-0622/seelex/application"
+ "github.com/RedHuang-0622/seelex/kernel/event"
+ contract "github.com/RedHuang-0622/seelex/contract/protocol"
// 类型限定名机械替换:
//  application.Event → event.Event; application.Snapshot → contract.Snapshot ...
// 禁止：重命名导出符号外面的字段/方法、改 json tag、新建 DTO
// 若发现 application.X 并非 alias 而是行为函数 → 停止，报告归属裁决（AGENTS §9）
```

### 4.5 M5 根入口伪代码

```go
// main_serve_gui.go  //go:build gui
func serveTopology(f *startuplaunch.Flags) error {
    if f.Topology != TopologySplit { return err明确("GUI 产物只支持 -topology=split") }
    return supervisorapp.RunWithFrontends(ctx, SupervisorOptions{Frontends: []string{"gui"}})
}
// main_serve_default.go  //go:build !gui → 既有 mono/split + tui/headless 分支，零语义变化
// main.go：只保留 flags → parse → pprof → version → serveTopology → shutdown 五步
```

### 4.6 改动文件全景（预估）

| 批次 | 新增 | 修改 | 删除 |
|---|---|---|---|
| 1-A | `test/gui_dependency_budget_test.go` | — | — |
| 1-B | `internal/startup/{flags,launch,pluginconfig,enginepaths}/*.go` + 各 README | `main.go`/调用方 import 改指向新包；`internal/startup/README.md` | — |
| 1-C | — | entry 五文件加 tag/搬家 | —（test_facade 迁 _test） |
| 2-D | `internal/hubstate/**`、`driver/hubhost/**`、（可选 `internal/process`） | `boot/hubapp/**`、`boot/sessiondapp/hostsock.go`（搬走）、`boot/supervisorapp/**`、`contract/hub` 常量、`internal/buildinfo` | `boot/sessiondapp/hostsock.go` 旧位（搬家） |
| 2-E | — | `gui/{bridge,view_stream,driver_deps,shutdown}.go` | — |
| 3-F | `main_serve_gui.go`、`main_serve_default.go` | `main.go` 收敛五步 | — |
| 3-根 | `batch-log.md`、最终报告 | `gui/README.md`、相关模块 README、compat 面收敛 | M1-M5 旧 alias |

### 4.7 接口契约（稳定的对外承诺）

```text
1. CLI：--version / --diagnose / -topology / -frontend 的语义与错误文案逐字兼容；
   GUI 产物新增唯一显式错误：“GUI 产物不接受 -topology=mono”（或 plan 定稿文案），可测。
2. wire：Wails 反射到的 JSON 字段（Snapshot/Message/PerfStats/Account*）零变化——
   因为旧 application.* 定义本来就是 alias，照抄映射即可；前端 reducer 不动。
3. hub/sessiond 协议：hostsock 的 JSONL 帧（hello/call/respond/kill）保序保语义，只搬家不改帧。
4. 存储：`.seelex` 数据根、hub state 文件格式、install id 推导算法不变。
5. ratchet 契约：门禁测试文件中的禁止名单+白名单+ratchet 常量表是唯一的"结构宪法"，
   变更必须同时过 M6 收口评审。
```
