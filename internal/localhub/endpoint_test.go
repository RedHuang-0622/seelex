package localhub

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
)

func sampleEndpoint(startedAt time.Time) HubEndpoint {
	return HubEndpoint{
		Pipe:         `\\.\pipe\seelex-hub-test`,
		PID:          4242,
		StartedAt:    startedAt,
		BootID:       "boot-2026-11-01T09:00:00Z",
		ProtoVersion: contracthub.ProtoVersion,
	}
}

// TestHubEndpointRoundTripAndAtomicWrite —— 发现文件必须写得出、读得回，
// 且发布之后 stateDir 里不残留临时文件（残留会让下次启动的"接管"判断看到两个候选）。
func TestHubEndpointRoundTripAndAtomicWrite(t *testing.T) {
	stateDir := t.TempDir()
	startedAt := time.Date(2026, 11, 1, 9, 0, 0, 0, time.UTC)
	want := sampleEndpoint(startedAt)
	want.DebugEndpoint = "http://127.0.0.1:0/debug"
	if err := WriteHubEndpoint(stateDir, want); err != nil {
		t.Fatalf("WriteHubEndpoint: %v", err)
	}
	got, err := ReadHubEndpoint(stateDir)
	if err != nil {
		t.Fatalf("ReadHubEndpoint: %v", err)
	}
	if got.Pipe != want.Pipe || got.PID != want.PID || got.BootID != want.BootID ||
		got.ProtoVersion != want.ProtoVersion || got.DebugEndpoint != want.DebugEndpoint {
		t.Fatalf("读回的 endpoint 与写入不一致: %+v vs %+v", got, want)
	}
	if !got.StartedAt.Equal(startedAt) {
		t.Errorf("started_at=%s want %s", got.StartedAt, startedAt)
	}
	leftovers, err := filepath.Glob(filepath.Join(stateDir, HubEndpointFileName+".tmp-*"))
	if err != nil {
		t.Fatalf("Glob: %v", err)
	}
	if len(leftovers) != 0 {
		t.Fatalf("原子写留下了临时文件: %v", leftovers)
	}
	entries, err := os.ReadDir(stateDir)
	if err != nil {
		t.Fatalf("ReadDir: %v", err)
	}
	if len(entries) != 1 || entries[0].Name() != HubEndpointFileName {
		t.Fatalf("stateDir 里多余的文件: %v", entries)
	}
}

// TestWriteHubEndpointRejectsBadShape —— 形状不对就写不进去（驱动拿到就敢连）。
func TestWriteHubEndpointRejectsBadShape(t *testing.T) {
	stateDir := t.TempDir()
	broken := sampleEndpoint(time.Now())
	broken.ProtoVersion = contracthub.ProtoVersion + 1
	if err := WriteHubEndpoint(stateDir, broken); !errors.Is(err, contracthub.ErrProtoVersionMismatch) {
		t.Fatalf("期望 ErrProtoVersionMismatch，实得 %v", err)
	}
	if _, err := ReadHubEndpoint(stateDir); !errors.Is(err, ErrHubEndpointMissing) {
		t.Fatalf("校验失败不该写出文件，实得 %v", err)
	}
	noPipe := sampleEndpoint(time.Now())
	noPipe.Pipe = ""
	if err := WriteHubEndpoint(stateDir, noPipe); err == nil {
		t.Fatalf("缺 pipe 的 endpoint 不该被写进去")
	}
}

// TestRemoveHubEndpointIsIdempotent —— 退出路径要能重复调用（Shutdown 幂等）。
func TestRemoveHubEndpointIsIdempotent(t *testing.T) {
	stateDir := t.TempDir()
	if err := WriteHubEndpoint(stateDir, sampleEndpoint(time.Now())); err != nil {
		t.Fatalf("WriteHubEndpoint: %v", err)
	}
	if err := RemoveHubEndpoint(stateDir); err != nil {
		t.Fatalf("RemoveHubEndpoint: %v", err)
	}
	if _, err := ReadHubEndpoint(stateDir); !errors.Is(err, ErrHubEndpointMissing) {
		t.Fatalf("删除之后仍能读到: %v", err)
	}
	if err := RemoveHubEndpoint(stateDir); err != nil {
		t.Fatalf("重复删除应当无害，实得 %v", err)
	}
}

// TestEndpointStatusIsLiveOnlyWhenAllThreeAgree 是判据 4 的核心：
// 「活着」必须同时满足 boot_id、pid 存活、进程启动时间三条。
// 任何一条不符都按陈旧处理——**只听 pid 是不够的**。
func TestEndpointStatusIsLiveOnlyWhenAllThreeAgree(t *testing.T) {
	startedAt := time.Date(2026, 11, 1, 9, 0, 0, 0, time.UTC)
	now := startedAt.Add(2 * time.Hour)
	base := sampleEndpoint(startedAt)

	cases := []struct {
		name      string
		probe     endpointProbe
		wantAlive bool
		wantWord  string
	}{
		{
			name: "三条全符合",
			probe: endpointProbe{
				BootID: base.BootID, Now: now,
				Alive:     func(int) bool { return true },
				StartedAt: func(int) (time.Time, bool) { return startedAt.Add(200 * time.Millisecond), true },
			},
			wantAlive: true,
			wantWord:  "存活",
		},
		{
			name: "boot_id 不符（机器重启过）",
			probe: endpointProbe{
				BootID: "boot-2026-11-01T12:00:00Z", Now: now,
				Alive:     func(int) bool { return true },
				StartedAt: func(int) (time.Time, bool) { return startedAt, true },
			},
			wantAlive: false,
			wantWord:  "boot_id",
		},
		{
			name: "pid 不存活",
			probe: endpointProbe{
				BootID: base.BootID, Now: now,
				Alive:     func(int) bool { return false },
				StartedAt: func(int) (time.Time, bool) { return time.Time{}, false },
			},
			wantAlive: false,
			wantWord:  "不存活",
		},
		{
			name: "pid 存活但启动时间不符（PID 被复用）",
			probe: endpointProbe{
				BootID: base.BootID, Now: now,
				Alive:     func(int) bool { return true },
				StartedAt: func(int) (time.Time, bool) { return startedAt.Add(time.Hour), true },
			},
			wantAlive: false,
			wantWord:  "复用",
		},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			status := base.StatusWith(testCase.probe)
			if status.Alive != testCase.wantAlive {
				t.Fatalf("alive=%v want %v（%s）", status.Alive, testCase.wantAlive, status.Reason)
			}
			if !strings.Contains(status.Reason, testCase.wantWord) {
				t.Errorf("reason=%q 应包含 %q", status.Reason, testCase.wantWord)
			}
			t.Logf("%s -> alive=%v reason=%s", testCase.name, status.Alive, status.Reason)
		})
	}
}

// TestEndpointStatusRejectsMissingBootID —— 没有 boot_id 就无法排除「机器重启过」，
// 按陈旧处理比"乐观地当活着"更安全（后者会让新 hub 不敢接管）。
func TestEndpointStatusRejectsMissingBootID(t *testing.T) {
	endpoint := sampleEndpoint(time.Now())
	endpoint.BootID = ""
	status := endpoint.StatusWith(endpointProbe{BootID: "boot-x", Alive: func(int) bool { return true }})
	if status.Alive {
		t.Fatalf("缺 boot_id 不该判活: %s", status.Reason)
	}
	if !strings.Contains(status.Reason, "boot_id") {
		t.Errorf("reason=%q", status.Reason)
	}
}

// TestEndpointStatusOnSelfIsLive —— 真实探针跑一遍本进程：判活口径不能把活人判死，
// 否则第二个 hub 会在第一个还没退出时就抢着接管。
func TestEndpointStatusOnSelfIsLive(t *testing.T) {
	startedAt, ok := processStartedAt(os.Getpid())
	if !ok {
		t.Skip("本平台拿不到进程启动时间")
	}
	endpoint := HubEndpoint{
		Pipe:         `\\.\pipe\seelex-hub-test`,
		PID:          os.Getpid(),
		StartedAt:    startedAt,
		BootID:       CurrentBootID(),
		ProtoVersion: contracthub.ProtoVersion,
	}
	status := endpoint.Status(time.Now())
	if !status.Alive {
		t.Fatalf("本进程的 endpoint 被判成陈旧: %s", status.Reason)
	}
	t.Logf("真实探针: alive=%v reason=%s boot_id=%s started_at=%s",
		status.Alive, status.Reason, endpoint.BootID, startedAt.UTC().Format(time.RFC3339Nano))
}

// TestDeriveInstallIDIsStableAndDistinct —— install_id 由 stateDir 派生：
// 同目录恒定（驱动能自己算出来），不同目录不同（两个安装不互认）。
func TestDeriveInstallIDIsStableAndDistinct(t *testing.T) {
	stateDir := filepath.Join(t.TempDir(), "hub")
	first := DeriveInstallID(stateDir)
	if first != DeriveInstallID(stateDir) {
		t.Fatalf("同一个 stateDir 派生出了不同 install_id")
	}
	if !strings.HasPrefix(first, "seelex-") || len(first) != len("seelex-")+16 {
		t.Fatalf("install_id 形状不符: %q", first)
	}
	base := t.TempDir()
	if DeriveInstallID(filepath.Join(base, "a")) == DeriveInstallID(filepath.Join(base, "b")) {
		t.Fatalf("不同 stateDir 派生出相同 install_id")
	}
	if runtime.GOOS == "windows" {
		// Windows 路径大小写不敏感：同一个目录的两种写法必须是同一个安装。
		if DeriveInstallID(strings.ToUpper(stateDir)) != first {
			t.Fatalf("Windows 上大小写不同的同一目录派生了不同 install_id")
		}
	}
}

// TestDeriveInstallIDTreatsRelativeAndAbsoluteAsOneInstall 是 W7 首次运行代跑的
// 现场回归：板子按文档用 `--state-dir .\state` 起（相对路径），驱动/诊断用绝对路径连，
// 两边派生出两个 install_id，hello 判 HUB_MISMATCH，现象是「板在跑、诊断说连不上、
// 说认错板子」。
//
// 根因是归一化顺序：先小写再 Abs，只把末段 "state" 小写了，CWD 那一段仍是原样大小写。
// 同一个目录的两种写法必须是同一个安装，所以先 Abs 再小写。
func TestDeriveInstallIDTreatsRelativeAndAbsoluteAsOneInstall(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	if err := os.MkdirAll(filepath.Join(dir, "state"), 0o755); err != nil {
		t.Fatalf("建目录: %v", err)
	}
	absolute := filepath.Join(dir, "state")
	relative := "." + string(filepath.Separator) + "state"
	if got, want := DeriveInstallID(relative), DeriveInstallID(absolute); got != want {
		t.Fatalf("相对与绝对写法派生了不同 install_id：%s vs %s（同一个目录 = 同一个安装）", got, want)
	}
}
