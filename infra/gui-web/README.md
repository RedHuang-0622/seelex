# infra/gui-web

## 生态位

`gui-web` 的纯 Go Web Dev Build 组合根：无 Wails/CGO 依赖，将桌面宿主传输层从 WebView2 替换为本地环回 HTTP + SSE，与 `infra/gui`（`seelex_gui.exe`）100% 共用同一份 `gui/frontend/dist/` 与 `*gui.Bridge`。

主要调用方：开发者本地热调试（`go run ./infra/gui-web --frontend-dir gui/frontend/dist --watch`）。

## 职责与非职责

职责：五步入口（BindFlags → flag.Parse → pprof 钩子 → 版本/诊断 → `ServeGUIWeb`），接入 `--addr`、`--frontend-dir`、`--watch` 与 hub/data-root 参数，并在启动就绪时向 stdout 打印带一次性随机 token 的访问 URL。

非职责：不装配引擎 owner、不链接 hub/sessiond 实现、不承载业务逻辑（WebHost 与反射/SSE 传输在 `gui/webhost.go`）。

## 目录与文件结构

- `main.go`：极薄五步入口（≤ 200 行，遵循 `infra/` 分层约束）。

## 核心实现与数据流

```text
infra/gui-web/main.go
  -> boot/supervisorapp.ServeGUIWeb (EnsureSplitBoard 复用或拉起 hub)
  -> boot/frontendapp/entry.RunSplitGUIWeb (SplitAttachGUI 复用拨号与 Bridge 装配)
  -> gui.RunWeb (gui.NewBridge + gui.WebHost HTTP RPC/SSE + 可选磁盘 Watch 热重载)
```

## 依赖方向

`infra/gui-web -> boot/supervisorapp -> boot/frontendapp/entry -> gui`。允许：`boot/shared`、`boot/supervisorapp`、`internal/buildinfo`、`internal/pprofhook`、`internal/startup`。禁止直接 import `application`、`kernel`、`backend`、`store`、`gui`、`tui`、`headless`、`contract/hub`（门禁：`test/infra_imports_test.go`）。

## 安全与错误语义

- 仅允许监听环回地址（`127.0.0.1` / `[::1]` / `localhost`，默认 `127.0.0.1:17777`）。
- 每次启动生成随机 token，经 URL `?token=...` 签发 `HttpOnly`/`SameSite=Strict` cookie 或 `X-Seelex-Token` 请求头校验，并在 `/api/*` 校验环回 `Host`/`Origin`（跨站或未授权返回 403）。
- 关闭进程只断开自身驱动连接并停止本地 HTTP 服务，不重启或关闭已运行的 `hub`/`sessiond`。

## 扩展方式与 Review 指南

- 新增 CLI 参数先确认是否属于 `internal/startup.BindFlags` 公共参数，仅 `gui-web` 专有参数留在本入口。
- Review 时核查 `test/infra_imports_test.go`（文件行数 ≤ 200 且无禁止 import）与 `e2e/layout_test.go`。

## 测试与验证

```text
go build ./infra/gui-web
go run ./infra/gui-web --addr 127.0.0.1:17777 --frontend-dir gui/frontend/dist --watch
go test ./gui/... ./boot/frontendapp/... ./test/ -count=1
```

## 文件与函数索引

### main.go

- `func main()` — 入口：run 失败即以非零码退出。
- `func run() error` — 执行五步入口：解析参数 → pprof 钩子 → 版本/诊断查询 → ServeGUIWeb。
