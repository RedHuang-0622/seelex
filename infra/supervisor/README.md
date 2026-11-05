# infra/supervisor — 生命周期编排面

谁该活着、谁先谁后、失败了怎么退。**只有本包做决定**，别处只做运输与转发。

## 三层分工

| 层 | 位置 | 允许做 | 不允许做 |
|---|---|---|---|
| 编排面 | `infra/supervisor/**`（本包） | 开机扫描、建现场、顺序、超时、回退、幂等、留痕 | 连板子、起进程、认识线上方法名 |
| 传输面 | `boot/supervisorapp/supervisor_transport.go` | 连板子、起宿主、按 pid 造句柄、把动作翻译成线上形状 | 决定"什么时候做"、逐个会话循环 |
| 驱动侧 | `boot/supervisorapp/supervisor_ports.go` | 转发 `Ready` / `Send` / `Presence` | 任何 `if` / `for`（判据：AST 零控制流） |

**级联不向驱动侧分写**：驱动侧写不出"先 A 后 B、A 失败就退"。
反向判据是 `test/supervisor_driver_side_test.go`（零控制流 + 动作词表必须被传输面穷尽覆盖 + 线上方法名只在一处翻译）。

## 三条判据

1. **开机扫描幂等**：同一份会话目录重复跑，不重复拉起、不重复建现场。
   两条判据任一成立就跳过：①台账里的 pid 还活着；②板上已有承载行。
   进程死了再开一次会补现场——那是恢复，不是重复。
2. **失败分级**（C10）：板子不可用 = 关键失败（不进扫描）；单会话起不来 = 该会话回退
   （杀进程 + 台账不留痕），其余照常，最后汇总成一个错误。
3. **收尾顺序固定**：一条 `board.shutdown` 动作 → 逐宿主等退出（超时才强杀并留痕）→ 板子。
   反过来会得到"板子已声明关了、宿主还在往它写"。

## 依赖纪律

本包只依赖标准库：不 import `store`（会话目录按只读文件系统事实读 `project-*/session-*/metadata/guide.json`）、
不 import `application/backend`（`test/driver_imports_test.go` 的 `TestSupervisorPackageStaysOutOfOwnerLayers`
钉传递闭包）、不 import `contract/hub`（`test/infra_imports_test.go` 的 `TestInfraDoesNotImportContractHub`），
所以动作词表是本包的一份枚举（`actions.go`），由 `test/` 对齐线上方法名。

## mono 专有（**不在本包**）

进程内引擎的存活、`--idle-exit` 自退、前端保活：只在 mono 拓扑成立，split 里没有对应物
（空闲只休眠、不主动退出，D27）。

## 怎么跑判据

```powershell
go test ./infra/supervisor/ -count=1 -v      # 真进程用例（不需要先构建 infra 产物）
go test ./test/ -run 'Supervisor|Infra' -count=1 -v
```
