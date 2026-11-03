package supervisor

// 本文件是**动作词表**：编排面唯一会发起的那几条动作。
//
// 为什么是枚举而不是方法名 + 参数结构体：
//
//  1. 本包不许 import `contract/hub`（`test/infra_imports_test.go` 的
//     TestInfraDoesNotImportContractHub 钉着），所以线上的方法名与参数形状只能出现在
//     **传输面**（`boot/supervisor_transport.go`）——那里把动作翻译成线上形状。
//  2. 编排面只该说"我要板子收工"，不该认识 `timeout_ms` 这种字段怎么拼。
//  3. 动作集合小到一屏看得完，枚举让"能不能发新命令"变成一次可见的 diff：
//     新加一条动作必须同时在传输面加一条映射，否则那边会明确报"未知动作"。

// Action 是编排面唯一会发起的一类动作。
type Action string

const (
	// ActionBoardShutdown 请**板子**把整台机器收干净（板逐宿主 drain/kill，超时兜底并留痕）。
	//
	// 为什么由板做而不是编排面逐个宿主下发：宿主命令（host.drain / host.kill）是
	// **板 → 宿主**的，编排面不是它的合法发送方（板要先 fence 写权再下发）；
	// 而且"板上有哪些宿主"的全集 owner 是板（路由表 + lease），编排面不该自己算一份。
	ActionBoardShutdown Action = "board.shutdown"
)

// Actions 返回全部已声明的动作（传输面的映射必须逐条覆盖它们，见 supervisor_transport.go）。
func Actions() []Action {
	return []Action{ActionBoardShutdown}
}

// Mode 是收尾口径，取值与线上 `board.shutdown` 的 mode 同词表（drain|force）。
type Mode = string

// 收尾口径。
const (
	// ModeDrain：先让宿主把在途回合落盘，超时才强杀。
	ModeDrain Mode = "drain"
	// ModeForce：人已经明确不等了，直接强杀。
	ModeForce Mode = "force"
)

// Order 是发出去的一条动作：动作 + 它自己的参数。
type Order struct {
	Action Action
	// Mode 只对 ActionBoardShutdown 有意义。
	Mode Mode
	// TimeoutMS 是板子兜底强杀之前的预算（毫秒），只对 ActionBoardShutdown 有意义。
	TimeoutMS int
}
