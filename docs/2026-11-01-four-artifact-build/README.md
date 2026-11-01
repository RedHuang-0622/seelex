# 四产物构建一致化 + post-commit 按路径分组（wi-p4-build）

- 日期：2026-11-01
- 角色：infra
- 上游：[`docs/arch/session-split-implementation-spec.md`](../arch/session-split-implementation-spec.md) §1 D6/D18（四产物 + 过渡薄启动器）、§4 P4 的 `wi-p4-build`
- 状态：**已落地**（验收判据 1–5 全绿，含真实构建、真实钩子、真实失败注入）

## 1. 三句话

1. **产物分区只有一处**：`dist/bin/{seelex_tui,seelex_gui,seelex-hub,seelex-sessiond}.exe` 是四个产物的真身；旧路径 `dist/dev/seelex.exe`、`dist/seelex-gui-dev/seelex-gui.exe` 由 `dist/bin` 的**同一份字节复制**过去（不是二次编译，所以不可能版本漂移）。
2. **一次提交只建该建的那一组**：`post-commit` 先判"这次提交有没有动会进二进制的路径"，再判"动了哪一组"——只动 `infra/hub`/`infra/sessiond` 只建服务端，只动 `gui/` 只打 GUI，**只有共享代码才四产物全建**。组名经 `SEELEX_BUILD_PARTS` 交给构建脚本，判定与执行各在一处。
3. **失败不许留半成品**：四个产物先编译到 `<产物>.new.<pid>` 暂存，**全部成功后才一起 mv 到位**；任一产物失败 → 点名失败产物、非 0 退出、清掉全部暂存，`dist/bin` 里的上一次成功产物**字节不变**。

## 2. 变更落点

| 文件 | 做了什么 |
|---|---|
| `scripts/build-dev.sh` | ① 产物组参数化：`all\|tui\|services\|gui`（位置参数或 `SEELEX_BUILD_PARTS`，旧旋钮 `SKIP_BUILD_GUI=1` 仍等价"不带 gui"）；② 编译到 `*.new.<pid>` 暂存 + `publish_all` 统一发布；③ 失败即点名 + 非 0 退出（`1` 构建失败 / `2` 参数错 / `3` 没有 Go 工具链 / `4` 发布被占用的 exe 挡住）；④ `config/`、`plugins/` 包内同步与旧路径复制**只在 gui 组**发生（只改 hub 的提交不再去动 dev GUI 包里的用户数据）；⑤ `SEELEX_GO` 供自测替换工具链、`SEELEX_BUILD_IN_WORKTREE=1` 供手工验收在 linked worktree 里构建。 |
| `.githooks/post-commit` | 路径 → 产物组的判定（见 §3），判定结果经 `SEELEX_BUILD_PARTS` 传给构建脚本；构建失败时把"提交已成功、旧产物仍在"说清楚，钩子本身仍返回 0（不让外层脚本误判提交失败）。 |
| `scripts/build-dev-selftest.sh`（新） | 构建脚本的 hermetic 自测：临时"仓库" + 假 Go，13 条用例。 |
| `scripts/hooks-selftest.sh` | 假构建命令改记 `SEELEX_BUILD_PARTS`，新增 `expect_post_commit_parts`；用例从 13 条扩到 19 条（覆盖 `services` / `gui` / `all` / `services,gui` / 服务端纯用例跳过）。 |
| `test/four_artifact_build_test.go`（新） | 可执行护栏：四产物令牌、产物组令牌、暂存→发布令牌、钩子的分组令牌；防止后人把"分组"和"失败保护"顺手拆掉。 |
| `scripts/README.md`、`.githooks/README.md` | 表格与说明同步到新行为（分组判据、失败语义、自测入口）。 |

## 3. 分组判据（判据只有一条：产物会不会变）

| 本次提交的改动 | 产物组 | 建什么 |
|---|---|---|
| 只有 `infra/hub/**`、`infra/sessiond/**` 的非用例改动 | `services` | `seelex-hub` + `seelex-sessiond` |
| 只有 `gui/**` | `gui` | `seelex_gui`（+ 包内 `config/`、`plugins/` 同步、旧路径复制） |
| 上面两者都有 | `services,gui` | 两组 |
| 其余会进二进制的改动（`kernel/`、`application/`、`contract/`、`boot/`、`store/`、`middle/`、根级 `.go`…） | `all` | 四产物全建 |
| `go.mod` / `go.sum` / `Makefile` / `config/*.yaml` / `scripts/*` / `plugins/**` | `all` | 依赖与包内容变化对四产物都有影响 |
| 纯文档、纯用例（`test/`、`e2e/`、`*_test.go`） | — | 跳过（也不去碰 `dist/` 里的数据） |

**为什么共享代码必须全建**：四产物共用 `internal/buildinfo.Version`（D25）。只建一组时，另一组仍是旧代码却印同一个版本号——那正是版本漂移，只是从"跨次"变成"同次"。所以"共享代码 → 全建"不是保守，是版本一致性的下限。

## 4. 失败语义（为什么"暂存 + 统一发布"）

Go 的 `-o` 会直接写目标文件，失败也可能已经落了一半字节。旧写法（直接写 `dist/bin/*.exe`）在这种情况下的现场是：**一个坏产物 + 三个新产物 + 没人知道哪个好**。现在：

- 编译失败 → 暂存文件删掉（`trap cleanup_stage EXIT` 兜底），`dist/bin` 四产物一个不动；
- 已编译成功但发布被占用（Windows 不允许覆盖运行中的 exe）→ 明确说"目标可能在运行，请关闭后重跑"，该文件仍是旧产物、其余按顺序已发布；
- 退出码区分"构建失败"与"参数/工具链/发布"四类，脚本化调用方（钩子）能分开报。

## 5. 验收证据

### 判据 1：一次构建后 `dist/bin/` 四产物齐且时间戳新于构建开始

```text
BUILD_START 2026-11-01T14:38:51Z     # = 22:38:51 本地
[build-dev] seelex_tui -> dist/bin/seelex_tui.exe
[build-dev] seelex-hub -> dist/bin/seelex-hub.exe
[build-dev] seelex-sessiond -> dist/bin/seelex-sessiond.exe
[build-dev] seelex_gui -> dist/bin/seelex_gui.exe
[build-dev] done: seelex_tui seelex-hub seelex-sessiond seelex_gui -> dist/bin/
```

```text
Name                  Length LastWriteTime
seelex-hub.exe      17476096 2026/11/1 22:43:50
seelex-sessiond.exe 27632128 2026/11/1 22:44:00
seelex_gui.exe      32274432 2026/11/1 22:44:24
seelex_tui.exe      29199360 2026/11/1 22:43:38
```

### 判据 2：三份控制台产物 `--version` 一致

```text
$ ./dist/bin/seelex_tui.exe --version
p4-build-check
$ ./dist/bin/seelex-hub.exe --version
p4-build-check
proto v1
$ ./dist/bin/seelex-sessiond.exe --version
p4-build-check
proto v1
```

（三个都是同一次 `SEELEX_DEV_VERSION=p4-build-check` 构建；hub/sessiond 额外印协议版本 `proto v1`。）

> **2026-11-02 修正（P6 复验）**：上面这份快照暴露了当时没被当回事的缺口——P0 判据说的是
> **四个**产物，而这里只验了三份控制台产物：`seelex_tui`/`seelex_gui` 由仓库根 main 包
> 自己 `fmt.Println(buildinfo.Version)`，只印一行、报不出 ProtoVersion，于是"版本面"分成
> 两套。现在根 main 包改成走 `boot.WriteVersion`（加 `-tags gui` 就是 `seelex_gui`，改一处
> 两产物同时生效），四条输出逐字相同：
>
> ```text
> $ ./dist/bin/seelex_tui.exe --version      # 重定向到文件才读得到 GUI 那条
> dev
> proto v4
> $ ./dist/bin/seelex_gui.exe --version
> dev
> proto v4
> $ ./dist/bin/seelex-hub.exe --version
> dev
> proto v4
> $ ./dist/bin/seelex-sessiond.exe --version
> dev
> proto v4
> ```
>
> 机械守卫两道：`boot/version_surface_test.go`（四产物共用同一个格式 + 不许自己格式化
> `buildinfo.Version`）与 `scripts/version-surface-check.sh`（拿四个真 exe 逐字比对，CI 里
> `bash scripts/version-surface-check.sh --build`）。

### 判据 3：按路径分组触发（真实钩子 + 真实构建）

在一个临时 worktree 里做两次真实提交，钩子与构建脚本都是提交后的 HEAD 版本：

**只改 `infra/hub/`（新增一个源文件）→ `parts=services`，只建两个服务端产物：**

```text
=== COMMIT 1: only infra/hub/ changed ===
[post-commit] 重建产物组：services（scripts/build-dev.sh；SKIP_BUILD=1 跳过）
[build-dev] seelex-hub -> dist/bin/seelex-hub.exe
[build-dev] seelex-sessiond -> dist/bin/seelex-sessiond.exe
[build-dev] done: seelex-hub seelex-sessiond -> dist/bin/
[detached HEAD 50ed8a47] probe: hub-only
=== dist/bin after commit 1 ===
-rwxr-xr-x 1 redre 197609 17476096 Nov  1 23:12 seelex-hub.exe
-rwxr-xr-x 1 redre 197609 27632128 Nov  1 23:12 seelex-sessiond.exe
```

（`dist/bin` 里此时**只有**这两个产物——tui/gui 根本没被编译。）

**只改 `gui/frontend/dist/` → `parts=gui`，只打 GUI，服务端产物时间戳不动：**

```text
=== COMMIT 2: only gui/frontend/dist/ changed ===
[post-commit] 重建产物组：gui（scripts/build-dev.sh；SKIP_BUILD=1 跳过）
[build-dev] seelex_gui -> dist/bin/seelex_gui.exe
[build-dev] config: seelex.yaml -> dist/seelex-gui-dev/config/
[build-dev] plugins: plugins/ -> dist/seelex-gui-dev/plugins/（只覆盖，不删包内自加目录）
[detached HEAD 3930a7cb] probe: gui-only
=== dist/bin after commit 2 ===
-rwxr-xr-x 1 redre 197609 17476096 Nov  1 23:12 seelex-hub.exe
-rwxr-xr-x 1 redre 197609 27632128 Nov  1 23:12 seelex-sessiond.exe
-rwxr-xr-x 1 redre 197609 32274432 Nov  1 23:15 seelex_gui.exe
```

**共享路径（本项自己的提交 625aa703，动了 `scripts/`、`.githooks/`、`test/`）→ `parts=all`：**

```text
=== HEAD = 625aa703 feat(build): 四产物构建分组 + 失败保留旧产物 + post-commit 按路径分组（wi-p4-build） ===
.githooks/README.md
.githooks/post-commit
scripts/README.md
scripts/build-dev-selftest.sh
scripts/build-dev.sh
scripts/hooks-selftest.sh
test/four_artifact_build_test.go
=== .githooks/post-commit 的决策（SEELEX_BUILD_COMMAND 换成 echo，不真的构建） ===
[post-commit] 重建产物组：all（scripts/build-dev.sh；SKIP_BUILD=1 跳过）
```

**真实分组构建（跳过钩子直调脚本）也印证同一条判据**：

```text
SERVICES_START:14:47:24Z
[build-dev] seelex-hub -> dist/bin/seelex-hub.exe
[build-dev] seelex-sessiond -> dist/bin/seelex-sessiond.exe
EXIT=0
→ hub 22:47:40、sessiond 22:47:54 更新；tui 22:43:38、gui 22:44:24 未变

GUI_START:14:48:06Z
[build-dev] seelex_gui -> dist/bin/seelex_gui.exe
EXIT=0
→ gui 22:48:30 更新；tui/hub/sessiond 未变
```

### 判据 4：人为造构建失败 → 非 0 退出且旧产物仍在

在 `infra/sessiond/` 放一个语法错误的源文件（`func broken( {`），然后 `scripts/build-dev.sh services`：

```text
FAIL_START:14:49:04Z
[build-dev] seelex-hub -> dist/bin/seelex-hub.exe
[build-dev] seelex-sessiond -> dist/bin/seelex-sessiond.exe
# github.com/RedHuang-0622/seelex/infra/sessiond
infra\sessiond\zz_broken_probe.go:3:14: syntax error: unexpected {, expected )
[build-dev] 构建失败：seelex-sessiond（dist/bin/seelex-sessiond.exe 保留上一次产物；本次调用不发布任何产物）
EXIT=1
```

```text
$ ls dist/bin | grep -c '\.new\.'      # 暂存文件残留
0
$ sha1sum -c /tmp/before.sha           # 失败前的快照
dist/bin/seelex-hub.exe: OK
dist/bin/seelex-sessiond.exe: OK
dist/bin/seelex_gui.exe: OK
dist/bin/seelex_tui.exe: OK
```

关键一点：**hub 这次编译是成功的，但也没有被发布**（`sha1sum` 仍 OK、mtime 没变）——这就是"暂存 + 统一发布"与"逐个覆盖"的区别：不会出现"两个新的、两个旧的、都印同一版本号"。

（探针文件用完即删，`git status` 无残留。同样的失败场景在 `scripts/build-dev-selftest.sh` 里是第 6 条常驻用例——假 go 先写半成品再失败。）

### 判据 5：不动用户未提交的文件

本项所有改动都在自己的 worktree（`G:/Program/go/seelex-seelex-infra-wi-p4-build`）里；主工作区 `G:/Program/go/seelex` 的 `git status --porcelain` 仍是用户自己的那批活，未被我碰过：

```text
 M gui/frontend/assets/seelex-logo.png
 M gui/frontend/dist/brand-and-topbar.test.mjs
 M gui/frontend/dist/styles.css
 M gui/icons/seelex.ico
 M rsrc_windows_amd64.syso
 M scripts/make-icon.sh
?? _probe/
```

（这六项全部是用户自己未提交的活：品牌图、顶栏用例、`styles.css`、`.ico`、`.syso`、`make-icon.sh`。本项一行未动。）

### 自测与护栏

```text
$ bash scripts/hooks-selftest.sh
... ---- hooks self-test: pass=19 fail=0
$ bash scripts/build-dev-selftest.sh
CASE all/four-artifacts: ok / all/legacy-paths: ok / all/package-sync: ok
CASE parts/services-rebuilt: ok / parts/services-leaves-tui-gui: ok
CASE parts/gui-rebuilt: ok / parts/gui-leaves-consoles-and-services: ok
CASE fail/nonzero-exit: ok / fail/names-failing-artifact: ok
CASE fail/keeps-previous-artifacts: ok / fail/no-staged-leftovers: ok
CASE cli/unknown-part-rejected: ok / toolchain/missing-go-is-loud: ok
---- build-dev self-test: pass=13 fail=0
$ go test ./test/ -run 'FourArtifact|PostCommitBuildGroups|BuildLayout|NoLegacy' -count=1
--- PASS: TestPostCommitBuildGroups / TestFourArtifactBuildScript
--- PASS: TestBuildLayoutSingleSource / TestNoLegacyBuildDirsInSources
ok  github.com/RedHuang-0622/seelex/test
```

## 6. 已知边界（未做 / 留给后续）

| 项 | 现状 | 说明 |
|---|---|---|
| 过渡薄启动器（D18） | ~~**未做**~~ → **2026-11-02 已做**，见 §8 | 旧路径曾按"同一份字节的复制"过渡，不是"打印迁移提示后 exec 新产物"的启动器。 |
| 分组粒度只到 `services` 合体 | `infra/hub` 与 `infra/sessiond` 恒同建 | 两者是同一个版本单元（hub 拉起 sessiond），分开建没有收益、只有"版本不同步"的风险。 |
| linked worktree 判断 | ~~`[[ -d .git ]]` 在 linked worktree 里为假~~ → **2026-11-02 已修**，见 §8 | `.git` 在 worktree 里是**文件**，旧判据只在主工作区成立：子代理工作树里的提交仍会触发真实构建。 |
| GUI 构建耗时 | gui 组一次约 30–60s（热缓存） | 所以"只改 hub 就不打 GUI"是**实打实的省**，不是纸面优化。 |

## 7. 提交

| 提交 | 内容 |
|---|---|
| `625aa703` | 本项主体：`scripts/build-dev.sh` 分组 + 暂存发布 + 失败语义；`.githooks/post-commit` 路径分组；`scripts/build-dev-selftest.sh`、`test/four_artifact_build_test.go`、两个 README 同步 |
| 紧随其后（docs-only） | 本文件；因为只动 `docs/`，post-commit 按判据**跳过构建**（可作"纯文档不建"的现场证据） |

## 8. 后续修正（2026-11-02，`wi-p4-build-legacy`）

§6 登记的两条边界在同一天补齐，两件都在构建链路上，拆开改会互相碰：

### 8.1 linked worktree 跳过：判据从"`.git` 是目录"改成"git 目录的事实"

旧判据 `[[ -d .git ]]` 在 linked worktree 里**恒为假**——那里 `.git` 是**文件**
（`gitdir: <主仓>/.git/worktrees/<名>`）。于是"worktree 里跳过构建"从没生效：
子代理的工作树每轮提交都去重打四个 30MB+ 产物，白抢磁盘与时间。现判据：

```bash
git rev-parse --git-dir        # 本工作树私有（worktree 里指向 <主仓>/.git/worktrees/<名>）
git rev-parse --git-common-dir # 所有工作树共享
# 两者归一成绝对路径后不等 => linked worktree
```

强制旋钮保留：`SEELEX_BUILD_IN_WORKTREE=1 scripts/build-dev.sh all`（post-commit
永远不设它）。跳过时的输出改成一条能读懂的话，不再是一行英文：

```text
[build-dev] 跳过构建（linked worktree）：<path> 是子代理的工作树，产物应留在共享的 dist/bin 里——在这里重建只会白抢磁盘与时间。
[build-dev] 确实要在这里构建（手工验收/自测）：SEELEX_BUILD_IN_WORKTREE=1 scripts/build-dev.sh all
```

### 8.2 旧路径：字节副本 → D18 薄启动器（`infra/legacy-launcher`）

复制出来的旧二进制"看着完全合法"（能跑、版本号也一样），没人会发现自己还在打
旧路径；过渡期一删就集体爆。现在旧路径是一个转发壳：打印一行迁移提示，再把
argv / 环境 / 工作目录 / 退出码**原样**交给 `dist/bin` 里的新产物。

| 旧路径 | 转发目标 | 子系统 |
|---|---|---|
| `dist/dev/seelex.exe` | `dist/bin/seelex_tui.exe` | 控制台（stderr 直接可见） |
| `dist/seelex-gui-dev/seelex-gui.exe` | `dist/bin/seelex_gui.exe` | `-H windowsgui`（双击不多开控制台窗口） |

两句关键取舍：

- **GUI 那份必须同样是 GUI 子系统**。控制台子系统的壳会让用户"双击旧 GUI 路径"
  时多出一个陪着整个会话的控制台窗口——那是功能降级，不是迁移提示。
- 所以 GUI 壳的提示要靠 `AttachConsole(ATTACH_PARENT_PROCESS)` + `CONOUT$` 才能
  在"从终端里调用"时看见；双击（父进程无 console）时**保持安静**。判据顺序是
  "先看现有 stderr 能不能写"（`GetFileType` 对终端/文件/管道都返回非 UNKNOWN，
  `2>` 重定向走这条），只有没有标准句柄才落到 attach 分支。

转发目标由构建脚本用 `-X main.targetName=<产物名>` 注入（同一份源码建两次）；
注入缺失时按自身路径推断（`inferTargetName`），手工复制启动器也不至于变成黑洞。
两处失败都是**大声**的：找不到 `dist/bin` 里的目标 → `exit 3` 并点名缺的路径；
目标起不来 → `exit 126`。

### 8.3 验收证据

```text
# 1) linked worktree（= 子代理工作树）里一次真实提交 → post-commit 触发 build-dev
[post-commit] 重建产物组：all（scripts/build-dev.sh；SKIP_BUILD=1 跳过）
[build-dev] 跳过构建（linked worktree）：... 是子代理的工作树 ...
dist/bin 时间戳：提交前后一致（见 §8.4 的运行记录）

# 2) 主工作区照常构建（hermetic 用例 worktree/main-worktree-still-builds；
#    真实主工作区的非破坏探针：build-dev.sh 越过 worktree 判据、停在 Go 工具链检查）

# 3) 强制旋钮在 worktree 里有效
$ SEELEX_BUILD_IN_WORKTREE=1 bash scripts/build-dev.sh all
[build-dev] done: seelex_tui seelex-hub seelex-sessiond seelex_gui -> dist/bin/（旧路径 … 已换成 D18 转发壳）

# 4) 旧路径 → 迁移提示 + 功能不降级（--version 与新产物逐字相同）
$ ./dist/dev/seelex.exe --version
[seelex-legacy] 旧路径已迁移：...\dist\dev\seelex.exe → ...\dist\bin\seelex_tui.exe
[seelex-legacy] 本次只做转发（参数/环境/工作目录/退出码原样传递）；请直接改用新路径，旧路径保留两个版本周期后删除。
dev
$ ./dist/seelex-gui-dev/seelex-gui.exe --version     # 同一份提示 + dev

# 5) 两个自测
$ bash scripts/build-dev-selftest.sh   → ---- build-dev self-test: pass=17 fail=0
$ bash scripts/hooks-selftest.sh       → ---- hooks self-test: pass=19 fail=0
```

自查用的**回归注入**（证明新用例真能抓住旧 bug）：把 `scripts/build-dev.sh` 换回
上一版（`git show HEAD:scripts/build-dev.sh`）后再跑自测：

```text
CASE worktree/linked-skips-build: FAIL — rc=0（worktree 里应跳过且不动 dist/bin）
---- build-dev self-test: pass=15 fail=2
```

### 8.4 变更落点

| 文件 | 做了什么 |
|---|---|
| `scripts/build-dev.sh` | ① `is_linked_worktree`（`--git-dir` vs `--git-common-dir`）替换 `[[ -d .git ]]`，跳过时打印可读原因与强制旋钮；② `copy_legacy` 删除，改为 `stage_launcher`/`install_launcher`（启动器编译进临时目录、**与产物同批**发布，GUI 那份带 `-H windowsgui`；安装时遇到占用中的 exe 只警告不中断）。 |
| `infra/legacy-launcher/`（新增） | `main.go`（解析目标 + 转发 + 退出码）、`console_windows.go`（提示写哪儿：stderr / attach 父 console）、`console_other.go`、`main_test.go`（目标解析、路径推断、argv/流/退出码转发、目标缺失必须大声）。 |
| `scripts/build-dev-selftest.sh` | `all/legacy-paths` → `all/legacy-forwarder`（断言旧路径是 `legacy-launcher` 编出的壳、不是产物副本）；新增 `worktree/git-is-a-file`、`worktree/linked-skips-build`、`worktree/main-worktree-still-builds`、`worktree/force-knob-builds`（真 git 仓 + 真 linked worktree，13 → 17 条）。 |
| `test/four_artifact_build_test.go` | 新增 D18 启动器令牌与 worktree 判据令牌，并**显式禁止** `[[ -d .git ]]` 回归。 |
| `scripts/README.md`、`.githooks/README.md` | 新口径（转发壳、worktree 判据与旋钮、自测条数）。 |

### 8.5 顺手修的三条既有红灯（与本次改动无关，但在同一条链路上）

`go test ./test` 在本轮之前就是红的（已用 `git show HEAD:scripts/build-dev.sh` 核实：HEAD
里既没有 `set -o pipefail` 字面量，也没有 `dist/bin/seelex_tui` 这种拼接串）。三条守卫按
脚本的**真实写法**校正：

| 守卫 | 失真原因 | 校正 |
|---|---|---|
| `TestBuildScriptBuildsFourProducts` | 找字面量 `dist/bin/seelex_tui`，而脚本写的是 `"$BIN_DIR/seelex_tui.exe"`（`BIN_DIR="$ROOT/dist/bin"`） | 改查 `BIN_DIR="$ROOT/dist/bin"` + 四条 `"$BIN_DIR/<产物>.exe"` |
| `TestDevPluginPayloadRefreshIsWired` | 找 `set -o pipefail`，脚本用的是 `set -euo pipefail`（同一件事） | 改查 `set -euo pipefail` |
| `TestFourArtifactBuildScript`（本轮新增的禁用式判据） | 第一版把注释里的 `` `[[ -d .git ]]` `` 也算命中 | 收窄为 `if [[ -d .git ]]`（只拦真实代码） |

`go test ./test` 里另有两处**与本链路无关**的既有红灯，本项不碰：`TestEnsureConfigFileSeedsDefaultThenReadsIt`
（config 种子与内置默认不同字节）、`TestNestedTeammateToolCallDoesNotBlockHistorySwitch`（teamwork 冒烟）。
