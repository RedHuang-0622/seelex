package sessiondapp

import (
	"bytes"
	"regexp"
	"strconv"
	"testing"
	"time"
)

// TestProbeStageLineFormat 断言分段探针行的唯一格式：
// `[probe] stage=<name> ms=<int>`。GUI 分发路径靠这份格式把冷启动分段耗时
// 从 `<数据根>/logs/sessiond-launch-<日>.log` 里筛出来，格式漂移等于探针失明。
func TestProbeStageLineFormat(t *testing.T) {
	var buf bytes.Buffer
	prev := probeOut
	probeOut = &buf
	defer func() { probeOut = prev }()

	probeStage("plugins", time.Now().Add(-12*time.Millisecond))

	line := buf.String()
	if line == "" || line[len(line)-1] != '\n' {
		t.Fatalf("探针行必须以换行收尾，got %q", line)
	}
	pattern := regexp.MustCompile(`^\[probe\] stage=([a-z_]+) ms=(\d+)\n$`)
	m := pattern.FindStringSubmatch(line)
	if m == nil {
		t.Fatalf("探针行格式不符（期望 `[probe] stage=<name> ms=<int>`），got %q", line)
	}
	if m[1] != "plugins" {
		t.Fatalf("stage 名漂移：got %q", m[1])
	}
	ms, err := strconv.Atoi(m[2])
	if err != nil || ms < 11 {
		t.Fatalf("ms 读数不符：got %q", m[2])
	}
}
