# sessiondapp/integration

## 生态位

该测试包覆盖需要“真 hub + 真管道 + 真宿主/子进程”的 sessiond 集成行为。

## 职责与非职责

职责：验证宿主注册、租约、子会话身份、进度投影、任务委派和真实关闭链。

非职责：不进入 sessiond 生产闭包，不测试纯函数细节，不复制生产装配语义。

## 文件结构与核心实现

- `sessiond_task_test.go`：真板、真 sessiond 子进程与真 store 的任务委派。
- `system_smoke_process_test.go`：真 sessiond 子进程下的跨进程事件顺序、TTFT、
  空闲挂起续聊与图片预上传冒烟。
- `subsession_identity_test.go`：子会话身份与 parent 块线上往返。
- `subsession_parent_register_test.go`：父会话归属和进度落点。
- `subsession_progress_test.go`：进度帧与断传输后的可观测失败。
- `support_test.go`：仅测试使用的 hub client、进程表与 helper 二进制夹具。

## 数据流与依赖方向

测试通过根 `boot` 装配 hub，通过 `boot/sessiondapp` 装配宿主，经
`internal/hubwire` 建立真实本机 IPC。生产包不得反向 import 本测试包。

## 并发与安全语义

所有异步子进程都注册清理；连接关闭和收尸必须在测试结束前完成。夹具只写临时目录。

## 扩展方式与 Review 指南

新增跨进程用例时优先复用 `identityRig`、`taskRig` 和真实协议；不要用空结果或假 hub
替代要验证的跨进程事实。

## 测试与验证

```text
go test ./boot/sessiondapp/integration -count=1 -timeout=120s
SEELEX_PROCESS_TEST=1 go test ./boot/sessiondapp/integration \
  -run TestSplitSystemProcessSmokeOrderingTTFTAndMediaPreparse -count=1 -v
```

系统冒烟使用本地确定性 provider；`media.attach` 必须在发送前返回图片 ref 和尺寸，
首轮的 `turn.started/item.delta/tool.started/tool.completed/turn.completed` 顺序与
跨轮 `seq` 必须连续，并对首包和工具返回设置时限。空闲挂起只释放驻留内容，不得让
sessiond 进程退出；下一轮必须自动恢复并继续原时间线。

## 文件与函数索引

测试辅助函数随用例维护；生产 API 的唯一索引在 `boot/sessiondapp/README.md` 和源码。
