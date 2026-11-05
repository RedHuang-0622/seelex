# 深度闸累加口径修正 — 实测记录（wi-m1d-depth）

## 根因（派活方已核）：`childEnv` 把"祖先层数"写成了"本进程层数+1"

`SEELEX_SUBSESSION_DEPTH` 的语义是"我有几层 subsession 祖先"（`normalizeSessiond` 的判据是
`depth >= 1` 即拒，文案里的 `depth+1` 才是"第几层"）。第 1 层 subsession 的**祖先层数是 0**。

旧 `childEnv`（`boot/subsession_spawn.go`）无条件写 `subsessionDepth() + 1`：顶层 session 起的
子进程拿到 `1` → 子进程启动时被自己的闸拒。修法：

```
depth := subsessionDepth()
if 本进程是 subsession { depth++ }   // 事实来自 SessiondSpawnerOptions.SelfIsSubsession（argv --role）
```

- 顶层 session（祖先 0、自己不是 subsession）→ 子得 **0** → 通过（生产路径能真起 subsession）；
- subsession（祖先 0、自己是 subsession）→ 子得 **1** → 孙进程被拒（"第 2 层"），与单层分工（D2）一致。

另加一道**早拒**：`start`（`Spawn` / `SpawnCommand` 的公共底）在写 spec 之前判
`SelfIsSubsession`，直接返回 `boot: subsession 不得再派生（本进程 role=subsession）：需要更深的
分工请回父会话派生（sub=…）`——环境闸的报错发生在孩子进程里，父只看得到"一个立刻退出、只留
几行 stderr 的子进程"；早拒让父在自己这一侧拿到可归因的错误。两道并存。

`normalizeSessiond` 一字未改（判据与文案都保留）：`git diff boot/sessiondapp/sessiond.go` 只有
`attachSubsessionSpawner` 传 `SelfIsSubsession` 与一段注释。

## 实测 1：真 `seelex-sessiond` 在顶层会话下起得来，没被闸拒

`go test ./boot/ -run TestRealSessiondChildPassesDepthGate -count=1 -v`
（现场 `go build github.com/RedHuang-0622/seelex/infra/sessiond`，**不是替身**）：

```
进程表读数 pid=10844：os.FindProcess 可用=true（err=<nil>） tasklist 命中=true
    "seelex-sessiond-realtest-3096.exe","10844","Console","1","23,308 K"
子进程 stderr（原样）：
    [sessiond] 提示：本平台没有 POSIX 权限位（Go 的 FileMode 是合成的），--spec / --system-prompt-file 的 0600 校验在此平台不可执行——请用目录 ACL 收紧
    2026/11/02 14:52:32 plugin: …plugins=3（共加载 3 个插件）；来源 default←…\plugins\default, hardware←…, impeccable←…
    2026/11/02 14:52:32 config: seele.yaml 候选链上都没有，已用内嵌默认档初始化到 …\config\seele.yaml（存在即读：之后直接用这份）
进程存活读数：alive=true
    "seelex-sessiond-realtest-3096.exe","10844","Console","1","23,308 K"
真 sessiond 子进程收尸读数：pid=10844 exit=1 err=subsession 被父进程终止：用例收尾
```

判据：stderr 里**没有** `不得再嵌套` / `需要更深的分工请回父会话派生`；观察窗口 3s 内进程表一直命中；
父侧回显 `子进程已起：sub=impl-real-1`。子进程最终 exit=1 是**用例收尾 Kill** 造成的（终态带
`被父进程终止：用例收尾`），不是闸。

手工复现（同一二进制，`SEELEX_SUBSESSION_DEPTH=0`）也跑过一次：进程存活 3s 后才被
`Stop-Process` 杀掉，stdout 有 `sessiond 装配：role=subsession kind=subagent parent=upid-parent`。

## 实测 2：反例 —— 手工 `SEELEX_SUBSESSION_DEPTH=1` 起 subsession 仍被拒

```
seelex-sessiond.exe --role=subsession --kind=subagent --session-id=impl-probe \
  --parent-upid=upid-parent --store=…\sessions --state-dir=…\state     # SEELEX_SUBSESSION_DEPTH=1
exit=2
stderr: seelex-sessiond: boot: subsession 不得再嵌套（SEELEX_SUBSESSION_DEPTH="1"；本进程已是第 2 层）：需要更深的分工请回父会话派生
```

文案含**原值 `"1"`** 与 **"已是第 2 层"**，退出码 2（`exitUsage`）。同一判据由用例
`TestSubsessionDepthFailClosed/refuse_1` 常态守着（另含 `abc` / `-1` / `2` 三个脏值）。

## 其它用例

- `TestSubsessionDepthEnvHasOneAccumulationPoint`：顶层→子得 `0`、subsession→子得 `1`、
  祖先 1 且自己是 subsession→子得 `2`、脏值保守、同名项（大小写）被剔除，每条都断言
  "环境里恰好一个同名项"。
- `TestSubsessionSpawnStartsRealProcessAndReapsIt`：原先照错的文档写成"顶层→子得 1"，已改成 `0`。
- `TestSpawnRefusedWhenSelfIsSubsession`：早拒用例——两条入口都报错、文案含
  `不得再派生` 与 `回父会话派生`、登记簿为 0、**没有**留下 spec 临时文件（早拒在写盘之前）。

## 全绿

```
go build ./...                    → 0
go vet ./boot/...                 → 0
go test ./boot/... -count=1       → ok  github.com/RedHuang-0622/seelex/boot  22.563s
```
