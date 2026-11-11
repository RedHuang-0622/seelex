# internal/pprofhook

## 生态位

pprof 构建钩子的唯一实现（`-tags pprof` 时才有行为）。调用方：`infra/{tui,gui,hub,sessiond}` 四个入口的 `main`。历史上这段逻辑在 mono/tui/gui 各有一份 `main_pprof.go`，hub/sessiond 接入观测面时按单一实现纪律（AGENTS §8）收敛到本包。**mono 产物刻意不接**（2026-11-12 用户裁决：现场只看 split 形态）。

## 职责与非职责

- 职责：`pprof` tag 下设置 mutex/block 全量采样、按 `SEELEX_PPROF_ADDR`（缺省 `127.0.0.1:6060`）监听并**回写实际绑定地址**（支持 `:0` 随机端口，多进程互不冲突——sessiond 的地址落 `<数据根>/logs/sessiond-launch-<日>.log` 可按 pid 发现）。
- 非职责：不选择何时开启（由构建 tag 决定，普通构建零行为差异）；不采集/落盘任何 profile 数据（数据面在 Go 标准库 `/debug/pprof/*`）。

## 核心实现

- `hook.go`（`//go:build pprof`）：`Start()`——`net.Listen` 后 `http.Serve` 挂 DefaultServeMux（`net/http/pprof` 空导入注册路由）。
- `stub.go`（`//go:build !pprof`）：空实现。

## 数据流

进程 main 早期调用 `Start()` → goroutine 监听 → 外部用 `go tool pprof http://<addr>/debug/pprof/<profile>` 抓取。监听失败只记日志不退出（观测面不挡主流程）。

## 依赖方向

只依赖标准库；禁止反向依赖与被业务包 import（仅入口 `main` 调用）。

## Review 指南

- 新增入口时只加一行 `pprofhook.Start()`，不要再造本地 `main_pprof.go`。
- mono 已被用户裁决不接（2026-11-12）；若未来要给 mono 接回，先推翻该裁决再动。
- 端口冲突排查：多进程同机时一律 `SEELEX_PPROF_ADDR=127.0.0.1:0` + 从日志取实际地址。

## 测试与验证

```text
go build ./... && go build -tags pprof ./...
go build -tags "tui,pprof" ./infra/tui && go build -tags "gui,desktop,production,pprof" ./infra/gui
```
