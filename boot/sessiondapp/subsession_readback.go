package sessiondapp

// subsession_readback.go — 阶段 4 **父侧**：在 `cmd.Wait()` 之后读子进程那条记录
// （wi-m4-parent-read，承接 loop 0 被网络读超时打断的 `wi-m4-parent-read`）。
//
// 读点**定死**在一个地方（`subsession_spawn.go` 的 `subsessionProcess.Wait`）：
//
//	ReportSubsessionSpawned → cmd.Wait() → **读结果 + 四类现场判定** → ReportSubsessionExited
//
// 为什么是 `Wait()` 而不是别的触发点：
//   - **不是**"等 hub 的 `exited` 回执再读"：那条回执是父自己发的，自证循环，
//     还白白多一次网络往返的决定性延迟；
//   - **不是**轮询 store：轮询会把"记录还没收口"误判成"失败"；
//   - `Wait()` 返回是"子已死"的**唯一**事实，而记录文件是原子替换的
//     （`store/workunit/store.go:70`），进程死后再读必然是一份完整 JSON。
//
// ## 键的对齐（子侧实测发现，别自己再撞一次）
//
// 子进程写记录用的键是 `--session-id`（= `<role>-<itemID>`，见 `boot/sessiond_record.go`
// 的 `subsessionRecord.sessionID` 与 `attachSubsessionRecord`）。父侧这个值一路来自
// `params.SubSessionID` / `req.SubSessionID`（`start` → `argv` 的 `--session-id=`），
// 所以**父读的就是 `SubSessionID`**。
//
// 它**不是** `RoleSessionID`（`<main>-<team>-<role>`，`dto.TeamMember.RoleSessionID`）：
// 那是团队编制里的角色会话号，落在另一个文件名上。拿它去 `Load` 会一辈子 `ErrNotFound`
// ——用例 `TestSubsessionReadbackKeyIsChildSessionKey` 把这条钉住（同一个 sub_id 能读到、
// 换成 RoleSessionID 就读不到）。
//
// 主会话坐标同源：子进程按 `--parent-upid` 的第一段折主会话 ID（`mainSessionIDFromUPID`），
// 父侧用**同一个函数、同一个输入**（自己那把 `UPID.Key()`）折，两边因此必然指同一个目录。
//
// ## 四类现场（判据唯一：`Status` 已终态且 `EndedAt` 非零）
//
//	| 现场                         | 父怎么办                                                   |
//	|------------------------------|------------------------------------------------------------|
//	| 子还活着（`Wait()` 未返回）  | **不读**（`subsessionSceneLive`）                           |
//	| 已死 + `ErrNotFound`         | 用 `Save`（= `Store.Write`，**不是** `MarkTerminal`）补写    |
//	| 已死 + 记录非终态            | 按 `MarkTerminal` 纪律补终态（只改 Status/Error/EndedAt）    |
//	| `Load` 返 IO 错（非 NotFound）| 显式报**环境故障**，与"子没写"分开报，不许静默当成功        |
//
// 超时不另开数据面：先 Kill → `Wait()` → 落进"已死"两行之一。
//
// ## 为什么不直接调 `store/workunit.Store.MarkTerminal`
//
// 那个方法只出声在目录作用域的 `*workunit.Store` 上（`store/workunit/store.go:148`），
// 而父侧手里只有会话作用域的 `*workunit.SessionStore`（Load/Save/List/Delete）。
// `store/workunit/**` 不在本件可改面，所以这里**逐条照抄它的纪律**（与子侧
// `sessiond_record.go` 的 `markTerminal` 同一个做法）：先读回盘上那份，只覆盖终态那一组
// 事实，身份栏一个字不动；记录不存在时**不凭空造**（Missing 那一行走的是另一条明确的路：
// 补写最小终态，且由 `Save` 显式留下一条新记录，不冒充"原记录已收口"）。

import (
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/RedHuang-0622/seelex/backend/workunit"
	"github.com/RedHuang-0622/seelex/contract/dto"
	storeworkunit "github.com/RedHuang-0622/seelex/store/workunit"
)

// SubsessionRecordLedger 是父侧读结果要的那一格：会话作用域的 node 记录面。
//
// 只列这三件事（读 / 写 / 项目键）：父侧要的是"读一份、必要时补一份"，不需要列举、
// 不需要删除，也不该在这里暴露存储布局。`*storeworkunit.SessionStore` 逐方法满足它，
// 生产装配直接把 `assembly.Store.WorkUnits` 交进来（与子进程写的是**同一棵树**）。
type SubsessionRecordLedger interface {
	ProjectID() string
	Load(projectID, mainSessionID, nodeSessionID string) (storeworkunit.Record, error)
	Save(projectID, mainSessionID string, record storeworkunit.Record) error
}

// 生产装配交进来的就是这个类型（`assembly.Store.WorkUnits`）：编译期钉住"端口没漂"。
var _ SubsessionRecordLedger = (*storeworkunit.SessionStore)(nil)

// subsessionScene 是"子已死之后，盘上那份记录落在哪一类现场"。
//
// 零值是 `live`：一个**没读过的**回读（`Wait()` 还没返回、或装配没接线）在类型上就
// 不是"读到了什么"，调用方据 Scene 分派，不必去猜零值记录的含义。
type subsessionScene int

const (
	// subsessionSceneLive = 没读：子还活着（`Wait()` 未返回）。读到的 `running` 不代表失败，
	// 所以"还活着"这条现场的唯一正确处理是**不读**。
	subsessionSceneLive subsessionScene = iota
	// subsessionSceneTerminal = 已死 + 盘上已是终态（子自己收了口，父原样读）。
	subsessionSceneTerminal
	// subsessionSceneRunning = 已死 + 盘上还没收口（子写了开跑/中途就被杀）→ 父补终态。
	subsessionSceneRunning
	// subsessionSceneMissing = 已死 + 盘上根本没有这条记录（子崩在写出第一份之前）→ 父补写。
	subsessionSceneMissing
	// subsessionSceneStoreFailure = 已死 + 记录读不动/补不动（IO、解码、权限）→ **环境故障**。
	// 与"子没写"必须分开：前者是存储层坏了，后者是子没跑到。
	subsessionSceneStoreFailure
	// subsessionSceneUnwired = 父侧没接上记录存储/坐标不全（装配缺一格）。
	subsessionSceneUnwired
)

// String 是这一类现场的人话（进父侧回显；四类各自一句，不合并成一句）。
func (s subsessionScene) String() string {
	switch s {
	case subsessionSceneLive:
		return "子还活着（未读）"
	case subsessionSceneTerminal:
		return "子已收口"
	case subsessionSceneRunning:
		return "子未收口"
	case subsessionSceneMissing:
		return "子未写记录"
	case subsessionSceneStoreFailure:
		return "存储故障（环境）"
	case subsessionSceneUnwired:
		return "回读未接线"
	}
	return "未知现场"
}

// subsessionReadback 是父侧在子退出后读到的那一份结果。
//
// 它是**结论**而不是"又一个句柄"：四类现场用 Scene 分开，盘上那一份原样放在 Record 里
// （父回合要的 Status/Summary/EndedAt 就是从这儿取的，逐字来自盘上），
// Backfilled 说明"这条终态是父补的，不是子写的"。
type subsessionReadback struct {
	SubID      string
	Scene      subsessionScene
	Record     storeworkunit.Record
	Exit       workunit.SubsessionExit
	Backfilled bool
	Err        error
}

// projection 把内部回读摊成端口投影（`workunit.SubsessionReadback`）：
// 只带父回合要折的那几格，**不把整个落盘 Record 抬出 boot**。
//
// 这一层存在的唯一原因：装配层不能 import boot（boot 已 import 装配层，反向成环），
// 所以结论只能经由两边都 import 的 `backend/workunit` 端口过桥。以前这座桥是
// 反射搭的（按字段名取值，改名就运行时炸），现在是类型。
func (r subsessionReadback) projection() workunit.SubsessionReadback {
	return workunit.SubsessionReadback{
		SubID:      r.SubID,
		Scene:      r.Scene.String(),
		Status:     r.Record.Status,
		Summary:    r.Record.Summary,
		ErrorText:  r.Record.Error,
		ExitCode:   r.Exit.ExitCode,
		EndedAt:    r.Record.EndedAt,
		Backfilled: r.Backfilled,
		ReadErr:    r.Err,
	}
}

// report 把这一份现场如实写进父侧回显。
//
// 四类**各自一句**：把"子没写"和"存储坏了"合成一句，读回显的人就分不出该去查子进程
// 还是查磁盘——而那正是本件要分开的两件事。
func (r subsessionReadback) report(out, errOut io.Writer) {
	switch r.Scene {
	case subsessionSceneTerminal:
		if out != nil {
			_, _ = fmt.Fprintf(out, "父侧回读：sub=%s 子已收口 status=%s summary=%q ended_at=%s\n",
				r.SubID, r.Record.Status, workunit.ClipPreview(r.Record.Summary), formatReadbackTime(r.Record.EndedAt))
		}
	case subsessionSceneRunning, subsessionSceneMissing:
		if errOut != nil {
			_, _ = fmt.Fprintf(errOut,
				"[sessiond] 父侧回读：sub=%s %s（exit=%d）——已由父补终态 status=%s error=%q（身份栏未动）\n",
				r.SubID, r.Scene, r.Exit.ExitCode, r.Record.Status, r.Record.Error)
		}
	case subsessionSceneStoreFailure, subsessionSceneUnwired:
		if errOut != nil {
			_, _ = fmt.Fprintf(errOut, "[sessiond] 父侧回读：sub=%s %s：%v\n", r.SubID, r.Scene, r.Err)
		}
	}
}

// formatReadbackTime 让回显里的时刻可核（零值明写，不印一个 0001-01-01 让人猜）。
func formatReadbackTime(value time.Time) string {
	if value.IsZero() {
		return "零值"
	}
	return value.UTC().Format(time.RFC3339Nano)
}

// subsessionReadbackPlan 是"父侧读哪一份"的坐标系：缺一格就读不了（读之前就判掉，
// 不要拿空坐标去 Load 一个必然 ErrNotFound 的路径，那会把装配缺格伪装成"子没写"）。
type subsessionReadbackPlan struct {
	Ledger        SubsessionRecordLedger
	ProjectID     string
	MainSessionID string
}

// usable 判这次回读有没有可读的坐标。
func (plan subsessionReadbackPlan) usable() bool {
	return plan.Ledger != nil && strings.TrimSpace(plan.MainSessionID) != ""
}

// unusableReason 说清缺的是哪一格（回显要能指到装配点）。
func (plan subsessionReadbackPlan) unusableReason() error {
	switch {
	case plan.Ledger == nil:
		return errors.New("boot: 父侧没有接上会话记录存储（子已退出，但结果无处可读）")
	case strings.TrimSpace(plan.MainSessionID) == "":
		return errors.New("boot: 父侧主会话坐标折不出来（--parent-upid 不是四段，记录落在哪无从定位）")
	default:
		return errors.New("boot: 父侧回读坐标不全")
	}
}

// read 是四类现场判定的**唯一实现**：读完就给结论，不读第二次、不轮询。
//
// 前置条件是"子已死"（`cmd.Wait()` 已返回）；调用方负责时序，本函数不检查存活——
// 它拿到的 `exit` 就是那条事实。`now` 可注入（用例要钉时刻），零值 = 当前时刻。
func (plan subsessionReadbackPlan) read(subID string, exit workunit.SubsessionExit, now time.Time) subsessionReadback {
	out := subsessionReadback{SubID: strings.TrimSpace(subID), Scene: subsessionSceneLive, Exit: exit}
	if !plan.usable() {
		out.Scene = subsessionSceneUnwired
		out.Err = plan.unusableReason()
		return out
	}
	if now.IsZero() {
		now = time.Now().UTC()
	}
	record, err := plan.Ledger.Load(plan.ProjectID, plan.MainSessionID, out.SubID)
	switch {
	case err == nil && subsessionRecordTerminal(record):
		// 现场一：子自己写了终态——原样交出去，父一个字也不改。
		out.Scene = subsessionSceneTerminal
		out.Record = record
		return out
	case err == nil:
		// 现场二：子写了开跑（或中途）就被杀——父按 MarkTerminal 纪律补终态。
		out.Scene = subsessionSceneRunning
		stored, markErr := plan.markTerminal(out.SubID, subsessionBackfillError("子进程在写出收口前退出", exit), now)
		if markErr != nil {
			out.Scene = subsessionSceneStoreFailure
			out.Err = fmt.Errorf("boot: 子未收口，父补终态失败（环境故障，与「子没写」不同）: %w", markErr)
			return out
		}
		out.Record = stored
		out.Backfilled = true
		return out
	case errors.Is(err, storeworkunit.ErrNotFound):
		// 现场三：子崩在写出第一份记录之前——父**补写**一条最小终态。
		// 用 Save（= Store.Write）而不是 MarkTerminal：后者对不存在的记录按设计显式报错
		// （终态是证据，不许凭空造一条没有历史的记录"当作已收口"）。
		out.Scene = subsessionSceneMissing
		written, writeErr := plan.writeMinimalTerminal(out.SubID, subsessionBackfillError("子进程退出", exit), now)
		if writeErr != nil {
			out.Scene = subsessionSceneStoreFailure
			out.Err = fmt.Errorf("boot: 子未写记录，父补写最小终态也失败（环境故障，与「子没写」不同）: %w", writeErr)
			return out
		}
		out.Record = written
		out.Backfilled = true
		return out
	default:
		// 现场四：读不动（IO/解码/权限）——环境故障，显式报，不许当成功。
		out.Scene = subsessionSceneStoreFailure
		out.Err = fmt.Errorf("boot: 子会话记录读不动（环境故障，不是子没写）: %w", err)
		return out
	}
}

// markTerminal 是 `store/workunit.Store.MarkTerminal`（store.go:148）在本层的**同纪律**落点。
//
// 纪律逐条：先读回盘上那份（不存在时 `ErrNotFound` 原样上抛，不凭空造）→
// 只覆盖 Status / Error / EndedAt / UpdatedAt → 其余（身份栏 NodeID/SessionID/
// MainSessionID/Goal/Unit/Subsession/History/Worktree/ResultJSON/StartedAt）一律取盘上那份。
//
// 唯一一处**刻意的不同**：`Summary` 一个字都不动。父手上没有正文，拿空串盖掉子写下的
// 中途预览就是销毁证据（`Store.MarkTerminal` 那一侧由调用方传值，它不知道父这一层没有正文）。
func (plan subsessionReadbackPlan) markTerminal(subID, errText string, now time.Time) (storeworkunit.Record, error) {
	stored, err := plan.Ledger.Load(plan.ProjectID, plan.MainSessionID, subID)
	if err != nil {
		return storeworkunit.Record{}, err
	}
	stored.Status = subsessionStatusFailed
	stored.Error = errText
	stored.EndedAt = now
	if stored.EndedAt.IsZero() {
		stored.EndedAt = now
	}
	stored.UpdatedAt = now
	if stored.UpdatedAt.IsZero() {
		stored.UpdatedAt = stored.EndedAt
	}
	if saveErr := plan.Ledger.Save(plan.ProjectID, plan.MainSessionID, stored); saveErr != nil {
		return storeworkunit.Record{}, saveErr
	}
	return stored, nil
}

// writeMinimalTerminal 补写一条**最小终态**（现场三：盘上什么都没有）。
//
// 最小 = 只写得出真来源的那几格：会话坐标（`--session-id` 与 `--parent-upid` 第一段，
// 都是父手上确有的）与终态三格（Status/Error/EndedAt）。**不编** NodeID（subagent 是
// `node-<hash>`、teammate 是 `<role>-<itemID>`，父手上没有这一格），也不编 Goal/Unit/History
// ——一条"只有终态、没有历史"的记录是事实，一条填满占位值的记录是伪造。
func (plan subsessionReadbackPlan) writeMinimalTerminal(subID, errText string, now time.Time) (storeworkunit.Record, error) {
	record := storeworkunit.Record{
		SchemaVersion: storeworkunit.SchemaVersion,
		SessionID:     subID,
		MainSessionID: plan.MainSessionID,
		Status:        subsessionStatusFailed,
		Error:         errText,
		EndedAt:       now,
		UpdatedAt:     now,
	}
	if err := plan.Ledger.Save(plan.ProjectID, plan.MainSessionID, record); err != nil {
		return storeworkunit.Record{}, err
	}
	return record, nil
}

// subsessionRecordTerminal 是**唯一判据**：`Status` 已终态**且** `EndedAt` 非零。
//
// 两个条件都要：终态词是子收口时写的，`EndedAt` 是同一笔写真下的——
// 只认词会让一条"词写了但没写时刻"的半条记录被当成收口，只认时刻则会把
// `running`（子每回合都会刷 UpdatedAt，但 EndedAt 仍是零）误判成收口。
//
// 词表从 `contract/dto` 读回（落盘状态与子代理树节点状态是同一份词，不在这里另立字面量）。
func subsessionRecordTerminal(record storeworkunit.Record) bool {
	if record.EndedAt.IsZero() {
		return false
	}
	state, ok := dto.ParseSubAgentNodeStatus(strings.TrimSpace(record.Status))
	if !ok {
		return false
	}
	return state == dto.SubAgentDone || state == dto.SubAgentFailed
}

// subsessionBackfillError 是父补终态时写进 `Record.Error` 的正文。
//
// 必须带 `exit=`：退出码是"为什么失败"里唯一不能靠文本复现的一格。被父杀掉时
// （deadline 到期/kill）`exit.Err` 里有原因，一并带上——否则父回合读到的是一个
// 无解的非零退出码。
func subsessionBackfillError(prefix string, exit workunit.SubsessionExit) string {
	text := fmt.Sprintf("%s(exit=%d)", strings.TrimSpace(prefix), exit.ExitCode)
	if exit.Err != nil {
		text += "：" + exit.Err.Error()
	}
	return text
}
