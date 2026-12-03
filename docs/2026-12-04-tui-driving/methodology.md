# TUI 驱动测试方法论（交接）

日期：2026-12-04
适用：任何"要证明某能力在真前端里能用"的验收，尤其是插件、MCP、工具面这类跨层链路。
事实来源：2026-12-03/04 把 `mbd-studio` 插件从单元测试一路验到 TUI 实机的全过程。

## 0 一句话

**不要在单元测试里假装验收。** 分层验证：契约单测 → 端口/装配级（不接 LLM）→ 真引擎单回合
→ 真 TUI 驱动。每上一层只引入一个新的不确定源，上一层必须已经绿。

## 1 分层与各层该证明什么

| 层 | 手段 | 能证明 | 不能证明 |
|---|---|---|---|
| L1 契约单测 | `go test ./<pkg>` | 解析、过滤、幂等、失败语义 | 装配是否正确、工具是否可见 |
| L2 装配级 | `newTestRuntime` + `AttachMCP` + `DispatchVisibleTool`（临时探针测试，跑完删） | manifest→loader→spawn→注册→派发 全链 | LLM 是否看得到、前端是否消费 |
| L3 真引擎单回合 | `-frontend backend -backend-prompt`（已退役）或 headless 驱动 | 真实模型 + 真工具 | 前端 UI 行为 |
| L4 真 TUI | pty 驱动（本文 §3） | 输入、审批、渲染、会话生命周期 | 仅能抽查，不能回归全量 |

L3 在当前产物里已退役（split-only），所以 L4 是唯一"真前端"验证手段——这正是要写优化议案的
原因（见 `proposal.md`）。

## 2 环境隔离（不污染、不互相踩）

```powershell
$env:SEELEX_HUB_STATE_DIR = "<run>/hub-state"   # endpoint/锁文件按此派生 install_id
<seelex.exe> -store "<run>/sessions" -plugins plugins -permission full
```

- **必须隔离 state 目录**：默认 `%AppData%\seelex\hub` 与别的实例共用。
- **`-store` 也要隔离**：否则测试会话会出现在用户的会话列表里。
- **管道名是全局的**（`\\.\pipe\seelex-hub`，`internal/hubwire/wire_windows.go:88`）：
  两个栈不能共存，第二个 frontend 会连到第一个 hub 并报
  `HUB_MISMATCH: install_id ... 与本板 ... 不一致`。跑之前确认没有别的 seelex 栈在跑。
- **进程只能按 PID + 可执行路径停**。机器上常有多套并行任务（`Temp\seelex-tui-run\...` 与
  `Temp\seelex-split\...` 同时存在过）。判定式子：
  `Get-CimInstance Win32_Process | ? { $_.ExecutablePath -like '*<我的构建目录>*' }`。
  绝不按 `Name -like 'seelex*'` 批量杀。

## 3 用真 pty 驱动 TUI（这是唯一能拿到键盘事件的方式）

管道喂 stdin 不行：bubbletea 会把字节当键盘事件，但只有真控制台/pty 才会进入交互循环；
用管道时你只能看到启动画面然后挂住。

```python
from winpty import PtyProcess          # pywinpty
p = PtyProcess.spawn([exe, "-store", store, "-plugins", "plugins", "-permission", "full"],
                     cwd=repo, env=env, dimensions=(45, 140))
```

要点，逐条都是踩过的坑：

1. **首屏是欢迎页**：必须单独发一个 Enter（`"\r"`）"enter to start"，**不能**和 prompt 一起发——
   第一段输入会被当成启动键吞掉。
2. **长文本会被折叠成粘贴**：TUI 的 `checkPaste` 把长文本/多行折成 `[Pasted text #N]`，
   紧随的第一个 Enter 被吞。对策：**分片打字**（8 字符/片，60ms 间隔），或发两次 Enter。
3. **`/命令 参数` 会弹建议列表**，Enter 被用来选建议而不是提交。对策：不要依赖 `/plugin`
   这类带参数的命令；让模型在对话里调工具，或发两次 Enter。
4. **审批卡不是自动过关的**：`-permission full` **不放行** Proc/Dangerous 工具（MCP 工具都是）。
   卡片出现时发数字键 `1`/`2`（`tui/dialog.go` 里数字直接 resolve），`2`=始终允许。
5. **检测必须只看当前帧**：累计转录里旧审批卡会永久命中，导致每轮都乱按键。按
   `\x1b[2J` 切最后一帧再匹配。
6. **回合结束的判据是状态栏**：运行中 `Ctrl+C stop`，空闲 `Ctrl+C copy`；先见到 stop 再回到
   copy 才是"这一轮跑完了"。
7. **退出**用 `Ctrl+Q`（`\x11`）；`esc` 在审批卡里是"拒绝/取消"。

## 4 事实来源：会话落盘，不是屏幕

屏幕是渲染结果，会截断、会重绘、丢历史。**验收判据必须从会话记录读**：

```
<store>/sessions-json/project-<hash>/session-<id>/message/message_*.jsonl
```

每行一条消息（`system`/`user`/`assistant`/`tool`），`tool` 行就是工具结果本体。
把它导成 `role :: 内容前 200 字` 的摘要，一眼就能看出：切插件成功没有、工具调没调到、
报的是 `unavailable in toolset epoch 0` 还是 OMEdit 的真回答。

配套日志：

- `<store>/logs/tui-frontend-<date>.log`：hub 拉起、endpoint、会话读面。
- `<store>/runtime/logs/sessiond-launch-<date>.log`：**插件加载、MCP attach、
  动态工具声明**都在这里（`mcp server attached server=... tools=N`）。
  插件"注册成功但 agent 看不见"这类问题，只有这份日志能一眼分开"没附加"与"附加了但被过滤"。

## 5 判据设计（避免自欺）

- **每层都要有一个"会红的反例"**：空板首启、依赖缺失降级、白名单外工具被拒——
  这些不是边界补充，它们正是缺陷最容易藏身的地方。这轮三个缺陷全是靠"反例先红"暴露的。
- **区分三种失败**：没注册（unknown tool）/ 注册了但不可见（`unavailable in toolset epoch N`）/
  调到了但外部依赖拒绝（`Error: No active model`）。三者根因完全不同，报告里必须写明是哪一种。
- **不要把"降级"当成"通过"**：`cad` 面 0 工具是**正确行为**（FreeCAD 未运行），要单独说明，
  不能算作"CAD 验证通过"。
- **屏幕信号只用于驱动，不用于判定**：可以用"允许执行"驱动按键，但"是否成功"必须落到
  session 记录或日志上。

## 6 模板（可直接复用）

```python
# 1) 起进程（隔离 env/store）
# 2) sleep 8 → 发 "\r" 关欢迎页
# 3) 分片打 prompt → 等 0.8s → "\r" → 0.6s → "\r"
# 4) 循环：当前帧含"允许执行" → 发 "1"（或 "2"），冷却 2.5s
#          当前帧含 "Ctrl+C stop" → running=True
#          running 且含 "Ctrl+C copy" 且稳定 12s → 结束
# 5) 发 "\x11" 退出；从 sessions-json 读判据
```

配套的驱动器实现见本次会话产物（`drive_tui.py`），但它只是**临时脚本**，不进仓库；
是否沉淀为正式工具由 `proposal.md` 的 P1 决定。
