package sessiondapp

import (
	"fmt"
	"unsafe"

	"golang.org/x/sys/windows"
)

// readRSSBytes 返回本进程的常驻集大小（RSS，Working Set）。
//
// 判据 3 要的是**进程实测**（不是 Go 堆读数）：Go 的 MemStats 看不到运行时之外的
// 映射（webview/系统 DLL/大块 mmap），用它报出来的数字会明显偏小。
func readRSSBytes() (uint64, error) {
	proc := windows.CurrentProcess()
	var counters processMemoryCounters
	// Cb 必须填结构体大小：GetProcessMemoryInfo 按它校验版本，填 0 会返回
	// 一份不可信读数（实测报出 3MB 这种明显偏小的数字）。
	counters.Cb = uint32(unsafe.Sizeof(counters))
	psapi := windows.NewLazySystemDLL("psapi.dll")
	getProcessMemoryInfo := psapi.NewProc("GetProcessMemoryInfo")
	r, _, err := getProcessMemoryInfo.Call(
		uintptr(proc),
		uintptr(unsafe.Pointer(&counters)),
		unsafe.Sizeof(counters),
	)
	if r == 0 {
		return 0, fmt.Errorf("GetProcessMemoryInfo: %v", err)
	}
	return uint64(counters.WorkingSetSize), nil
}

// processMemoryCounters 是 PROCESS_MEMORY_COUNTERS（psapi.h）。
type processMemoryCounters struct {
	Cb                         uint32
	PageFaultCount             uint32
	PeakWorkingSetSize         uintptr
	WorkingSetSize             uintptr
	QuotaPeakPagedPoolUsage    uintptr
	QuotaPagedPoolUsage        uintptr
	QuotaPeakNonPagedPoolUsage uintptr
	QuotaNonPagedPoolUsage     uintptr
	PagefileUsage              uintptr
	PeakPagefileUsage          uintptr
}
