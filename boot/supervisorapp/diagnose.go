package supervisorapp

// diagnose.go —— 诊断可读化（wi-m4-product）：把 DriverPorts 的关键/边缘两档判据
// 翻成人话清单。
//
// 为什么需要这一格：`DriverPorts.Critical()` / `Optional()` 已经把 D7 的分级写成了
// 机器可读的清单，但**读它的只有装配期代码**——人在现场能看到的始终是一句"前端连不上"。
// 这个入口用一条命令回答两个问题：这块板上我这个前端还缺什么？缺了做不到什么？
//
// 三条纪律（与 `boot/residency.go` 同一条）：
//   - **只读**：连一次板子做 hello（顺带走兼容矩阵那一把尺），折出 `DriverPorts` 逐格说明；
//     不装配引擎、不起前端、不碰 store。所以在"装配会失败"（缺 config、数据根被占）的
//     机器上它照样给得出读数。
//   - **不猜**：板子连不上就直说连不上，清单标 `UNVERIFIED` 并给下一步命令，退出码非 0。
//     拿一张全绿的静态表糊过去是这格最坏的失效方向。
//   - **措辞分两档**（D7 / C10）：关键缺 = 不能运行；边缘缺 = 哪块退场、其余照常。
//
// 依赖纪律：本文件只认识 `driver/*` 与 `contract/hub`（拨号在 `boot/tui_dial.go`，
// 形态无关的唯一拨号点），不认识 application/backend/store。

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"runtime"
	"strings"
	"time"

	"github.com/RedHuang-0622/seelex/boot/frontendapp"
	"github.com/RedHuang-0622/seelex/boot/shared"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
	storeroot "github.com/RedHuang-0622/seelex/store/root"
)

// DiagnoseOptions 是一次诊断的输入（全部可省：缺省就是"本机默认安装 + 标准输出"）。
type DiagnoseOptions struct {
	// StateDir 是 hub 状态目录（endpoint 与锁文件的落点）；空 = DefaultHubStateDir()。
	StateDir string
	// Out 是清单的去处；nil = os.Stdout。
	Out io.Writer
	// Version 是本次调用的构建版本（只用于报告首行；空 = 不打印）。
	Version string
	// BuildID 随 observer.register 报给板子；空 = Version。
	BuildID string
	// ConnectTimeout / CallTimeout 两次墙钟上限；0 = 由拨号层取缺省。
	ConnectTimeout time.Duration
	CallTimeout    time.Duration
}

// 诊断清单里的四种状态。用 ASCII 标记而不是 ✅/❌：Windows 控制台的代码页会把
// 那些符号打成问号，"诊断可读化"当场变成"诊断不可读"。
const (
	diagnoseOK         = "ok"
	diagnoseMissing    = "MISSING"    // 关键端口缺失：不能运行
	diagnoseDegraded   = "DEGRADED"   // 边缘端口缺失：降级 + 必须说原因
	diagnoseUnverified = "UNVERIFIED" // 板子连不上：这一格判不了，不许当成通过
)

// Diagnose 打印一次人话清单并返回结论错误（关键端口缺失 / 板子不可达时非 nil）。
//
// 退出码口径由调用方决定：入口拿到 error 就当失败退出（这里不用 os.Exit，
// 免得测试里跑不了）。
func Diagnose(ctx context.Context, options DiagnoseOptions) error {
	out := options.Out
	if out == nil {
		out = os.Stdout
	}
	stateDir := strings.TrimSpace(options.StateDir)
	if stateDir == "" {
		stateDir = DefaultHubStateDir()
	}

	fmt.Fprintln(out, "Seelex 诊断 —— 这个前端在这块板上还缺什么")
	fmt.Fprintf(out, "  板：state_dir=%s\n", stateDir)
	fmt.Fprintf(out, "      发现文件 %s\n", HubEndpointPath(stateDir))
	fmt.Fprintf(out, "  本进程：版本 %s，协议 v%d\n",
		shared.OrUnknown(options.Version), contracthub.ProtoVersion)

	// 第一步：发现文件。它答"板子在哪"——这是现场最常见的第一个岔路，三种情况
	// 必须给人**不同**的下一步（板子没起 / 旧板子留下的残档 / 文件坏了），
	// 一句"不可达"会把三条路指成同一条。
	endpoint, endpointErr := ReadHubEndpoint(stateDir)
	if endpointErr != nil {
		var next string
		startHint := diagnoseStartBoardHint()
		switch {
		case errors.Is(endpointErr, ErrHubEndpointMissing):
			fmt.Fprintf(out, "  板状态：没起过 —— %v\n", endpointErr)
			next = "板子还没起：" + startHint
		case errors.Is(endpointErr, contracthub.ErrProtoVersionMismatch):
			fmt.Fprintf(out, "  板状态：旧板子留下的残档 —— %v\n", endpointErr)
			next = "有旧板子（或旧产物）留下的 endpoint：先停掉它，再用**同一份** release 里的 seelex-hub 重起"
		default:
			fmt.Fprintf(out, "  板状态：发现文件不可用 —— %v\n", endpointErr)
			next = "endpoint 文件不可用：先删掉它，再" + startHint
		}
		printPortTable(out, DriverPorts{}, diagnoseUnverified)
		return fmt.Errorf("诊断未完成（state_dir=%s）。\n  下一步：%s", stateDir, next)
	}
	{
		fmt.Fprintf(out, "      发现文件：pipe=%s pid=%d proto=v%d 起于 %s\n",
			endpoint.Pipe, endpoint.PID, endpoint.ProtoVersion,
			endpoint.StartedAt.Local().Format("2006-01-02 15:04:05"))
		if compatErr := checkHubCompat(hostHelloInfo{ProtoVersion: endpoint.ProtoVersion, BuildID: endpoint.BootID}); compatErr != nil {
			fmt.Fprintf(out, "  兼容：不兼容 —— %v\n", compatErr)
			printPortTable(out, DriverPorts{}, diagnoseUnverified)
			return compatErr
		}
		fmt.Fprintf(out, "  兼容：板 v%d = 本进程 v%d\n", endpoint.ProtoVersion, contracthub.ProtoVersion)
		// 先探测 PID 存活态：对已退出的残留 endpoint 文件立即快速失败，避免白等管道拨号超时。
		if endpoint.PID > 0 && !storeroot.ProcessAlive(endpoint.PID) {
			fmt.Fprintf(out, "  板状态：发现文件残留（pid=%d 已退出）\n", endpoint.PID)
			printPortTable(out, DriverPorts{}, diagnoseUnverified)
			return fmt.Errorf("诊断未完成：发现文件残留（pid=%d 已退出，state_dir=%s）。\n"+
				"  下一步：删除 %s，再 %s",
				endpoint.PID, stateDir, HubEndpointPath(stateDir), diagnoseStartBoardHint())
		}
	}

	// 第二步：真拨一次，把端口折出来。拨不上就是拨不上，清单标未验证。
	buildID := strings.TrimSpace(options.BuildID)
	if buildID == "" {
		buildID = options.Version
	}
	client, err := DialDriver(ctx, DriverDialOptions{
		StateDir:       stateDir,
		DriverID:       "seelex-diagnose",
		Kind:           "debug",
		BuildID:        buildID,
		Out:            io.Discard,
		ConnectTimeout: options.ConnectTimeout,
		CallTimeout:    options.CallTimeout,
	})
	if err != nil {
		fmt.Fprintf(out, "  板状态：发现文件在，但连不上 —— %v\n", err)
		printPortTable(out, DriverPorts{}, diagnoseUnverified)
		// 与第一步同一把尺：这一步也要给人**下一步**，而不是把三条岔路指成一句"不可达"。
		// 这个分支最常见的有两种原因——板还在启动（文件先写、pipe 后能拨）、或文件指向的
		// 进程已被回收/换了数据根，所以下一步要同时给出"等一等"和"清残档"两条。
		return fmt.Errorf("诊断未完成：板子不可达（state_dir=%s）。\n"+
			"  下一步：①稍等几秒重试（板可能还在启动，endpoint 文件先于 pipe 就绪）；"+
			"②仍不通就删掉这个 endpoint 文件，再 %s", stateDir, diagnoseStartBoardHint())
	}
	defer func() { _ = client.Close() }()
	fmt.Fprintln(out, "  板状态：已连上（hello 完成）")

	// 第三步：逐格说人话。清单与判据同源（driverPortGrades 那张卡），不另抄一份。
	ports := DriverPortsFromClient(client)
	missingCritical := printPortTable(out, ports, diagnoseOK)

	fmt.Fprintln(out, "  怎么读这份清单：")
	fmt.Fprintln(out, "    关键（sessionunit / turnunit / boardunit 的底线）缺任一 → 这个前端不能运行，")
	fmt.Fprintln(out, " 按括号点名看单元再看产物升对应产物；边缘缺 → 该块退场、其余照常，界面必须说明原因。")
	if len(missingCritical) > 0 {
		return fmt.Errorf("不能运行：关键端口缺 %d 项（%s）",
			len(missingCritical), strings.Join(missingCritical, "、"))
	}
	fmt.Fprintln(out, "  结论：可用（关键端口齐全）")
	return nil
}

// printPortTable 逐格打印分级卡，返回**关键档**缺失的名字（结论与错误文案共用一份读数）。
//
// fallback 只在"拿不到真读数"时用：传 diagnoseOK = 逐格按 ports 判；
// 传 diagnoseUnverified = 全部标未验证（板子连不上，判不了就不许写成通过）。
func printPortTable(out io.Writer, ports DriverPorts, fallback string) []string {
	unverified := fallback == diagnoseUnverified
	grades := frontendapp.DriverPortGrades()
	missingCritical := make([]string, 0, len(grades))
	for _, level := range []struct {
		critical bool
		title    string
	}{
		{true, "关键端口（缺任一 = 这个前端不能运行）"},
		{false, "边缘端口（缺了降级，但界面必须说出原因）"},
	} {
		fmt.Fprintf(out, "\n  %s\n", level.title)
		for _, grade := range grades {
			if grade.Critical != level.critical {
				continue
			}
			status := fallback
			if unverified {
				status = diagnoseUnverified
			} else if frontendapp.DriverPortIsSet(ports, grade.Name) {
				status = diagnoseOK
			} else if grade.Critical {
				status = diagnoseMissing
				missingCritical = append(missingCritical, grade.Name)
			} else {
				status = diagnoseDegraded
			}
			fmt.Fprintf(out, "    [%-10s] %-11s %-13s %s\n",
				status, grade.Name, grade.Unit, grade.Breaks)
		}
	}
	return missingCritical
}

func diagnoseStartBoardHint() string {
	if runtime.GOOS == "windows" {
		return "运行 .\\seelex-hub.exe（或直接启动 .\\seelex.exe / .\\seelex_gui.exe 自动拉起）"
	}
	return "bash scripts/start.sh --board-only"
}

// orUnknown 让"没传版本"看起来是没传，而不是一个空字符串（boot/proposal.go 已有
// 同名小工具，这里复用同一份，不另造第二个）。
