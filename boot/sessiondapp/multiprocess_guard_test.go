package sessiondapp

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/RedHuang-0622/seelex/kernel/limit"
	storeroot "github.com/RedHuang-0622/seelex/store/root"
)

// TestGuardMultiProcessNamesTheKeyToChange 是 P3 判据 3：`runtime.allow_multi_process`
// 没开时，第二个进程的拒绝文案必须**告诉用户改哪个键**（贴的是真实报错原文）。
//
// 判据要点：
//   - 拒绝真的发生（不是"看起来有提示、其实照常启动"）；
//   - 文案里出现 `limits.runtime.allow_multi_process` 与配置文件路径；
//   - 打开后同一个判据放行（否则用户改了键还是起不来，等于提示是假的）。
func TestGuardMultiProcessNamesTheKeyToChange(t *testing.T) {
	saved := runtimeLimits
	t.Cleanup(func() { runtimeLimits = saved })

	dataRoot := t.TempDir()
	parentPID := os.Getppid()
	if parentPID <= 0 || !storeroot.ProcessAlive(parentPID) {
		t.Skip("no alive parent process to simulate a foreign holder")
	}
	// 造"另一个存活进程正持锁"的现场：pid 活着 + 续租时间新鲜（两条都成立才算活）。
	record := storeroot.NewOwnerRecord(dataRoot)
	record.PID = parentPID
	record.OwnerToken = "foreign-process-token"
	record.RenewedAt = time.Now().UTC()
	if err := storeroot.WriteOwnerRecord(filepath.Join(dataRoot, storeroot.DataRootLockFile), record); err != nil {
		t.Fatalf("写外来锁记录: %v", err)
	}
	storePath := filepath.Join(dataRoot, "sessions")

	// 臂一：出厂配置（allow_multi_process=false）→ 拒绝，且文案点出要改的键。
	runtimeLimits = limit.DefaultLimits()
	err := guardMultiProcess(storePath)
	if err == nil {
		t.Fatal("默认单实例下第二个进程必须被拒绝")
	}
	for _, want := range []string{"limits.runtime.allow_multi_process", "config/seelex.yaml", "pid="} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("拒绝文案缺少 %q：\n%s", want, err.Error())
		}
	}
	// 贴原文：这条错误是唯一会被人读到的"多进程未开"提示。
	t.Logf("判据 3 报错原文：%s", err.Error())

	// 臂二：显式打开该键 → 同一个数据根放行（提示是可执行的，不是装饰）。
	runtimeLimits.Runtime.AllowMultiProcess = true
	if err := guardMultiProcess(storePath); err != nil {
		t.Fatalf("allow_multi_process=true 后仍被拒绝: %v", err)
	}
}

// TestSessionHostForcesMultiProcessArm 钉住 D11 的接线：会话宿主**强制**打开
// allow_multi_process（否则 hub 先起时宿主起不来），且不覆盖两个 LRU 键。
func TestSessionHostForcesMultiProcessArm(t *testing.T) {
	base := limit.RuntimeLimits{AllowMultiProcess: false, MaxLiveHosts: 7, MaxIdleMinutes: 20}
	got := sessionHostRuntimeLimits(base)
	if !got.AllowMultiProcess {
		t.Fatal("会话宿主必须强制 allow_multi_process=true（D11）")
	}
	if got.MaxLiveHosts != 7 || got.MaxIdleMinutes != 20 {
		t.Fatalf("宿主不得改写 LRU 键：%d/%d, want 7/20", got.MaxLiveHosts, got.MaxIdleMinutes)
	}
	if base.AllowMultiProcess {
		t.Fatal("不得就地改写传入值（返回副本）")
	}
	// 出厂值也要一并带过来（4 / 15 是 hub 的默认决策参数）。
	def := sessionHostRuntimeLimits(limit.DefaultLimits().Runtime)
	if def.MaxLiveHosts != limit.DefaultMaxLiveHosts || def.MaxIdleMinutes != limit.DefaultMaxIdleMinutes {
		t.Fatalf("宿主带出的出厂 LRU 值 = %d/%d, want %d/%d",
			def.MaxLiveHosts, def.MaxIdleMinutes, limit.DefaultMaxLiveHosts, limit.DefaultMaxIdleMinutes)
	}
}
