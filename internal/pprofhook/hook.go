//go:build pprof

// Package pprofhook 是 pprof 构建钩子的唯一实现（-tags pprof 时才有行为）。
//
// 调用方：infra/{tui,gui,hub,sessiond} 四个入口的 main。历史上这段逻辑在
// mono/tui/gui 各有一份 main_pprof.go，hub/sessiond 接入观测面时按仓库单一实现
// 纪律（AGENTS §8）收敛到本包；mono 产物刻意不接（2026-11-12 用户裁决：现场
// 只看 split 形态），构建 mono 时本包无调用方、零行为。
//
// 用法：go build -tags pprof ./infra/<entry>；监听地址取 SEELEX_PPROF_ADDR
// （缺省 127.0.0.1:6060），设 127.0.0.1:0 可让多进程（hub + 每会话一个
// sessiond）各自随机端口互不冲突——实际绑定地址会打进日志，sessiond 的日志
// 落 <数据根>/logs/sessiond-launch-<日>.log，按 pid 对号抓 profile。
package pprofhook

import (
	"log"
	"net"
	"net/http"
	_ "net/http/pprof" // 注册 /debug/pprof/* 到 DefaultServeMux
	"os"
	"runtime"
)

// Start 启动 Go 侧采样端口。带 pprof 构建默认采集全部 mutex/block 事件，供
// headless 冒烟观察锁等待与阻塞链（普通构建不引入这两个采样点）。监听失败只
// 记日志不退出：pprof 是观测面，不能挡主流程。
func Start() {
	runtime.SetMutexProfileFraction(1)
	runtime.SetBlockProfileRate(1)
	addr := os.Getenv("SEELEX_PPROF_ADDR")
	if addr == "" {
		addr = "127.0.0.1:6060"
	}
	go func() {
		ln, err := net.Listen("tcp", addr)
		if err != nil {
			log.Printf("pprof: listen %s: %v", addr, err)
			return
		}
		// 回写实际绑定地址：随机端口（:0）只有从这里才拿得到真值。
		log.Printf("pprof: Go 侧采样端口 %s（curl %s/debug/pprof/heap 抓 heap）", ln.Addr(), ln.Addr())
		if err := http.Serve(ln, nil); err != nil {
			log.Printf("pprof: serve %s: %v", ln.Addr(), err)
		}
	}()
}
