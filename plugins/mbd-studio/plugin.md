---
schema_version: 1
name: mbd-studio
description: 基于模型的设计（MBD）：Modelica 系统建模与仿真 + FreeCAD 机械 CAD 出图，两者共用一套参数与校验口径
include: [switch_plugin, switch_mode, get_time, read_file, grep_search, glob, "write*", "edit*", bash]
exclude: []
mcp_servers:
  - name: model
    transport: stdio
    command: ./bin/mbd-bridge
    args: ["omedit"]
  - name: cad
    transport: stdio
    command: ./bin/mbd-bridge
    args: ["freecad"]
---

# MBD Studio

基于模型的设计（Model-Based Design）垂直面：**先用 Modelica 把系统行为算清楚，再用 FreeCAD
把结构画出来**。两条能力共享同一份参数、同一套量纲与校验口径，不是两个互不相干的工具箱。

## 为什么合在一起

MBD 的工作顺序天然是"行为 → 结构"：先定传递函数、时间常数、负载，再把它们变成壁厚、孔位、
轴径。分开时最容易出的错是**两边参数各写一份、漂了没人发现**；合在一个插件里，Skill 才能
要求"结构尺寸必须回指模型参数"。

## 两个能力面

| 面 | Skill | 入口 |
|---|---|---|
| 系统建模与仿真 | `$modelica` | OMEdit 内建 MCP（经 `bin/mbd-bridge omedit`） |
| 机械 CAD | `$cad-core` 及 `cad-*` 族 | FreeCAD MCP（经 `bin/mbd-bridge freecad`）+ FreeCADCmd 批处理 |

工具名带前缀：两个 server 都在时是 `mbd-studio__model__*` 与 `mbd-studio__cad__*`。

## 外部依赖与本机配置

依赖两个本机安装。**缺一个不会让插件装不上**：对应的 server 退化成空工具面，并在
`initialize.instructions` 里说明缺什么。

- **OpenModelica**（含 OMEdit）
- **FreeCAD** + `freecad-mcp`（xmlrpc 模式下需先启动 FreeCAD；未启动时 cad 面自动降级）

配置在插件目录的 `mbd-studio.local.yaml`，首次使用由桥接程序探测生成：

```yaml
install_path: 'C:\Program Files\OpenModelica1.27.1-64bit'   # OpenModelica
omedit_exe: ''          # 可省略，默认 <install_path>/bin/OMEdit[.exe]
mcp_port: 3000
freecad_mcp: 'C:\Users\me\anaconda3\Scripts\freecad-mcp.exe'
freecad_args: ["--mode", "xmlrpc"]
tools: []               # 留空 = 内置 10 个建模工具
```

路径写 YAML 单引号或裸值；双引号里反斜杠是转义符。

## 工作纪律

1. **先行为后结构**：先用 `$modelica` 定参数与曲线，再用 `$cad-core` 出图；不要用几何反推行为。
2. **参数单一事实源**：结构尺寸的取值要能指回模型参数，并在交付说明里写出这层对应关系。
3. **两边都要过校验**：Modelica 看稳态/量级/守恒；CAD 看体积、质心、包围盒与最小壁厚。
4. **批量走脚本**：CAD 超过 10 次 MCP 调用就切 `cad_batch.py`；仿真要扫参数就走命令行而非
   交互式 MCP（见 `$modelica` 的"何时不要用本插件"）。

## 维护

- 桥接源码 `infra/mbd-bridge`，发布时编译进 `plugins/mbd-studio/bin/`。
- 插件本机配置与 `bin/` 不入库（见 `.gitignore`）。
- `cad-*` 七个 Skill 原属独立插件 `freecad`（2026-10-05 并入 hardware，2026-12-03 并入本插件），
  正文仅改路径口径，内容逐字节保留。
