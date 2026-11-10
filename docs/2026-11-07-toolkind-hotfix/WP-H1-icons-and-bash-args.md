# WP-H1 工具图标断链修复 + bash 入参缺失定位（2026-11-10）

## 背景（一句话）
工具分类图标已实现（commit 0227b6f4/47a21e64）但真机上全部显示终端图标；bash 调用摘要行总显示「入参未记录」。根因已由调度层定位，本包负责修复与验证。

## 缺陷 1：图标全是终端（根因已确认，修 3 行 + 补测试）

**根因**：`internal/host/runtime_port.go` 的 `RuntimePort` 是 `*assemble.Runtime` 的转发壳（约 40 个转发方法），但**没有转发 `ToolKindOf`**。`application/assembly/service.go` 的 `toolKindOf()` 经 `contract.ToolKindOfFor(service.Deps.Runtime)` 取能力时对 `RuntimePort` 类型断言失败 → 返回 nil → kind 恒空串 → 前端 `components.js` 的 `toolKindIcon("")` 回退 terminal。

**修法**：
1. `internal/host/runtime_port.go` 补一个转发方法：
   ```go
   func (port RuntimePort) ToolKindOf(toolName string) string { return port.Runtime.ToolKindOf(toolName) }
   ```
2. 补一个**组合根级**测试钉住断链（这是车道 A 漏测的层）：用真 `assemble.Runtime`（或最小可构造的 runtime）包进 `host.RuntimePort`，断言 `contract.ToolKindOfFor(port)` 非 nil 且 `port.ToolKindOf("bash") == "bash"`、`port.ToolKindOf("computer_click") == "computer"`。放 `internal/host/` 包内测试；若构造真 Runtime 过重，允许在 `boot/sessiondapp` 集成测试层钉（已有 runtime 装配）。

**纪律**：判据唯一落点仍是 `backend/tool/registry/tool_kind.go` 的 `KindOf`（按权限/能力族归类：readonly 族→read、readwrite 写位→write、bash/exec/ssh→bash、computer_*→computer、task/fork/jobs→async、websearch/fetch→web、MCP→plugin）。本包**不改判据、不改词表、不在第二处写前缀判断**。用户口径：分类即权限位置（读/写/终端/computer use/异步），判据表已按此口径归类，无需改动。

## 缺陷 2：bash 入参总显示「入参未记录」（根因未定，先复现再修）

**现象**：前端摘要行 `toolInvocationSummary`（components.js:942）只在 `tool.arguments` 为空时显示「入参未记录」——bash 调用**总是**如此，即 start/completed 两帧的 Arguments 到前端都空。

**链路**（每一环都接了参数，断点要实测找出）：
`Seele 引擎 session.ToolCallInfo.Arguments`
→ `application/execution/toolhooks/bridge.go` OnToolStart（info.Arguments 原样传出）
→ `application/execution/toolhooks/projection.go` Start(name, id, arguments)
→ `application/assembly/service_assembler_conversation_turn.go:322` AppendToolLocked（构造 model.ToolCall{Arguments: arguments}）
→ 会话快照/事件 `protocol.ToolCall`（json 字段 `arguments`）→ 前端 protocol.js upsert。

**排查步骤（按序）**：
1. 写一个复现测试：在 `application/assembly/integration/` 仿照既有集成用例，跑一轮带 bash 工具调用的会话（或直接单元级调 projection.Start 传非空 arguments），断言快照里 ToolCall.Arguments 非空。若集成层Arguments 已空 → 断点在 Seele 引擎侧（OnToolStart 时 arguments 未聚合？查 Seele 的 ToolCallInfo 填充时机）。
2. 若后端快照里有、前端显示没有 → 查 hub/split 传输序列化（`contract/hub`、sessiond 事件转发）是否丢 arguments 字段。
3. 若 start 帧空、completed 帧有 → 前端 `buildConversationItems` 已有 `existing.input = existing.input || tool.arguments` 合并逻辑，理论上能补——若没补上则查 upsert 顺序。
4. **注意**：bridge.go 的 `beginTool` 只发 ID 不动参数；`EnsureToolTranscript` 会转录参数。若 Seele 在流式工具调用时 OnToolStart 的 Arguments 为空串、OnToolComplete 才带全参，修法应在 projection 侧用 completed 帧的 arguments 回填（`Complete` 已收 arguments 参数，查它是否写回消息）。

**红线**：不改变 wire 格式既有字段语义；不删测试；不动 gui/frontend/dist 下文件（若确证前端合并逻辑缺陷，单独报告不改——前端是另一车道）。

## 验证命令（全绿才交付）
```
gofmt -l .
go build ./...
go vet ./internal/host/... ./application/... ./contract/...
go test ./internal/host/... ./application/execution/toolhooks/... ./application/assembly/... ./backend/tool/registry/... -count=1 -timeout=180s
```

## 交付格式
1) 红测证据（缺陷 1 的组合根断链测试先红；缺陷 2 的复现测试先红或明确记录"未能复现，实测定位于 X"）；2) 修后绿证据；3) 修改文件列表；4) 缺陷 2 的定位结论（断点在哪一层、证据）；5) 阻塞（没有写"无"）。不得只回"已完成"。

## 预算
约 60k token。超出或遇未决语义（如 Seele 侧行为无法在本仓修）→ 停止并报告，不擅自绕。
