package integration

// sessiond_task_test.go — TestTeammateSpecCarriesTaskToWiring 钉 spec 的 `task` 段：
// 读完 → 生效装配，逐字不变；以及其它真进程端到端用例共用的 SSE / sessiond 构建辅助。

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	. "github.com/RedHuang-0622/seelex/boot/sessiondapp"
	"github.com/RedHuang-0622/seelex/contract/dto"
	"github.com/RedHuang-0622/seelex/internal/startup"
)

const taskProcessGate = "SEELEX_PROCESS_TEST"

func requireTaskProcessGate(t *testing.T) {
	t.Helper()
	if strings.TrimSpace(os.Getenv(taskProcessGate)) != "1" {
		t.Skipf("真进程端到端用例：%s=1 才跑（本机默认不跑真进程，别把跳过读成通过）", taskProcessGate)
	}
}

// TestTeammateSpecCarriesTaskToWiring 钉 spec 的 `task` 段：读完 → 生效装配，逐字不变。
func TestTeammateSpecCarriesTaskToWiring(t *testing.T) {
	const taskTurnText = "请把 README 第三段改成中文，并保留代码块原样"
	specIn := TeammateSpec{
		TeamMember: dto.TeamMember{RoleName: "impl", ToolsPolicy: ToolsPolicyReadWrite},
		Execution: TeammateExecution{
			ParentUPID: "upid-parent-spec",
			WorkItemID: "wi-m4-delegate",
		},
		Task: TeammateTask{
			TurnID:   "impl-wi-m4-delegate-turn-1",
			Input:    taskTurnText,
			BudgetMS: 90000,
		},
	}
	raw, err := json.Marshal(specIn)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "spec.json")
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	spec, hash, err := LoadTeammateSpec(path)
	if err != nil {
		t.Fatalf("LoadTeammateSpec: %v", err)
	}
	if _, statErr := os.Stat(path); !os.IsNotExist(statErr) {
		t.Fatalf("spec 读完没删（%v）：提示词与权限不许留在盘上", statErr)
	}
	if strings.TrimSpace(hash) == "" {
		t.Fatalf("spec 读完了却没有哈希（审计面唯一的凭证）")
	}
	if spec.Task.Input != taskTurnText {
		t.Fatalf("spec 上的正文 = %q，want %q", spec.Task.Input, taskTurnText)
	}
	wiring := WiringFromSpec(spec)
	if got, want := spec.Task.BudgetMS, 90000; got != want {
		t.Fatalf("spec 里的时间预算 = %d，want %d（这一格漏了，子进程就只会干等父侧 kill）", got, want)
	}
	if got, want := wiring.Task.BudgetMS, spec.Task.BudgetMS; got != want {
		t.Fatalf("spec→wiring 把时间预算弄丢了：wiring=%d spec=%d", got, want)
	}
	if wiring.Task.Input != spec.Task.Input {
		t.Fatalf("生效装配丢了正文：wiring=%q spec=%q", wiring.Task.Input, spec.Task.Input)
	}
	if wiring.Task.TurnID != "impl-wi-m4-delegate-turn-1" {
		t.Fatalf("生效装配里的回合号 = %q（回合号是审计面的键，不许在这里丢）", wiring.Task.TurnID)
	}
	t.Logf("spec → 装配：turn=%s 正文=%d 字节 spec_hash=%s", wiring.Task.TurnID, len(wiring.Task.Input), hash)
}

func writeTaskSSE(t *testing.T, writer http.ResponseWriter, flusher http.Flusher, payload map[string]any) {
	t.Helper()
	raw, err := json.Marshal(payload)
	if err != nil {
		t.Fatalf("SSE 载荷编码失败: %v", err)
	}
	fmt.Fprintf(writer, "data: %s\n\n", raw)
	flusher.Flush()
}

// buildTaskSessiondBinary 现场编真 `infra/sessiond`（不碰 dist/）。
func buildTaskSessiondBinary(t *testing.T) string {
	t.Helper()
	goBin, err := exec.LookPath("go")
	if err != nil {
		t.Skipf("找不到 go 命令（%v）：真进程用例跳过而不是假装通过", err)
	}
	dir := t.TempDir()
	out := filepath.Join(dir, "seelex-sessiond"+startup.ExeSuffix())
	build := exec.Command(goBin, "build", "-o", out, "./infra/sessiond")
	build.Dir = versionSurfaceRepoRoot(t)
	build.Env = os.Environ()
	if output, err := build.CombinedOutput(); err != nil {
		t.Fatalf("编 infra/sessiond 失败: %v\n%s", err, output)
	}
	return dir
}

// writeTaskAccounts 把 accounts.yaml 落到二进制旁边（`AccountsPath` 的第一顺位）。
func writeTaskAccounts(t *testing.T, binDir, baseURL string) {
	t.Helper()
	dir := filepath.Join(binDir, "config")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatalf("建 config 目录: %v", err)
	}
	entry := func(name string) string {
		return fmt.Sprintf("  %s:\n    - model: test-model\n      base_url: %s\n      api_key: test-key\n", name, baseURL)
	}
	body := "defaults:\n  provider: openai\n  max_tokens: 1024\nroles:\n" +
		entry("agent") + entry("subagent") + entry("teammate") + entry("goalplan")
	if err := os.WriteFile(filepath.Join(dir, "accounts.yaml"), []byte(body), 0o600); err != nil {
		t.Fatalf("写 accounts.yaml: %v", err)
	}
}
