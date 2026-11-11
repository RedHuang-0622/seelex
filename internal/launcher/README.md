# launcher —— 薄启动器共享判定与进程装配

服务两类调用方：

- `infra/legacy-launcher`：旧路径转发壳，解析自己的开关、找出 `dist/bin` 里的新产物；
- `infra/startup-launcher`：guidev 根目录的 split 启动项，解析同目录 `bin/` 前端并启动。

## 为什么单独成包

- **为什么不留在 `infra/legacy-launcher`**：`test/infra_imports_test.go` 的
  `TestInfraFilesStayThin` 规定 `infra/` 下每个文件不超过 200 行。那条门禁的意图是
  "业务逻辑不许往 infra 里长"，不是"多写几行就换个文件"。启动壳加上 `--gui/--tui/--help`
  显式选择之后越了线（207 行），正确处置是把这坨**可判定的纯逻辑**搬出来，`infra/` 只留
  进程装配（`main` + 三路标准流与退出码的转发）。
- **为什么不搬进 `boot/`**：`boot` 的依赖闭包会带上 `application/assembly`，而启动壳每次
  调用都要先起一个进程——把 30MB 的依赖图塞进一个 2MB 的转发壳，换来的只是"文件在哪个
  目录"，代价是启动变慢、产物变大。**这个包只依赖标准库。**

## 边界

- `launcher.go` 的旧路径开关与目标判定保持纯函数。
- `startup.go` 额外提供启动项解析与 `Start`：只装配一个子进程，不承载业务逻辑。
- 旧路径的选择规则只有一份；split 启动模式到前端产物的映射也只有一份。

## 测试

```bash
go test ./internal/launcher/ -count=1
```

`launcher_test.go` 覆盖：显式 `--gui/--tui` 优先、`--help` 用法、旧路径推断目标、
未知开关报错。`startup_test.go` 覆盖：GUI/TUI 目标、启动目录、split 参数顺序与
缺目标时的完整错误路径。

## 文件与函数索引

> 由源码 doc 注释自动提取（首行摘要）；描述源码行为，与实现保持同步。
> 刷新方式：`python scripts/gen_core_readme_index.py`。

### launcher.go

- `func ParseFlags(args []string) (choice string, rest []string, help bool)` — ParseFlags 剥掉**属于启动器自己**的开关，剩下的原样交给目标产物。
- `func ResolveTarget(self, name string) (string, error)` — ResolveTarget 返回 `dist/bin` 里真正要跑的那个产物。
- `func FindRepoRoot(dir string) (string, error)` — FindRepoRoot 从 dir 起向上找第一个含 `dist/bin` 的目录。
- `func InferTargetName(self string) string` — InferTargetName 是 ldflags 缺席时的退路：按旧路径自己的名字猜新产物。
- `func ExeSuffix() string` — ExeSuffix 返回当前平台的可执行文件扩展名。
- `func PrintUsage(w io.Writer, self string)` — PrintUsage 打印启动器自己的用法。**不启动任何产物**，所以可以安全地在命令行里

### launcher_test.go

- `func TestFindRepoRootFromLegacyPaths(t *testing.T)`
- `func TestResolveTargetAndInference(t *testing.T)`
- `func TestParseFlags(t *testing.T)` — TestParseFlags 锁住启动器自己的开关语义：--gui/--tui 显式选目标，

### startup.go

- `func ResolveStartup(self, mode string, userArgs []string) (StartupSpec, error)` — ResolveStartup 把 guidev 根目录下的启动项解析成同目录 bin/ 里的前端产物。
- `func Start(spec StartupSpec, stdin io.Reader, stdout, stderr io.Writer) error` — Start 启动目标后立即释放进程句柄，让启动项 exe 本身退出，行为与原来的

### startup_test.go

- `func TestResolveStartupBuildsSplitInvocation(t *testing.T)` — TestResolveStartupBuildsSplitInvocation 锁定双击启动项的三条行为：
- `func TestResolveStartupMissingTargetIsLoud(t *testing.T)` — TestResolveStartupMissingTargetIsLoud 目标缺失时必须点名完整路径：GUI 启动项是
- `func TestResolveStartupRejectsUnknownMode(t *testing.T)`
