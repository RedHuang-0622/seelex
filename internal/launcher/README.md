# launcher —— 过渡薄启动器（D18）的**纯判定部分**

解析属于启动器自己的开关、找出 `dist/bin` 里真正要跑的那个产物、按旧路径推断目标、打印用法。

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

- 只做判定，不做副作用：不建进程、不碰标准流、不写文件（除了打印用法到给定的 `io.Writer`）。
- 目标产物的选择规则只有一份，写在 `launcher.go`；`infra/legacy-launcher` 只把它算出来的
  路径交给 `exec`。

## 测试

```bash
go test ./internal/launcher/ -count=1
```

`launcher_test.go` 覆盖：显式 `--gui/--tui` 优先、`--help` 用法、旧路径推断目标、
未知开关报错。
