package boot

// residency_test.go —— P1/P2/P3 的**装配面**判据（不起进程）。
//
// 真进程的判据在 `test/residency_lifecycle_test.go` 与
// `test/board_shutdown_process_test.go`；本文件只管"纯判定"那几格：
//   - `-topology` 词表与缺省（缺省必须是回滚点 mono）；
//   - 兼容矩阵：协议版本对不上时**显式拒绝**，且错误里点名该升哪个产物（P3 判据）；
//   - 驱动端口交齐与缺项报告。

import (
	"errors"
	"strings"
	"testing"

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

// TestDriverPortsReportsMissingOwners —— 端口缺项必须被点名（不是静默降级）。
func TestDriverPortsReportsMissingOwners(t *testing.T) {
	t.Parallel()
	if missing := (DriverPorts{}).Complete(); len(missing) != 6 {
		t.Fatalf("空端口表应报 6 个缺项，实得 %v", missing)
	}
	ports := DriverPortsFromClient(nil)
	if missing := ports.Complete(); len(missing) != 6 {
		t.Fatalf("nil 客户端折出来的端口表应报 6 个缺项，实得 %v", missing)
	}
}
