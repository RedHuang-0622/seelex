package supervisorapp

// residency_test.go —— P1/P2/P3 的**装配面**判据（不起进程）。
//
// 真进程的判据在 `test/residency_lifecycle_test.go` 与
// `test/board_shutdown_process_test.go`；本文件只管"纯判定"那几格：
//   - `-topology` 词表与缺省（缺省必须是回滚点 mono）；
//   - 兼容矩阵：协议版本对不上时**显式拒绝**，且错误里点名该升哪个产物（P3 判据）；
//   - 驱动端口交齐与缺项报告。

import (
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/RedHuang-0622/seelex/boot/frontendapp"
	"github.com/RedHuang-0622/seelex/driver/hubclient"

	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
)

func TestParseTopologyDefaultsToMono(t *testing.T) {
	t.Parallel()
	for _, value := range []string{"", "  ", "mono", "MONO"} {
		topology, err := ParseTopology(value)
		if err != nil {
			t.Fatalf("ParseTopology(%q): %v", value, err)
		}
		if topology != TopologyMono {
			t.Fatalf("ParseTopology(%q) = %q，want %q（缺省必须是回滚点）", value, topology, TopologyMono)
		}
	}
	if topology, err := ParseTopology("split"); err != nil || topology != TopologySplit {
		t.Fatalf("ParseTopology(split) = %q,%v", topology, err)
	}
	if _, err := ParseTopology("双进程"); err == nil {
		t.Fatal("词表外的拓扑必须显式拒绝（不能静默按缺省跑）")
	}
}

// TestResolveTopologyDefaultsTUIToSplit 是 W8 第二步新增的缺省口径：
// `-topology` 没给时按前端取缺省——tui → split（它已经没有进程内装配表了），
// 其余三种前端 → mono（它们的装配表右值还是进程内 owner）。
func TestResolveTopologyDefaultsTUIToSplit(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name     string
		raw      string
		frontend string
		explicit bool
		want     Topology
	}{
		{"没给 -topology，前端 tui（缺省调用 seelex）", "mono", "tui", false, TopologySplit},
		{"没给 -topology，前端 TUI（大小写不该决定形态）", "mono", "TUI", false, TopologySplit},
		{"没给 -topology，前端 gui（2026-11-07 裁决：与 tui 一样缺省 split，裸拉不落单体）", "mono", "gui", false, TopologySplit},
		{"没给 -topology，前端 headless", "mono", "headless", false, TopologyMono},
		{"没给 -topology，前端 backend", "mono", "backend", false, TopologyMono},
		{"显式 -topology=mono + tui：照办 mono（随后点名拒绝，不许被悄悄改拓扑）", "mono", "tui", true, TopologyMono},
		{"显式 -topology=split + tui", "split", "tui", true, TopologySplit},
		{"显式 -topology=split + gui", "split", "gui", true, TopologySplit},
		{"显式 -topology=mono + gui", "mono", "gui", true, TopologyMono},
	}
	for _, one := range cases {
		got, err := ResolveTopology(one.raw, one.frontend, one.explicit)
		if err != nil {
			t.Fatalf("%s: %v", one.name, err)
		}
		if got != one.want {
			t.Fatalf("%s：解释成 %q，期望 %q", one.name, got, one.want)
		}
	}
	if _, err := ResolveTopology("双进程", "tui", false); err == nil {
		t.Fatal("词表外的拓扑必须显式拒绝：缺省补全不该把非法值洗成合法")
	}
}

// TestCheckHubCompatNamesTheArtifactToUpgrade —— P3 判据：
// 混跑不同 build 被拒，且错误里**点名该升哪个产物**。
func TestCheckHubCompatNamesTheArtifactToUpgrade(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name     string
		info     hostHelloInfo
		wantErr  bool
		contains []string
	}{
		{
			name:    "同版本不同构建：兼容",
			info:    hostHelloInfo{ProtoVersion: contracthub.ProtoVersion, BuildID: "seelex-hub@dev+proto7"},
			wantErr: false,
		},
		{
			name:     "板子更旧：该升 seelex-hub",
			info:     hostHelloInfo{ProtoVersion: contracthub.ProtoVersion - 1, BuildID: "seelex-hub@dev+proto6"},
			wantErr:  true,
			contains: []string{"seelex-hub", "升"},
		},
		{
			name:     "启动壳更旧：该升本进程产物",
			info:     hostHelloInfo{ProtoVersion: contracthub.ProtoVersion + 1, BuildID: "seelex-hub@dev+proto8"},
			wantErr:  true,
			contains: []string{"seelex", "升"},
		},
		{
			name:     "板子没报版本：当成不兼容并点名 seelex-hub",
			info:     hostHelloInfo{BuildID: "seelex-hub@ancient"},
			wantErr:  true,
			contains: []string{"seelex-hub"},
		},
	}
	for _, testCase := range cases {
		err := checkHubCompat(testCase.info)
		if !testCase.wantErr {
			if err != nil {
				t.Fatalf("%s：不该拒绝，实得 %v", testCase.name, err)
			}
			continue
		}
		if err == nil {
			t.Fatalf("%s：必须显式拒绝（半懂状态比直接拒绝更难查）", testCase.name)
		}
		if !errors.Is(err, ErrHubIncompatible) {
			t.Fatalf("%s：错误必须是 ErrHubIncompatible，实得 %v", testCase.name, err)
		}
		for _, fragment := range testCase.contains {
			if !strings.Contains(err.Error(), fragment) {
				t.Fatalf("%s：错误里没有 %q（要能回答「我该升哪个产物」）：%v", testCase.name, fragment, err)
			}
		}
	}
}

// TestDriverPortsReportsMissingOwners —— 端口缺项必须被点名（不是静默降级），
// 而且**关键与边缘必须分开报**（D7）。
//
// 分级表（`driver_ports.go` 的 `driverPortGrades`）是唯一事实源：本用例从它取格数，
// 与结构体字段数对账——加了字段忘了加卡，或缺了字段卡还在，两种漂移都红。
func TestDriverPortsReportsMissingOwners(t *testing.T) {
	t.Parallel()
	empty := DriverPorts{}
	critical, optional := empty.Critical(), empty.Optional()
	grades := frontendapp.DriverPortGrades()

	if fields, graded := reflect.TypeOf(empty).NumField(), len(grades); graded != fields {
		t.Fatalf("分级表 %d 格 vs DriverPorts 字段 %d：每个字段都必须有且只有一张分级卡", graded, fields)
	}
	// 关键五格是 plan §4 定死的那五条；其余全部由分级表派生为边缘。
	wantCritical := []string{"catalog", "reads", "turns", "answers", "observations"}
	wantOptional := make([]string, 0, len(grades)-len(wantCritical))
	for _, grade := range grades {
		if !grade.Critical {
			wantOptional = append(wantOptional, grade.Name)
		}
	}
	assertGradeNames(t, "关键", critical, wantCritical)
	assertGradeNames(t, "边缘", optional, wantOptional)

	// 两条报告必须是**两份**：混成一份时调用方只能二选一（对边缘也拒绝启动 / 对关键也继续跑），
	// 两种都是 D7 禁止的失效方向。
	if len(critical)+len(optional) != reflect.TypeOf(empty).NumField() {
		t.Fatalf("关键 %v + 边缘 %v 应覆盖全部 %d 格", critical, optional, reflect.TypeOf(empty).NumField())
	}
	for _, entry := range append(append([]string(nil), critical...), optional...) {
		// 每条都要带"缺了会怎样"：装配期的人只看得见这一句。
		if !strings.Contains(entry, "（") {
			t.Fatalf("%q 没带人话原因（装配期只看得见这条消息）", entry)
		}
	}

	if missing := DriverPortsFromClient(nil).Critical(); len(missing) != len(wantCritical) {
		t.Fatalf("nil 客户端折出来的端口表应报 %d 个关键缺项，实得 %v", len(wantCritical), missing)
	}
	// 真实客户端折出来的表：九格全齐（hubclient 九个面都实现了 = 编译期断言那一块）。
	full := DriverPortsFromClient(&hubclient.Client{})
	if missing := full.Critical(); len(missing) != 0 {
		t.Fatalf("真实客户端折出来的关键端口不该有缺项：%v", missing)
	}
	if missing := full.Optional(); len(missing) != 0 {
		t.Fatalf("真实客户端折出来的边缘端口也不该有缺项（否则字段就是装饰）：%v", missing)
	}
}

// assertGradeNames 对账一份分级报告里的名字（顺序按按键链，逐条比对）。
func assertGradeNames(t *testing.T, level string, got, want []string) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("%s 格数 %d，期望 %d：%v", level, len(got), len(want), got)
	}
	for index, name := range want {
		reported := strings.SplitN(got[index], "（", 2)[0]
		if reported != name {
			t.Fatalf("%s第 %d 格报的是 %q，期望 %q（顺序与分级表一致）", level, index, reported, name)
		}
	}
}
