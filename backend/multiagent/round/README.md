# round —— job / subagent / teammate 三方共用的一轮回合执行核

`RunRound(Scene + Member + Task) → Record`：一处实现、两处调用（W6 / D10）。

## 为什么有这个包

此前两条执行路径各写一遍"跑一轮"：

- **subagent**（父进程内的协程）：`backend/tool/node/agent_node.go` 的 `AgentNode.Run` —— 节点会话
  `SetMaxLoops` → `ChatStream`（分片投进节点实时面）→ 完成节点记录。
- **teammate**（独立进程 / 进程内两种宿主）：`backend/engine/assemble/runtime_role_turn.go` 的
  `runRoleRound` —— 角色引擎 → 重设系统提示 → `ChatStream`（分片交给 `OnDelta`）→ 单元记录。

重复的不是"怎么装配执行面"（那边差得远：节点走 PromptBlocks / SceneScope，角色走权限主档、
插件装配、项目根绑定——那些留在各自装配处，一行也没搬），而是**一轮回合本身的纪律**：

- 一次跑 **恰好一条** Record（跑挂了也是记录，不是"没产出"）；
- 正文分片在**跑的过程中**经注入端口扇出（不是回合结束后补投影）；
- 空分片不投；
- 执行面取不到 / 不支持本轮要求时**显式报错**，绝不假装跑过一轮。

## 刻意不做的两件事

- **Record 的落点不做成端口**：两处落点语义本来就不同（subagent 是"完成节点记录"一格；
  teammate 是 running 先写、终态后补的两阶段单元记录 + 作业输出文件）。抽成端口只会得到
  一个双方各写一遍、谁也不共用的空壳；共用的是 Record 的**形状与不变式**，落点由调用方
  拿返回值自己落。
- **不装会话获取**：`Ports.Open` 由调用方给（哪一份会话、是否 Register、权限怎么分，都是宿主事实）。

## 测试

```bash
go test ./backend/multiagent/round/ -count=1
```

`round_test.go` 覆盖：恰好一条 Record、分片按序扇出、空分片不投、执行面缺失时显式报错。
