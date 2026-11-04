package hubapp

import (
	"fmt"
	"strings"

	hubsrv "github.com/RedHuang-0622/seelex/application/hub/server"
)

// 本文件是 debug 监听面的装配（P6 的 wi-p6-headless）。
//
// 它补的缺口：`-debug-endpoint` 到 P5 为止只是一个**透传字段**——`infra/hub` 把
// 值写进 endpoint 文件，却没有任何环节去监听。驱动/运维照着这个地址连，只会挂住。
//
// 现在的语义（三条都是判据）：
//  1. 不给 `-debug-endpoint` = 不开 debug 面：endpoint 文件里**没有** debug_endpoint
//     字段（omitempty），`seelex-hub debug rpc` 会报「未开启」而不是超时；
//  2. 给了就必须是环回 host:port（`127.0.0.1:0` 由系统分配端口）；非环回地址是
//     **装配错误**，启动失败——静默降到"没开"会让人以为 debug 面开着；
//  3. 监听失败（端口被占等）**不得把地址写进 endpoint**：一个没人听的地址比空着更坏。
const debugFaceOffNote = "未开启（启动时没给 --debug-endpoint；debug rpc 会报「未开启」）"

// debugFace 是一次 debug 监听面的装配结果。
type debugFace struct {
	// Listener 是监听端；nil = 没起（未开启，或监听失败）。
	Listener hubsrv.Listener
	// Address 是**实际**绑定地址（系统分配之后的），空 = 不写进 endpoint 文件。
	Address string
	// Note 是给启动日志看的一行说明（"监听中 tcp 127.0.0.1:5xxxx" / "监听失败"）。
	Note string
}

// listenDebugFace 按 `requested` 起 debug 监听面。
//
// 返回 error 的只有"参数写错"这一类（地址为空/非环回）：那是装配错误，
// 不该在运行期降级。端口被占之类的运行期失败只反映在 Note 与空 Address 上。
func listenDebugFace(requested string) (debugFace, error) {
	trimmed := strings.TrimSpace(requested)
	if trimmed == "" {
		return debugFace{Note: debugFaceOffNote}, nil
	}
	normalized, err := hubsrv.NormalizeLoopbackAddr(trimmed)
	if err != nil {
		return debugFace{}, fmt.Errorf("boot: debug 端点: %w", err)
	}
	listener, listenErr := hubsrv.ListenLoopback(normalized)
	if listenErr != nil {
		return debugFace{Note: fmt.Sprintf("监听失败（%v）：endpoint 不写 debug_endpoint", listenErr)}, nil
	}
	address := listener.Addr()
	return debugFace{
		Listener: listener,
		Address:  address,
		Note:     fmt.Sprintf("监听中 tcp %s（仅环回、无鉴权；实际端口以 endpoint 文件为准）", address),
	}, nil
}
