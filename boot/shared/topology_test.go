package shared

import "testing"

// TestResolveTopologyDefaults：显式 -topology 永远赢；未给时按前端取缺省。
// 2026-11-07 用户裁决：gui 与 tui 一样缺省 split——解耦形态（hub + sessiond）
// 是本机使用的主形态，裸拉 exe / 双击不得再落单体；`-topology=mono` 逃生口
// 保留。headless / backend 维持 mono 缺省（无人值守/宿主装配表语义不变）。
func TestResolveTopologyDefaults(t *testing.T) {
	cases := []struct {
		name     string
		raw      string
		frontend string
		explicit bool
		want     Topology
	}{
		{"gui 未给 → split（2026-11-07 裁决）", "", "gui", false, TopologySplit},
		{"tui 未给 → split（既有缺省）", "", "tui", false, TopologySplit},
		{"gui 显式 mono → mono（逃生口）", "mono", "gui", true, TopologyMono},
		{"gui 显式 split → split", "split", "gui", true, TopologySplit},
		{"headless 未给 → mono", "", "headless", false, TopologyMono},
		{"backend 未给 → mono", "", "backend", false, TopologyMono},
		{"空前端未给 → mono（宿主装配表语义不变）", "", "", false, TopologyMono},
	}
	for _, tt := range cases {
		got, err := ResolveTopology(tt.raw, tt.frontend, tt.explicit)
		if err != nil {
			t.Fatalf("%s: %v", tt.name, err)
		}
		if got != tt.want {
			t.Fatalf("%s: got %q want %q", tt.name, got, tt.want)
		}
	}
}
