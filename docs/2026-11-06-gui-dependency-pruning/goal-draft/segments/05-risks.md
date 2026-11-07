## 5. 风险、回滚与降级方案

### 5.1 风险登记表

| # | 风险 | 触发信号 | 等级 | 预防/处置 |
|---|---|---|---|---|
| K1 | GUI 生产代码真用 `application.Service` 方法，contract 替代不了 | M4 扫描出现行为函数（非 alias） | 高 | 触即停（plan §12.1）：报告冲突与候选，不造第二实现 |
| K2 | supervisor 甩开 hubapp/sessiondapp 后缺 endpoint/lock/transport 对等能力 | 编译失败/`--diagnose` 快照变化 | 高 | hubstate/hubhost 先搬家再断线；对等能力缺失 → §5.4 停止评审 |
| K3 | Wails 反射类型因换 import 改变 wire | 前端 JSON 快照 diff | 高 | M4 约束"仅改限定名"；快照对照门禁；不一致即回滚本 commit |
| K4 | M0 门禁长期红污染 CI 与并行批次 | 批次 1 期间 `go test ./...` 红 | 中高 | skip 默认态 + 批次验收显式开（§2.5） |
| K5 | `split_frontend.go`（无 tag）隐藏第二污染边 | M2 后 tui/charmbracelet 仍有命中 | 中 | C 代理先核 import；漏网→补拆 |
| K6 | `internal/startup` 现存未列文件（exe/modes/deepseek）落位争议 | B 代理报告未定义区 | 中 | R2 已给缺省归属；争议→根 Agent 裁决 |
| K7 | 体积未随包数下降（未识别总闸门） | M4/M5 后闭包仍>600 包 | 中 | `go list` 差异二分定位新闸门，回 M1 式拆分 |
| K8 | 单一实现违规（ProcessAlive/transport 第二份） | grep 出两份同名实现 | 中 | D 代理交付必须附删除清单；违者退回 |
| K9 | 子代理越锁表改文件 | `git diff --stat` 越界 | 中 | 冻结验收第一步核对；越界文件单独回滚 |
| K10 | Windows `CGO_ENABLED=0` 下 race 假声明 | — | 低 | 本目标只做 `go list`/构建/体积；不做 race 声明 |

### 5.2 回滚方案（按 commit 对应里程碑）

```text
回滚规则：只回滚"最后一批"，不回滚已通过验收的批次；
不复活任何已删除的第二实现（alias 已归零的不再补回）。
M1 → 回 internal/startup 新包 + 调用方 import（旧根导出面原样，历史绿）
M2 → 回 build tag 与文件迁移，恢复多前端 entry
M3 → 回 hubstate/hubhost 搬家（旧位置实现仍在 git 历史；不复制）
M4 → 回 gui import 映射（类型来源还原）
M5 → 回 main 入口三文件，恢复 mono 分支
每个 commit 前保留闭包快照与体积日志，回滚后重跑快照对照证明"回到验收点"
```

### 5.3 降级方案（达不到时）

1. **体积不达标**（>27 MiB 但依赖面已全绿）→ 降级目标为"依赖面验收通过 + 体积记录在案"，体积另立后续工作项；不虚报。
2. **M3 对等能力不全**（K2）→ 降级为保留 supervisor 对 hubapp 的最小 alias import，序列为"M5 依旧落地 + alias 挂删除里程碑"，M6 记回欠账。
3. **M4 出现行为函数**（K1）→ 降级为白名单临时含 `application` 指定聚合包（明示、挂删除里程碑），engine/backend/store 严禁回潮。
4. **变异自证不红**（门禁失灵）→ 停批：先修扫描路径，再谈绿。

### 5.4 停止并汇报条件（对齐 plan §12）

1. K1 命中 → 修不了就直接汇报候选方案；
2. K2 的对等能力拼图缺失 → 汇报冲突与两条候选（补对等实现或缩小 M3 范围）；
3. tui/headless 测试被迫进 GUI 生产闭包 → 汇报；
4. Wails wire 变化无法用限定名映射保住 → 汇报 + 回滚 M4；
5. 第一轮拆包后包数/体积零下降 → 汇报新总闸门位置。
