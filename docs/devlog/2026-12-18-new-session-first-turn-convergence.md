# 2026-12-18 新建会话首轮状态停滞修复

范围：`gui/frontend/dist/client-state.js`、`gui/bridge.go`、对应回归测试；处理
`docs/issue/new-session-state-stall.md` 登记的问题。旧问题条目已删除（结论收在这里与模块 README）。

## 根因

真实 split 栈（隔离 gui-web + hub + sessiond + 假模型）复现后确认的主因是前端 live turn
收编判据与终态对账调度：

1. **临时 assistant 身份被当成永久身份**：生产 `conversation.chat` 路径的
   `message.added(assistant)` 与 `message.delta` 都指向临时 ID
   `turn:<turnID>:assistant`；回合收尾后权威快照把助手行换成持久 ID `message-N`。
   旧 `assistantSettledRow` 在 `durableAssistant` 存在时要求快照行 ID 严格相等，
   同时 `liveTurnProtectsUnsettledRows` 把临时行缺失当作"仍有未收编内容"，导致
   `durableTurnAcked` 永远失败：
   - `diag.terminalToAbsorbMs` 始终为 null、`unsettledShown` 每轮递增；
   - 终态对账进入 8s 宽限轮询，并且它挂在 `eventChain` 上，期间后续实时事件（新回合 /
     新会话首轮）全部被串行阻塞——界面停在等待态，切会话或整页刷新才恢复。
2. **终态收敛无强制刷新兜底**：`snapshot.changed` 在 `revision <= snapshotRevisionFloor`
   时被吞掉；`message.delta` 命中缓冲后也依赖匹配的 `message.added`。终态
   `chat.changed(running=false)`（revision=0）虽不被 floor 过滤，但旧流程只记
   `terminalSeen`，没有立即触发一次权威刷新把持久行收编回来。
3. **split 目录读缓存跨订阅换代复用**：`syncSubscriptionToView` 先读快照（此时 hub
   observer 仍指向旧会话，empty-draft 可见性按 `attachedSessionIDs` 去重，且 `sessions`
   附加读面有 1s TTL）再重建订阅；切换后的首次 refresh 可能复用旧目录，新建空草稿在侧栏
   出现重复"未命名会话"或当前草稿缺失。

## 修复

- `client-state.js`
  - `assistantSettledRow` / `liveTurnProtectsUnsettledRows`：识别
    `turn:<turnID>:assistant` 为流式临时身份；权威快照出现覆盖本轮流式正文的新持久行
    （排除回合基线旧行）时按内容收编，不再要求临时 ID 与 `message-N` 相等。
  - 终态对账改走独立 `reconcileChain`（原注释本就要求"链外轮询"，实现误挂到
    `eventChain`），宽限轮询不再阻塞后续事件；每回合仍按既有宽限窗/重试/横幅口径收口。
  - pending 看门狗不再在 `chat.running === true` 时直接 return：运行中若提交迟迟
    未被认领/事件停滞，也刷新一次并有限重试（运行中最多两次、3s 间隔）。
- `gui/bridge.go`
  - `resubscribeWithSnapshot` 完成订阅换代后调用驱动器可选 `InvalidateReadCaches`，
    让紧接着的 refresh 用新 observer filter 重新投影会话目录（消除旧空草稿重复行）。
- 回归测试
  - 新增 `gui/frontend/dist/new-session-first-turn-convergence.test.mjs`：覆盖临时
    assistant ID 换持久 ID 收编、终态 `snapshot.changed` 被 revision floor 吞掉时的强制
    收敛、终态对账宽限窗不阻塞 `eventChain`。
  - `gui/bridge_snapshot_once_test.go` 增加订阅换代后读缓存失效断言。

## 验证

- `node --test gui/frontend/dist/new-session-first-turn-convergence.test.mjs`
- `node --test gui/frontend/dist/*.test.mjs`（全量前端用例；注：既有
  `settle-flicker-regression.test.mjs` 的 60ms 宽限断言在 Windows 高负载下存在历史偶发
  超时，与本次改动无关，HEAD 同样可复现）
- `go test ./gui -run 'TestBridgeViewSwitchReadsSnapshotOnce|TestBridgeBeginNewSession|TestBridgeResumeSession' -count=1`

## 未改动的假设

- 空草稿首帧在 split 驱动仍可能缺 `session.draft/status/chat`（hub
  `isUnmaterializedEmptyDraft` 短路不带 View）；本次用订阅换代缓存失效修复了由此引发的
  目录重复行症状，未扩展读面协议字段。
- `session.create` 本身仍不广播板级事件；同一实例内的新建流程由驱动 refresh 收敛，
  跨窗口即时同步不在本次范围。
