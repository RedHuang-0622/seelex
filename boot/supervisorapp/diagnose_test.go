package supervisorapp

// diagnose_test.go —— 「诊断清单与判据同源」的机器判据（wi-m4-product）。
//
// 这一格守的不是字符串长相，而是两件容易悄悄漂的事：
//  1. 清单**覆盖每一格**分级卡（加了一格忘了加卡 → 清单与判据就对不上）；
//  2. 关键/边缘两档**不许混**：关键缺必须点名为"不能运行"，边缘缺只能算降级；
//     板子连不上时一格都不许写成 `ok`（"没读数"不等于"通过"）。

import (
	"bytes"
	"context"
	"os"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/RedHuang-0622/seelex/boot/frontendapp"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
	"github.com/RedHuang-0622/seelex/internal/localhub"
)

// TestDiagnoseTableCoversEveryGrade 钉"清单 = 分级卡"：行数、名字集合两处都必须相等。
func TestDiagnoseTableCoversEveryGrade(t *testing.T) {
	var out bytes.Buffer
	printPortTable(&out, DriverPorts{}, diagnoseOK)
	grades := frontendapp.DriverPortGrades()

	var gradeLines []string
	for _, line := range strings.Split(out.String(), "\n") {
		if strings.Contains(line, "[") && strings.Contains(line, "]") {
			gradeLines = append(gradeLines, line)
		}
	}
	if len(gradeLines) != len(grades) {
		t.Fatalf("清单行数 %d != 分级卡格数 %d；加一格漏一卡会让两处读数分家",
			len(gradeLines), len(grades))
	}
	for _, grade := range grades {
		found := false
		for _, line := range gradeLines {
			if strings.Contains(line, grade.Name) && strings.Contains(line, grade.Unit) {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("分级卡 %s（%s）没有出现在清单里", grade.Name, grade.Unit)
		}
	}
}

// TestDiagnoseTableSeparatesCriticalFromOptional 钉 D7 的两档措辞：
// 空端口集下只有**关键**格算缺失，边缘格只算降级；两者在同一张清单里也必须能分开读。
func TestDiagnoseTableSeparatesCriticalFromOptional(t *testing.T) {
	var out bytes.Buffer
	missing := printPortTable(&out, DriverPorts{}, diagnoseOK)
	text := out.String()
	grades := frontendapp.DriverPortGrades()

	criticalCount, optionalCount := 0, 0
	for _, grade := range grades {
		if grade.Critical {
			criticalCount++
		} else {
			optionalCount++
		}
	}
	if len(missing) != criticalCount {
		t.Fatalf("关键缺失 %d 项，want %d（边缘缺不许混进关键档）", len(missing), criticalCount)
	}
	if got := strings.Count(text, diagnoseMissing); got != criticalCount {
		t.Errorf("清单里 %s 出现 %d 次，want %d", diagnoseMissing, got, criticalCount)
	}
	if got := strings.Count(text, diagnoseDegraded); got != optionalCount {
		t.Errorf("清单里 %s 出现 %d 次，want %d", diagnoseDegraded, got, optionalCount)
	}
}

// TestDiagnoseUnverifiedNeverReadsAsOK 钉"没读数 != 通过"：
// 板子连不上时全部标 UNVERIFIED，且一个都**不许**记成缺失（那会变成"判过了"）。
func TestDiagnoseUnverifiedNeverReadsAsOK(t *testing.T) {
	var out bytes.Buffer
	missing := printPortTable(&out, DriverPortsFromClient(nil), diagnoseUnverified)
	text := out.String()
	grades := frontendapp.DriverPortGrades()

	if len(missing) != 0 {
		t.Fatalf("未验证档不许给出缺失结论，got %v", missing)
	}
	if strings.Contains(text, "[ok") || strings.Contains(text, "["+diagnoseMissing) ||
		strings.Contains(text, "["+diagnoseDegraded) {
		t.Fatalf("未验证档混进了结论性标记：\n%s", text)
	}
	if got := strings.Count(text, diagnoseUnverified); got != len(grades) {
		t.Errorf("%s 出现 %d 次，want %d", diagnoseUnverified, got, len(grades))
	}
}

func TestDiagnoseFailsFastOnDeadPIDEndpoint(t *testing.T) {
	stateDir := t.TempDir()
	// Use a PID that is guaranteed not to exist on this host.
	deadPID := 9999999
	ep := localhub.HubEndpoint{
		Pipe:         `\\.\pipe\seelex-nonexistent-diagnose-test`,
		PID:          deadPID,
		StartedAt:    time.Now().Add(-time.Hour).UTC(),
		BootID:       "test-boot",
		ProtoVersion: contracthub.ProtoVersion,
	}
	if runtime.GOOS != "windows" {
		ep.Pipe = os.TempDir() + "/seelex-nonexistent-diagnose-test.sock"
	}
	if err := localhub.WriteHubEndpoint(stateDir, ep); err != nil {
		t.Fatalf("WriteHubEndpoint: %v", err)
	}

	var out bytes.Buffer
	start := time.Now()
	err := Diagnose(context.Background(), DiagnoseOptions{
		StateDir:       stateDir,
		Out:            &out,
		Version:        "test",
		ConnectTimeout: 5 * time.Second,
	})
	elapsed := time.Since(start)
	if err == nil {
		t.Fatalf("expected error for dead PID endpoint")
	}
	if elapsed > 2*time.Second {
		t.Fatalf("Diagnose waited %v instead of failing fast on dead PID", elapsed)
	}
	combined := out.String() + "\n" + err.Error()
	if !strings.Contains(combined, "已退出") && !strings.Contains(combined, "残留") {
		t.Fatalf("expected dead PID message mentioning 已退出/残留, got:\n%s", combined)
	}
	if runtime.GOOS == "windows" && strings.Contains(combined, "bash scripts/start.sh") {
		t.Fatalf("Windows diagnose should not tell user to run bash scripts/start.sh, got:\n%s", combined)
	}
}
