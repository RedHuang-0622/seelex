# WinHide

## 生态位

`internal/winhide` 为 GUI 应用启动后台节点、加载项目（git）、执行 bash 工具或沙箱命令时隐藏 Windows 子进程控制台窗口（`CREATE_NO_WINDOW`），避免弹出黑色终端窗口；非 Windows 平台为空操作。主要调用方：`boot/supervisorapp`（hub）、`boot/hubapp`（sessiond）、`boot/sessiondapp`（subsession）、`workspace`、`backend/tool/worktree`、`backend/tool/registry`、`backend/limit/gate`、`backend/engine/schedule`。

## 职责与非职责

- 职责：对传入的 `exec.Cmd` 设置隐藏子进程窗口所需的 `SysProcAttr`。
- 非职责：不管理子进程生命周期，不做超时或输出捕获，也不修改命令 argv。

## 架构图

```mermaid
flowchart LR
    W["workspace（git 加载）"] --> H["internal/winhide"]
    WT["backend/tool/worktree"] --> H
    T["backend/tool/registry（bash）"] --> H
    SEC["backend/limit/gate（沙箱命令）"] --> H
    SCH["backend/engine/schedule（白名单命令）"] --> H
    SUP["boot/supervisorapp（hub）"] --> H
    HUB["boot/hubapp（sessiond）"] --> H
    SUB["boot/sessiondapp（subsession）"] --> H
    H --> WIN["Windows：CREATE_NO_WINDOW"]
    H --> OTHER["非 Windows：空操作（编译期隔离）"]
    WIN --> CMD["exec.Cmd.SysProcAttr"]
    NOTE["不管理子进程生命周期<br/>不做超时 / 输出捕获<br/>不修改 argv"] -.-> H
```

## 核心实现

按平台拆分文件，在编译期隔离 Windows 专属字段：

- `winhide.go`：包文档。
- `winhide_windows.go`：Windows 实现，设置 `HideWindow: true` 与 `CreationFlags: 0x08000000`。
- `winhide_other.go`：非 Windows 空操作。

## Review 指南

- 平台专属字段只允许出现在 `winhide_windows.go`；新增平台时沿用 `winhide_other.go` 的空操作模式。
- 调用方统一走 `winhide.Apply(cmd)`，不要自行设置 `SysProcAttr` 覆盖该能力。

## 测试与验证

```text
gofmt -l internal/winhide
go test ./internal/winhide -count=1
go build ./...
CGO_ENABLED=0 GOOS=windows go build ./internal/winhide
CGO_ENABLED=0 GOOS=linux go build ./internal/winhide
CGO_ENABLED=0 GOOS=darwin go build ./internal/winhide
```

## 文件与函数索引

> 由源码 doc 注释自动提取（首行摘要）；描述源码行为，与实现保持同步。
> 刷新方式：`python scripts/gen_core_readme_index.py`。

### winhide_other.go

- `func Apply(_ *exec.Cmd)` — Apply 在非 Windows 平台为空操作。

### winhide_windows.go

- `func Apply(cmd *exec.Cmd)` — Apply 隐藏子进程控制台窗口（Windows）；其它平台无副作用。

### winhide_windows_test.go

- `func TestApplySetsHiddenConsoleFlags(t *testing.T)` — Apply 必须同时设置 `HideWindow` 与 `CREATE_NO_WINDOW`。
- `func TestApplyPreservesExistingCreationFlags(t *testing.T)` — Apply 只补隐藏位，不覆盖调用方已有的 creation flags。
- `func TestApplyNilIsNoop(t *testing.T)` — nil command 是空操作。
