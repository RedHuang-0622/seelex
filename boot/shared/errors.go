package shared

import "errors"

// ErrRuntimeNotWired marks an entrypoint whose runtime is not assembled yet.
var ErrRuntimeNotWired = errors.New("运行时尚未接线")

var (
	ErrHubContended     = errors.New("boot: 本机已有另一个 hub（锁被占用但探不通）")
	ErrHubNotReady      = errors.New("boot: 板子在超时内没有就绪")
	ErrHubIncompatible  = errors.New("boot: 板子与本进程的协议版本不兼容")
	ErrNoHubBinary      = errors.New("boot: 找不到 seelex-hub 可执行文件")
	ErrNoSessiondBinary = errors.New("boot: 找不到 seelex-sessiond 可执行文件")
)
