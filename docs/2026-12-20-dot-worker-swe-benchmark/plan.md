# Dot→Worker SWE Benchmark 与侧边栏 Web 展示面打点项

> 日期：2026-12-20。实际运行与结果见 [`report.md`](report.md)（30 题 pass@1 0.3333，
> 侧边栏 Web 展示面静态 30/30 PASS + 实时 5/5 PASS）。本文保留最初登记的打点项与验收口径。

## 已登记的运行打点

- Suite：`dot-worker-one-dot-30swe-20261220`（30 题、attempt-1、1 hub + 1 Dot + 30 工作区，
  前 4 题并发 4，后续并发 8、Worker role=`backend-coding`）
- 运行日志：评测工作区 `user-20261220-dot-worker/one-dot-pass1-30swe.log` 与 `one-dot-finish.log`
- 结果目录：评测工作区 `runs/dot-worker-one-dot-30swe-20261220/attempt-1/`
- 运行期采样项：Dot 审批数、Worker 审批数（应为 0）、Worker 终态、耗时、patch 字节数、
  grade resolved / F2P / P2P / 自测、pass@1、失败分类。

## 待测打点项：侧边栏 Web 展示面（用户 2026-12-20 追加）

> 状态：**已测（2026-12-20）**。静态交互 30/30 PASS、实时状态 5/5 PASS；证据在
> `runs/dot-worker-one-dot-30swe-20261220/attempt-1/sidebar-web-evidence/`（summary.json、
> realtime_summary.json、1600×1000 与 1280×800 截图）。测试期间发现并修复：
> ① Worker chip/指针裸展示 `ws-*`（`91806a82`）；② 板级事件帧 kind 误用导致看板不实时刷新
> （`6587da44`）。

### 覆盖范围

1. **聊天页左侧会话侧栏（`#session-list`）**
   - Worker 会话作为顶层会话出现，归属正确的工作区分组；Dot 私聊/群聊不混入普通会话列表。
   - 标题不为空、不出现裸 session id；状态点/状态文本与 Worker 真实状态一致（运行中/就绪/失败等）。
   - 同工作区下 Dot 派出的 Worker 与普通会话重名时编号正确、无重复行、刷新/重进页面后行不丢。
   - 完成/失败后侧栏状态与 ledgers / Snapshot 一致，不残留 running。
2. **联系人页（`#left-page-contacts` / `#dot-view`）**
   - 新建 Dot 后即时出现在联系人列表（无需 reload），展示 name / plugin / 管辖工作区 / 绑定状态。
   - Worker 不误进入联系人列表；Dot 状态（工作台就绪/运行中/已钉住）与本 Dot 实际状态一致。
3. **Agent 工作台 Dots 页（`#left-page-dots` / `#dot-windows`）**
   - 1:1 私聊窗口行存在且可点击进入 Dot 会话；未读计数/置顶态不串线。
   - 群聊/任务看板中 Worker chip 展示 role_id 的可读角色名、状态、目标工作区；unread 标记正确。
   - 右栏 Dot dock（`group-todo` / `dot-todo` / `workers` / `memory`）读取同一账本：Worker 指针列表
     显示 role / workspace / status，不重复、不遗漏、不裸泄漏原始 id 到主要展示位。
   - 点击 `data-jump-worker` / 会话行跳转到 Worker 工程会话；顶部返回面包屑（`data-worker-jump-back`）
     能返回原 Dot 会话，不串会话、不丢目标会话。
4. **实时性与交互**
   - Worker 从 running → done/failed/blocked_permission 时，侧栏行状态与右栏 Worker 指针同步刷新，
     不需要刷新页面。
   - Worker 审批 / 交付未读在侧栏与看板的状态一致；消费（mark_read / 打开会话）后未读清除正确。
   - 左栏折叠/展开工作区分组、切换聊天/联系人/工作台页、窄窗口（至少 1280×800 与 1600×1000）
     不出现横向溢出、主操作按钮被浮层遮挡、控制台 error。
5. **证据留档**
   - 每项输出 PASS/FAIL、截图（默认宽度 + 窄宽度）、关键 DOM 文本、`consoleErrors`、
     `summary.json` 与相关会话/账本 JSONL；FAIL 必须记录可复现交互步骤与根因候选。

## 验收门

- 上述 1–4 项全部 PASS 且证据留档，才可把“侧边栏 Web 展示面”记为通过；
- 任何一项 FAIL：单独登记缺陷并复测，不能用“正式 benchmark 分数已出”替代侧边栏验收。
