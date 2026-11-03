package startup

// flags_test.go —— 启动参数的"给了 vs 没给"判据（W8 第二步）。
//
// 为什么需要 `TopologyExplicit`：`-topology` 的默认值就是 `mono`，"没给"与
// "给了 mono"的**值**一样、**语义**不同。前者要按前端取缺省（tui → split，
// 见 boot.ResolveTopology），后者必须照办（mono + tui 由 boot.StartFrontend
// 点名拒绝）。值分不出来，只能问 flag 包"到底 visit 没 visit"。
//
// 判据两半：没给 → false；给了（哪怕给的就是默认值 mono）→ true。

import (
	"flag"
	"testing"
)

func TestTopologyExplicitDistinguishesUnsetFromMono(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name string
		args []string
		want bool
	}{
		{"命令行空着（缺省调用 seelex）", nil, false},
		{"给了无关参数", []string{"-frontend", "tui"}, false},
		{"显式给了默认值 mono", []string{"-topology", "mono"}, true},
		{"显式给了 split", []string{"-topology=split"}, true},
		{"显式给了词表外的值（要显式拒绝，也必须先认得出「给了」）", []string{"-topology=双进程"}, true},
	}
	for _, one := range cases {
		fs := flag.NewFlagSet("test", flag.ContinueOnError)
		BindFlags(fs)
		if err := fs.Parse(one.args); err != nil {
			t.Fatalf("%s: 解析 %v: %v", one.name, one.args, err)
		}
		if got := TopologyExplicit(fs); got != one.want {
			t.Fatalf("%s：TopologyExplicit = %v，期望 %v", one.name, got, one.want)
		}
	}
}

func TestTopologyExplicitToleratesANilFlagSet(t *testing.T) {
	t.Parallel()

	if TopologyExplicit(nil) {
		t.Fatal("nil FlagSet 下返回 true：没有事实源时该说的只能是「没给」")
	}
}
