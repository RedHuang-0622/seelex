// Package hub 承载 Seelex 控制板（hub）与驱动、会话宿主之间的跨进程契约：
// JSONL 帧编解码、UPID / Lease / 观察者视图、错误码。它只放**形状与常量**，
// 不放任何运行时；运行时在 application/hub 与 infra/。
//
// 依赖方向：contract 不 import application / kernel / backend / infra。
package hub

// ProtoVersion 是 hub ↔ 驱动 ↔ 会话宿主之间 JSONL 帧协议的唯一版本常量。
//
// 为什么只能有一份（实施规格 D25）：「四个产物各自一套版本号」是协议版本漂移的
// 标准来源——hub 与 sessiond 明明同源编译，却因为各自定义常量而握手失败，症状
// 表现为随机断连，极难排查。四个产物共享 internal/buildinfo.Version（构建版本），
// 协议版本只认这一个常量；不匹配时 hub 回 VERSION_UNSUPPORTED。
//
// 纪律：
//   - 帧形状只加字段不删字段；删/改字段语义必须把本常量 +1；
//   - 不在这里派生"兼容区间"常量——兼容策略属于 hub 的拒绝逻辑（P1 wi-p1-index）。
const ProtoVersion = "v1"
