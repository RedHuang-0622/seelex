# boot/monoapp

## 生态位

`boot/monoapp` 是 mono 形态的完整 Application 组合根，由根 `main.go` 直接调用。

## 职责与非职责

职责：装配 Runtime/Store/Application、mono 前端适配与逆序关闭；团队编排后端复用
`sessiondapp.ConfigureTeamwork`，与 split 宿主保持同一套注册语义。非职责：不处理
split 拓扑的前端进程，不拥有 hub/sessiond 的进程内服务循环。

## 文件结构与核心实现

- `app.go`：Options/App/Run/Serve/Shutdown。
- `frontend*.go`：mono 前端分派与具体适配。
- `mono_*_adapter.go`：Application owner 到窄端口的构造期适配。
- `dial.go`：mono GUI 读取板驻留信息的拨号边界。

## 数据流

`main.go` → monoapp.Run → Runtime/Store/Application → Serve → Shutdown。

## 依赖方向

允许 Application、Backend、Store、Kernel 与 frontend/entry；禁止 split 前端反向依赖本包。

## 并发与存储

关闭按装配逆序；数据根闸门先于 Store；前端退出不得绕过 App cleanup。

## 测试与验证

```text
go test ./boot/monoapp -count=1
go build -tags "gui,desktop,production" ./boot/monoapp
```

## 文件与函数索引

核心入口：`Run`、`(*App).Serve`、`(*App).Shutdown`。
