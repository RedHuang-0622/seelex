package integration

// subsession_identity_test.go — wi-m2-identity 的判据：父宿主**真的把子进程身份发出去**。
//
// 三件读数，全部走生产路径（没有一条是我自己编的载荷形状）：
//
//	判据 1 TestSpawnedIdentityComesFromStartedProcess
//	        spawner → 上报口：`spawned` 的身份段逐格非零，且 pid 有**三个独立读数**对得上
//	        （`process.PID()` / 子进程自己写下的 pid.txt / 进程表）。role/kind/work_item_id
//	        来自派工现场，parent_upid 来自父宿主；`exited` 上报的是**同一份身份**。
//	判据 2 TestHostSubsessionIdentityLandsInHubIndex
//	        宿主 → 真板子：`ReportSubsessionSpawned(identity)` 发的是
//	        `contracthub.HostSubsessionParams`，真 hub 解码后索引行
//	        `SessionEntry.Subsessions` 出现该子进程，PID/Role/Kind/ParentUPID/WorkItemID
//	        逐格非零；随后 `exited` 带同一份身份，板子按 sub_id 把那条投影移除、计数归零。
//	判据 3 同用例末段：只带 `sub_id` 的老形状（其余格零值）仍然合法（§3.2 兼容表第一行）
//	        —— 板子只记账、不报参数错。
//
// 为什么判据 2 里的宿主跑**本进程**（不再起一个 helper 进程）：这一段量的是**线上载荷 +
// 板子投影**，不是进程隔离（真进程的起进程/收尸/强杀判据在 subsession_spawn_test.go 与
// test/ 里）。子进程本身是真的（现场编的 helper），所以 pid 是那个真进程的号。

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	apphub "github.com/RedHuang-0622/seelex/application/hub"
	"github.com/RedHuang-0622/seelex/backend/workunit"
	hubapp "github.com/RedHuang-0622/seelex/boot"
	. "github.com/RedHuang-0622/seelex/boot/sessiondapp"
	"github.com/RedHuang-0622/seelex/contract/dto"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
)

// identitySpawnRequest 是一次判据用的派工请求：四格身份各有来源（role 走 RoleName，
// kind 走 workunit.Kind，work_item_id 走 WorkItemID，sub_id 走 SubSessionID）。
func identitySpawnRequest(parentSessionID, subID, roleName, workItemID string) workunit.SubsessionSpawnRequest {
	return workunit.SubsessionSpawnRequest{
		ParentSessionID: parentSessionID,
		SubSessionID:    subID,
		Kind:            workunit.KindTeammate,
		RoleName:        roleName,
		WorkItemID:      workItemID,
		Member: dto.TeamMember{
			RoleName: roleName, ToolsPolicy: ToolsPolicyReadOnly,
			SystemPrompt: "你是 " + roleName, Plugins: []string{"backend"},
		},
	}
}

// childSelfPID 读子进程自己写下的 pid.txt（helper 的 `os.Getpid()`）：
// 它是"这个 pid 真属于那个孩子"的独立读数，不是父侧自说自话。
func childSelfPID(t *testing.T, outDir string) int {
	t.Helper()
	raw := strings.TrimSpace(string(readHelperFile(t, outDir, "pid.txt")))
	pid, err := strconv.Atoi(raw)
	if err != nil || pid <= 0 {
		t.Fatalf("子进程自己写的 pid.txt 读不出来（原文 %q）: %v", raw, err)
	}
	return pid
}

// TestSpawnedIdentityComesFromStartedProcess —— 判据 1：身份每格都有真来源。
func TestSpawnedIdentityComesFromStartedProcess(t *testing.T) {
	helper := buildSubsessionHelper(t)
	outDir := t.TempDir()
	reports := &recordingSubsessionReports{}
	spawner := newTestSpawner(t, SubsessionSpawnerOptions{
		Binary: helper, StorePath: filepath.Join(t.TempDir(), "sessions"), StateDir: t.TempDir(),
		Env: append(os.Environ(), "SEELEX_TEST_SUBSESSION_OUT="+outDir),
	})
	parent := contracthub.UPID{
		SessionID: "sess-identity", Epoch: 4, PID: os.Getpid(), StartedAt: time.Now().UTC(),
	}.Normalize()
	spawner.AttachSubsessionReports(parent, reports)

	const (
		subID    = "impl-wi-m2-identity"
		roleName = "impl"
		itemID   = "wi-m2-identity"
	)
	process, err := spawner.Spawn(context.Background(),
		identitySpawnRequest(parent.SessionID, subID, roleName, itemID))
	if err != nil {
		t.Fatalf("Spawn: %v", err)
	}
	defer spawner.KillAll("用例收尾")

	// —— spawned 上报的身份段 ——
	spawned := reports.identityOf(t, "spawned", subID)
	selfPID := childSelfPID(t, outDir)
	if process.PID() != spawned.PID || selfPID != spawned.PID {
		t.Fatalf("pid 三个读数不一致：process.PID()=%d spawned.PID=%d 子进程自报=%d（"+
			"身份里的 pid 必须就是 cmd.Start() 拿到的那个进程）",
			process.PID(), spawned.PID, selfPID)
	}
	if alive, rows := processTableHasPID(t, spawned.PID); !alive {
		t.Fatalf("身份里的 pid=%d 在进程表里查不到：\n%s", spawned.PID, rows)
	}
	problems := identityProblems(spawned, identityWant{
		subID: subID, pid: selfPID, epoch: parent.Epoch,
		role: roleName, kind: contracthub.SubsessionKindTeammate,
		parentUPID: parent.Key(), workItemID: itemID,
	})
	if len(problems) > 0 {
		t.Fatalf("spawned 身份段逐格不对：\n- %s", strings.Join(problems, "\n- "))
	}
	t.Logf("spawned 身份段原文：%+v", spawned)

	// —— exited 上报的身份段：同一份 ——
	_ = process.Kill("用例收尾")
	exit := process.Wait()
	exited := reports.identityOf(t, "exited", subID)
	if exited != spawned {
		t.Fatalf("exited 的身份段必须与 spawned 逐格相同：\nspawned=%+v\nexited=%+v", spawned, exited)
	}
	t.Logf("exited 身份段原文：%+v（终态 pid=%d exit=%d）", exited, exit.PID, exit.ExitCode)
}

// identityWant 是身份段逐格期望值（判据表：一格一条）。
type identityWant struct {
	subID      string
	pid        int
	epoch      uint64
	role       string
	kind       string
	parentUPID string
	workItemID string
}

// identityProblems 逐格比对身份段并返回差异清单（空 = 逐格都对）。
//
// 单独成一个函数是为了**两条判据共用同一把尺**（spawner 侧与板子投影侧），
// 免得一边松一边紧。
func identityProblems(got contracthub.SubsessionIdentity, want identityWant) []string {
	var problems []string
	check := func(field string, gotValue, wantValue any) {
		if gotValue != wantValue {
			problems = append(problems, field+" got="+anyText(gotValue)+" want="+anyText(wantValue))
		}
		if anyText(gotValue) == "" || anyText(gotValue) == "0" {
			problems = append(problems, field+" 是零值（身份逐格必须有真来源）")
		}
	}
	check("sub_id", got.SubID, want.subID)
	check("pid", got.PID, want.pid)
	check("epoch", got.Epoch, want.epoch)
	check("role", got.Role, want.role)
	check("kind", got.Kind, want.kind)
	check("parent_upid", got.ParentUPID, want.parentUPID)
	check("work_item_id", got.WorkItemID, want.workItemID)
	return problems
}

// anyText 把身份段的某一格折成可贴进失败信息的文本（不引 fmt 的 %v 语义差异）。
func anyText(value any) string {
	switch typed := value.(type) {
	case string:
		return typed
	case int:
		return strconv.Itoa(typed)
	case uint64:
		return strconv.FormatUint(typed, 10)
	default:
		return ""
	}
}

// ---------------------------------------------------------------------------
// 判据 2/3：宿主真的把身份发到板子上（真 hub + 真子进程）
// ---------------------------------------------------------------------------

// identityRig 是一套"真板子 + 本进程宿主"的装置（判据 2/3 用）。
type identityRig struct {
	t        *testing.T
	app      *hubapp.HubApp
	client   *lruClient
	stateDir string
	pipePath string
	store    string
	served   chan error
}

// identityNoLaunch 保证"本用例不唤醒会话"：判据 2 直接 RunHost 注册，
// 走 session.resume 会把一个 helper 进程拉起来，那不是这里要量的东西。
type identityNoLaunch struct{ t *testing.T }

func (l identityNoLaunch) Launch(context.Context, apphub.LaunchRequest) error {
	l.t.Fatalf("本用例不唤醒会话（不经 session.resume），拉起宿主是装配面越界")
	return nil
}

func newIdentityRig(t *testing.T) *identityRig {
	t.Helper()
	root := t.TempDir()
	stateDir := filepath.Join(root, "state")
	dataRoot := filepath.Join(root, "data")
	if err := os.MkdirAll(dataRoot, 0o755); err != nil {
		t.Fatalf("建数据根: %v", err)
	}
	logFile, err := os.Create(filepath.Join(t.TempDir(), "hub.log"))
	if err != nil {
		t.Fatalf("建 hub 日志: %v", err)
	}
	pipePath := testPipePath(t)
	storePath := filepath.Join(dataRoot, "sessions")
	app, err := hubapp.RunHub(hubapp.HubOptions{
		Version: "identity-test", Out: logFile, StateDir: stateDir, PipePath: pipePath,
		StorePath: storePath,
		Limits:    apphub.LRULimits{MaxLiveHosts: 4, MaxIdleMinutes: 15},
		Launcher:  identityNoLaunch{t: t},
		BootID:    "boot-identity-test",
	})
	if err != nil {
		_ = logFile.Close()
		t.Fatalf("RunHub: %v", err)
	}
	rig := &identityRig{
		t: t, app: app, stateDir: stateDir, pipePath: pipePath, store: storePath,
		served: make(chan error, 1),
	}
	go func() { rig.served <- app.Serve() }()
	t.Cleanup(func() {
		if err := app.Shutdown(); err != nil {
			t.Errorf("Shutdown: %v", err)
		}
		if err := <-rig.served; err != nil {
			t.Errorf("Serve: %v", err)
		}
		_ = logFile.Close()
	})
	rig.client = newLruClient(t, app, stateDir)
	return rig
}

// createSession 用驱动口在索引里先落一行（`upsertSubsession` 需要那一行存在）。
func (r *identityRig) createSession(sessionID string) {
	r.t.Helper()
	var created struct {
		Created bool `json:"created"`
	}
	r.client.ok(contracthub.MethodSessionCreate, map[string]any{
		"session_id": sessionID, "title": sessionID,
	}, &created)
	if !created.Created {
		r.t.Fatalf("session.create 没创建 %q", sessionID)
	}
}

// subsessionsOf 读索引行里的子进程投影（读面 = 驱动能看到的 session.list）。
func (r *identityRig) subsessionsOf(sessionID string) (contracthub.SessionEntry, []contracthub.SubsessionSummary) {
	r.t.Helper()
	entry := entryOf(r.t, r.client.boardState(), sessionID)
	return entry, entry.Subsessions
}

// identityNoopTurn 是宿主必需的回合执行器（本例不起回合）。
type identityNoopTurn struct{}

func (identityNoopTurn) RunTurn(context.Context, string, string, string, func(contracthub.HostEvent)) error {
	return nil
}

// TestHostSubsessionIdentityLandsInHubIndex —— 判据 2/3（本项的主判据）。
func TestHostSubsessionIdentityLandsInHubIndex(t *testing.T) {
	helper := buildSubsessionHelper(t)
	rig := newIdentityRig(t)
	const sessionID = "s-identity"
	rig.createSession(sessionID)

	var hostLog syncBuffer
	host, err := RunHost(HostOptions{
		PipePath: rig.pipePath, StateDir: rig.stateDir, SessionID: sessionID,
		Turn: identityNoopTurn{}, Out: &hostLog, ErrOut: &hostLog,
	})
	if err != nil {
		t.Fatalf("RunHost（本进程宿主）: %v\n%s", err, hostLog.String())
	}
	t.Cleanup(func() {
		if err := host.Shutdown("用例收尾"); err != nil {
			t.Errorf("host.Shutdown: %v", err)
		}
		if t.Failed() {
			t.Logf("---- 宿主回显 ----\n%s", hostLog.String())
		}
	})

	// 生产装配：`attachSubsessions` 把父身份（register 之后的完整 UPID）与上报口一起接上
	// ——上报口就是这台宿主自己，所以 `spawned` 走的是**生产的 encode + 真板子的 decode**。
	outDir := t.TempDir()
	var spawnLog syncBuffer
	spawner := newTestSpawner(t, SubsessionSpawnerOptions{
		Binary: helper, StorePath: rig.store, StateDir: rig.stateDir,
		Env: append(os.Environ(), "SEELEX_TEST_SUBSESSION_OUT="+outDir),
		Out: &spawnLog, ErrOut: &spawnLog,
	})
	host.AttachSubsessions(spawner)

	const (
		subID = "impl-wi-m2-identity"
		role  = "impl"
		item  = "wi-m2-identity"
	)
	process, err := spawner.Spawn(context.Background(),
		identitySpawnRequest(sessionID, subID, role, item))
	if err != nil {
		t.Fatalf("Spawn: %v\n%s", err, spawnLog.String())
	}

	// `spawned` 是同步回执（宿主 call 等到板子答复），所以这里不需要轮询猜测时序。
	entry, subsessions := rig.subsessionsOf(sessionID)
	if len(subsessions) != 1 {
		t.Fatalf("spawned 之后索引行应有 1 条子进程投影，实际 %d 条（count=%d）：%+v\n%s",
			len(subsessions), entry.SubsessionCount, subsessions, hostLog.String())
	}
	got := subsessions[0].SubsessionIdentity
	selfPID := childSelfPID(t, outDir)
	wantUPID := host.Upid()
	problems := identityProblems(got, identityWant{
		subID: subID, pid: selfPID, epoch: wantUPID.Epoch,
		role: role, kind: contracthub.SubsessionKindTeammate,
		parentUPID: wantUPID.Key(), workItemID: item,
	})
	if got.PID != process.PID() {
		problems = append(problems,
			"板子上记的 pid="+strconv.Itoa(got.PID)+" 与父侧 cmd.Start 的 pid="+
				strconv.Itoa(process.PID())+" 不同")
	}
	if len(problems) > 0 {
		t.Fatalf("索引投影里的身份段逐格不对：\n- %s\n原文：%+v", strings.Join(problems, "\n- "), got)
	}
	if entry.SubsessionCount != 1 {
		t.Fatalf("子会话计数=%d want 1（身份字段不参与计数，±delta 才是唯一来源）", entry.SubsessionCount)
	}
	t.Logf("判据 2 实测：会话 %s 的索引行 subsessions[0] = %+v（count=%d）",
		sessionID, got, entry.SubsessionCount)

	// —— exited 带同一份身份：板子按 sub_id 移除那条投影，计数归零 ——
	_ = process.Kill("用例收尾")
	exit := process.Wait()
	afterEntry, afterSubs := rig.subsessionsOf(sessionID)
	if len(afterSubs) != 0 || afterEntry.SubsessionCount != 0 {
		t.Fatalf("exited（pid=%d exit=%d）之后投影应被移除且计数归零，实际 %d 条 / count=%d：%+v",
			exit.PID, exit.ExitCode, len(afterSubs), afterEntry.SubsessionCount, afterSubs)
	}
	t.Logf("判据 2 收尾：exited 之后 subsessions=%d count=%d（pid=%d exit=%d）",
		len(afterSubs), afterEntry.SubsessionCount, exit.PID, exit.ExitCode)

	// —— 判据 3：只带 sub_id 的老形状仍然合法（§3.2 兼容表第一行） ——
	if err := (contracthub.SubsessionIdentity{}).Validate(); err != nil {
		t.Fatalf("零值身份必须合法（老宿主不带身份）：%v", err)
	}
	if err := host.ReportSubsessionSpawned(contracthub.SubsessionIdentity{SubID: "sub-legacy"}); err != nil {
		t.Fatalf("只带 sub_id 的老形状被拒了（向后兼容破了）：%v", err)
	}
	legacyEntry, legacySubs := rig.subsessionsOf(sessionID)
	if len(legacySubs) != 1 || legacySubs[0].SubID != "sub-legacy" {
		t.Fatalf("老形状应照旧记账 + 登记一条只有 sub_id 的投影，实际 %+v", legacySubs)
	}
	if legacySubs[0].PID != 0 || legacySubs[0].Role != "" || legacySubs[0].Kind != "" {
		t.Fatalf("老形状不该凭空出现身份（投影只写收到的）：%+v", legacySubs[0].SubsessionIdentity)
	}
	if err := host.ReportSubsessionExited(contracthub.SubsessionIdentity{SubID: "sub-legacy"}); err != nil {
		t.Fatalf("老形状的 exited 被拒了：%v", err)
	}
	finalEntry, finalSubs := rig.subsessionsOf(sessionID)
	if len(finalSubs) != 0 || finalEntry.SubsessionCount != 0 {
		t.Fatalf("老形状 exited 之后应收敛到 0，实际 %+v / count=%d", finalSubs, finalEntry.SubsessionCount)
	}
	t.Logf("判据 3：零值身份 Validate 通过；只带 sub_id 的 spawned/exited 全程未报错（count %d→0）",
		legacyEntry.SubsessionCount)
}
