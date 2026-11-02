# 自证进程身份（teammate bash 跑在哪个 OS 进程里）

执行者：teammate `probe`（本 worktree `seelex-probe-wi-probe2` 上的一次只读探针）。
方式：`bash` 工具 → 主机执行体为 `WindowsPowerShell v1.0`（powershell.exe -NoLogo -NoProfile -NonInteractive -Command ...）。
零文件修改（本文件是探针产出的报告，不属于被测代码）。

采集时间：`Get-Date` → `2026-11-02 23:34:37`（本机时钟）。

---

## 1) 自身祖先链（8 层）

```
$me = Get-CimInstance Win32_Process -Filter "ProcessId=$PID"; 循环沿 ParentProcessId 向上 8 层
```

原文输出：

```
===== 1) ANCESTOR CHAIN (8 levels) =====
[level 1] powershell.exe(pid 27284) ppid 22804
           CommandLine: C:\Windows\System32\WindowsPowerShell\v1.0\powershell.exe -NoLogo -NoProfile -NonInteractive -Command "...(整段脚本原文太长，略去脚本正文，仅保留可执行文件与开关)..."
[level 2] seelex_gui.exe(pid 22804) ppid 9744
           CommandLine: G:\Program\go\seelex\dist\bin\seelex_gui.exe
[level 3] seelex-gui.exe(pid 9744) ppid 17240
           CommandLine: "G:\Program\go\seelex\dist\seelex-gui-dev\seelex-gui.exe" 
[level 4] explorer.exe(pid 17240) ppid 17012
           CommandLine: C:\WINDOWS\Explorer.EXE
[level 5] <null>
[stop] 循环在此终止（pid 17012 NOT FOUND (exited)）
```

复现（第二次调用另起一个 powershell，链路一致，只是 pid 变）：

```
self: powershell.exe(pid 7512) ppid 22804
parent: seelex_gui.exe(pid 22804) ppid 9744 cmd=G:\Program\go\seelex\dist\bin\seelex_gui.exe
```

`seelex_gui.exe(22804)` 的子进程清单：

```
ProcessId ParentProcessId Name
     7992           22804 msedgewebview2.exe
    25148           22804 powershell.exe
     7512           22804 powershell.exe
```

## 2) 全机 sessiond / seelex 清单

`Get-CimInstance Win32_Process | Where-Object { $_.Name -match 'sessiond|seelex' } | ... | Format-List` 原文：

```
===== 2) MACHINE-WIDE sessiond|seelex =====

ProcessId       : 9744
ParentProcessId : 17240
Name            : seelex-gui.exe
CommandLine     : "G:\Program\go\seelex\dist\seelex-gui-dev\seelex-gui.exe" 

ProcessId       : 22804
ParentProcessId : 9744
Name            : seelex_gui.exe
CommandLine     : G:\Program\go\seelex\dist\bin\seelex_gui.exe
```

只有这两条。补充口径（更强）：`CommandLine -match 'role=|sessiond|seelex'` **或** `Name -match 'role|sessiond|seelex'` 的进程

```
count = 10
     9744           17240 seelex-gui.exe
    22804            9744 seelex_gui.exe
     7992           22804 msedgewebview2.exe
    18288            7992 msedgewebview2.exe
    21012            7992 msedgewebview2.exe
    10804            7992 msedgewebview2.exe
     7248            7992 msedgewebview2.exe
    25240            7992 msedgewebview2.exe
    25148           22804 powershell.exe
     7512           22804 powershell.exe
```

（其余 8 条是 webview2 子进程 + 2 个 powershell，只因自身的 `--webview-*`/脚本命令行里出现字面量而命中。）
全机进程总数 321，`Name` 分布头部：svchost.exe 97 / msedgewebview2.exe 25 / msedge.exe 16 / conhost.exe 11 …——**没有任何名字含 `sessiond` 的进程，也没有任何进程的 CommandLine 含 `--role=`**。

## 3) 环境变量

```
===== 3) SEELEX_* env =====
NO SEELEX_* environment variables
```

放宽容错再查（`Name -match '(?i)seelex|session'`）：

```
Name        Value  
----        -----  
SESSIONNAME Console
```

只有 Windows 内建的 `SESSIONNAME=Console`，与 Seelex 无关。**无 `SEELEX_*` 环境变量，`SEELEX_SUBSESSION_DEPTH` 不存在。**

## 4) Get-Process -Id $PID

```
Id        : 27284
StartTime : 2026/11/2 23:34:26
Path      : C:\Windows\System32\WindowsPowerShell\v1.0\powershell.exe
```

---

## 据原文回答

**A) bash 跑在哪个可执行文件里？祖先链里有没有 seelex-sessiond.exe？**
bash 工具实际执行体是 `C:\Windows\System32\WindowsPowerShell\v1.0\powershell.exe`（每次调用现起一个：27284、7512 等），其父是 `seelex_gui.exe`（`G:\Program\go\seelex\dist\bin\seelex_gui.exe`，pid 22804），再上是 `seelex-gui.exe`（dist 的 dev 壳，pid 9744），再上 `explorer.exe`(17240)，再上 pid 17012 已退出。
**祖先链 8 层内没有 `seelex-sessiond.exe`**；全机也没有。也就是说：本次运行的 bash 是 GUI 主进程直接 spawn 的，中间不存在 sessiond 宿主进程。

**B) 全机有没有 `--role=subsession` 的 sessiond？有没有 `--role=session` 的？**
都没有。全机 321 个进程里，名字含 `sessiond` 的 0 个，CommandLine 含 `--role=` 的 0 个；能匹配 `seelex` 的只有 `seelex-gui.exe`(9744) 与 `seelex_gui.exe`(22804)，两条命令行都没有任何参数（`seelex_gui.exe` 甚至不带 `--gui`）。

**C) `SEELEX_SUBSESSION_DEPTH` 有没有出现，值是多少？**
没有出现。`SEELEX_*` 环境变量一个都没有（连名字含 `SEELEX`/`SESSION` 的也只有 Windows 内建 `SESSIONNAME=Console`），因此不存在这个变量的值。

---

## 结论与影响

1. 事实层面可复核：**本 teammate 的工具执行体 = 被 `seelex_gui.exe`（GUI 主进程）直连 spawn 的 powershell.exe**，没有任何 sessiond 中转，也没有 `SEELEX_SUBSESSION_DEPTH` 等角色/深度注入的环境变量。
2. 由此，"subsession 隔离"若被假设为「sessiond 以 `--role=subsession` 起子进程 + 用 `SEELEX_SUBSESSION_DEPTH` 传递深度」，则在本机这次运行中**该假设没有物证**：要么这条路线尚未落到 OS 进程形态（sessiond 是进程内组件而非独立 exe），要么本次跑的是 GUI 直连路径而非 sessiond 宿主路径。
3. 若要真正证明/证伪"subsession 由 sessiond 承载"，需要下一轮补两项证据：(a) 在**已知**会走 sessiond 宿主的调用路径下再取一次祖先链；(b) 让 sessiond 侧打印自己的 pid/role 并回传（自我声明 + 外部观测双向对齐）。仅凭本机此刻的进程表，只能得出「无 sessiond 进程、无角色环境变量」。
