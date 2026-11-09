# WP-4：frontends-hub-sessiond 单机伪分布式 agent harness 冒烟测试（G4）

> 规格来源：用户 2026-11-08 口述方法论，**逐字为权威规格**（覆盖本文档此前的"读数表"版本）。
> 执行器策略（用户裁决）：**opencode 能代劳则 opencode 代劳，否则调度层亲自做**；WP-1/2/3 同此策略。
> 自动化替换许可：§六允许把探针字段替换为现有 harness 的 stream-json / PTY snapshot 断言——这是 opencode 可代劳的依据（TUI pane 观察按 PTY snapshot 断言执行）。

## 用途

frontends-hub-sessiond 微服务拆分的单机伪分布式 agent harness 冒烟测试。

## 执行方式

严格按阶段 1→10 顺序执行；每个检查点只输出 PASS / FAIL / BLOCKED；只记录动作、探针原样关键字段、异常形态、原始错误日志；不得作语义解释性发挥。

单机伪分布式边界：同一主机上 frontends / hub / sessiond 为独立进程、独立端口、独立日志；**不得用进程内状态、单侧日志、TUI 列表可见性替代跨服务探针证据**。

## 一、执行宪法（先于所有用例，违反任一即整体无效）

0.1 禁止修改任何代码、配置、数据文件或数据库。
0.2 禁止跳过失败用例继续执行。任一阶段出现 FAIL 或 BLOCKED，立即停止后续阶段，只记录当前阶段现象与已执行步骤。
0.3 每个检查点只回答布尔值 PASS / FAIL / BLOCKED；不写"看起来正常""应该没问题""大致可用"。
0.4 所有等待必须有明确上限：流式/工具调用 30s；teammate 返回 15s；subagent 请求出现 10s；board 消项 5s；hub 注册/心跳同步 30s，心跳周期 10s；首 chunk 30s。超时即 FAIL，不得继续等待，不得在未达上限前手动取消并判"无返回"。
0.5 探针输出必须原样记录关键字段：frontend_id、registration_id、heartbeat_seq、online_status、route_entry、session_id、project_id、turn/step、chunk sequence、tool name、request_id/run_id、teammate_id、subagent_id、snapshot_version、pane 标识。不接受"内容正常"等模糊结论。
0.6 TUI split 的每个 pane 视为独立观察面；左右 pane 操作与探针不得在同一观察窗口混记。headless 与 TUI 探针分别记录，不得混记。
0.7 环境未启动 hub 或 sessiond 时，先启动 sessiond → hub → TUI split；等待 hub 就绪信号。hub 未就绪前不得进入任何会话操作。
0.8 hub 路由、sessiond 快照、frontend 渲染三方证据独立采集；不得以单侧日志代替其他侧状态。
0.9 hub 启动就绪后，frontend 必须向 hub 发送在线注册请求；观察注册响应、路由表、心跳与在线状态。不得伪造注册或心跳。
0.10 BLOCKED 仅用于环境未就绪、hub 端口无监听、sessiond 不可达、TUI 任一侧未渲染、前置不满足；不得将 FAIL 记为 BLOCKED。

## 二、阶段与用例

### [阶段 1] 启动与基线确认
动作：启动 sessiond、hub、split 模式 TUI；确认无残留会话进程占用；hub 就绪后进入。
前置：wp4 环境可用；sessiond 可被 hub 路由；frontend 可连接 hub。
探针：TUI 状态栏；hub 日志/状态端点；sessiond 健康端点；hub 监听端口；frontend 注册响应。
单一断言：TUI split 两个 pane 均渲染完成；hub 接受连接并监听；sessiond 可达；frontend 在线注册得到响应。
禁止：hub 未确认就绪时向 TUI 输入任何会话操作；用 TUI 列表可见性替代 hub/sessiond 探针。
阻塞条件：TUI 任一侧未渲染、hub 端口无监听、sessiond 探针超时、frontend 注册无响应 → 整个冒烟 BLOCKED。

### [阶段 2] 删除未关联会话下的任意一个会话
动作：在"未关联到任何项目"的会话列表中选中任意 1 个会话并删除。
前置：阶段 1 PASS；未关联会话列表非空；该会话无运行中的 turn/step。
探针：删除前后会话列表计数；sessiond 日志中该 session_id 的 tombstone/removal 事件；hub 路由表是否清除该 session_id。
单一断言：该会话从 TUI 列表消失，且 sessiond 不再对该 session_id 返回有效快照，且 hub 不再将其列入可路由会话；三者必须同时成立。
边界：只删 1 个；不得级联删除其他未关联会话；不得触碰已关联项目会话。
禁止/假阳性：用"刷新后消失"代替即时列表更新；用 hub 单侧日志代替 sessiond 状态确认；TUI 移除但 sessiond 仍可 session open → FAIL（会话残留）。

### [阶段 3] 新建一个未关联项目的会话
动作：新建 1 个不关联任何 project 的会话；不指定 workspace 绑定。
前置：阶段 2 PASS。
探针：新 session_id；TUI 当前活动 pane 绑定的 session_id；hub 路由条目指向的 sessiond 实例；sessiond 持有的 session_id 与 project 字段。
单一断言：TUI 活动上下文、hub 路由、sessiond 持有的 session_id 三者一致；project 字段为空或未设置；不得继承上一个被删会话的 project 关联。
边界：只新建 1 个。
禁止：新建后切到其他会话再切回以"验证存在"；必须在当前 pane 直接确认。

### [阶段 4] 在该未关联会话中进行对话并观察工具调用
动作：向阶段 3 会话发送 1 条触发至少一次工具调用的请求；优先低副作用只读工具。
前置：阶段 3 PASS；会话 idle。
探针：TUI 工具调用卡片/事件；sessiond 事件日志中 tool/request → tool/result 对；流式 chunk sequence 连续性。
单一断言：至少 1 个完整 tool request→result 闭环；tool name 与请求匹配；result 非空；无 tool 事件乱序；无同一 sequence 重复渲染。
边界：等待工具结果上限 30s；工具调用期间不得发送第二条用户消息。
禁止：用"模型回复了"代替工具闭环；将 tool card 出现视为结果已返回。
超时判定：30s 内无 tool/result → FAIL（工具调用无返回），立即停止后续阶段。

### [阶段 5] 查看任意项目的会话，观察探针返回
动作：在 split 另一侧或同一 TUI 可切换视图查看 1 个已关联项目会话；只读，不修改、不发送消息。
前置：存在至少 1 个已关联项目会话；阶段 4 未 FAIL。
探针：项目会话列表；目标会话 projection/snapshot；sessiond 对该 session_id 的探针响应。
单一断言：探针返回包含会话标识、所属 project、当前状态（idle/running），且不包含阶段 3 未关联会话的任何事件或上下文片段。
边界：只读查看；不切换当前活动会话绑定。
禁止：向项目会话发送请求；将"列表可见"等同于"探针返回正确"。
串流检查：项目会话 projection 出现未关联会话的 tool 事件或用户消息 → FAIL（跨会话投影污染）。

### [阶段 6] 就地发送带 teammate 的请求，观察及时返回与 TUI 接收
动作：在阶段 3 未关联会话中就地发送 1 条明确要求使用 teammate 路径的请求，不依赖隐式触发。
前置：阶段 5 PASS；当前会话 idle；teammate 机制已启用。
探针：TUI 15s 内 teammate 相关事件（spawn/status/返回内容）；sessiond 日志中 teammate session_id 传播；hub 是否路由到正确 teammate 运行体。
单一断言（3 个不可合并布尔量）：
(a) teammate 工作结果在 15s 内回到发起会话；
(b) TUI 接收到该返回，表现为消息/事件出现在当前 pane，而非仅后台日志有记录；
(c) 返回内容带有可归因的 teammate 标识，不是空壳。
三项全部 PASS 才 PASS。
边界：等待上限 15s；teammate 请求发出后不得并行发送其他请求干扰观察。
禁止：用 board 卡片代替 TUI 接收；用 hub 日志 spawn 记录代替会话内返回。
超时判定：15s 内 TUI 无任何 teammate 事件 → FAIL，停止后续阶段。

### [阶段 7] Board 消项：正常运行，不出现异常形态
动作：阶段 6 teammate 返回后，观察 board 上该请求对应条目的消项行为；不手动触发额外消项。
前置：阶段 6 的 (a)(b)(c) 全部 PASS。
探针：board 条目状态迁移；TUI 中该条目是否残留、闪烁、重复出现或产生空白项；board 与 sessiond 事件日志对应关系。
单一断言：消项在与 teammate 返回同 turn 或紧随 step 的正常窗口内发生，不超过 5s；消项后 board 不出现残留占位、重复同名条目、状态倒退、空 title 项。
边界：只观察 1 个条目；不得通过刷新/重连 TUI 消除异常；异常必须在自然运行中确认。
禁止：把"board 为空"当作消项成功；空 board 可能是过滤或投影丢失。
记录：正常消项记录 PASS-board-stable；出现闪烁/重复/残留记录 FAIL-board-unstable，并保留 TUI 截图或事件序列。

### [阶段 8] 另一侧新开会话，验证 subagent 请求如常进行
动作：在 split 另一侧（与阶段 6–7 不同 pane）新开 1 个会话，发送 1 条触发 subagent 的请求；阶段 3 原会话保持打开、不发送新请求作为对照。
前置：阶段 7 PASS；两个 pane 的会话归属清晰可辨。
探针：新会话 subagent 请求 10s 内是否出现（spawn/task 事件）；subagent 独立标识；原会话是否被新会话 subagent 事件侵入。
单一断言（2 个布尔量）：
(a) 新会话中 subagent 请求在 10s 内正常发起；
(b) subagent 流式输出归属新会话，不落入原会话 pane。
两项均 PASS 才 PASS。
边界：等待上限 10s；新会话与原会话必须处于不同 pane 或不同可区分 TUI 区域。
禁止：触发后切换 pane 来"确认隔离"；隔离必须在两个会话同时可见/可探针状态下判定。
失败形态：原会话 pane 出现新会话 subagent 的 chunk/tool 事件 → FAIL（跨会话 subagent 污染）。

### [阶段 9] Frontend 双会话并发：串流/省略/非流式/重复请求
动作：在 frontend 上同时打开两个会话（阶段 3 未关联会话 + 阶段 8 新会话，或两个新建会话），向两个会话同时发送各自 1 条流式请求；请求内容包含可区分文本标记（如"会话A标记""会话B标记"）。
前置：阶段 8 PASS；frontend 可同时呈现两个会话流式输出。
探针：两个会话各自 chunk sequence；每条消息 request id/run id；TUI 两个 pane 渲染内容；sessiond 事件日志中两个 session_id 事件是否交叉。
单一断言（逐项独立布尔，不得合并）：
(a) 无互串：会话 A pane 不出现"会话B标记"的任何 chunk 或完整消息；B 同理。
(b) 无省略：两个会话流式输出均从第一个 chunk 到最后一个 chunk 连续可见；不出现"中间消失但最终消息出现"或"只有最终消息无增量"。
(c) 有流式输出：两个会话请求发出后均先出现增量 chunk，而非等待完整响应后一次性渲染。
(d) 无重复相同请求：每个会话的 request id/run id 在事件日志和 TUI 中只出现一次；不出现同一请求重复投递、同一 chunk 重复拼接导致文本翻倍。
以上 4 项全部 PASS 才算阶段 9 PASS；任一 FAIL 即整体 FAIL。
边界：两个请求必须同时发出或尽可能接近；不得串行发送后声称并发；流式完成等待上限 30s；任一会话 30s 内无首 chunk → 该项 FAIL。
禁止：用"最终内容正确"代替流式检查；用"没有崩溃"代替无互串；用"日志有两条请求"代替无重复渲染。
记录：对 (a)(b)(c)(d) 独立记录 PASS/FAIL，不得合并为"并发正常"。

### [阶段 10] Headless 启动与多前端注册/心跳/探针同步
动作：阶段 9 PASS 后启动 headless frontend；headless 向 hub 发送在线注册请求；保持 TUI 不关闭；观察心跳周期 10s、等待上限 30s 内的注册、路由、在线状态与探针同步。
前置：阶段 9 PASS；TUI 仍在线；hub 已就绪；sessiond 可达。
探针：headless 探针字段 frontend_id、registration_id、heartbeat_seq、online_status、route_entry、session_id、sequence、request_id；TUI 探针字段 pane、frontend_id、session_id、sequence；hub 探针字段 registration_id、frontend_id、heartbeat_seq、online_status、route_entry；sessiond 探针字段 session_id、snapshot_version、state、project_id。
单一断言（逐项独立布尔）：
(a) 在线注册：headless 启动后向 hub 发送在线注册请求，30s 内收到注册响应，hub 注册表出现该 frontend_id。
(b) 心跳与防误判：心跳周期 10s，30s 观察窗口内 heartbeat_seq 递增且 online_status 保持在线；不得出现误判下线导致事件未达。
(c) 路由同步：hub 路由表包含 TUI 与 headless 两个 frontend_id，且路由到正确 sessiond；新前端注册后旧前端在线状态不丢。
(d) 探针一致：对同一目标 session_id/request_id，headless 探针、TUI 探针、hub 路由、sessiond 快照在归属与 sequence 上一致；不得出现同一 request_id/sequence 归属冲突。
(e) 有响应：hub 对 headless 注册、路由查询、事件投递有可观察响应；headless 能接收目标会话事件，不是仅注册成功。
(f) 无跨前端污染：TUI pane 与 headless 输出不互串；不得用关闭 TUI 消除差异，差异必须在 TUI 与 headless 同时可见/可探针状态下判定。
以上 (a)–(f) 全部 PASS 才算阶段 10 PASS；任一 FAIL 即 FAIL。
边界：注册/心跳同步等待上限 30s；心跳周期 10s；不得伪造注册或心跳；不得将"hub 日志有注册记录"代替 headless 实际接收响应。
失败形态：新前端注册后 hub 未响应、旧前端在线状态丢失、heartbeat 误判下线、TUI/headless/sessiond 同一 session 归属不一致、跨前端事件污染 → FAIL。

## 三、全局禁令

- G1 不得修改测试代码、配置、探针或数据以"让用例通过"。
- G2 不得在 FAIL 后继续执行后续阶段并选择性汇报 PASS 项。
- G3 不得用"功能可用""大致正常""没有明显问题"替代布尔断言。
- G4 不得跨会话借用事件、日志或 projection 推断当前会话行为。
- G5 不得在未达到等待上限前手动取消请求并判"无返回"。
- G6 不得把 TUI 列表可见性当作 sessiond/hub 状态的唯一证据。
- G7 不得用刷新/重连 TUI 消除异常形态。
- G8 不得伪造 hub 在线注册请求或心跳；只观察自然运行。
- G9 不得将 FAIL 记为 BLOCKED，不得将 BLOCKED 记为 PASS，不得超时后继续等待。
- G10 不得在 hub 未就绪时输入会话操作；不得并行发送干扰观察的请求。

## 四、记录格式（每个阶段一行）

```
[阶段编号] [动作摘要] → PASS / FAIL / BLOCKED
  探针关键字段: frontend_id=..., registration_id=..., heartbeat_seq=..., online_status=..., route_entry=..., session_id=..., project_id=..., turn/step=..., sequence=..., tool=..., request_id=..., teammate_id=..., subagent_id=..., snapshot_version=..., pane=...
  异常形态（如有）: ...
  原始错误日志（如有）: ...
  备注: 只记录已执行步骤与现象，不作解释性发挥。
```

## 五、整体判定

- 阶段 1–10 全部 PASS，且无 G1–G10 违反 → **SMOKE PASS**。
- 任一阶段 FAIL，且按宪法 0.2 停止后续阶段 → **SMOKE FAIL**，只报告已执行阶段的 PASS/FAIL 链。
- 阶段 1 BLOCKED 或环境未就绪 → **SMOKE BLOCKED**，不产生 PASS 结论。

## 六、可自动化断言替换原则

可将上述探针字段替换为现有 harness 的 stream-json 或 PTY snapshot 断言，例如 teammate 15s 返回等待、阶段 9 chunk sequence 去重、阶段 10 注册/心跳/路由表快照；**不得改变动作顺序、等待上限、布尔结构与停止规则**。
GUI 人工执行若纳入，按同一布尔结构和记录格式执行；不纳入本提示词自动判定。

## 附录：执行底座备忘（调度层补充，非规格）

- guidev（`dist/seelex-gui-dev`）：`启动 GUI.bat` / `启动 TUI.bat`（CWD=guidev 根）；`sync_guidev`（scripts/build-jobs.sh）保证 dist 产物 = 当前工作树。
- 手动起 hub：必须传**绝对** `--store-path`（相对路径导致 sessiond 起不来、resume 反复超时）；`--debug-endpoint 127.0.0.1:0` + `seelex-hub.exe debug rpc` 可查快照/路由/索引；`SEELEX_LIVE_EVENT_PROBE=1` 开 hub 事件身份探针。
- Windows 进程管理：Git Bash 下 `taskkill /F` 的 /F 被 MSYS 转路径——用 PowerShell `Stop-Process`；Wails 窗口 CloseMainWindow() 打不到；有托盘时 WM_CLOSE=隐藏不退出。
- 历史读数表（本规格前身）中的采集点已被阶段探针覆盖：Dropped/gap/重拉/resync 计数可由阶段 4/9 的 chunk sequence 与 hub 探针字段推出，不再单列。
