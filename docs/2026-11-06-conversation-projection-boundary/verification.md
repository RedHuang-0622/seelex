# 会话投影修复验证

## 结论

现场不是单一渲染问题，而是四条边界同时失守：

1. 空闲提交后的 `chat.changed(running=true)` 会把乐观 user 行当成“已被自己认领”，随后撤掉 pending 并过滤该行，正文变空。
2. `turn.started` 与 `beginSubmission` 各自投影同一条用户输入，可能显示两行；队列中的同文提交晋升后也可能继续留在队列。
3. `chat.changed(running=false)` 早于最终持久提交时，旧逻辑按终结标志或文本相等清掉 liveTurn；重复输入“继续”可被旧轮次误确认。
4. 工具结果的原始 JSON 会经 presenter preview 或折叠摘要外溢；历史热快照还可能出现无 tool 身份的 `tool_output` 文章。

## 红灯与修复

新增回归文件：

`gui/frontend/dist/conversation-domain-regression.test.mjs`

最终 12 条用例全部通过：

- terminal `chat.changed` 不得在持久行到达前清空流式内容；
- refresh 不得消费尚未被权威回执认领的乐观提交；
- `chat.changed(running=true)` 不得吞掉空闲提交；
- `turn.started` 必须领取同一空闲提交；
- 队列提交晋升后必须从队列撤下；
- 重复“继续”不能被旧 user/assistant 文本误确认；
- durable user 出现在任意位置时不得插出第二条 live user；
- durable assistant id 一旦到达即以最终正文为准，不比较流式草稿；
- `bash` 结构化信封不得展示原始 JSON；
- `read_batch` / `bg_manage` / `fork_subagents` 的入参摘要和结果都不得外溢 JSON；
- 无 tool 身份的孤儿工具结果只能显示错误占位；
- board/runtime/task 事件不得修改 conversation。

## 外部验证

```text
node --test gui/frontend/dist/conversation-domain-regression.test.mjs
```

结果：12 pass，0 fail。

```text
node --test gui/frontend/dist/client-state.test.mjs gui/frontend/dist/components.test.mjs gui/frontend/dist/chat-changed-render.test.mjs
```

结果：74 pass，0 fail。

```text
node --test gui/frontend/dist/*.test.mjs
```

结果：全量前端测试 1132 pass，0 fail。

```text
go test ./application/session/viewstate -count=1
go test ./application/assembly/integration -count=1
go test ./boot/sessiondapp -count=1
go test ./gui/... -count=1
```

结果：全部通过。

## 真实数据回放

对现场 34 行 transcript 做离线投影并渲染：

- 输入：34 条持久行，投影为 41 条可见消息；
- 结果：3 个工具域；
- 禁止 token：`"env"`、`"execution_surface"`、`"exit_code"`、`"jobs"`、`"handle"`、`"paths"`、`"subagents"`、`"status"`、入参/出参 JSON；
- 工具域内命中数：0。

## Computer Use 合验

使用当前源码重建 `seelex_gui` / `seelex-hub` / `seelex-sessiond` 到隔离目录，复制现场数据到隔离数据根，并用独立 state 根与独立命名管道启动。

- 旧热进程：仍可能保留启动前形成的脏内存投影；
- 当前完整构建冷加载同一 transcript：只显示 `bash 11`、`bg_manage 2`、`bash 4` 三个工具域，主对话没有原始 JSON 文章；
- 当前实现保留了孤儿 `tool_output` 的错误占位门禁，升级后即使再次碰到该类旧快照，也不会把 payload 当正文。

## 残余事项

- 本轮没有 commit/push；工作区包含用户既有的大量未提交改动，不能用单一 commit 混装。
- Computer Use 的短回合实时提交未完成自动输入验证（Windows WebView 的 Chromium textarea 没有向 UI Automation 暴露可写焦点）；实时路径由 12 条客户端状态回归与真实事件序列覆盖，未伪称截图已覆盖。
- 隔离多 hub 必须显式传不同 `--pipe-path`；Windows 默认 pipe 名仍是全局单实例设计，属于独立的多安装/隔离生命周期问题。

## 2026-11-06 底部重复用户行补充验证

### 现场根因

持久 transcript 中当前回合只有一条 user 行和一条 assistant 行，但对话区在回答
底部又出现一条禁用编辑的同文 user 行。该行来自前端 `pendingSubmissions`：
权威 `message.added(user)` 漏带 `client_msg_ids` 时，旧实现只按 client ID 撤
pending，导致每次快照都把乐观用户行重新追加到 conversation 末尾。

同一现场还记录到 `message.delta(message_id=message-78)`，而持久行是
`user message-78`、`assistant message-79`。这是上游 live 视图消息派号与持久
transcript seq 的另一条身份漂移，不允许写进用户气泡。

### 修复与回归

- 权威 user `message.added` 在完全缺 client 身份、且同会话内恰好只有一条同正文
  pending 时一对一认领并删除 pending；同文多条不认领。
- `message.delta` 命中 user 行时，协议权威路径、缓冲 flush 路径和 live overlay
  路径统一拒写。
- 新增 `conversation-pending-submission-regression.test.mjs`：先复现 2 条红灯，
  修复后 5 条边界用例全绿。

验证结果：

```text
node --test gui/frontend/dist/conversation-pending-submission-regression.test.mjs
→ 5 pass, 0 fail

node --test gui/frontend/dist/client-state.test.mjs gui/frontend/dist/conversation-domain-regression.test.mjs gui/frontend/dist/client-state-stream-probe.test.mjs gui/frontend/dist/chat-changed-render.test.mjs gui/frontend/dist/components.test.mjs
→ 84 pass, 0 fail

node --test gui/frontend/dist/*.test.mjs
→ 1147 pass, 0 fail

go test ./gui ./application/session/viewstate ./application/assembly/integration ./application/hub/server ./boot/sessiondapp -count=1
→ 全部通过
```

### Computer Use 真实冒烟

重建前端并复用隔离 hub/sessiond：

- GUI PID：`30596`
- hub PID：`22632`（复用，未重启）
- sessiond PID：`10552`（复用，未重启）
- GUI：`tmp/goal-baseline-20261106-1805/bin/fix-20261106-2040/seelex_gui.exe`

实际发送：

`修复后回归冒烟：请用一句话确认该段只出现一份输入，不要调用工具。`

结果：

- 新用户输入在完整可访问树中出现 1 次；
- 上一轮故障输入也只出现 1 次；
- assistant 正常回答，底部无第二条禁用编辑的用户行；
- 切换到“你好”会话再切回后，新输入仍只出现 1 次；
- 前端显示 `就绪`，无 loading 卡死。

### 未完成的上游门禁

当前 hub 新回合仍记录：

```text
message.delta message_id=message-78
persisted user message-78
persisted assistant message-79
```

因此前端拒写守卫避免了污染，但流式片段仍可能被丢弃到最终 `message.added`
才显示。opencode 已定位候选根因：live 视图 `messageSeq` 与持久 transcript
`event.Seq` 是两套 ID 空间，`MessageOriginOf` 未携带 transcript `MessageID`。
继续修此项时 opencode 返回 `AI_APICallError: Free usage limit reached`
（模型固定 `opencode/glm-5.3-flash-free`，未切换 DeepSeek）。该上游问题当前
明确保留为阻塞，未伪造流式通过；opencode 留下的未编译红测脚手架已移除。
> 2026-11-07 更新：该上游 ID 门禁已在下一节修复并转绿。

## 2026-11-07 会话标题稳定性补充验证

### 现场根因

隔离现场的新会话首问是“你有 computer use 的能力吗？”，但第三轮之后
`metadata/message.json` 的 `head.Meta.Summary` 已变成第三问。会话标题不是
只在首次生成，而是被内存标题表和存储写穿的“后写覆盖前写”改掉了。

### 修复

- `kernel/session.SetSessionTitleLocked`：自动标题首写锁定；已有非空标题时，
  后续 `first_request` / `legacy_history` 不再覆盖。空标题仍可清理草稿槽，
  显式 `user` / `manual` 来源仍可作为手动改名入口。
- `store.setMessageTitleStored`：message head 已有非空 `Summary` 时，后续自动
  标题写穿是幂等 no-op。手动改名继续走 `SessionMeta.alias`，不改写自动标题。
- 冷恢复：持久 record 标题存在时只写这一个值；history 猜名只用于没有持久标题
  的旧会话，避免尾部窗口首条 user 消息被误当成会话第一问。

### 红绿证据

```text
go test ./kernel/session -run TestSetSessionTitleLockedKeepsFirstAutomaticTitle -count=1
修复前失败：SessionTitleFor 返回第三问；修复后通过。

go test ./store -run TestSessionTitleAutoWriteDoesNotOverwriteExistingTitle -count=1
修复前失败：SessionTitle 返回第三问；修复后通过。

go test ./application/session/cold -run TestSessionColdActivationDoesNotWriteHistoryTitleBeforeRecordTitle -count=1
修复前多写一次 history 标题；修复后只写持久 record 标题。
```

影响域门禁：

```text
go test ./kernel/session ./store ./application/session/cold ./kernel/sessionpolicy ./application/session ./gui -count=1
→ 全部通过

go test ./application/assembly/integration ./boot/sessiondapp -count=1
→ 全部通过

go build ./...
→ 通过

node --test gui/frontend/dist/*.test.mjs
→ 1147 pass, 0 fail
```

全仓 `go test ./...` 另有既有失败（`application/session/history` 工具身份用例，
以及 worktree/e2e/terminal 的超时），与本标题修复不相关，未在本次改动中处理。
按用户要求没有重启正在执行功能测试的 Seelex 进程。

## 2026-11-07 队列晋升与流式 ID 稳定性补充验证

### 现场根因

用户现场同时出现三个现象：

- 初始 user 行在回答尾部又出现一次；
- 工具密集的长回合中，正文在回合结束前不再更新；
- 前端探针显示 `刷 398`、`buf 76`，说明同一轮发生了大量整份刷新，并有
  `message.delta` 因身份未接上而只能进入缓冲。

持久 transcript 与 hub probe 证明这不是单一渲染问题：

- live 视图用可见消息派号 `messageSeq`，持久投影用 transcript `event.Seq`；
  internal 事件造成 seq 空洞后，助手流式占位会复用持久 user 行的 ID；
- `turn.started` 画出的 `turn:<request_id>:user` 临时行在权威 user
  `message.added` 到达后没有撤掉；
- 队列晋升是 Application 内部轮次，不会稳定发送第二次 raw `turn.started`，
  前端却继续把新轮 delta 绑在已 terminal 的旧 liveTurn；
- 已由当前 revision 覆盖的延迟 `snapshot.changed` 仍会重复整份拉取。

### 红灯

```text
go test ./application/assembly/integration \
  -run '^TestLiveMessageIDsUseTranscriptCoordinatesAcrossInvisibleEvents$' -count=1
修复前：live user message ID = "message-1", want transcript coordinate "message-2"

node --test gui/frontend/dist/conversation-domain-regression.test.mjs \
  --test-name-pattern='promoted queued turn'
修复前：旧 live user 临时行残留，新轮 assistant delta 未出现。

node --test gui/frontend/dist/protocol.test.mjs \
  --test-name-pattern='snapshot.changed already covered'
修复前：revision 已被当前快照覆盖仍返回 needsRefresh=true。
```

### 修复与结构证据

- `contract/protocol.MessageOrigin` 增加可选稳定 `ID`；
  `MessageOriginOf` 使用事件 `MessageID` 或 `message-<event.Seq>`。
- `viewstate.Coordinator` 按 `MessageOrigin.ID` 落行，并继续推进会话内
  `messageSeq`，避免旧路径后续撞号。
- 回合起点与队列晋升共用 `conversation.AssistantMessageOrigin`，唯一生成
  `turn:<request_id>:assistant` 流式占位身份。
- `protocol.js` 用权威 user `message.added` 撤掉同 request 的临时 user 行；
  已覆盖 revision 的 `snapshot.changed` 只推进 delivery 水位，不再重拉。
- `client-state.js` 在权威 user 行开启新 request 时替换已 terminal 的旧
  liveTurn，使队列晋升无需伪发 `turn.started` 也能立即绘制新轮 delta。

### 修复后验证

```text
go test ./application/assembly/integration -count=1 -timeout=180s
go test ./contract/protocol ./application/session/viewstate ./application/conversation -count=1
go test ./boot/sessiondapp/... -count=1 -timeout=180s
go test ./gui/... -count=1 -timeout=180s
go build ./...
go build -tags "gui,desktop,production" ./...
go vet ./...
node --test gui/frontend/dist/*.test.mjs
→ 全部通过（前端 1151 pass，0 fail）

go test ./... -count=1 -timeout=600s
→ 除既有、本改动未触碰的
  `application/session/history: TestAdaptEngineMessageMapsToolOutputIdentity`
  外全部通过；该失败与消息 ID / liveTurn / snapshot 刷新路径无关。
```

## 2026-11-07 hub-owned tray 与 sessiond 激活门补充验证

### 现场问题

split 现场把“索引里有会话”误当成“sessiond 已活着”。GUI 恢复视图或热加载时直接走
`host.invoke`，宿主被淘汰后只得到 `HOST_UNREACHABLE`；用户重复按发送又形成多条
重复 user 行。GUI 与 hub 两个进程还各自创建 systray，控制入口不唯一。

第二层现场原因：重启测试把工作目录设成构建目录，那里没有真实
`config/accounts.yaml`，sessiond 只加载 fallback 账户，模型请求没有真实流。
源码修复后改用仓库根作为 GUI/hub 工作目录，账号池恢复为真实的 agent/goalplan/
subagent/teammate 四个 deepseek-flash 账户。没有读取或输出配置正文。

### 修复

- `application/hub/server.InvokeHost` 统一增加 sessiond 激活门：
  `hostConn` 存在才直接调用；否则 `Wake(sessionID, "host.invoke:<method>")`
  拉起并等待 `host.register`。`session.snapshot/history/events`、
  `conversation.view/chat/recover` 以及所有 driver-facing owner 调用共用这条门。
- `boot/hubapp.HubTray` 成为 `--tray` 的唯一托盘控制面，提供打开/关闭 GUI、
  收掉全部 sessiond、完全关闭；GUI 收到 `SEELEX_HUB_OWNS_TRAY=1` 后不再创建
  第二个 systray，关窗即结束该 frontend。
- GUI 提交 admission RPC 在途时禁止重复 Enter，并立即显示
  “正在确认会话宿主…”；状态在成功或失败后统一清除。

### 验证

```text
go test ./application/hub/server -count=1 -timeout=180s
go test ./boot/hubapp ./gui ./infra/hub -count=1 -timeout=180s
go test ./test -run 'TestInfraFilesStayThin|TestInfraImportsStayOutOfBusinessLayers|TestHubHasNoFrontendOrEngineDependencies' -count=1
go build ./...
go build -tags "gui,desktop,production" ./...
go vet ./...
node --test gui/frontend/dist/*.test.mjs
→ 全部通过
```

实机拓扑：

```text
hub --tray
  ├─ GUI frontend（关闭不带走 hub/sessiond）
  └─ seelex-sessiond（按会话首访/唤醒激活）
```

使用仓库根作为工作目录重启后，`session.snapshot` 的 runtime 账号池为四个真实
deepseek-flash 角色，`sessiond` 由 hub 拉起并进入 `active`。
