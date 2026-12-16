# GitHub Automation

## 模块定位

`.github/workflows` 定义 Seelex 的持续集成、前端契约、race/coverage、安全扫描和发布流程，是本地验证要求的自动化事实来源。

## Workflows

- `ci.yml`：格式、夹具纪律 grep、普通/GUI 构建、五份产物独立可编（`build-parts`）、`--version` 版本面一致、vet、sessiond 范围 golangci-lint v2、全量 Go 测试与 TUI 标签测试、源码安全 grep（密钥 / `return nil, nil` / config 白名单）、前端静态规范与 Node tests、Linux race+coverage、release allowlist 和 govulncheck。
- `release.yml`：按 tag 构建和打包发布产物，注入版本号并复制公开运行资源。

门禁面的详细口径（每条检查失败意味着什么、本地怎么等价复现）见
[`docs/gui/ci-and-testing.md`](../docs/gui/ci-and-testing.md)。

## 设计原则

- 无业务依赖的 job 分开并行，缩短反馈时间。
- Linux 承担 race runner；Windows 承担真实 GUI build-tag 编译与版本面自证。
- 安全 grep 规则必须精确，不能因多返回值或 JSON tag 产生系统性误报。
- `plugins/` 不入库（外包内容随发布包分发）：克隆下来没有它是**合法缺件**，构建脚本必须跳过而不是红，读真实插件根的用例走 `internal/pluginstest` 显式 skip。
- 源码仓库的 `config/` 只允许跟踪模块说明和白名单公开配置（`accounts.example.yaml`、`mcp.example.yaml`、`search_engine.example.yaml`、`seele.yaml`、`seelex.yaml`）；release 产物只允许携带白名单公开配置，禁止携带本机账号、local config、session data 或开发缓存。

## Review 指南

- Action 固定到可信版本或 commit，权限采用最小值。
- 新 job 是否真的独立，是否错误依赖 build/test 顺序。
- shell 命令是否跨平台，bash 与 PowerShell 语义是否混用。
- 自动创建 Issue 时必须去重、标记来源，并避免秘密进入日志/body。

本地等价命令以根 [`AGENTS.md`](../AGENTS.md) 为准。
