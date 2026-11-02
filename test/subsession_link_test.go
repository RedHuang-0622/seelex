package test

// subsession_link_test.go 处理判据 1/2（独立 PID / 不残留孤儿）的**可达性**问题：
// 这件事只能由生产入口证明，而"生产入口"到底能不能从 test 包驱动，必须先量出来。
//
// 生产入口是谁（已核实，不改生产代码）：
//
//	boot/subsession_spawn.go:114  NewSubsessionSpawner(SubsessionSpawnerOptions) —— 导出
//	boot/subsession_spawn.go:214  (*SubsessionSpawner).SpawnCommand(...)        —— 导出
//	boot/sessiond_host.go:358     case MethodHostSubsessionSpawnCmd → spawnSubsession
//	                                                                 → 就是调上面那个
//	boot/subsession_spawn.go:373  KillAll / :388 Shutdown                        —— 导出（收尸）
//
// 但 SpawnCommand 的前置条件是**父身份已接上**（同文件 :228）：
//
//	if parent.IsZero() { return result, errors.New("…必须先接上父身份与上报口（attach）") }
//
// 而注入父身份的唯一路径是 `attach`（:162，**未导出**），它只被
// `(*SessiondHost).attachSubsessions`（sessiond_host.go:510，也未导出）在
// `RunSessiond` 内部调用（sessiond.go:214 + :517）——也就是说父身份只能由
// **生产装配流程自己**注入，test 包拿不到这个缝。
//
// 本文件因此做两件事，都不放宽断言：
//  1. 把"缺的是哪一条缝"量成一个可复现的事实（不是一句猜测）：装配面可达、
//     参数合法、但 SpawnCommand 拒绝，且进程表里**没有**任何子进程被起；
//  2. 装一个**自翻红**的闸：一旦 boot 导出父身份注入面，本用例立刻失败并指名
//     "请把判据 1/2 补成实测"——缺口不会被悄悄 forgot。
//
// 默认跳过（要构建真二进制）：SEELEX_PROCESS_TEST=1 go test ./test/ -run TestSubsessionSpawnCommand -v

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/RedHuang-0622/seelex/boot"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
	"github.com/RedHuang-0622/seelex/internal/testutil"
)

// knownSpawnerExports 是**今天**已经导出的 SubsessionSpawner 方法面（全是"驱动/收尸"，
// 没有一条能注入父身份）。出现集合外的新导出方法 = 缝可能开了。
var knownSpawnerExports = []string{"Spawn", "SpawnCommand", "Live", "KillAll", "Shutdown"}

// findParentIdentitySeam 在 boot 的生产源码里找父身份注入面（返回 `rel:行` 原文）。
//
// 只看两处，避免误报（`SessiondOptions.ParentUPID` 是**子进程**的参数，与父身份注入无关）：
//   - `type SubsessionSpawnerOptions struct { … }` 的字段名（出现 Parent/Reports = 可注入）；
//   - `func (… *SubsessionSpawner) Xxx(` 里集合外的新导出方法（= 新缝）。
func findParentIdentitySeam(t *testing.T, root string) []string {
	t.Helper()
	var found []string
	base := filepath.Join(root, "boot")
	entries, err := os.ReadDir(base)
	if err != nil {
		t.Fatalf("读 boot 目录失败: %v", err)
	}
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		data, readErr := os.ReadFile(filepath.Join(base, name))
		if readErr != nil {
			continue
		}
		lines := strings.Split(string(data), "\n")
		inOptions := false
		for index, line := range lines {
			trimmed := strings.TrimSpace(line)
			switch {
			case strings.HasPrefix(trimmed, "type SubsessionSpawnerOptions struct {"):
				inOptions = true
			case inOptions && trimmed == "}":
				inOptions = false
			case inOptions && (strings.HasPrefix(trimmed, "Parent") || strings.HasPrefix(trimmed, "Reports")):
				found = append(found, "boot/"+name+":"+itoa(index+1)+": "+trimmed)
			}
			if method, ok := spawnerMethodName(trimmed); ok && !containsString(knownSpawnerExports, method) {
				found = append(found, "boot/"+name+":"+itoa(index+1)+": "+trimmed)
			}
		}
	}
	return found
}

// spawnerMethodName 取 `func (… *SubsessionSpawner) Xxx(` 里的 Xxx（只认导出方法）。
func spawnerMethodName(line string) (string, bool) {
	const prefix = "func ("
	if !strings.HasPrefix(line, prefix) || !strings.Contains(line, "*SubsessionSpawner) ") {
		return "", false
	}
	rest := line[strings.Index(line, "*SubsessionSpawner) ")+len("*SubsessionSpawner) "):]
	end := strings.IndexAny(rest, "(")
	if end <= 0 {
		return "", false
	}
	name := rest[:end]
	if name[0] < 'A' || name[0] > 'Z' {
		return "", false
	}
	return name, true
}

// itoa 只为拼 `rel:行` 用（strconv 在这里多一个 import 不划算）。
func itoa(value int) string {
	if value == 0 {
		return "0"
	}
	var digits []byte
	for value > 0 {
		digits = append([]byte{byte('0' + value%10)}, digits...)
		value /= 10
	}
	return string(digits)
}

// validSpawnParams 是板子下发 `host.subsession.spawn` 时会带的一份合法参数。
//
// 形状照 contract/hub/subsession.go:180 走：kind=teammate、role_name、
// sub_session_id=`<role>-<wi>`、spec 内联 JSON。
func validSpawnParams(t *testing.T, sessionID, roleName, workItemID string) contracthub.HostSubsessionSpawnParams {
	t.Helper()
	spec, err := json.Marshal(map[string]any{
		"role_name":     roleName,
		"tools_policy":  "readonly",
		"system_prompt": "你是 " + roleName,
		"execution": map[string]any{
			"session_id":      sessionID,
			"max_subsessions": 0,
		},
	})
	if err != nil {
		t.Fatalf("序列化 spec 失败: %v", err)
	}
	return contracthub.HostSubsessionSpawnParams{
		SessionID:    sessionID,
		WorkItemID:   workItemID,
		Kind:         "teammate",
		RoleName:     roleName,
		SubSessionID: roleName + "-" + workItemID,
		Spec:         spec,
	}
}

// TestSubsessionSpawnCommandReachableFromTestLayer 量"生产入口能不能从 test 包驱动"。
//
// 断言的是**可达性事实**，不是判据 1/2 的绿：本用例绿 = "缺口就是父身份注入面这一条，
// 其余（二进制探测、参数校验、开关、argv、收尸 API）都可达"。判据 1/2 变实测的那一天，
// 本用例会因为 findParentIdentitySeam 命中而翻红——那是升级信号，不是回归。
func TestSubsessionSpawnCommandReachableFromTestLayer(t *testing.T) {
	requireProcessGate(t)
	requireWindowsProcessTable(t)

	root := testutil.RepoRoot()

	// 1. 缺缝闸（自翻红）：boot 一旦导出父身份注入面，本用例就必须被改写。
	if seams := findParentIdentitySeam(t, root); len(seams) > 0 {
		t.Fatalf("boot 已出现父身份注入面的候选导出（%v）：请把判据 1/2（独立 PID/不残留孤儿）"+
			"从「不可达」改成经生产入口的实测，而不是继续断言缺缝", seams)
	}

	// 2. 装配面可达：真 seelex-sessiond 二进制 + 真 store/state-dir，NewSubsessionSpawner 成立。
	workDir := t.TempDir()
	sessiondBin := buildInfraBinary(t, workDir, "seelex-sessiond", "./infra/sessiond")
	dataRoot := filepath.Join(workDir, "data")
	storePath := filepath.Join(dataRoot, "sessions")
	stateDir := filepath.Join(dataRoot, "state")
	for _, dir := range []string{storePath, stateDir} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatalf("建数据根失败: %v", err)
		}
	}
	spawner, err := boot.NewSubsessionSpawner(boot.SubsessionSpawnerOptions{
		Binary:    sessiondBin,
		StorePath: storePath,
		StateDir:  stateDir,
		PipePath:  `\\.\pipe\seelex-m1-link-absent`, // 没起 hub：本用例不看注册，只看入口可达性
		Out:       io.Discard,
		ErrOut:    io.Discard,
	})
	if err != nil {
		t.Fatalf("NewSubsessionSpawner 装配失败（导出的装配面应当可达）: %v", err)
	}
	t.Logf("装配面实测：NewSubsessionSpawner 成立（binary=%s store=%s state=%s）",
		sessiondBin, storePath, stateDir)

	// 3. 参数合法：拒绝必须来自"缺父身份"，不能来自参数校验（那会把结论读歪）。
	params := validSpawnParams(t, "sess-link", "impl", "wi-m1-link")
	if err := params.Validate(); err != nil {
		t.Fatalf("本用例给的参数不合法（先修参数，别把校验失败当成缺缝）: %v", err)
	}

	// 4. 实测调用：生产入口对"父身份未接"是 fail-closed 的，且**一个进程都不起**。
	childrenBefore := subsessionChildren(t, os.Getpid())
	result, spawnErr := spawner.SpawnCommand(context.Background(), params)
	if spawnErr == nil {
		t.Fatalf("SpawnCommand 在父身份未接的情况下成功了（回执 pid=%d）：入口语义变了，请复核", result.PID)
	}
	if !strings.Contains(spawnErr.Error(), "父身份") {
		t.Fatalf("SpawnCommand 拒绝的理由不是「缺父身份」，本用例的结论不成立: %v", spawnErr)
	}
	t.Logf("入口实测：SpawnCommand(sub=%s kind=%s) 被拒 → %q", params.SubSessionID, params.Kind, spawnErr.Error())

	if result.PID != 0 {
		t.Fatalf("被拒却回了 pid=%d（回执不该有半个进程）", result.PID)
	}
	if live := spawner.Live(); live != 0 {
		t.Fatalf("被拒却登记了 %d 个子进程句柄", live)
	}
	childrenAfter := subsessionChildren(t, os.Getpid())
	if len(childrenAfter) != len(childrenBefore) {
		t.Fatalf("被拒却真的起了子进程：调用前 %d，调用后 %d（%+v）",
			len(childrenBefore), len(childrenAfter), childrenAfter)
	}
	t.Logf("进程表实测：本测试进程 pid=%d 的 subsession 子进程 调用前=%d 调用后=%d；Live()=%d",
		os.Getpid(), len(childrenBefore), len(childrenAfter), spawner.Live())

	// 5. 收尸 API 可达（导出且幂等）：没有活进程时 Shutdown/KillAll 都不得炸。
	//    这两条是判据 2 的收尸入口，本层能确认"入口存在且行为是 no-op"。
	if err := spawner.Shutdown("m1-link: 没有活子进程", 2*time.Second); err != nil {
		t.Fatalf("Shutdown 在零活进程时应当 no-op，却报错: %v", err)
	}
	spawner.KillAll("m1-link: 没有活子进程")
	t.Logf("收尸入口实测：Shutdown(2s)/KillAll 在零活进程时 no-op，Live()=%d", spawner.Live())

	// 6. 结论（本轮唯一的诚实结论）：判据 1/2 仍**不可达**，缺口是唯一的一条缝。
	t.Logf("判据 1/2 结论：不可达。缺口 = boot/subsession_spawn.go:162 的 attach 未导出、" +
		"SubsessionSpawnerOptions 无父身份字段；SpawnCommand(:228) 因此只能由 RunSessiond " +
		"(sessiond.go:214 → sessiond_host.go:517) 内部驱动，而 hub 侧 host.subsession.spawn " +
		"无发送方。需要 boot 开一个父身份注入面（导出 Attach(parent, reports) 或选项加 Parent/Reports 字段），" +
		"之后本用例按注释翻成真起进程 + 注册 + 收尸 + 5s 复查三条断言（params 已在 validSpawnParams 就位）")
}

// ---------------------------------------------------------------------------
// 判据 2 的**父退出形态**：没有 Shutdown/KillAll 的那个最坏路径
// ---------------------------------------------------------------------------

// TestSubsessionChildSurvivesHardKilledParent 量"父进程被强杀之后，子进程还活着吗"。
//
// 为什么要单独量这一条：生产代码的收尸**全部是显式调用**——
//   - 优雅路径 boot/sessiond_host.go:657 drainLocked → reapSubsessions → Shutdown(:388)；
//   - 最后手段 boot/sessiond_host.go:720 Kill → KillAll(:373)。
//
// 两条都要求"父还有机会跑代码"。父被强杀（taskkill /F、崩溃、断电）时没有收尸人，
// 子进程不会自己变成孤儿检测器（Windows 上要 Job Object 或子侧父存活监控才有这一层）。
//
// 本用例的读数是**进程表事实**，不是推断：父真 exe、子真 exe（生产 argv 形状）、
// 真 hub、真注册；父被杀之后隔 5 秒再读一次子进程。
//
// 想翻红的条件写在 wantOrphan 上：等 host 侧补上"父死子随"（Job Object / 子侧监控）那一天，
// 把 wantOrphan 改成 false——本用例就是那个判据的锚点。
func TestSubsessionChildSurvivesHardKilledParent(t *testing.T) {
	requireProcessGate(t)
	requireWindowsProcessTable(t)
	hubBin, sessiondBin := buildProcessBinaries(t)
	rig := newProcessRig(t, hubBin)

	parent := startHostProcess(t, rig, sessiondBin, "sess-orphan-parent", nil, nil)
	parentPID := parent.cmd.Process.Pid

	// 子进程用**生产 argv 形状**起来（与 boot/subsession_spawn.go:282 argv() 同形）：
	// 本用例不负责证明"谁 exec 它"（那是上面那条用例的结论），只负责量收尸形态。
	const childSessionID = "impl-wi-m1-link"
	parentUPID := fmt.Sprintf("sess-orphan-parent|e1|p%d|%s",
		parentPID, time.Now().UTC().Format("2006-01-02T15:04:05Z"))
	specPath := writeSubsessionSpec(t, filepath.Join(rig.dataRoot, "spec"), childSessionID, parentUPID, "impl")
	child := startHostProcess(t, rig, sessiondBin, childSessionID, []string{
		"--role=subsession",
		"--kind=teammate",
		"--parent-upid=" + parentUPID,
		"--spec=" + specPath,
	}, nil)
	childPID := child.cmd.Process.Pid

	// 前置事实：子进程此刻活着且命令行对得上（否则"之后消失"的读数没有意义）。
	row, alive := readProcessRow(t, childPID)
	if !alive {
		t.Fatalf("子进程 pid=%d 注册后就没了，本用例的前置不成立", childPID)
	}
	if !strings.Contains(row.CommandLine, "--role=subsession") {
		t.Fatalf("子进程命令行不含 --role=subsession：%q", row.CommandLine)
	}
	t.Logf("父退出前：child pid=%d ppid=%d 命令行=%s", row.PID, row.ParentPID, row.CommandLine)

	// hub 侧确认它真的注册了（活 lease，不是"只是有个进程"）。
	entries := listSessionsViaDriver(t, rig, "orphan-check")
	childEntry, ok := entryBySessionID(entries, childSessionID)
	if !ok {
		t.Fatalf("hub 的 session.list 里没有子会话 %q（可见：%v）", childSessionID, sessionEntryIDs(entries))
	}
	t.Logf("父退出前 hub 读面：session=%s state=%s upid=%s",
		childEntry.SessionID, childEntry.State, childEntry.UPID.String())

	// 最坏形态：父被 taskkill /F（没有 drain、没有 KillAll、没有 deregister）。
	if out, err := exec.Command("taskkill", "/F", "/PID", itoa(parentPID)).CombinedOutput(); err != nil {
		t.Fatalf("强杀父进程 pid=%d 失败: %v（输出 %q）", parentPID, err, string(out))
	}
	goneDeadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(goneDeadline) {
		if _, stillAlive := readProcessRow(t, parentPID); !stillAlive {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if _, stillAlive := readProcessRow(t, parentPID); stillAlive {
		t.Fatalf("父进程 pid=%d 强杀后仍在进程表里，本用例的读数不可信", parentPID)
	}
	t.Logf("父进程 pid=%d 已从进程表消失（taskkill /F）", parentPID)

	// 5 秒复查：够长到"父留下的任何异步收尸"都该跑完。
	time.Sleep(5 * time.Second)
	rowAfter, aliveAfter := readProcessRow(t, childPID)
	entriesAfter := listSessionsViaDriver(t, rig, "orphan-check-2")
	childEntryAfter, listedAfter := entryBySessionID(entriesAfter, childSessionID)

	// wantOrphan = 今天的事实：强杀路径没有收尸人。
	// 等 host 侧补上"父死子随"（Job Object 或子侧父存活监控），把它改成 false。
	const wantOrphan = true
	if aliveAfter != wantOrphan {
		t.Fatalf("5 秒复查：child pid=%d 存活=%v（期望 %v）。存活的命令行=%q；hub 仍列出=%v state=%s",
			childPID, aliveAfter, wantOrphan, rowAfter.CommandLine, listedAfter, childEntryAfter.State)
	}
	if wantOrphan {
		t.Logf("父退出后 5s 复查：child pid=%d **仍存活** 命令行=%s；hub 仍列出=%v state=%s — "+
			"这是缺口（不是绿）：强杀路径没有收尸人，只有 drain/Shutdown 与 Kill/KillAll 两条显式路径收子。"+
			"归阶段 2（host 侧 Job Object 或子侧父存活监控）；本用例读数为证",
			childPID, rowAfter.CommandLine, listedAfter, childEntryAfter.State)
	}

	// 收尾：把这条孤儿清掉（用例不该给机器留进程）。
	_ = exec.Command("taskkill", "/F", "/PID", itoa(childPID)).Run()
	if _, stillAlive := readProcessRow(t, childPID); stillAlive {
		t.Logf("收尾警告：孤儿 child pid=%d 未能被 taskkill 清掉（请人工复核）", childPID)
	}
}
