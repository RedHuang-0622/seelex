# WP-5：session.delete 重设计——顺序、门禁与前端缓存失效（用户定案设计）

> 来源：WP-4 冒烟缺陷（dormant 未绑定会话不可删）+ 用户 2026-11-08 口述定案。
> 执行宪法同 WP-4；Bugfix 铁律：先红后绿。Token 预算 ~200k。

## 用户定案的删除顺序（权威规格）

1. **hub 关掉该会话的 sessiond**（若有活宿主；dormant 此步空过）；
2. **通知全部 frontends 清对应会话缓存**：若某前端当前视图正是该会话 → 清空当前视图；否则失效该会话的行缓存与书签。**此步必须先于第 3 步**（防前端在删除中途重拉把缓存复活）；
3. hub 删除对应存储内容（dormant 按 session_id 直接定位 store 目录，绑定只作归属展示不作定位依据）；
4. 前两道门禁通过后，删内存注册表元数据（Index.Remove）；
5. frontends 同步移除会话列表条目（收到列表更新后）。
6. **TUI 与 GUI 同等支持**（两者的驱动侧缓存同源：driver/boardview.Cache）。

## 现状与差距

- 三步主链已存在（`application/hub/server/session_lifecycle_rpc.go:40` handleSessionDelete：活宿主→invokeOwner+evict；休眠→dataDeleter；最后 Index.Remove）——顺序与门禁符合定案；
- **差距 A（定位器）**：`boot/hubapp/hub_session_delete.go:49` 绑定缺失即拒绝。修复：绑定在走原路；绑定缺失按确定性命名 `sessions-json/project-*/session-<Hash(session_id)>` 定位（`store/sessionstore.go:1537` 命名权威）+ 读 metadata/system.json 确认 session_id 防碰撞；附带清 lease epoch 目录（`LeaseEpochStore.SessionDir` 同哈希）；
- **差距 B（前端失效）**：LRU 淘汰广播已有先例（`application/hub/lru.go:272` 发 `{"kind":"evicted"}` board_event），但前端不消费 @board 流（memory 记录）。新增 `session-deleted` 失效事件 + tui/gui 驱动侧消费：boardview.Cache 增 InvalidateSession 规则；当前视图命中 → 清空视图；会话目录条目移除；
- **差距 C（调度空壳）**：调度任务建会话不注册进列表（或完成即删）——用户已定案，另批实施。

## 实施序（每步先红后绿）

| # | 步骤 | 文件面 |
|---|---|---|
| 1 | 定位器修复（红测：无绑定 dormant 会话删除成功） | `boot/hubapp/hub_session_delete.go` + 新 `hub_session_delete_test.go` |
| 2 | 契约：失效事件形状（board_event kind=session-deleted，载荷 session_id） | `contract/hub`（若复用 board_event 通道则零新方法） |
| 3 | hub 发射：删除流程第 2 步前广播失效 | `application/hub/server/session_lifecycle_rpc.go`（或 lru.go 同通道） |
| 4 | 前端消费：boardview InvalidateSession + 当前视图清空 + 会话列表移除 | `driver/boardview`、`tui/driver_client.go`、`gui/driver_deps.go` |
| 5 | 全链验证 + 指定活标本复验（s-9b32d5398823b982ab84ce23935a0c28 仍在列表） | 冒烟重跑阶段 2 |

## 验证

```text
gofmt -l . && go build ./... && go vet ./...
go test ./boot/hubapp/ ./application/hub/... ./driver/... ./tui/ ./gui/ -count=1
go test ./test/ -count=1
```

实机：重建 guidev hub 产物 → 重启板 → 对活标本 s-9b32d539 执行 session.delete → 三方证据（hub 列表消项 / store 目录消失 / TUI 列表消项且当前视图清空）。

## 实施记录（2026-11-08）

- **步骤 1 定位器：完成 ✅**（红→绿→实机三验）
  - 红测 `TestHubSessionDataDeleterDeletesUnboundSessionByLocation` 首跑失败（"没有项目绑定"，复现实机症状）→ 修复后绿；`go test ./boot/hubapp/` 全绿。
  - 修复内容：绑定在走原路（router.DeleteWorkspace）；绑定缺失按 `project-*/session-<Hash(session_id)>` 确定性定位 + **目录身份双源反核**（metadata/system.json 或 metadata/message.json 模块头，后者是 message commit 时必写的信封）——首版只核 system.json 被实机拦截（session.create 会话无系统提示词快照），身份双源化后通过。
  - 实机三验（guidev 真板，debug rpc 与 TUI 同契约链路）：
    1. active 宿主存活删除 ✅（84ms，宿主路径）；
    2. **dormant + 未绑定 + 有内容 → `{"deleted": true}`（12ms），列表零残留** ✅（本轮缺陷的精确靶心）；
    3. 附带修正两处误导文案："没有项目绑定"→"在数据根里不存在（既无绑定也无存储目录）"（index-only 空会话重启后自愈的现场解释）。
  - 顺带发现：未绑定会话落盘在 `project-e3b0c44298fc1c14`（空串哈希的"无项目"作用域）。
- **步骤 2-4（前端缓存失效：boardview InvalidateSession + 当前视图清空 + 会话目录移除）**：设计已定（见上表），实施未开始。
- 活标本 `s-9b32d539…` 已随 hub 冷扫描自愈消失（index-only 条目）；验证用的合成标本已删净。

## 补修：`session.delete` 串行门禁（2026-11-08 WP-4 重跑）

WP-5 首版只覆盖"未绑定但有会话目录"。WP-4 重跑发现 `session.create` 会产生
**index-only** 会话：索引行存在，但持久目录尚未物化。首版数据删除器把
"没有持久数据"直接报成读取失败，导致后续索引删除永远到不了。这里把删除链拆成
可逐段确认的串行门禁，错误返回只回答当前门禁的一句话。

### 串行链路

```text
S0 参数门禁：session_id 非空
  -> S1 索引准入：该 session_id 必须在板索引中存在
  -> S2 活跃宿主门禁：有活宿主时先宿主删除 + 淘汰；无活宿主空过
  -> S3 持久数据门禁：删除目录；无持久数据是合法通过态
  -> S4 索引移除：删除派生索引行
  -> S5 广播：发布 deleted 事实
```

### 阶段门禁与返回

| 门禁 | 允许通过 | 显式返回 | 禁止的混淆 |
|---|---|---|---|
| S0 参数 | `session_id` 非空 | 缺参 → `SESSION_NOT_FOUND`，文案点名缺少 `session_id` | 不拿空串去查 store |
| S1 索引 | 索引命中 | 未命中 → `SESSION_NOT_FOUND`；索引读错 → `READ_FAILED` | 不把"索引没有"报成 store 读取失败 |
| S2 活宿主 | 无宿主空过；有宿主则宿主删除并淘汰 | busy → `SESSION_BUSY`；宿主不可达 → `HOST_UNREACHABLE` | 不把 busy 删除降级成静态删盘 |
| S3 持久数据 | 目录删除成功；或返回 `ErrSessionDataNotFound` 明确表示"无数据" | 身份不符/读盘/删除失败 → `READ_FAILED` | 不把"没有目录"与"目录坏了"合成一句 |
| S4 索引移除 | `Index.Remove` 成功 | 失败 → `READ_FAILED`，并说明存储前序门禁已通过 | 不在数据删失败时先删索引 |
| S5 广播 | 发布 board deleted 事件 | 广播不参与删除成败判定 | 不拿广播替代前序门禁 |

### 三态判据

S1 已证明索引行存在，因此 S3 的 `ErrSessionDataNotFound` 表示 **index-only**：
继续执行 S4，整次删除返回 `{"deleted":true}`。

- 索引存在 + 持久数据存在：S3 删除数据 → S4 删除索引；
- 索引存在 + 持久数据不存在：S3 以 `ErrSessionDataNotFound` 通过 → S4 删除索引；
- 索引不存在：S1 直接回 `SESSION_NOT_FOUND`，S2/S3 都不执行。

回归门禁：

- `TestHubSessionDataDeleterReportsAbsentData`：数据端口把缺失报成专用哨兵；
- `TestSessionDeleteIndexOnlyDormantRemovesIndex`：index-only 会话返回 deleted 且索引归零；
- `TestSessionDeleteUnknownSessionDoesNotProbeStore`：未知会话返回 `SESSION_NOT_FOUND`，不进入 store。

实施结果（2026-11-08）：

- `application/hub.ErrSessionDataNotFound` 是唯一“索引存在但尚无持久数据”的哨兵；
- RPC 索引准入先于 host/store，数据缺失哨兵通过 S3、索引移除继续；
- 数据目录身份核验失败与租约目录删除失败仍阻断 S4，不把坏数据伪装成 index-only；
- 三只红测均已先红后绿；
- 重建 hub 后 WP-4 阶段 2 实机 PASS：新建 index-only 未绑定会话
  `s-wp6gates-20261108-stage2` 删除后，session.list 与 board.state 均为 0 残留，
  后续 snapshot 返回 `SESSION_NOT_FOUND`。
