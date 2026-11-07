## 1. M0-M6 依赖图与批次划分

### 1.1 里程碑 DAG

```text
M0 ──┬──> M1 ──┬──> M5 ──> M6
     ├──> M2 ──┘  (M5 还依赖 M3-lite 与 M4 的接线前提)
     └──> M3 ──┬──> M5
             M4 ──┘
```

线性表达：`M0 → {M1, M2} → {M3, M4} → M5 → M6`。M3 与 M4 互不依赖；M5 依赖 M1 + M3 全绿（M4 可并行收尾，最终接线归 F 批次）。

### 1.2 里程碑 → 领域归属 → 边界

| 里程碑 | 领域 | 独占文件面 | 上游依赖 | 下游 |
|---|---|---|---|---|
| M0 | 门禁/质检（安检门） | `test/gui_dependency_budget_test.go`、`docs/2026-11-06-gui-dependency-pruning/baseline*` | 无 | 所有 |
| M1 | startup（配电箱） | `internal/startup/**` | 无 | M3、M5 |
| M2 | frontendapp/entry（大门） | `boot/frontendapp/entry/**` | 无 | M3、M5 |
| M3 | supervisorapp（司机长）+ hubstate + hubhost | `boot/supervisorapp/**`、`boot/hubapp/**`、`boot/sessiondapp/hostsock.go`、`internal/hubstate/**`（新）、`driver/hubhost/**`（新）、`internal/process/**`（若迁 ProcessAlive） | M1、M2 | M5 |
| M4 | gui（驾驶舱） | `gui/**`（仅 4 个生产文件 + 类型 import 映射） | 无硬依赖（可与 M1-M3 并行，排在批次 2 只为避开 M2 的 entry 面） | M5 |
| M5 | 根入口（总装台） | 仓库根 `main*.go` | M1、M3、M4 | M6 |
| M6 | 收口（根 Agent） | M1-M5 遗留 alias、README、最终报告 | 全部 | — |

### 1.3 可并行且不冲突的工作项

| 并行组 | 成员 | 冲突核验 |
|---|---|---|
| 组 P1 | M1（B）、M2（C） | B 只写 `internal/startup`，C 只写 `boot/frontendapp/entry`，零交集；共同触达面是"闭包结果"，由 M0 门禁统一裁判 |
| 组 P2 | M3（D）、M4（E） | D 面 `boot/{supervisor,hub,sessiondapp} + internal/hubstate + driver/hubhost` 与 E 面 `gui/**` 零交集 |
| 组 P3 | M4（E）可与批次 1 尾部并行（备选） | E 只动 `gui/**`，与 B/C 无文件交集；但为简化验收序，默认仍排批次 2 |
| 不可并行 | M5（F） | 触达 `main*.go` + 最终接线，与所有批次有瓜葛；单独排 |
| 组内例外 | M0（A） | A 先落红基准（默认 skip，不牺牲 CI），随后在批首串行收尾验收 |

### 1.4 批次划分（子代理派遣）

```text
批次 0（根 Agent，前置）
  └─ 用户 Gate 确认 goal → 记录基线分支与当前 git 状态（不代用户 commit）

批次 1（最多 3 路并行：A | B | C）
  A: M0 门禁测试 + 基线记录（先落红基准文件，验收时展示红→绿与变异自证）
  B: M1 startup 拆分包（flags/launch/pluginconfig/enginepaths）
  C: M2 entry 标签隔离（TUI/headless 移出 GUI 闭包）
  共同禁令：不改 main.go；不删旧 alias；不改 gui/**；不动 sessiond/hub 依赖

批次 2（批次 1 验收后，2 路并行：D | E）
  D: M3 hubstate + hubhost + supervisor-lite + 启动常量下沉
  E: M4 gui 类型来源映射（4 个生产文件 import/限定名替换）
  共同禁令：host transport 只能有一份实现；E 不复制功能函数；D 不在 store/root 留第二份

批次 3（批次 2 验收后串行）
  F: M5 纯 GUI 入口（main_serve_gui.go / main_serve_default.go）
  根 Agent: M6 收口（alias 清理、README、最终体积/闭包对照报告）

每批之后由根 Agent 冻结验收（§2.4 门禁清单），未验收不派下一批。
```

### 1.5 目标依赖形状（改后）

```text
main GUI entry
  -> main_serve_gui.go (tag: gui)
       -> boot/supervisorapp (lite)
            -> boot/frontendapp/entry/gui (tag: gui)
                 -> gui
                      -> driver/hubclient, driver/port
                      -> contract/*, kernel/event
                      -> Wails / systray / driver/*
            -> internal/hubstate, driver/hubhost
            -> internal/startup/flags, internal/startup/launch
```

禁止边（写进门禁，命中即红）同 plan §11。
