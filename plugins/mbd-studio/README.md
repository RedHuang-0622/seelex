# Plugin mbd-studio

## 生态位

基于模型的设计（Model-Based Design）垂直面：**Modelica 系统建模与仿真** + **FreeCAD 机械 CAD**，
两条能力放在一个插件里，因为 MBD 的工作顺序就是"先算行为、再画结构"，参数与校验口径必须是同一份。

主要调用方：激活本插件的 Seelex 会话（含派发到 `cad-eng` 之类角色的 teammate）。
前身是两个独立插件 `hardware`（2026-10-05 由 `freecad` 并入）与 `openmodelica`（2026-12-03 落地），
2026-12-03 合并为本插件。

非职责：不做电路/PCB/固件（原 `hardware` 曾预留这些方向，未落地，合并不代表已实现）；
不托管 OpenModelica / FreeCAD 安装；不把建模结果自动转成 CAD 实体（那是一次需要人确认的语义映射）。

## 能力结构

| 目录 | 职责 |
|---|---|
| `modelica/` | Modelica 建模与仿真 Skill：OMEdit MCP 用法、物理校验清单、常见坑 |
| `cad-core/` | FreeCAD document、primitive、boolean、transform、array、export、inspect 基础函数 |
| `cad-batch/` | JSON 驱动的批量建模兜底路径 |
| `cad-boolean/`、`cad-fillet/`、`cad-inspect/`、`cad-repair/`、`cad-template/` | 领域工作流 Skill 与脚本 |
| `plugin.md` | 工具白名单（include）、两个 MCP server 声明、路径口径 |
| `bin/mbd-bridge` | 桥接程序（发布时注入，不入库）：`omedit` 模式接 OMEdit MCP，`freecad` 模式拉起 FreeCAD MCP |
| `mbd-studio.local.yaml` | 本机配置（运行时生成，不入库）：安装路径、端口、freecad-mcp 路径、工具白名单 |

## 数据流

```text
模型面：agent → Seelex mcp(stdio) → bin/mbd-bridge omedit → OMEdit Streamable HTTP → 用户预览中的模型
结构面：agent → Seelex mcp(stdio) → bin/mbd-bridge freecad → freecad-mcp → FreeCAD
批处理：agent → bash → FreeCADCmd cad_batch.py → STEP/STL
```

## 降级链（CAD）

```mermaid
flowchart LR
    TASK["CAD 任务"] --> MCP["MCP 交互探索<br/>逐步建模与 inspect"]
    MCP -->|调用过多 / 连续超时| BATCH["cad-batch<br/>JSON 驱动批量建模"]
    BATCH -->|批量仍不可用| HEADLESS["headless FreeCADCmd 脚本"]
    MCP --> SKILLS["领域 Skill<br/>boolean / fillet / repair / template"]
    BATCH --> SKILLS
    HEADLESS --> EXPORT["产物导出：STEP / STL"]
    SKILLS --> EXPORT
    EXPORT --> VERIFY["cad-inspect 校验"]
```

建模面没有对应降级链：OMEdit MCP 不可用时，`$modelica` 会退到"告诉用户缺什么"，
不假装能用命令行替代交互式改模型。

## 依赖方向与依赖缺失语义

`plugin/mcp → bin/mbd-bridge → 外部进程`。两个 server 都由同一个二进制按 `args[0]` 分派。

**关键约束**：一个 MCP server 附加失败会让整个插件回滚（`manager.attachLocked` 全有或全无）。
因此两个模式在依赖缺失时**不退出**，而是以空工具面响应 `initialize`（`instructions` 里写明缺什么）。
否则"没装 FreeCAD"会连带把建模能力也关掉。

## 本机配置

`mbd-studio.local.yaml`（首次使用由 `mbd-bridge omedit` 探测并生成）：

```yaml
install_path: 'C:\Program Files\OpenModelica1.27.1-64bit'
omedit_exe: ''
mcp_port: 3000
freecad_mcp: 'C:\Users\me\anaconda3\Scripts\freecad-mcp.exe'
freecad_args: ["--mode", "xmlrpc"]
output_dir: ''
tools: []
```

- 路径用 YAML 单引号或裸值；双引号中的反斜杠是转义符（`"C:\Program Files"` 会解析失败）。
- `freecad_mcp` 为空时 `cad` server 退化为空工具面，CAD 仍可走 `cad-batch` + `FreeCADCmd`。
- `--mode xmlrpc` 下 `freecad-mcp` 依赖**正在运行的 FreeCAD**（XML-RPC 9875）。桥接会先探测该端口；不可达就直接降级并说明，而不是让子进程崩掉、拖垮整个插件的附加。

## 并发、存储与安全

- 桥接单 goroutine 串行转发；图片落盘到 `output_dir`（默认系统临时目录），不写外部安装目录。
- FreeCAD 脚本的输入 JSON、输出 STEP/STL 与临时文件必须限制在 project/artifact scope。
- `mbd-bridge omedit` 会幂等写 OMEdit 的 `[modelContextProtocol]`；OMEdit 退出时会重写该文件并丢节，
  所以每次启动前重写是常态。

## 扩展方式

- 新增 CAD 领域 Skill：在插件根建 `<skill-name>/SKILL.md`，目录名匹配 `^[a-z0-9][a-z0-9_-]*$`。
- 调整建模工具面：改 `infra/mbd-bridge` 的 `DefaultTools` 或本机配置 `tools`，同步 `$modelica` 表格。
- 新增 MCP server：在 `plugin.md` 的 `mcp_servers` 加一条并指向 `./bin/mbd-bridge <mode>`，
  同时在桥接里实现该模式；不要另起一个二进制。

## Review 指南

- 两个 server 是否都能在依赖缺失时降级为空工具面（否则整个插件回滚）。
- `command` 是否仍是 `./bin/...` 相对路径（不得写开发机绝对路径）。
- CAD 脚本是否 headless、确定性、显式产物路径；循环里是否避免 recompute。
- 输入/输出是否限制在 project scope；是否把本机路径写进仓库文档。
- include/exclude 是否覆盖预期工具面；manifest 名称与目录名是否一致。

## 验证

```text
plugins_list / plugins_reload      # 运行树：mbd-studio 应带 cad-* 与 modelica 两个 Skill 族、两个 MCP server
go test ./test/ -run 'MBDStudio|OpenModelica' -count=1
go test ./infra/mbd-bridge/... -count=1
```

Python/FreeCAD 与 OpenModelica 都属外部安装，普通 Go CI 只验证目录、manifest、Skill 契约与桥接单测。
