package server

// hello_build_test.go —— P3：`hello` 回执补 `build_id`。
//
// 为什么必须要有这一格：混跑两代产物时，"该升哪个产物"这个问题在**协议版本相同**
// 的情况下看不出来（同版本、不同构建）。启动壳（`boot/residency.go` 的
// `checkHubCompat`）据此做兼容矩阵校验并在不兼容时点名该升谁。
//
// 只加不删：老板子没有这一格，驱动侧按"未知构建"处理，不当成不兼容。

import (
	"testing"
	"time"

	apphub "github.com/RedHuang-0622/seelex/application/hub"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
)

// TestHelloCarriesBuildID —— 握手回执带 build_id（装配给了才有值）。
func TestHelloCarriesBuildID(t *testing.T) {
	// 复用既有 harness 的装配口径（只额外给一格 BuildID）。
	h := newHarnessWithOptions(t, Options{
		Hub:     testHubUPID(),
		Index:   apphub.NewMemoryIndex(),
		Push:    apphub.NewFanout(apphub.FanoutOptions{Now: func() time.Time { return fixedNow }}),
		Now:     func() time.Time { return fixedNow },
		BuildID: "seelex-hub@dev+proto" + itoa(contracthub.ProtoVersion),
	})
	client := h.dialAndHello()

	var welcome struct {
		ProtoVersion int    `json:"proto_version"`
		BuildID      string `json:"build_id"`
	}
	if err := client.helloReply.DecodeResult(&welcome); err != nil {
		t.Fatalf("解 hello 回执: %v", err)
	}
	if welcome.ProtoVersion != contracthub.ProtoVersion {
		t.Fatalf("hello 的 proto_version=%d，want %d", welcome.ProtoVersion, contracthub.ProtoVersion)
	}
	if welcome.BuildID != "seelex-hub@dev+proto"+itoa(contracthub.ProtoVersion) {
		t.Fatalf("hello 的 build_id=%q（兼容矩阵要读这一格判断该升哪个产物）", welcome.BuildID)
	}
}

// itoa 是小整数转字符串（只用于 1..999 的协议版本，避免为一行再引 strconv）。
func itoa(value int) string {
	if value == 0 {
		return "0"
	}
	digits := make([]byte, 0, 3)
	for value > 0 {
		digits = append([]byte{byte('0' + value%10)}, digits...)
		value /= 10
	}
	return string(digits)
}
