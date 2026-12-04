# WP-4 十阶段冒烟报告

**整体判定：SMOKE FAIL**（阶段 2 FAIL；两臂驱动后续见文末"补充轮"——缺陷边界已精化）

执行者：调度层亲自（opencode 两轮均因 Free quota 中断：第一轮死前起好了栈、无判定输出；第二轮 8 点重派后 10 分钟内额度再次耗尽）。
数据根：真板（guidev 日常数据，`--store-path G:\...\dist\seelex-gui-dev\.seelex\sessions`，用户裁决"真板上指定牺牲会话"）。
牺牲会话：`sched_1791871200027509400_1`（用户从 8 个未绑定会话中指定；dormant、无运行中 turn）。

---

## [阶段 1] 启动与基线确认 → PASS（带异常记录）

探针关键字段:
- hub.endpoint.json: pipe=`\\.\pipe\seelex-hub`, pid=30700, proto_version=23, boot_id=boot-2026-10-31T11:19:00Z, debug_endpoint=127.0.0.1:52705
- board.state: proto_version=23, sessions=192（后经 session.list 精确=68 条实会话+账本展开）, busy_count=0, live_hosts=1/4
- hosts: `[{"session_id":"seelex-1794059793328255400-2", pid=30556, phase="idle", lease_epoch=2}]`
- frontends: `[{"observer_id":"seelex-tui","driver_id":"seelex-tui","pid":24788,"build_id":"tui@dev+proto23","attached_at":"2026-11-08T03:33:09Z"}]`
- TUI 渲染（§六人工执行，用户目视）：两个 TUI 终端窗口 split 双窗格均渲染完成
- debug rpc 双方法（board.state / session.list）均 200 回执

异常形态: 第二个 TUI 进程（pid=32392，11:33:15 启动，与 24788 同参 `-topology split`）**未出现在 hub frontends 注册表**（采样 07:04 仍缺席，进程存活、Responding=True、CPU 与 24788 同量级）。同 driver_id="seelex-tui" 双开只有一个注册成功——疑似注册表按 driver_id 键控发生顶替/拒绝，或第二实例连接失败被静默吞掉。**未阻塞**（断言只要求在线前端注册有响应，24788 成立），移交阶段 10 多前端注册用例深查。

原始错误日志: 无（hub 日志目录无 driver 拒绝记录）。

## [阶段 2] 删除未关联会话 → FAIL（未关联会话不可删除）

动作: hub debug rpc `session.delete {"session_id":"sched_1791871200027509400_1"}`（与 TUI 删除同一契约方法 `contract/hub/session_fork.go SessionDeleteParams`）。

删除前证据:
- board.state 含该会话（grep=1）；session.list 68 条中它在列，state=dormant、seq=0、无运行中 turn
- store 侧文件存在：`sessions-json/project-03b5b8d29af3f44b/session-4c45c21a6faca4ce/metadata/{system,guide}.json`
- workspace_index.json：63 绑定/11 工作区，该会话不在 bindings（8 个未绑定之一，用户目视确认列表）

探针原始错误日志:
```
板子拒绝 session.delete（板子 pid=30700，耗时 6ms）：
{
  "code": "READ_FAILED",
  "message": "删除会话存储失败: hub: 会话 \"sched_1791871200027509400_1\" 没有项目绑定（数据根里找不到它）",
  "remedy": "存储目录可能被占用；重试或手工检查数据根"
}
```

单一断言（三者同时成立）: ❌ 未成立——删除操作本身被板子拒绝，会话仍在 board.state；TUI 列表消项与 sessiond tombstone 未到达（前置失败）。

**发现的产品缺陷（本冒烟的核心产出）**: 删除链路（hub invokeOwner → 唤醒宿主 → 删除会话存储）**依赖项目绑定定位存储位置**——未绑定到任何项目的会话（典型：调度任务自动建的 `sched_*` 空壳会话）在数据根里"找不到"，删除被拒绝。而 GUI/TUI 会话列表对这些会话照常展示（删除入口可见），用户点删除会得到同样的失败。附带风险：这类空壳会话**只能积累、无法清理**。

按 0.2 停止：阶段 3-10 未执行。

## 执行宪法遵守记录

- 0.1 未修改任何代码/配置/数据文件（删除是产品链路用例，非数据手工清理；且被拒绝未生效）
- 0.4 等待上限：delete 6ms 返回，未触碰任何超时
- 0.5 关键字段原样记录（frontend_id/driver_id/pid/build_id/lease_epoch/session_id/state/seq）
- 0.8 三方证据独立采集（hub board.state / store 文件 / TUI 用户目视），无单侧替代
- 0.10 无 FAIL→BLOCKED 降级；BLOCKED 未使用
- G1-G10 无违反

## 遗留与建议

1. **产品缺陷修复（建议立 work item）**：未绑定会话的删除路径——owner 侧按 session_id 直接定位存储（store 本来就有该会话目录），或在列表层不给未绑定会话暴露删除入口（二选一，前者更符合用户预期）。
2. 阶段 3-10 待缺陷修复后重跑（规格不变）。
3. 第二 TUI 注册缺席：阶段 10 的专项用例覆盖，重跑时验证。

---

## 补充轮（两臂驱动，2026-11-08 上午，用户裁决后调度层亲自执行）

### 左臂：sched 空壳清理 + 缺陷登记

1. **手动清理**（用户指令"先手动删一下"，危险操作铁律执行）：
   - 备份 → `%TEMP%\seelex-smoke-backup-20261108\`（两个会话目录 + workspace_index.json.bak + session-meta.json.bak）；
   - 删 `sessions-json/project-03b5b8d29af3f44b/session-4c45c21a6faca4ce`（=sched_1791871200027509400_1）与 `session-9e13fb392cb09f8c`（=sched_1791957600069880300_2）；
   - 清 `project-42d437d0309fe89d/session-meta.json` 里两条 permission_tier 残留键；
   - hub 冷启动重建索引（reindex 是冷启动动作，无在线刷新口）→ session.list 0 残留 ✅；board.state sessions 192→190。
2. **登记产品修复项**（用户定案）：① 调度任务空壳会话不注册到会话列表；② 任务完成后的调度会话删除要删干净。

### 右臂：新建会话多轮 + 删除判据

- `session.create` → `s-dbb2195eaaa0415eb8605e45745b096c`（dormant）
- `session.resume` → 宿主 pid=33192 epoch=1（401ms）
- 三轮真 API 对话（conversation.chat，client_msg_id=smoke-turn-1/2/3）：
  - 第 1 轮：用户行×1 + 助手回复 ✅ **无重复**（本 goal 原始 bug 检查点通过）
  - 第 2 轮：bash 工具 request→result 闭环存在（含一次重试）；**新发现**：工具在未绑定会话被拒（"本次会话没有绑定项目"），模型如实转述
  - 第 3 轮：正常 ✅；host 回 idle
- 删除判据：`session.delete` → **`{"deleted": true}`（144ms）**，列表 0 残留 ✅

### 缺陷边界精化（关键产出）

| 会话形态 | 删除结果 | 证据 |
|---|---|---|
| dormant + 无内容空壳（sched_*，仅 metadata 无转录） | ❌ 6ms 拒绝："没有项目绑定（数据根里找不到它）" | 阶段 2 |
| **active（宿主存活）+ 有内容 + 未绑定** | ✅ 144ms 删除成功 | 右臂 |

**精化诊断**：删除失败的分界不是"有无绑定"，而是"**删除时宿主是否存活**"——active 会话由存活宿主就地删除（store 目录在，直接删）；dormant 会话走 hub 静态解析路径，该路径依赖项目绑定定位存储。可复核推断：休眠的 TUI 会话（如"你好啊"，dormant+未绑定+有内容）同样不可删。修复方向：dormant 删除路径按 session_id 直接定位 store 目录（目录存在即删），绑定只做归属展示。

### 阶段 10 证据（提前采集）

双 TUI 注册异常 **2/2 复现**（重启前后两次起栈，每次两个 `seelex_tui.exe -topology split` 都只注册一个；driver_id 同为 "seelex-tui"）。主嫌疑：hub 驱动注册表按 driver_id 键控，同 ID 第二连接被顶替/拒绝。待专项用例确认。

### 状态

阶段 3（新建会话）/阶段 4（对话+工具闭环）/删除判据已由右臂覆盖（工具因未绑定返回错误结果，闭环仍成立）；阶段 5-10 待续。

---

## 第二轮冒烟（2026-11-08 上午晚些，用户裁决"重启后从头测"+纠偏"多前端是最后阶段的事"）

- [阶段 1] → PASS：hub pid=14828 proto=23；单 TUI（33260）注册；sessions=190。**纠偏记录**：调度层误将 0.7 读成"一次起双 TUI"，用户纠正后撤多余前端——"双开只注册一台"的观察移入阶段 10 待验项，单前端阶段不再计入异常。
- [阶段 2] → FAIL（缺陷二确）：删除对象改为**新建的 dormant 未绑定会话**（s-9b32d5398823b982ab84ce23935a0c28，非空壳、有标题），同样 4ms 拒绝（"没有项目绑定（数据根里找不到它）"）。
- 按 0.2 停止，阶段 3-10 未执行。

**缺陷最终边界（两轮+左右臂合并）**：删除成败的分界 = 删除时宿主是否存活（active→宿主就地删✅；dormant→hub 静态解析依赖绑定❌）。空壳与否无关（本轮非空壳同样失败）。影响面：所有未绑定项目的休眠会话（TUI/GUI 手建 + 调度空壳）均不可删，只能积累。修复方向：dormant 删除路径按 session_id 直接定位 store 目录。

---

## 第三轮冒烟（2026-11-08 下午，WP-5 步骤1 修复后的整链重跑；二进制 16:11 重建=当前工作树）

**整体判定：SMOKE FAIL**（阶段 6 FAIL；阶段 1-5 PASS；按宪法 0.2 停止，阶段 7-10 未执行）

底座：手动 hub（pid=33944，`--store-path` 绝对 + `--debug-endpoint 127.0.0.1:0` + `SEELEX_LIVE_EVENT_PROBE=1`）；单 TUI（用户裁决单前端口径）经 ptyharness ConPTY 驱动（ctrl 词表 wait/type/key/sleep/mark；§六自动化替换口径）；驱动级操作（create/resume/evict/delete/workspace.write）走 hub debug rpc——与前端同契约链路（round-1 右臂先例）。panes 观测=pty.log 原始流+协议事件行（TUI inline 重绘，非 alt-screen，可读）。

### 执行记录（记录格式）

```
[阶段1] 启动与基线确认 → PASS
  探针: hub.endpoint.json pid=33944 proto=23 debug_endpoint=127.0.0.1:49291; board.state sessions=192;
        TUI observer.register seelex-tui（hub frontends 在册 pid=22600→重启后 4024）; sessiond 由 hub 按需拉起
        （resume→宿主 526ms/258ms）；TUI splash→会话视图渲染完成（单 pane 口径）
  备注: 0.7 的"先起 sessiond"在 split 拓扑下不适用——sessiond 为一会话一进程、由 hub 唤醒，起栈顺序=hub→TUI。
[阶段2] 删除未关联会话 → PASS（WP-5 步骤1 修复靶心验证）
  动作: 自建牺牲会话 s-8f94270bed158ce65423a9853a488320（不碰用户数据；round-1 的牺牲会话已清理），
        resume→真 API 写入内容标记→evict 转 dormant→session.delete
  探针: deleted=true 10ms；列表 67→66 且目标不在；board.state 无该条目；conversation.view 被拒
        （"会话不在板子索引里"）；store 目录 sessions-json/project-e3b0c44298fc1c14/session-d373aaf93bcb03fb 已删
  三断言同瞬成立。round-1/2 的 dormant+未绑定+有内容删除缺陷确认已修复。
[阶段3] 新建未关联会话 → PASS
  动作: session.create（s-adc1c4e6c21c31554d71ce1a3bfb36eb，dormant）→resume（pid=25180）→重启 TUI 绑定
  探针: TUI enterSession 进会话 session=s-adc1c4e6…（最近活跃口径，驱动日志原文）;
        board 路由 upid.pid=25180; 宿主 hosts 在册 phase=idle; workspace_index bindings 无该会话（project 空）
  备注: TUI 无会话新建/切换 UI（键位仅 alt+e/q/r 等），创建走 rpc=驱动同契约（§六）。
[阶段4] 对话+工具闭环 → PASS
  动作: TUI 输入框发送（真实前端路径）"请用 bash 工具执行 echo smoke-wp4r3-stage4"
  探针: TUI chunk 事件 seq=46→62 递增、增量渲染（"也可以确认：工具面是通的…"逐段增长）;
        sessiond 记录 3 组 tool_call→tool_result 闭环（bash×2、glob×1），name 匹配、result 非空、无乱序;
        工具被 project scope 拒（未绑定会话预期形态，round-1 已知行为面）
[阶段5] 查看项目会话 → PASS（含副作用记录）
  动作: 对已绑定会话 s-3ad63575113648d3（ws-1792228912417515700）只读 session.snapshot+conversation.view
  探针: snapshot ok（session_id/state=dormant/title）；view 78 行无阶段3/4 污染（无 s-adc1c4e6… 无
        "smoke-wp4r3-stage4"标记）
  副作用: session.snapshot 探针把 dormant 会话唤醒（宿主 pid=25276）并写入一条"已恢复会话"system 行
        （16:28:23）——读探针经 hub 会走 resume 路径；已 evict 恢复 dormant。副作用已登记。
[阶段6] teammate 15s 返回 → FAIL
  动作: TUI 发送明确 teammate 请求（team_dispatch 派 runner 执行 echo team-wp4r3-stage6）
  探针: 15s 窗口内无任何 teammate 事件；sessiond 记录 team_plan/team_dispatch/team_context 三连拒:
        `teamwork: 无法解析会话 "s-adc1c4e6…" 的作用域键（项目/会话）`
  (a) FAIL——无 teammate 结果; (b) FAIL——无返回可接收; (c) FAIL——无 teammate 标识
  根因: teammate="一 Work Item = 一 Session + 一 git worktree"，worktree 必须落已绑定项目→未绑定会话
        连编排入口都进不去。规格前提（未关联会话+teammate 机制）与产品作用域模型不相容。
[阶段7-10] 未执行（宪法 0.2/G2，FAIL 即停）
```

### 用户追加验证：绑定项目会话发起 teamwork（同日，用户指令）

新建会话 `s-cd900d49308403a1348b076009d4da84`，绑定一次性 scratch git 仓库（`%TEMP%\seelex-wp4r3-teamwork\project-alpha`，ws-1794126865973923100，避免碰真实项目），TUI 重启绑定该会话，派发 teammate。**暴露三个真实缺陷（代码定位齐全，未修——0.1）**：

1. **worktree 模式：spec 相对路径 → spawn 必败（exit=2）**
   - 链条：`WorkItemWorktreeName`/`TeammateWorktreeName` 产指派名 `seelex/runner`（相对）→ `BindWorkspace`
     （backend/engine/assemble/runtime_teamwork_items.go:82）建好 worktree 后只回填 `binding.Path`（绝对），
     **未回填 `binding.Worktree`** → `WorkerRequest.Worktree` 带相对名 → 父宿主
     `subsession_spawn.go:671` 原样写 `spec.Site.Worktree` → 子 boot 校验
     （boot/sessiondapp/sessiond_teammate.go:399）要求绝对路径 → exit=2。
   - 证据：`.seelex/logs/sessiond-launch-20261108.log` 两次 `boot: spec 的 site.worktree="seelex/runner" 必须是绝对路径`；
     worktree 本体创建成功（`project-alpha-seelex-runner`，分支 `seelex/runner`）——机器是好的，只有 spec 字段带错值。
2. **workspace=main 模式：子成功、父判败（回读作用域失配）**
   - 子 teammate（session=runner-echo-main-1，pid=13504）正常 spawn、跑完 1 轮 16 条记录、
     **`子会话记录已收口：status=done exit=0`**；
   - 但子记录落盘在**无项目作用域** `project-e3b0c44298fc1c14/session-62f6869fd35dde5e`，父（绑定项目
     `project-c569c67a19478ba6` 侧）回读按父作用域找 → "子未写记录" → 补终态
     `status=failed error="子进程在写出结果前退出(exit=0)"`（报文自相矛盾：exit=0 且已写）；
   - jobs_manage fetch 回 `state=failed exit_code=1`，发起会话收到的是败讯。
3. **teammate 子会话自身工具面无项目作用域**
   - 子转录 seq4/5/7/8：子自己的 bash/glob 同样被"该工具未能完成本次操作"（scope）拒绝——workspace=main
     未把项目作用域传进 subsession 工具面（与 #2 同根：作用域未随派工传播）。
   - 子最终用 datetime 等非 scope 工具凑齐输出收口 done——好结果被 #2 判 failed。

### 附带登记（本会话对用户真实数据的扰动，均已如实记录）

- 真实会话 `seelex-1794059793328255400-2`：/help 探针误发产生 1 条 system 行（16:16:01"可用命令"表）；
  /new 探针误发使该会话引擎置"下次发送开新会话"标志（未再发消息，未产生新会话）——**用户下次向该会话
  发消息会开新会话而非续聊**，如需续聊请先核实。
- `s-3ad63575113648d3`：阶段5 读探针唤醒副作用 1 条 system 行（已 evict 回 dormant）。
- 新增冒烟会话：s-adc1c4e6…（阶段3，保留）、s-cd900d49…（teammate 验证，保留）；牺牲会话已删。
- scratch 产物：`%TEMP%\seelex-wp4r3-teamwork\`（含 worktree），可随时整目录删除。

### 缺陷登记建议（下一批工作项）

- 修 BindWorkspace 回填绝对路径（一处赋值）→ worktree 模式复活；
- 修 subsession 项目作用域传播（spec 带父作用域或读回按子实落作用域）→ 回读失配与子工具面两案同根；
- 回读补终态的错误文案修正（"写出结果前退出(exit=0)"自相矛盾）；
- 未绑定会话的 teammate 入口拒绝语义是否要前置到工具面声明（避免模型空转三连拒）。

---

## 第四轮冒烟（2026-11-08，session.delete index-only 门禁修复后从头重跑）

**整体判定：SMOKE BLOCKED**（阶段 1-7 PASS；阶段 8 因“先单 TUI”不满足双 pane 前置而 BLOCKED；
阶段 9-10 未执行）

底座：当前工作树重建 hub/sessiond/TUI（`wp4-smoke-delete-gates`）；单 TUI；
hub `pid=31208`、`proto_version=23`、debug endpoint `127.0.0.1:65124`。

```text
[阶段1] 启动与基线 → PASS
  探针: frontend observer_id/driver_id=seelex-tui pid=31272
        build_id=tui@wp4-smoke-delete-gates+proto23
        live_hosts=1, sessions=193；TUI 渲染完成

[阶段2] index-only 未绑定会话删除 → PASS
  动作: session.create s-wp6gates-20261108-stage2 → session.delete
  探针: list_after=69, list_target=0, board_target=0,
        snapshot=SESSION_NOT_FOUND
  结论: 数据缺失专用哨兵通过数据门禁，索引行正常移除

[阶段3] 新建未绑定会话 → PASS
  动作: session.create/resume s-wp6gates-20261108-stage3b；重启单 TUI 绑定该会话
  探针: TUI snapshot session=s-wp6gates-20261108-stage3b,
        host_pid=7188, phase=idle, lease_epoch=1, project_binding=false

[阶段4] 对话与工具闭环 → PASS
  动作: TUI 发送 bash echo wp4-gate-stage4 请求
  探针: bash request→result 闭环，result 非空；event seq 1..53 连续
        工具因未绑定项目返回 project scope 错误，但闭环成立

[阶段5] 只读项目会话探针 → PASS
  目标: s-3ad63575113648d3（ws-1792228912417515700）
  探针: snapshot ok, rows=31；conversation.view ok；
        无 s-wp6gates-20261108-stage3b / wp4-gate-stage4 污染

[阶段6] teammate 15s 返回 → FAIL
  动作: 在阶段3未绑定会话内明确触发 team_dispatch
  探针: TUI 出现 team_dispatch 调用卡片与失败结果；
        原始返回: {"error":"teamwork: 无法解析会话
        \"s-wp6gates-20261108-stage3b\" 的作用域键（项目/会话）"}
  (a) FAIL：无 teammate 工作结果
  (b) FAIL：TUI 只收到失败卡/错误说明，未收到 teammate 返回
  (c) FAIL：无 teammate_id 或可归因输出
  根因: WP-6 遗留裁决未变——未关联会话不可进入 teamwork 作用域

[阶段7-10] 未执行（宪法 0.2/G2）
```

### 阶段 6 后续裁决与实现

用户裁决：绑定项目工作空间后继续测试；项目未初始化 Git 时，在 teammate 开启
teamwork 后自动 `git init`，不开放未绑定会话的 teammate/bash 权限。

实现：`team_plan` 在计划持久化前对**已绑定项目根**调用
`worktree.EnsureRepository`。已有仓库不改 HEAD；非仓库先 `git init`，按项目
`.gitignore` 执行 `git add -A`，再建立一个基线提交供 `git worktree add` 使用。
未绑定会话仍由 teamwork 作用域门禁显式拒绝。

实机复验（2026-11-08 第五轮，单 TUI）：

- 新建 stage6 会话并在首条消息前绑定未初始化 Git 的 scratch 项目；
- `team_plan` 调用后约 5.6 秒出现 `.git`，HEAD 为
  `99e2de8667b6c4a2c355792d55b9978c59478f3c`，提交标题
  `chore: initialize Seelex teamwork baseline`，基线包含 `README.md`；
- `team_work`、`team_dispatch` 随后成功发起，返回 handle `bteam-1`；
- `jobs_manage(op=fetch, wait_ms=60000)` 已发起；首个 15 秒窗口内没有结果。

用户随后澄清：15 秒门禁等的是 teammate **工作结果返回发起会话**，不是
`pending → running`；并要求改为异步任务继续等待结果。异步复验结果：

- `jobs_manage` 最终返回 `state=done`、`exit=0`、handle=`bteam-1`；
- TUI 收到结果，含角色 `executor`、Role Session、job session/subject 与工作项 `w1`；
- 阶段 6 (a)(b)(c) 按异步口径 PASS。

阶段 7（用户补充口径）：teammate 返回 `review` 后，由 main agent 审核并显式调用
`team_accept(item=w1)`；回执 `{"id":"w1","ok":true}`，工作项变为
`status=done`、`gate=done:已验收`、`live=false`，无重复项或空标题。因此阶段 7 PASS。

阶段 8：规格要求 split 另一侧 pane / 可区分前端同时观察 subagent 隔离；用户当前
指定“先单 TUI”，只有一个可观察 pane，前置不满足，判 BLOCKED。阶段 9-10 未执行。
