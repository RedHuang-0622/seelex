## 生态位

`infra/startup-launcher` 是 guidev 根目录下 `Seelex GUI (Split).exe` 与
`Seelex TUI (Split).exe` 的薄启动入口。它替代原来的 `.bat` 启动项，被双击启动
或桌面快捷方式调用；前端产物仍位于同目录的 `bin/`。

## 职责

- 用编译期 `main.startupMode=gui|tui` 选择同目录 `bin/seelex_gui.exe` 或
  `bin/seelex_tui.exe`。
- 把子进程工作目录固定为启动器所在目录，使 `.seelex`、`config/` 与
  `plugins/` 仍相对 guidev 根目录解析。
- 默认追加 `-topology=split`，再接用户参数；用户可用后面的参数覆盖默认值。
- 成功启动后立即退出；目标缺失和启动失败通过 Windows 对话框显示。

## 非职责

- 不解析 Seelex 业务参数，不读取配置，不判断会话状态。
- 不复制或包装前端二进制；目标路径仍由 `dist/bin` 单一产物区提供。
- 不等待前端退出。需要等待并透传退出码的是 `infra/legacy-launcher`。

## 文件

| 文件 | 职责 |
|---|---|
| `main.go` | 读取自身路径、调用共享启动判定、启动后退出。 |
| `report_windows.go` | Windows 上的失败对话框。 |
| `report_other.go` | 非 Windows 上写 stderr，保持包可测试。 |

## 核心实现

纯判定与进程装配共用 `internal/launcher`：

- `launcher.ResolveStartup` 校验模式并解析 `<启动器目录>/bin/<产物>`；
- `launcher.Start` 设置工作目录、环境与三路标准流，启动后 `Process.Release()`。

## 数据流

```text
double click -> startup exe -> ResolveStartup(bin/<frontend>, -topology=split)
             -> Start(cwd=guidev root) -> launcher exits, frontend continues
```

## 依赖方向

允许标准库与 `golang.org/x/sys/windows`。禁止依赖 `boot`、Application、Backend、
Store 或前端包。

## 并发、存储与错误语义

无缓存、无 goroutine；每次调用只启动一个子进程。解析失败退出 3，起进程失败
退出 126。Windows GUI 启动项使用 `-H windowsgui`，失败时弹窗而不是留下不可见错误。

## 扩展方式

新增启动模式时只在 `internal/launcher.ResolveStartup` 增加唯一的目标映射，并在
`scripts/build-dev.sh` 增加一次同源码编译；不要在 infra 里复制路径判断。

## Review 指南

- 启动目录必须仍是 exe 所在目录，否则配置、插件与会话可能落到错误位置。
- split 参数必须位于用户参数之前，否则用户无法显式覆盖。
- 不要把 `Start` 改成 `Run`：启动项应像原 `.bat` 一样立即退出。

## 测试与验证

```text
go test ./internal/launcher -count=1
go test ./infra/startup-launcher -count=1
bash scripts/build-dev-selftest.sh
go test ./test -run 'TestSplitStartupItemsAreEXE' -count=1
```

## 文件与函数索引

> 由源码 doc 注释自动提取（首行摘要）；描述源码行为，与实现保持同步。
> 刷新方式：`python scripts/gen_core_readme_index.py`。

### main.go

- `func main()` — Command startup-launcher 是 guidev 根目录下 GUI/TUI split 启动项的薄 exe。

### main_test.go

- `func TestMain(m *testing.M)` — 测试替身：子进程命中探针环境变量时先记录 argv 与 cwd 再退出。
- `func mustGetwd() string` — 返回测试子进程的当前目录，失败时保留可诊断文本。
- `func TestStartUsesGuidevRootAndSplitArgs(t *testing.T)` — TestStartUsesGuidevRootAndSplitArgs 启动测试二进制作为替身目标，验证真实进程

### report_windows.go

- `func reportStartupError(err error)` — Windows 上用系统对话框报告启动失败，避免 GUI 子系统静默退出。

### report_other.go

- `func reportStartupError(err error)` — 非 Windows 上把启动失败写到 stderr。
