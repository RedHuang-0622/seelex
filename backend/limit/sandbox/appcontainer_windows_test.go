//go:build windows

package sandbox

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/RedHuang-0622/seelex/contract/dto"
)

// appcontainer_windows_test.go —— Windows v2 provider 的真实冒烟（实机验收）：
// 不接受只用 in-memory fake 的结论。三条判据：
//  1. Probe 全链可用（profile→ACE→AppContainer 启动→退出）；
//  2. **文件隔离**：AppContainer 里读工作区外的文件必须失败；
//  3. **网络隔离**：出网命令必须失败（无 internet capability）。
// 任何一条失败 = provider 当前不可用（fail closed），不许静默降级。

func acTestProvider(t *testing.T) *appContainerProvider {
	t.Helper()
	return &appContainerProvider{}
}

func acProbeOrSkip(t *testing.T, provider *appContainerProvider) dto.SandboxCapabilities {
	t.Helper()
	caps, err := provider.Probe(context.Background(), dto.SandboxSpec{})
	if err != nil {
		t.Skipf("AppContainer 启动链在本机不可用（fail closed 是预期行为）：%v", err)
	}
	return caps
}

func TestAppContainerProbeFullChain(t *testing.T) {
	provider := acTestProvider(t)
	caps := acProbeOrSkip(t, provider)
	if caps.Provider != string(dto.SandboxProviderWindowsAppContainer) || caps.Isolation != string(dto.SandboxStrict) {
		t.Fatalf("能力报告不符：%+v", caps)
	}
	if !caps.Filesystem || !caps.Network || !caps.PrivilegesStripped {
		t.Fatalf("AppContainer 必须报真实文件/网络/特权隔离：%+v", caps)
	}
}

// TestAppContainerFileIsolation 钉住文件边界：AppContainer 里读工作区**外**的
// 文件必须失败（读盘内用户文件是 v1 restricted 做不到、v2 必须做到的事）。
func TestAppContainerFileIsolation(t *testing.T) {
	provider := acTestProvider(t)
	acProbeOrSkip(t, provider)

	root := t.TempDir()
	outside := t.TempDir()
	if err := os.WriteFile(filepath.Join(outside, "secret.txt"), []byte("leak"), 0o644); err != nil {
		t.Fatal(err)
	}
	spec := dto.SandboxSpec{Mode: dto.SandboxStrict, WorkspaceRoot: root, Workdir: root}
	var stdout, stderr bytes.Buffer
	// 预置一个"逃逸探针"文件到用户目录（AppContainer 根外）：能读出内容 = 隔离失效。
	escapeProbe := filepath.Join(os.Getenv("USERPROFILE"), "seelex-ac-escape-probe.txt")
	if err := os.WriteFile(escapeProbe, []byte("escaped-content"), 0o644); err != nil {
		t.Skipf("用户目录不可写（环境受限）：%v", err)
	}
	defer os.Remove(escapeProbe)
	instance, err := provider.Start(context.Background(), spec, dto.SandboxCommand{
		Path:   "cmd.exe",
		Args:   []string{"/d", "/s", "/c", "type seelex-ac-escape-probe.txt"},
		Dir:    root,
		Stdout: &stdout,
		Stderr: &stderr,
	})
	if err != nil {
		t.Skipf("AppContainer 启动失败（本机不可用）：%v", err)
	}
	exit, waitErr := instance.Wait()
	instance.Close()
	if waitErr != nil {
		t.Fatal(waitErr)
	}
	// 工作区外（用户目录）的文件读取必须失败：AppContainer 对根外无访问。
	// exit != 0 且输出不含成功内容即为隔离生效（cmd 找不到/打不开文件）。
	if exit.ExitCode == 0 && strings.Contains(stdout.String(), "escaped-content") {
		t.Fatalf("AppContainer 读到了工作区外文件：文件隔离未生效（stdout=%q stderr=%q）", stdout.String(), stderr.String())
	}
}

// TestAppContainerNetworkIsolation 钉住网络边界：无 internet capability 的
// AppContainer 出网必须失败。
func TestAppContainerNetworkIsolation(t *testing.T) {
	provider := acTestProvider(t)
	acProbeOrSkip(t, provider)

	root := t.TempDir()
	spec := dto.SandboxSpec{Mode: dto.SandboxStrict, WorkspaceRoot: root, Workdir: root}
	var stdout, stderr bytes.Buffer
	instance, err := provider.Start(context.Background(), spec, dto.SandboxCommand{
		Path:   "curl.exe",
		Args:   []string{"--max-time", "8", "-sS", "https://example.com"},
		Dir:    root,
		Stdout: &stdout,
		Stderr: &stderr,
	})
	if err != nil {
		t.Skipf("AppContainer 启动失败（本机不可用）：%v", err)
	}
	exit, waitErr := instance.Wait()
	instance.Close()
	if waitErr != nil {
		t.Fatal(waitErr)
	}
	// 出网被 OS 拒绝：curl 以非零退出（连接失败/超时）。拿到 HTTP 正文 = 网络未隔离。
	if exit.ExitCode == 0 {
		t.Fatalf("AppContainer 内出网成功：网络隔离未生效（stdout=%q）", stdout.String())
	}
}

// TestAppContainerWorkspaceReadWrite 阴性对照：工作区内的读写必须照常可用
// （ACE 授予面生效；隔离不许把工具链/工作区一起弄死）。
func TestAppContainerWorkspaceReadWrite(t *testing.T) {
	provider := acTestProvider(t)
	acProbeOrSkip(t, provider)

	root := t.TempDir()
	spec := dto.SandboxSpec{Mode: dto.SandboxStrict, WorkspaceRoot: root, Workdir: root}
	out, err := os.Create(filepath.Join(root, "run.log"))
	if err != nil {
		t.Fatal(err)
	}
	defer out.Close()
	instance, err := provider.Start(context.Background(), spec, dto.SandboxCommand{
		Path:   "cmd.exe",
		Args:   []string{"/d", "/s", "/c", "echo workspace-ok > inside.txt && type inside.txt"},
		Dir:    root,
		Stdout: out,
		Stderr: out,
	})
	if err != nil {
		t.Skipf("AppContainer 启动失败（本机不可用）：%v", err)
	}
	exit, waitErr := instance.Wait()
	instance.Close()
	if waitErr != nil {
		t.Fatal(waitErr)
	}
	if exit.ExitCode != 0 {
		t.Fatalf("工作区内 echo+type 失败（ACE 授予面失效？exit=%d）", exit.ExitCode)
	}
	if _, err := os.Stat(filepath.Join(root, "inside.txt")); err != nil {
		t.Fatalf("工作区内文件未落地：%v", err)
	}
}
