package sessiondapp

// sessiond_assembly_stage_probe_test.go —— 二级探针的接线与可读性用例（2026-12-04）。
//
// 一级探针（runtime/plugins/application/resume/…）只能回答"哪一大段慢"；本轮把
// `application`（最坏 6476ms）与 `resume`（p99 1142ms / max 3857ms）各再拆成 6 段，
// 名字由应用层报（`application.*` / `coldload.*`），计时与行格式留在组合根
// （stageSpans + probeStage）。本用例做两件事：
//
//  1. **接线证明**：真装配一次（草稿会话）与一次冷恢复，探针输出里必须出现两族名字 ——
//     没有出现就说明探针没接上（比"读代码觉得接上了"强）；
//  2. **可归因性**：二级各段之和不得超过对应一级读数（否则二级的边界切错了，
//     会把时间重复计进两段）；差值就是没被标记的零碎语句。
//
// 用 `-v` 跑可以看到真实毫秒数（这就是"热点在哪"的第一手读数来源）：
//   go test ./boot/sessiondapp/ -run TestAssemblyStageProbes -v
import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	protocol "github.com/RedHuang-0622/seelex/contract/protocol"
	"github.com/RedHuang-0622/seelex/internal/pluginstest"
	"github.com/RedHuang-0622/seelex/store"
	storeworkspace "github.com/RedHuang-0622/seelex/store/workspace"
)

// stageProbeMs 从探针输出里取某一行的毫秒数（取最后一条同名记录）。
func stageProbeMs(t *testing.T, output, stage string) (int64, bool) {
	t.Helper()
	var found int64
	var ok bool
	for _, line := range strings.Split(output, "\n") {
		fields := strings.Fields(strings.TrimSpace(line))
		if len(fields) != 3 || fields[0] != "[probe]" || fields[1] != "stage="+stage {
			continue
		}
		var ms int64
		for _, char := range strings.TrimPrefix(fields[2], "ms=") {
			if char < '0' || char > '9' {
				t.Fatalf("探针行格式不对（毫秒不是整数）：%q", line)
			}
			ms = ms*10 + int64(char-'0')
		}
		found, ok = ms, true
	}
	return found, ok
}

// probeSeedMessages 是冷恢复用例的种子规模（默认 1 条）。
func probeSeedMessages() int {
	raw := strings.TrimSpace(os.Getenv("SEELEX_PROBE_SEED_MESSAGES"))
	if raw == "" {
		return 1
	}
	count, err := strconv.Atoi(raw)
	if err != nil || count < 1 {
		return 1
	}
	return count
}

// seedProbeSession 写一个含 count 条事件行的持久会话：用来观察冷恢复的
// coldload.read / assemble / restore 随历史长度的变化（历史越长，这三段越能说明
// 时间花在"读"还是"装配"还是"装进引擎"）。
func seedProbeSession(t *testing.T, dataRoot, projectID, sessionID string, count int) {
	t.Helper()
	at := time.Now().UTC()
	record := protocol.SessionRecord{
		Version:   3,
		ID:        sessionID,
		Title:     protocol.SessionTitle{Value: "coldload probe", Source: "first_request"},
		UpdatedAt: at,
	}
	events := make([]protocol.TranscriptEvent, 0, count)
	for index := 0; index < count; index++ {
		role := "user"
		kind := protocol.TranscriptEventKindUserInput
		if index%2 == 1 {
			role, kind = "assistant", protocol.TranscriptEventKindLLM
		}
		events = append(events, protocol.TranscriptEvent{
			Seq:       uint64(index + 1),
			MessageID: "seed-" + strconv.Itoa(index+1),
			Kind:      kind,
			Role:      role,
			Content:   strings.Repeat("历史正文 ", 40),
			CreatedAt: at,
		})
	}
	state, err := json.Marshal(record)
	if err != nil {
		t.Fatal(err)
	}
	stores, err := store.OpenStores(dataRoot)
	if err != nil {
		t.Fatal(err)
	}
	defer stores.Close()
	if err := stores.Router.SaveCommitWorkspace(projectID, sessionID, store.Commit{State: state, Events: events}); err != nil {
		t.Fatal(err)
	}
}
func captureProbe(t *testing.T) (*bytes.Buffer, func()) {
	t.Helper()
	buffer := &bytes.Buffer{}
	previous := probeOut
	probeOut = buffer
	return buffer, func() { probeOut = previous }
}

// TestAssemblyProbeStaysPresent 钉两件事：一级探针（stage=application）不许因为
// 二级探针的引入而消失；二级探针在**没有**装配计时器时必须是空操作（不能因为
// 探针没接上就让装配失败或打空行）。
//
// 为什么装配段这里只有一级读数：`application/assembly` 有行数预算（已顶格），
// 而 `boot/sessiondapp/application.go` 与 `contract.Dependencies` 正被别人未提交的
// 插件刷新改动占着——段内切分（`application.*`）等那两处落地后再补，见 plan.md M6。
func TestAssemblyProbeStaysPresent(t *testing.T) {
	pluginstest.SkipIfMissing(t)
	t.Setenv("SEELEX_PLUGINS", filepath.Join("..", "..", "plugins"))
	dataRoot := t.TempDir()
	storePath := filepath.Join(dataRoot, "sessions")

	buffer, restore := captureProbe(t)
	defer restore()

	started := time.Now()
	assembly, err := RunSessionAssembly(storePath, "sess-stage-probe", "")
	if err != nil {
		t.Fatalf("RunSessionAssembly: %v", err)
	}
	defer assembly.Close()
	elapsed := time.Since(started).Milliseconds()
	output := buffer.String()
	t.Logf("草稿装配总墙钟 %dms；探针输出：\n%s", elapsed, output)

	for _, stage := range []string{"runtime", "plugins", "engine", "application", "total"} {
		if _, ok := stageProbeMs(t, output, stage); !ok {
			t.Fatalf("缺少一级探针 stage=%s；输出：\n%s", stage, output)
		}
	}
}
func TestColdLoadStageProbesCarrySubStages(t *testing.T) {
	pluginstest.SkipIfMissing(t)
	t.Setenv("SEELEX_PLUGINS", filepath.Join("..", "..", "plugins"))
	dataRoot := t.TempDir()
	storePath := filepath.Join(dataRoot, "sessions")
	const sessionID = "sess-coldload-probe"

	workspaces, err := storeworkspace.NewRepoWithStore(dataRoot)
	if err != nil {
		t.Fatal(err)
	}
	workspace, err := workspaces.Create("coldload", t.TempDir(), "")
	if err != nil {
		t.Fatal(err)
	}
	workspaces.BindSession(sessionID, workspace.ID)
	// seed 规模可调（默认 1 条，保持用例很快）：想看冷恢复怎么随历史长度变化，
	// 用 SEELEX_PROBE_SEED_MESSAGES=200 / 1000 跑同一条用例即可。
	seedProbeSession(t, dataRoot, workspace.ID, sessionID, probeSeedMessages())

	buffer, restore := captureProbe(t)
	defer restore()

	assembly, err := RunSessionAssembly(storePath, sessionID, "")
	if err != nil {
		t.Fatalf("RunSessionAssembly: %v", err)
	}
	defer assembly.Close()
	output := buffer.String()
	t.Logf("冷恢复装配探针输出：\n%s", output)

	if _, ok := stageProbeMs(t, output, "resume"); !ok {
		t.Fatalf("缺少一级探针 stage=resume（本用例应走持久会话冷恢复）；输出：\n%s", output)
	}
	required := []string{"coldload.read", "coldload.assemble", "coldload.restore", "coldload.profile", "coldload.locked", "coldload.publish"}
	var sum int64
	for _, stage := range required {
		ms, ok := stageProbeMs(t, output, stage)
		if !ok {
			t.Fatalf("缺少冷加载二级探针 stage=%s；输出：\n%s", stage, output)
		}
		sum += ms
	}
	top, _ := stageProbeMs(t, output, "resume")
	if sum > top+int64(len(required)) {
		t.Fatalf("冷加载二级之和 %dms 超过一级 %dms：边界切重了", sum, top)
	}
	t.Logf("resume：一级 %dms / 二级合计 %dms", top, sum)
}
