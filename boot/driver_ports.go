package boot

// driver_ports.go —— **形态无关的驱动端口折法**（P1）。
//
// 一件事只有一处：`*hubclient.Client` 同时满足 `driver/port` 的几个接口（编译期
// 断言在 hubclient 里），装配表按接口交出**同一份指针**。这里曾经只有 TUI 一份
// （`boot/tui_hub_ports.go` 的 `TUIHubPorts`），GUI 要接驱动形态就必须再抄一遍
// ——而"再加一个入口，就会有两份'哪个端口由谁交'的表"。所以折法搬到这里，
// TUI 与 GUI 共用同一份。
//
// 依赖纪律：本文件只认识 `driver/*`（不得 import application/backend/store ——
// `test/driver_imports_test.go` 的文件级门禁钉着）。驱动形态的整个意义就是
// **前端二进制里没有引擎**。

import (
	"github.com/RedHuang-0622/seelex/driver/hubclient"
	"github.com/RedHuang-0622/seelex/driver/port"
)

// DriverPorts 是一个驱动（GUI / TUI / headless）从**一条已握手的板连接**上
// 取到的全部端口。字段一个都不能少着交出去：
//
//   - `Catalog`：`session.list`，列会话；
//   - `Reads`：`session.snapshot` / `session.history`，读内容；
//   - `Answers`：`interaction.answer`，裁决待批；
//   - `Turns`：`turn.on` / `turn.off`，提交与中止；
//   - `Observations`：`observer.register` / `observer.ack`，推送面；
//   - `Subagents`：`execution.subagent_list`，子代理读面。
//
// 缺一格不是"降级"而是装配错误：端口只会在用户按到那个键时才炸，那时错误已经
// 离装配现场很远了（与 `NewTUIHub` 的判断同一条理由）。
type DriverPorts struct {
	Catalog      port.Catalog
	Reads        port.Reads
	Answers      port.Answers
	Turns        port.Turns
	Observations port.Observations
	Subagents    port.Subagents
	// Residency 是"整台机器收工"的口（v7 起）：托盘"退出"用它，别处不用。
	// nil = 板子还没实现 board.shutdown（老板子）——此时收尾退回"只断连接"。
	Residency port.Residency
}

// Critical 报告**关键端口**缺失（D7：关键模块失败 = 明确"不能运行"，不许静默降级）。
//
// 判据（plan §4 的表）：`Catalog` / `Reads` / `Turns` / `Answers` / `Observations`
// 是驱动的"能不能用"底线——缺任一条，这个前端连"看会话、发一句、批一下"都做不了。
// 调用方必须把它当成装配错误：报错原文点名缺什么、并指出该升哪个产物（产物与协议的
// 对应关系见 `boot/residency.go` 的兼容矩阵），不要"看起来跑起来了"。
//
// 措辞与 `Optional` 分开是这一格的全部意义：把两类混在一张清单里时，调用方只能
// 二选一——要么对边缘缺失也拒绝启动（过度），要么对关键缺失也继续跑（危险）。
func (p DriverPorts) Critical() (missing []string) {
	if p.Catalog == nil {
		missing = append(missing, "catalog")
	}
	if p.Reads == nil {
		missing = append(missing, "reads")
	}
	if p.Answers == nil {
		missing = append(missing, "answers")
	}
	if p.Turns == nil {
		missing = append(missing, "turns")
	}
	if p.Observations == nil {
		missing = append(missing, "observations")
	}
	return missing
}

// Optional 报告**边缘端口**缺失（D7：边缘模块失败 = 兜底顶着，但**必须上报原因**）。
//
// 两格都属于边缘：
//   - `Subagents`：子代理面板退场，其余照常（面板自述"未装配：<原因>"）；
//   - `Residency`：`board.shutdown` 是较新板子才有的口，nil = 老板子/没有板子，
//     收尾退回"只断连接"——这正是 P2 立的既有口径。
//
// 调用方拿到非空结果**不许静默**：界面一行 + stderr 一行，把原因说出来（C10）。
// 反过来也**不许**因为这两格缺失而拒绝启动（那是把边缘当关键）。
func (p DriverPorts) Optional() (missing []string) {
	if p.Subagents == nil {
		missing = append(missing, "subagents")
	}
	if p.Residency == nil {
		missing = append(missing, "residency")
	}
	return missing
}

// DriverPortsFromClient 把一条握手完成的驱动连接折成各端口。
//
// 这是**唯一**的折端口入口（TUI 的 `TUIHubPortsFromClient` 只是它的一层薄包装）：
// 再加一个入口就又有两份表了。
func DriverPortsFromClient(client *hubclient.Client) DriverPorts {
	if client == nil {
		return DriverPorts{}
	}
	return DriverPorts{
		Catalog:      client,
		Reads:        client,
		Answers:      client,
		Turns:        client,
		Observations: client,
		Subagents:    client,
		Residency:    client,
	}
}
