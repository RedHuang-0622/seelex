## 生态位

`infra/legacy-launcher` 是实施规格 **D18 的过渡薄启动器**：它被打包成旧路径上的可执行文件（`dist/dev/seelex.exe`、`dist/seelex-gui-dev/seelex-gui.exe`），职责只有一件——**打印一行迁移提示后把 argv / 环境 / 工作目录 / 退出码原样转交 `dist/bin/` 里的真产物**。两个版本周期后删除。被谁调用：还在打旧路径的用户脚本、桌面快捷方式与本地习惯。

## 职责

- 从自身路径向上找第一个含 `dist/bin` 的目录（不写死「上两级」），定位转发目标。
- `targetName` 为空时按自身路径推断目标（名字含 `gui` 或父目录含 `gui` → `seelex_gui`，否则 `seelex_tui`）。
- 打印迁移提示，把三路标准流、环境与退出码原样转交；目标不存在或起不来时**响亮失败**。

## 非职责

- 没有任何业务逻辑：不做参数解释、不做配置发现、不判断是不是该起 GUI。
- 不复制产物字节：复制出来的「看着完全合法」的旧二进制正是这个壳要避免的失败形态。
- 不做版本检查、不校验目标内容。

## 文件

| 文件 | 职责 |
|---|---|
| `main.go` | `main`（解析自身路径 → 定目标 → 提示 → 转发）、`resolveTarget` / `findRepoRoot` / `inferTargetName` / `forward`、退出码常量 |
| `console_windows.go` | `noticeWriter`：决定提示写哪（终端直写 / GUI 从终端调用时 `AttachConsole` 到父进程再开 `CONOUT$` / GUI 双击时保持安静） |
| `console_other.go` | 非 Windows 的 `noticeWriter`：直接写 stderr |
| `main_test.go` | 路径推断、目标解析、转发传递性、缺目标时响亮失败 |

## 核心实现

- 退出码：`0` 成功 / `3` 找不到转发目标（`exitNoTarget`）/ `126` 目标存在但起不来（`exitNotExec`）/ 其余原样透传被转交进程的退出码。旧路径「看起来跑起来了但什么也没干」是最坏的失败形态，所以缺目标必须非 0。
- 转发目标由 `scripts/build-dev.sh` 用 ldflags 注入（同一份源码建两次）：`-X main.targetName=seelex_tui` / `=seelex_gui`。留空是退路，防止启动器被手工复制到别处后变成「什么也不说直接退出」的黑洞。
- `findRepoRoot` 判据是「哪个目录底下有 `dist/bin`」——`dist/bin` 是产物分区的唯一真源（build-layout P0）。
- Windows 上没有「替换自身进程」的 exec，所以只能起子进程再等；界面/终端仍对着同一控制台与输出管道。

## 数据流

```text
argv ─> main ─> os.Executable + EvalSymlinks ─> resolveTarget（找 dist/bin/<target>.exe）
      ─> noticeWriter 打印迁移提示 ─> forward(target, args, stdin, stdout, stderr) ─> os.Exit(码)
```

## 依赖方向

允许：标准库与 `golang.org/x/sys/windows`（仅 `console_windows.go`）。
禁止：任何 seelex 内部包。壳一旦能 import `boot` 就能长业务；转发器只读 `dist/bin` 路径。

## 并发与错误语义

- 无 goroutine、无缓存：每次调用一次转发。
- `AttachConsole` 失败（GUI 双击，父进程 Explorer 无 console）时**保持安静**——为旧 GUI 路径配一个陪整个会话的控制台窗口是功能降级。
- `GetFileType` 对终端 / 文件 / 管道都返回非 UNKNOWN，所以 `2>` 重定向到管道时走「直接写 stderr」分支。

## 扩展方式

这个包只应当变短。新增转发目标 = 在 `scripts/build-dev.sh` 加一次 ldflags 构建 + 在 `install_launcher` 里落一份壳，不要在本包加名字分支。到期下线时：删 `scripts/build-dev.sh` 的 `install_launcher` 步骤与本目录（判据 `test/four_artifact_build_test.go` 会同时检查 `./infra/legacy-launcher`、`main.targetName`、`install_launcher` 三处）。

## Review 指南

- 出现业务分支、配置读取、版本比较 → 打回。
- 缺目标时退出码被改成 0 → 打回（静默失败最难排查）。
- 转发时漏传 `cmd.Env` 或退出码 → 用户视角「换了路径后行为变了」，属功能降级。
- 别把它当长期方案：D18 明确两个版本周期后删除。

## 测试与验证

```text
go test ./infra/legacy-launcher/ -count=1
go test ./test/ -run 'TestFourArtifactBuildScript' -count=1
```

本包用例：`TestFindRepoRootFromLegacyPaths` / `TestResolveTargetAndInference` / `TestForwardPassesExitCodeStreamsAndArgs` / `TestForwardMissingTargetIsLoud`。真产物上的验证见 [`docs/2026-11-01-four-artifact-build/README.md`](../../docs/2026-11-01-four-artifact-build/README.md)。

## 启动器自己的开关

壳不只"按文件名猜目标"了——同一个入口可以显式选起哪一侧：

```
seelex-gui.exe            # 不带开关：按文件名/所在目录推断（guidev 里默认 GUI）
seelex-gui.exe --gui      # 显式启动 GUI  -> dist/bin/seelex_gui
seelex-gui.exe --tui      # 显式启动 TUI  -> dist/bin/seelex_tui
seelex-gui.exe --help     # 只打印用法，不启动任何产物（可安全自测）
```

这三个开关由启动器自己吞掉，其余参数（含未知的 `--xxx`）一律原样透传给目标产物，
壳不解释也不拦截目标程序的 flag。两个都给时**后者胜**。

