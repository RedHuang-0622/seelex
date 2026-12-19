---

name: "modelica"
description: "OpenModelica 建模与仿真：在用户正在预览的 OMEdit 会话里读/改模型、调参数、重仿真、取曲线与预览图。凡涉及 Modelica 建模、参数整定、仿真结果核对，先读本技能。"
runtime: external
requires: [omc, omedit]
---

# OpenModelica 建模

能力来自 OMEdit 内建 MCP（经插件内 `bin/mbd-bridge omedit` 转 stdio）。
工具名可能带 `mbd-studio__model__` 前缀（同插件的 `cad` server 也在时会加），按后缀匹配即可——
下文写 `activeModel` 指的是列表中以它结尾的那个工具。

**改的是用户窗口里
正在预览的那份模型**，改完立刻可见，不需要让用户手动 Reload。

## 先看清现状，再动手

1. `activeModel` → 用户此刻在看哪个模型。空结果说明没有激活的模型，先问用户。
2. `listComponents` → 模型里有谁（实例名 + 类名）。
3. `listComponentParameters` → 目标组件的参数名、类型、当前值。**参数名以这里为准**，
   不要凭 MSL 版本记忆猜（`Basic.EMF` vs `Basic.RotationalEMF` 这类改名很常见）。

## 两条改法，别混用

| 意图 | 工具 | 代价 |
|---|---|---|
| 只改数值（增益、时间常数、初值） | `setElementModifierValue` → `resimulate` | 不重编译，秒级 |
| 加/删组件、改连接、改方程 | `getSourceCode` → 改文本 → `setSourceCode` → `simulate` | 重编译，十秒级 |
| 画布外观 | `plot` / `classDiagram` | 即时 |

`simulate` 用模型自带 experiment 注解的参数；要改 stopTime 就先改注解再 `simulate`。
`resimulate` 只接受**数值**覆盖，键是变量/参数名（可带点号，如 `pid.k`）。

## 建模流程（从零写一个模型）

1. 先写完整源码，用 `setSourceCode` 一次写入——不要在 GUI 里逐个 `addComponent` 试错，
   连接关系错了加进去更难排查。
2. `simulate`。失败时读返回的诊断：`kind=lookup` 是类名/库名错，`balance` 是方程数与未知数
   不匹配，`connect` 是连接器类型或因果颠倒。
3. 结果正常后，把关心的变量用 `plot` 画出来，再向用户汇报。

## 物理校验清单（编译通过 ≠ 模型对）

模型能编译、能跑、甚至 `steady=true`，都可能物理错误。交付前至少做一项：

- **稳态核对**：静态输入下的终值应当有闭式解。例：一阶系统终值 = 输入；弹簧-质量系统
  位移终值 = F/c。
- **量级核对**：特征时间 ≈ 1/ωn、超调 ≈ exp(-πζ/√(1-ζ²))，算出与仿真对比。
- **连接型核对**：串联还是并联。弹簧与阻尼接成串联时，"速度稳态 = F/d" 是假稳态，
  弹簧永不参与——编译不报错，只能靠量级发现。
- **守恒核对**：能量/质量/电荷的流入流出。

发现不一致时，先怀疑拓扑，再怀疑参数，最后才怀疑求解器。

## 结果读取

- `plot`/`classDiagram` 返回的是**图片**，桥接已落盘，结果里是 `[image saved] <path>`。
  用 `read_file` 读不了图；需要数值就用 `simulate` 的结果变量或让用户在 GUI 里看。
- 大结果不要在对话里展开。需要精确数值时，写一个小脚本读结果文件，只回摘要。

## 常见坑

- **参数名写错不报错**：仿真进程静默忽略未知覆盖，桥接层把它转成 `kind=override` 失败。
  看到这个错误就是名字错了，用 `listComponentParameters` 重新确认。
- **`omedit.ini` 会被 OMEdit 退出时重写**：`[modelContextProtocol]` 会丢。桥接启动前会重写，
  但如果用户抱怨"MCP 又连不上了"，先看桥接的 stderr。
- **改了源码但没生效**：`setSourceCode` 是整类替换，必须给出完整 `model ... end X;`，
  局部片段会替换掉整个类。
- **重复起窗口**：已有 OMEdit 但没开 MCP 时，桥接会再起一个实例；提醒用户关掉旧窗口。
- **Windows 路径**：配置里用单引号或裸值；双引号中的反斜杠是转义符。

## 何时不要用本插件

- 批量参数扫描、蒙特卡洛、需要脚本化几十次仿真 → 用 `omc` 命令行（`buildModel` 一次 +
  exe `-override` 重跑），交互式 MCP 一次一调不适合。
- 纯文件转换、无 GUI 出图 → 同上。
