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
| 过渡薄启动器（D18） | **未做** | 旧路径目前是"同一份字节的复制"，不是"打印迁移提示后 exec 新产物"的启动器。判据里"干净检出跑脚本 → 4 文件齐"已满足；薄启动器属 D18 的过渡工程，建议在 `wi-p4-gui-tray` 之后单独一刀（它会改旧路径的语义，和 GUI 托盘壳同批验证更省事）。 |
| 分组粒度只到 `services` 合体 | `infra/hub` 与 `infra/sessiond` 恒同建 | 两者是同一个版本单元（hub 拉起 sessiond），分开建没有收益、只有"版本不同步"的风险。 |
| linked worktree 判断 | `[[ -d .git ]]` 在 linked worktree 里为假（`.git` 是文件） | 于是 `build-dev.sh` 的"worktree 跳过"实际只在主工作区生效——子代理工作树里的提交仍会触发真实构建。本项不改这条既有行为（会改变别人的构建时机），已在这里登记：要么改成 `git rev-parse --git-common-dir` 判别，要么干脆删掉这条注释，别让文档说谎。 |
| GUI 构建耗时 | gui 组一次约 30–60s（热缓存） | 所以"只改 hub 就不打 GUI"是**实打实的省**，不是纸面优化。 |

## 7. 提交

| 提交 | 内容 |
|---|---|
| `625aa703` | 本项主体：`scripts/build-dev.sh` 分组 + 暂存发布 + 失败语义；`.githooks/post-commit` 路径分组；`scripts/build-dev-selftest.sh`、`test/four_artifact_build_test.go`、两个 README 同步 |
| 紧随其后（docs-only） | 本文件；因为只动 `docs/`，post-commit 按判据**跳过构建**（可作"纯文档不建"的现场证据） |
