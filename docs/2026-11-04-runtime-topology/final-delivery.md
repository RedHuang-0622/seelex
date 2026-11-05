# Hub 统一施工交付记录

> 状态：T0–T7 全部完成。

## 1. 契约与端口

- `contract/hub.ProtoVersion` 从 v8 升至 v18：
  - v17 增加 `policy.changed` 推送；
  - v18 把 `media.attach` 改为有界分块上传。
- 新增：goal、P1 账户/工作区读面、P2 对话面、P3 policy、P4 workspace/media/
  work-item/schedule、P5 账户写面/SSH、P6 会话生命周期。
- 宽端口保持既有方法；需要当前视图会话的调用通过显式 session 动作适配，
  没有把业务判定复制到板侧。
- GUI split 的 `DriverPorts`、当前会话绑定、台账与 `hello.implemented` 已同步。

## 2. 删除与合并

| 旧面 | 新唯一落点 |
|---|---|
| server 内恢复候选、LRU 候选、dormant 判据 | `application/hub/units/sessionunit` |
| host.append persist-then-publish 双路径 | `application/hub/hostappend.go` |
| 前端各自解释 `HostEvent` | `driver/boardview.EventOfPush` / `IsGapPush` |
| 根 `boot` 的单体生产装配 | `boot/{hubapp,sessiondapp,frontendapp,monoapp,supervisorapp,shared}` |
| `internal/host.WorkspacePort` 实现 | `internal/host/workspaceadapter.Port` |
| `internal/host.SessionPort` / `SessionManager` 实现 | `internal/host/sessionadapter` |
| conversation stream/records/compressed store | `internal/host/conversationadapter` |
| account window/residency/role sessions/skill activation | `internal/host/policyadapter` |
| account admin/goal coordinator | `internal/host/executionadapter` |
| provider message 转换 | `internal/host/messageadapter.Adapt` |

根 `internal/host` 暂保留类型别名和单行构造转发；各包 README 已登记删除里程碑。

## 3. `go list -deps` 差集（相对 HEAD）

`infra/hub`：

- 新增内部包：`boot/hubapp`、`boot/shared`、`internal/fsretry`、`internal/hubwire`。
- 删除 application/assembly、backend engine/tool、driver、frontend、kernel、store 领域的
  大段闭包；hub 不再编译执行引擎和前端。

`infra/sessiond`：

- 新增内部包：`boot/sessiondapp`、`boot/shared`、`internal/fsretry`、`internal/hubwire`，
  以及六个 host adapter 子包。
- 删除：`application/hub/server`、hub units、frontend、driver、supervisor、TUI 等闭包。

机器门禁：

- `test/runtime_topology_baseline_test.go`
- `TestSessiondHasNoHubServerDependency`
- `TestHubHasNoFrontendOrEngineDependencies`
- `TestFrontendHasNoOwnerOrEngineDependencies`
- `internal/host/host_boundary_test.go`

## 4. 验证

已通过：

```text
go build ./...
go build -tags "gui desktop production" ./...
go test ./application/...
go test ./backend/...
go test ./boot/...
go test ./contract/... ./driver/... ./e2e/...
go test ./gui/... ./tui/... ./headless/...
go test ./store/... ./kernel/... ./middle/... ./internal/... ./infra/...
go test ./test/...
go vet ./internal/host/... ./boot/... ./application/hub/server ./contract/hub \
  ./driver/hubclient ./driver/port ./gui ./test
```

曾受并行/环境影响的 compaction、sessiond 子进程预算与单条 GUI 链路均已单独复跑通过；
`gui/terminal` 真 PTY 用例已改为先剥离 ANSI 控制序列再断言。

## 5. 安全与传输收口

- **媒体**：`media.attach` 使用 `upload_id/offset/finish` 分块；单帧上限
  `ComposerImageChunkBytes = 512 KiB`，总图上限
  `ComposerImageMaxBytes = 5 MiB`。sessiond 做顺序、元数据一致性和总大小校验，
  只在 finished 帧调用媒体 owner。
- **workspace 权限**：板侧先读取会话生效权限档；`manual` 拒绝，`edit/auto/full`
  才允许项目写。拒绝发生在 owner 调用前。
- **workspace 审计**：成功写追加 `workspace.changed` journal entry，回执带
  `audit_seq`；审计失败显式报“已执行但未落审计”，不静默成功。
- **policy 通知**：成功 `policy.write` 推送 `policy.changed`，载荷只含
  `session_id` 与 `op`，不复制策略真相。

## 6. 未决语义

- 会话恢复已冻结为 `frontend → hub → sessiond → Application → store`；hub 只路由、
  发租约与补 `turn.interrupted`，不重建会话内容。
- `conversation.chat` 的既有端口没有幂等键；本轮未擅自改变 owner 语义。
- 队列编辑仍按 owner 既有索引语义迁移；本轮未新增 revision/CAS。

## 7. 架构对照

迁移前、当前实现与目标终态的图及差异见
[`architecture-comparison.md`](architecture-comparison.md)。目标图的事实源是
[`session-split-implementation-spec.md`](../arch/session-split-implementation-spec.md)
§2；当前主链已对齐，唯一明确未收口项是 headless/debug 驱动仍为独立前端入口。

## 8. 最终验收补充（2026-11-05）

按交接文档从 T0 重新对账并串行复跑。最终验收另外暴露并修复了两处冷草稿回归：

- 草稿物化不再把“未选择 workspace”解释成“清空 CLI 进程级项目根”；显式清理仍由
  `DraftEntry` 负责，避免首轮文件工具因 `project scope` 未绑定而失败。
- 草稿物化把 task 台账的当前会话切到早分配 SID，`todo_add` 等工具产生的活体行
  才能被项目看板的 `WorkTableRowsFor` 读到。

最终验证通过：

```text
go build ./...
go build -tags "gui,desktop,production" ./...
go vet ./application/... ./boot/... ./contract/hub ./driver/... ./internal/hubwire ./test
go test ./application/... ./backend/... -count=1 -timeout=20m
go test ./boot/... ./contract/... ./driver/... -count=1 -timeout=20m
go test ./gui/... ./tui/... ./headless/... ./e2e/... -count=1 -timeout=20m
go test ./store/... ./kernel/... ./middle/... ./internal/... ./infra/... -count=1 -timeout=20m
go test ./test/... -count=1 -timeout=20m
node --test gui/frontend/dist/*.test.mjs
git diff --check
```

Node 前端用例 1110 条全部通过。工作树中仍有本交接之外的用户改动，本轮未提交、
未推送，也未清理任何 `.seelex`、`dist/` 或真实配置。
