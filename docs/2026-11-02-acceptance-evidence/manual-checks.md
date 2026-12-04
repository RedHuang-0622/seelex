# P6 人工验证清单（只有人能做的那一截）

> 机器能验的部分见同目录 `README.md` 第 1–4 节。本文件只列**必须有人在真实桌面/真机上眯一眼或动手**的判据。
> agent 不代劳、不截图、不驱动 GUI：桌面是用户的工作台，不是画布。

## 前置

1. 在仓库根目录、**main 分支且工作区干净**（先 `git status` 确认）的状态下重建四产物：

   ```powershell
   & "G:\Tools\Git\Git\bin\bash.exe" -lc "cd /g/Program/go/seelex && scripts/build-dev.sh all"
   ```

   产物落在 `dist/bin/`：`seelex_gui.exe`、`seelex_tui.exe`、`seelex-hub.exe`、`seelex-sessiond.exe`。
   要求：**四产物时间戳都新于 HEAD 提交时间**（否则说明构建没覆盖）。

2. 记下 HEAD：`git log -1 --format='%h %ad'`。本清单的结论只对这一个 HEAD 有效。

3. 每验完一条，把结果写回本文件末尾的「记录」表（PASS / FAIL + 一句话现象 + 时间）。

## 判据 1 · 托盘图标可见

1. 起 `dist/bin/seelex_gui.exe`（正常双击或命令行起均可）。
2. 在 GUI 里开会话、发一句话（等价 `turn.on`），等它跑完。
3. **点窗口右上角关闭按钮**。
4. 期望：窗口消失，**任务栏通知区出现 seelex 托盘图标**；进程仍在（任务管理器里 `seelex_gui.exe` 还在）。

失败现象示例：窗口关了进程也退了（= 关窗被当成退出）；或图标不出现。

## 判据 2 · 托盘退出后无残留

1. 承接判据 1（托盘图标在）。
2. 右键托盘图标 → 选「退出」。
3. 期望：GUI 进程完全退出；任务管理器里**没有** `seelex_gui.exe` 残留。
4. 同时用 `Get-Process seelex*` 确认没有孤儿 `seelex-hub.exe` / `seelex-sessiond.exe`（hub 若由 GUI 拉起，应随之收尾；若你手动起过 hub 则单独算）。

## 判据 3 · hub 被强杀后的恢复

> 这条与 `test::TestTwoRunningViewThirdThenSwitchedFinishesCold` 同源，是本轮正在修的那条链路。

1. 起 hub（`dist/bin/seelex-hub.exe`），从端点文件确认它在跑（端点文件位置见 `boot/hub_endpoint.go`）。
2. 让 GUI 连上并开一个会话、发一句话，等 idle。
3. **`kill -9`（Windows 上是 `Stop-Process -Force`）hub 进程**。
4. 期望：没有孤儿 session host 卡住（`Get-Process seelex-sessiond` 要么空，要么能被正常收掉）。
5. 重启 hub，GUI 重连，对该会话 `resume`。
6. 期望：会话能恢复、历史消息在、能继续发下一句。

## 判据 4 · MaxLiveHosts 淘汰

1. 连续开 **6 个以上**会话（出厂 `runtime.max_live_hosts` = 4）。
2. 让最旧的几个都处于空闲。
3. 期望：最旧的空闲会话被淘汰（宿主机进程数不超过上限），**淘汰后 `resume` 仍成功**。

注意：不要在被淘汰的会话里留下未完成审批，否则会变成孤儿审批（那是另一条处置口）。

## 判据 5 · 空闲清理

1. 开一个会话发一句话后放着不动（出厂 `runtime.max_idle_minutes` = 15）。
2. 等 ≥15 分钟。
3. 期望：该会话被清掉（宿主退出）。
4. 同时在另一个会话里**保持有活**（正在跑 turn），期望它**不被误杀**。

> 想缩短等待可在配置里把空闲分钟数调小（属验证手段，不是改判据）。

## 判据 6 · 托盘二段式 supervisor

1. 承接判据 1，GUI 在托盘里活着。
2. 用任务管理器杀掉 **webview 子进程**（不是整个 `seelex_gui.exe`）。
3. 期望：supervisor / host **仍在**，GUI 能自行恢复或至少不整体崩掉。

## 判据 7 · 审批卡全链渲染

1. 触发一个需要审批的动作（提案路径）。
2. 期望卡片上**同时**看到：问题、选项、风险、工具、预览、超时、以及十字段提案（intent / lineage / touches / blast_radius / reversibility / rollback_plan / evidence_refs / cost / idempotency_key / expires_at）。
3. 点「同意」后：卡片消失、动作确实执行、账本里能查到这条裁决。

失败现象：只有问题+按钮而没有证据面（= 提案没带上来，属 `interaction.proposal` 缺失）。

## 记录

| 判据 | 结果 | 现象 | 时间 |
|---|---|---|---|
| 1 托盘图标可见 | | | |
| 2 退出无残留 | | | |
| 3 hub 强杀恢复 | | | |
| 4 MaxLiveHosts 淘汰 | | | |
| 5 空闲清理 | | | |
| 6 二段式 supervisor | | | |
| 7 审批卡全链 | | | |

## 已知不必验的

- `seelex-hub debug rpc --method board.state`：本轮 `wi-p6-headless` 正在实现（此前子命令与 loopback 端点都不存在）。该项由机器验收，不进本清单。
- 四产物 `--version` 逐字一致：机器可验（`boot` 包 AST 门禁 + 直接跑三条控制台产物），不进本清单。
