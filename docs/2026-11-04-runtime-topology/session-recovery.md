# 会话恢复链路与所有权

> 状态：T6 设计裁决。本文区分“用户恢复一条会话”“崩溃接管补结局”和
> “读取恢复状态”三条链路；三者都经过 hub 路由，但恢复内容与状态机只属于
> sessiond/Application。

## 1. 结论

会话恢复**不是恢复到 hub**，也不是 frontend 绕过 hub 直接连接 sessiond。

用户触发的恢复链路固定为：

```text
frontend
  → hub（session.resume）
  → 所属 sessiond（host.register / host.deliver / host.invoke）
  → sessiond Application
  → store
```

hub 是恢复请求的入口、会话归属路由与写权协调者；sessiond 是恢复内容的执行者。
会话历史、上下文窗口、压缩记录、Runtime、队列与执行现场由 sessiond 从 store
重建。hub 不持有这些状态的第二份副本，也不从 store 自行组装一个“恢复后的会话”。

## 2. 三条不能混用的链路

### 2.1 用户恢复会话

入口端口：

```text
port.SessionLifecycle.ResumeSession
  → contract/hub session.resume
  → hub Server.Wake
  → sessiond 注册并获得 epoch
  → sessiond Application/Session.Resume
  → store
```

`session.resume` 的同步回执只表示：

- 板已经确认会话索引存在；
- 板已经找到或拉起所属 sessiond；
- 宿主已经注册，板已返回该任写者的 epoch。

它**不表示**会话正文与 Runtime 已经在 frontend 本地可用。frontend 随后通过
`session.snapshot` / `session.history` 等读面取得投影。若冷加载异步完成，
frontend 仍以 sessiond 发布的事实为准。

### 2.2 崩溃接管补结局

旧 sessiond 租约到期后，新 sessiond 注册取得 `epoch+1`。hub 在新写者获准写第一批
业务事件之前，扫描持久时间线并补写旧 epoch 未收口回合的 `turn.interrupted`：

```text
store lease / journal
  → hub 检测接管
  → sessionunit.PlanTakeoverRecovery
  → hub host.append 先落盘、再扇出
  → 新 sessiond 开始接收业务写入
```

这一步是 hub 的板侧独立不变量：只有它同时掌握租约授予、旧 epoch 与新 epoch 的顺序。
它补的是**回合结局事实**，不是会话内容恢复，也不重建 Runtime。

### 2.3 读取恢复状态

P2 规划的 `conversation.recover` 是恢复状态读面：

```text
frontend
  → hub（conversation.recover）
  → 会话所属 sessiond
  → application/conversation.UnifiedApplication.Recover
```

它返回 `live` / `cold` / `interrupted` / `missing` 等状态投影，不执行恢复。
真正把 cold 会话装载起来仍要走 `session.resume`。

## 3. 所有权

| 事实或动作 | 唯一 owner | hub 的角色 |
|---|---|---|
| 会话索引行、驻留状态、写权 epoch | sessionunit + store lease | 读索引、发租约、路由、观察 |
| 会话正文、历史、上下文、压缩记录 | sessiond/Application + store | 不读取、不复制、不重建 |
| hot / restoring / cold 分支 | `application/session.ResumeApplication` | 只把命令送到所属 sessiond |
| 旧 epoch 未收口回合的筛选 | sessionunit | 计算并补写 `turn.interrupted` |
| 恢复后的 snapshot/history | sessiond | 通过宿主调用取回并投影 |
| frontend 当前选中会话与滚动锚点 | frontend | 不进入任何 unit |

## 4. 审查判据

1. `session.resume` 只能走 hub 路由；frontend 进程不得 import store/Application。
2. hub 不得 import `application/session` 来实现内容恢复；它只依赖会话驻留端口。
3. `turn.interrupted` 的接管补写必须早于新宿主业务写入，并由 hub 的唯一 append
   路径先落盘再扇出。
4. `conversation.recover` 只读状态，不得偷偷执行 cold load。
5. 现有跨进程证据
   `TestSplitHeadlessReachesTheSessiondRow`、`TestDriverSessionLifecycleOverHubPipe`
   必须继续证明 Resume → Snapshot/History/Submit 的请求跨越 hub 到达 sessiond。
