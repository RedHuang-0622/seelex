//go:build !windows

package sessiondapp

import (
	"fmt"
	"os"
	"strconv"
	"strings"
)

// readRSSBytes 返回本进程的常驻集大小（RSS）。非 Windows 走 /proc/self/statm。
func readRSSBytes() (uint64, error) {
	data, err := os.ReadFile("/proc/self/statm")
	if err != nil {
		return 0, err
	}
	fields := strings.Fields(string(data))
	if len(fields) < 2 {
		return 0, fmt.Errorf("statm 字段不足: %q", string(data))
	}
	pages, err := strconv.ParseUint(fields[1], 10, 64)
	if err != nil {
		return 0, err
	}
	return pages * uint64(os.Getpagesize()), nil
}
