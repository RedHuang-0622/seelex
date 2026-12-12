package sessiondapp

// sessiond_record.go — 子进程**自己写自己那条记录**（阶段 4「结果返回」的子侧）。
//
// 为什么由子进程写而不是父替它代笔：**一文件一写者**。隔离之前父进程替子写
// （`backend/engine/assemble/runtime_teamwork.go` 的 recordTeamUnitRoundOutput /
// writeWorkerOutput）；隔离之后父那一侧只剩"子在 `Wait()` 返回后**读**"
// （docs/2026-11-09-subsession-dataflow §2.3）。父侧的**补写**（子崩在写记录之前）是
// 另一条独立路径（同文 §2.4），不在本文件里——两条路各写各的时刻，不互相覆盖。
//
// 落点包与形状都是既有的：`store/workunit` 的 `SessionStore` / `Record` /
// `SubsessionStamp`（后两者是 wi-m4-record 做完的那份形状）。本文件只负责**填**，
// 并且复用子进程装配时已经打开的那一份 store（`RunSessionAssembly` 在
// `boot/sessiond_assembly.go` 里 `InitStoreScoped(storePath, SessionScope(sessionID))`
// 打开、挂在 `SessionAssembly.Store` 上）——不另开一份会话面。
//
// 三条纪律，每条都有对应用例（boot/sessiond_record_test.go）：
//
//  1. **开跑前先写一条**：`Status=running` + 身份栏（`Record.Subsession` 的
//     PID/Role/Kind/ParentUPID/WorkItemID）与既有 `Record.SessionID`。身份栏每一格
//     都有真来源（本进程 pid / argv / spec / 派工方写下的 ParentUPID），**缺来源就空着**
//     ——不拿占位值冒充事实。
//  2. **收口写终态**：`done`/`failed` + Summary（有界预览）+ ResultJSON + Error +
//     `Subsession.ExitCode` + EndedAt。终态那一笔**只改** Status/Summary/Error/EndedAt
//     ——这就是 `store/workunit.Store.MarkTerminal`（store.go:148）的既有纪律。它只出声在
//     `*workunit.Store`（目录作用域）上，而本层手里只有 `*workunit.SessionStore`
//     （会话作用域，没有这一格，且 `store/workunit/**` 不属本件可改面），所以这里对它的
//     纪律**逐条照抄**：先读回盘上那份，再只覆盖终态那一组事实，身份栏一个字不动。
//  3. **并发回合不互相覆盖身份栏**：身份只在开跑前写一次；之后每一笔（每回合的产出预览、
//     收口）都**先读回盘上那份再改**，身份从盘上原样带过来。

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/RedHuang-0622/Seele/types"
	"github.com/RedHuang-0622/seelex/backend/workunit"
	"github.com/RedHuang-0622/seelex/contract/dto"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
	storeworkunit "github.com/RedHuang-0622/seelex/store/workunit"
)

// subsessionResultInlineLimit 是一轮正文进 `Record.ResultJSON` 的上限（字节）。
//
// 为什么要有这一格：记录是"这件事跑到哪"的证据，不是正文的第二个副本。超限时只留
// **字节数 + sha256**（不可复现的那两格），正文本身归产品自有输出文件
// （`writeWorkerOutput` 那条路，见同文 §2.2）——本层**不新造大对象通道**。
//
// 8KiB 的取法：`workunit.StagePreviewLimit`（240 rune）是 `Summary` 预览的口径，
// 不是正文口径；8KiB 够装一次正常答复（含工具回执摘要），又远小于一条记录该有的量级。
const subsessionResultInlineLimit = 8 << 10

// subsessionHistoryPreviewLimit 是一轮正文进 `Record.History` 的单条上限（字节）。
//
// 与 `subsessionResultInlineLimit` 同一个 8KiB 口径：记录是"这件事跑到哪"的证据，不是
// 正文的第二个副本；完整正文仍归 `persistOutput` 的落点与 `ResultJSON` 的内联口径。
// 单条预览按**字节**封顶（截断点回退到 rune 边界，不许切出非法 UTF-8），并在尾部标注。
const subsessionHistoryPreviewLimit = 8 << 10

// History 的**总量**上限：最多保留最近 subsessionHistoryMaxEntries 条、
// Content 合计不超过 subsessionHistoryMaxBytes 字节（JSON 包装不计），超出从最旧丢弃。
//
// 为什么要封顶：History 每回合增长一条，而父侧每次冷读都要把整份记录 JSON 解出来
// （`runtime_agent_conversation.go` 的 `conversationRecordsFromHistory`）；不封顶就是
// 记录随回合数无限膨胀。40 条 / 64KiB 足够覆盖"界面里最近发生了什么"，更早的正文
// 由输出落点与 ResultJSON 承担。
const (
	subsessionHistoryMaxEntries = 40
	subsessionHistoryMaxBytes   = 64 << 10
)

// 记录的 status 词表只有一份：`backend/workunit` 的 StatusRunning 与契约的
// `dto.SubAgentDone/Failed`（与 `backend/multiagent/teamwork/unit_record.go` 的
// UnitStatus* 同一个来源，不在这里另立字面量）。
var (
	subsessionStatusRunning = workunit.StatusRunning.String()
	subsessionStatusDone    = dto.SubAgentDone.String()
	subsessionStatusFailed  = dto.SubAgentFailed.String()
)

// subsessionRecord 是"本进程那条记录"的唯一写者（一进程一记录）。
//
// 零值不可用：坐标（会话作用域 / 主会话 / 子会话）与身份栏由 `attachSubsessionRecord`
// 从**本进程自己的事实**折出来。
type subsessionRecord struct {
	ledger *storeworkunit.SessionStore
	// outputPath 是本轮正文的产品自有落点（空 = 无落点）。收口时把 `lastText` 全文写进去
	// ——记录只留 8KiB 内联口径，正文不能只活在内存里。
	outputPath    string
	out           io.Writer
	projectID     string
	mainSessionID string // 记录按主会话索引：= --parent-upid 的第一段（见 mainSessionIDFromUPID）
	sessionID     string // = --session-id（与父宿主 spawned 报的 sub_id 同一个键）
	nodeID        string // teammate：与 sessionID 同一个键（`<role>-<itemID>`，见 teamwork.SceneNodeID）
	stamp         storeworkunit.SubsessionStamp
	startedAt     time.Time
	now           func() time.Time

	mu       sync.Mutex
	begun    bool
	rounds   int
	lastText string
	// lastHistorySource 是**最后一条真正写进 `Record.History` 的原始正文**（不是预览）。
	// finish 靠它与 `lastText` 比对，判断"最后一轮是否已入 History"——单回合从未经过
	// noteRound 时要补一条，已经入过的重复补会把同一轮写成两条。
	lastHistorySource string
	lastErr           error
}

// attachSubsessionRecord 折出本进程那条记录的写者（坐标不全 = nil）。
//
// B9 起生产路径不再调用它（`Serve` 已停挂旧记录写者，subsession 不再写 workunit
// 记录）；函数与下方写者实现保留到 B10c 随执行面整批删除，现有用例仍直接驱动它。
//
// 坐标不全时**不写**并留一行原因：一条落在错目录里的记录比不写更坏（父按主会话索引
// 永远找不到它，人却看到"记录有了"）。
func (a *SessiondApp) attachSubsessionRecord(assembly *SessionAssembly) *subsessionRecord {
	if a == nil || assembly == nil || assembly.Store == nil || assembly.Store.Stores == nil {
		return nil
	}
	ledger := assembly.WorkUnits
	if ledger == nil {
		_, _ = fmt.Fprintf(a.opts.ErrOut,
			"[sessiond] 子会话记录未写：workunit 记录存储未装配（装配表未声明 AttachSubSessionStore）\n")
		return nil
	}
	sessionID := strings.TrimSpace(a.opts.SessionID)
	mainSessionID := mainSessionIDFromUPID(a.opts.ParentUPID)
	missing := make([]string, 0, 2)
	if sessionID == "" {
		missing = append(missing, "--session-id")
	}
	if mainSessionID == "" {
		missing = append(missing, "--parent-upid 第一段（主会话 ID）")
	}
	if len(missing) > 0 {
		_, _ = fmt.Fprintf(a.opts.ErrOut,
			"[sessiond] 子会话记录未写：缺 %s（记录按主会话索引，坐标不全就不落——不往错目录里写一条人找不到的记录）\n",
			strings.Join(missing, " / "))
		return nil
	}
	// 身份栏的每一格：
	//   PID        = 本进程（唯一不可能从别处抄来的一格）；
	//   Role       = 生效装配的角色名（spec 优先于 --role-name，见 resolveTeammateWiring）；
	//   Kind       = --kind（subagent | teammate）；
	//   ParentUPID = --parent-upid 逐字（与 register 的 parent 块同一份事实）；
	//   WorkItemID = spec 的 execution.work_item_id（派工方写下的那一格；argv 里没有它，
	//                老 spec / 非 teammate 路径为空 —— 空着，不编）。
	roleName := strings.TrimSpace(a.wiring.RoleName)
	if roleName == "" {
		roleName = strings.TrimSpace(a.opts.RoleName)
	}
	stamp := storeworkunit.SubsessionStamp{
		PID:        os.Getpid(),
		Role:       roleName,
		Kind:       strings.TrimSpace(a.opts.Kind),
		ParentUPID: strings.TrimSpace(a.opts.ParentUPID),
		WorkItemID: strings.TrimSpace(a.wiring.Execution.WorkItemID),
	}
	// NodeID 在 bound 子代理（含旧 --kind=teammate 归一）上与 sessionID 同源
	// （`<role>-<itemID>` 既是 sub session id 也是计划节点身份）。
	nodeID := ""
	if strings.TrimSpace(a.opts.Persistence) == string(workunit.PersistenceBound) ||
		strings.TrimSpace(a.opts.Kind) == SessiondKindTeammate {
		nodeID = sessionID
	}
	startedAt := a.opts.StartedAt
	if startedAt.IsZero() {
		startedAt = time.Now().UTC()
	}
	out := a.opts.ErrOut
	if out == nil {
		out = os.Stderr
	}
	return &subsessionRecord{
		ledger: ledger, out: out,
		projectID:     ledger.ProjectID(),
		mainSessionID: mainSessionID,
		sessionID:     sessionID,
		nodeID:        nodeID,
		stamp:         stamp,
		startedAt:     startedAt.UTC(),
		// 正文落点随 spec 进来（`execution.output_path`）；老 spec / 未派工方给路径时为空，
		// 收口就不写文件——旧行为逐字节不变。
		outputPath: strings.TrimSpace(a.wiring.Execution.OutputPath),
		now:        func() time.Time { return time.Now().UTC() },
	}
}

// mainSessionIDFromUPID 取 `UPID.Key()` 的第一段 = 父会话 ID。
//
// 判据与 hub 侧逐字相同：`UPID.Key()` 是 `<sessionID>|e<epoch>|p<pid>|<startedAt>`
// （contract/hub/identity.go），hub 的 `SessionIDFromKey` 也拿第一段当父会话 ID——
// 于是"记录落哪个主会话目录"与"板上这条子进程算谁的"是同一个答案。subsession 不许
// 嵌套（单层分工），父会话就是主会话。
//
// 空/非四段 = 折不出来 → 返回空串（调用方按坐标不全处理），不猜。
func mainSessionIDFromUPID(parentUPID string) string {
	segments := strings.Split(strings.TrimSpace(parentUPID), "|")
	if len(segments) != 4 {
		return ""
	}
	return strings.TrimSpace(segments[0])
}

// begin 写"这一轮开始了、是谁"：`Status=running` + 身份栏（开跑前那一笔）。
//
// 幂等：`begun` 之后不再写身份（并发回合不互相覆盖身份栏的落点之一）。盘上已有记录时
// **只填空、不覆盖**别人已经写下的事实（Goal / Unit / Worktree / History 原样留着）：
// 这是 `store/workunit` 写链的既有取向（"只填空、不覆盖"），父的补写与本进程的首次写
// 因此不会互相抹掉。
func (r *subsessionRecord) begin() {
	if r == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.begun {
		return
	}
	record := r.loadOrNew()
	record.Status = subsessionStatusRunning
	record.SessionID = r.sessionID
	record.MainSessionID = r.mainSessionID
	if r.nodeID != "" {
		record.NodeID = r.nodeID
	}
	if record.StartedAt.IsZero() {
		record.StartedAt = r.startedAt
	}
	stamp := r.stamp
	record.Subsession = &stamp
	record.UpdatedAt = r.now()
	if err := r.ledger.Save(r.projectID, r.mainSessionID, record); err != nil {
		r.reportf("开跑记录（running）没写下去", err)
		return
	}
	r.begun = true
	r.reportf("子会话记录已写（running）：node=%s session=%s pid=%d role=%q kind=%q work_item_id=%q",
		record.NodeID, r.sessionID, stamp.PID, stamp.Role, stamp.Kind, stamp.WorkItemID)
}

// noteRound 记一回合的产出预览与错误（状态仍是 running：这是"跑到哪"，不是结论）。
//
// 身份栏**不重新构造**：先读回盘上那份，只改 Status/Summary/Error/History 与 UpdatedAt。
// 于是两个先后回合（或并发的两个回合）谁后写都不会把身份栏写成另一个答案。
//
// History 是跨进程父侧读会话记录的**唯一**来源（冷读路径只认 `Record.History`，
// 见 runtime_agent_conversation.go 的 subagentConversationRecords）：每回合把本轮正文的
// 有界预览追加一条 assistant 消息，追加后按条目数/总字节上限从最旧开始丢。空正文不追加
// （"没产出"与"产出为空"是两件事）。
func (r *subsessionRecord) noteRound(text string, turnErr error) {
	if r == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.rounds++
	if trimmed := strings.TrimSpace(text); trimmed != "" {
		r.lastText = text
	}
	if turnErr != nil {
		r.lastErr = turnErr
	}
	if !r.begun {
		return // 身份没写下去时不做"半条记录"的更新（缺身份的记录没有读者）
	}
	record := r.loadOrNew()
	record.Status = subsessionStatusRunning
	appended := r.appendRoundHistory(&record, text)
	if preview := workunit.ClipPreview(text); preview != "" {
		record.Summary = preview
	}
	if turnErr != nil {
		record.Error = turnErr.Error()
	}
	record.UpdatedAt = r.now()
	if err := r.ledger.Save(r.projectID, r.mainSessionID, record); err != nil {
		r.reportf("回合产出预览没写下去", err)
		return
	}
	if appended {
		r.lastHistorySource = text
	}
}

// appendRoundHistory 把一轮正文的预览追加进 `Record.History` 并施加总量上限。
//
// 只追加有正文的回合；重新读回盘上那份之后的追加是"接着写"，不是"覆盖"——身份栏与父侧
// 补写的事实仍然原样保留。返回值 = 是否追加了一条（写盘成功后才由调用方记下
// `lastHistorySource`：写失败时不能假装这一轮已经进了 History）。
func (r *subsessionRecord) appendRoundHistory(record *storeworkunit.Record, text string) bool {
	preview := clipHistoryPreview(text)
	if preview == "" {
		return false
	}
	content := preview
	record.History = append(record.History, types.Message{Role: "assistant", Content: &content})
	// 条目上限：只留最近 N 条。
	if len(record.History) > subsessionHistoryMaxEntries {
		record.History = record.History[len(record.History)-subsessionHistoryMaxEntries:]
	}
	// 总字节上限：从最旧一条开始丢（至少留一条——单条已由 clipHistoryPreview 封顶，
	// 不会自己超过总上限）。
	total := 0
	for _, message := range record.History {
		total += historyEntryBytes(message)
	}
	for len(record.History) > 1 && total > subsessionHistoryMaxBytes {
		total -= historyEntryBytes(record.History[0])
		record.History = record.History[1:]
	}
	return true
}

// clipHistoryPreview 把一轮正文压成一条有界预览（字节封顶 + 截断标注）。
//
// 截断点回退到 rune 起始字节，避免把多字节字符切成非法 UTF-8；标注本身计入上限，
// 因此返回值的字节数**不会超过** subsessionHistoryPreviewLimit。空/纯空白 = 空串
// （调用方据此不追加空消息）。
func clipHistoryPreview(text string) string {
	trimmed := strings.TrimSpace(text)
	if trimmed == "" {
		return ""
	}
	if len(trimmed) <= subsessionHistoryPreviewLimit {
		return trimmed
	}
	marker := fmt.Sprintf("…（已截断：原文 %d 字节，单条上限 %d）", len(trimmed), subsessionHistoryPreviewLimit)
	cut := subsessionHistoryPreviewLimit - len(marker)
	for cut > 0 && !utf8.RuneStart(trimmed[cut]) {
		cut--
	}
	return trimmed[:cut] + marker
}

// historyEntryBytes 是总字节上限的计量口径：Content 字节（JSON 包装不计）。
func historyEntryBytes(message types.Message) int {
	if message.Content == nil {
		return 0
	}
	return len(*message.Content)
}

// finish 收口：写终态（`done`/`failed` + Summary + ResultJSON + Error + ExitCode + EndedAt）。
//
// 两笔，顺序固定：
//  1. 先把**产出那几格**写进去（ResultJSON / `Subsession.ExitCode`）——它们不是
//     `MarkTerminal` 能改的格（它只认 Status/Summary/Error/EndedAt），而形状里又没有
//     另开"大对象"通道的余地；
//  2. 再用**终态纪律**收口：只改 Status/Summary/Error/EndedAt（身份栏一个字不动）。
//
// serveErr 是本进程主循环的结论（`SessiondApp.Serve` 的返回值）；回合错误已经在
// `noteRound` 记下了。两者任一失败 = 这条记录 failed。
func (r *subsessionRecord) finish(serveErr error) {
	if r == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.begun {
		// begin 没成 = 盘上没有这条记录。不凭空造一条终态（`MarkTerminal` 的既有纪律：
		// 终态是证据，写不到明确的人身上就必须显式失败）。原因已经在 begin 那行报过了。
		return
	}
	status, reason := r.outcome(serveErr)
	exitCode := subsessionExitCodeFor(serveErr)
	summary := r.terminalSummary()
	// 正文落点：全文写进派工方给的那条路径（记录里仍是 8KiB 口径的预览，不双写）。
	//
	// 顺序刻意在终态之前：先让"正文已可读"成为事实，再写终态——反过来会出现
	// "记录说 done，正文还没写完"的窗口，而父侧正是拿到 done 就去读文件。
	// 写失败不吞：留一行原因，父侧按"无落点"降级（拿 Summary 预览），不伪装成全文。
	r.persistOutput()

	record := r.loadOrNew()
	// 单回合路径可能从未经过 noteRound（`lastText` 有正文、History 里却没有它）：收口时补一条，
	// 否则跨进程父侧读到的终态记录仍然没有会话正文。已经入过 History 的不重复补。
	backfilled := false
	if trimmed := strings.TrimSpace(r.lastText); trimmed != "" && r.lastText != r.lastHistorySource {
		backfilled = r.appendRoundHistory(&record, r.lastText)
	}
	if record.Subsession == nil {
		// 只可能发生在"身份栏被外部删掉"之后：把手上这份身份补回去（本进程的身份是
		// 自己的事实，不依赖盘上那份在不在）。
		stamp := r.stamp
		record.Subsession = &stamp
	}
	record.Subsession.ExitCode = exitCode
	if resultJSON := r.resultJSON(); len(resultJSON) > 0 {
		record.ResultJSON = resultJSON
	}
	record.UpdatedAt = r.now()
	if err := r.ledger.Save(r.projectID, r.mainSessionID, record); err != nil {
		r.reportf("收口产出（ResultJSON/ExitCode）没写下去", err)
	} else if backfilled {
		// 只在补写那一笔真的落盘之后才记：写失败时 finish 不留下"已入 History"的假事实。
		r.lastHistorySource = r.lastText
	}

	// 终态那一笔：`store/workunit.Store.MarkTerminal` 的纪律逐条照抄（见文件头第 2 条）。
	terminal := storeworkunit.Record{
		SessionID: r.sessionID,
		Status:    status,
		Summary:   summary,
		Error:     reason,
		EndedAt:   r.now(),
		UpdatedAt: r.now(),
	}
	if err := r.markTerminal(terminal); err != nil {
		r.reportf("终态没写下去", err)
		return
	}
	r.reportf("子会话记录已收口：status=%s exit=%d rounds=%d summary=%q error=%q",
		status, exitCode, r.rounds, workunit.ClipPreview(summary), reason)
}

// markTerminal 是 `store/workunit.Store.MarkTerminal`（store.go:148）在本层的**同纪律**落点。
//
// 为什么不是直接调它：那个方法只出声在 `*workunit.Store`（目录作用域）上，而本层手里
// 只有会话作用域的 `*workunit.SessionStore`（Save/Load/List/Delete，没有这一格），
// 且 `store/workunit/**` 不属本件可改面。纪律因此在这里逐条照抄：
//   - 记录不存在 = 显式报错（`ErrNotFound` 原样上抛），不凭空造一条没有历史的记录；
//   - 只覆盖 Status/Summary/Error/EndedAt/UpdatedAt 五格，其余（身份栏、Unit、History、
//     Worktree、ResultJSON、Subsession）一律取盘上那份。
func (r *subsessionRecord) markTerminal(terminal storeworkunit.Record) error {
	stored, err := r.ledger.Load(r.projectID, r.mainSessionID, r.sessionID)
	if err != nil {
		return err
	}
	stored.Status = terminal.Status
	stored.Summary = terminal.Summary
	stored.Error = terminal.Error
	stored.EndedAt = terminal.EndedAt
	if stored.EndedAt.IsZero() {
		stored.EndedAt = r.now()
	}
	stored.UpdatedAt = terminal.UpdatedAt
	if stored.UpdatedAt.IsZero() {
		stored.UpdatedAt = stored.EndedAt
	}
	return r.ledger.Save(r.projectID, r.mainSessionID, stored)
}

// outcome 把"主循环结论 + 最后一回合的结论"折成记录的终态与 Error 正文。
func (r *subsessionRecord) outcome(serveErr error) (string, string) {
	switch {
	case serveErr != nil && !errors.Is(serveErr, ErrHostStopped):
		return subsessionStatusFailed, serveErr.Error()
	case r.lastErr != nil:
		return subsessionStatusFailed, r.lastErr.Error()
	default:
		return subsessionStatusDone, ""
	}
}

// terminalSummary 是收口那一笔的 Summary：正文的有界预览；超限时只留字节数与 sha256。
func (r *subsessionRecord) terminalSummary() string {
	text := r.lastText
	trimmed := strings.TrimSpace(text)
	if trimmed == "" {
		return ""
	}
	if len(text) <= subsessionResultInlineLimit {
		return workunit.ClipPreview(trimmed)
	}
	return fmt.Sprintf("正文 %d 字节（超出记录上限 %d）：sha256:%s（正文不随记录落盘，归产品自有输出文件）",
		len(text), subsessionResultInlineLimit, sha256Hex(text))
}

// resultJSON 是收口那一笔的 ResultJSON：小正文原样，超限只留字节数与 sha256。
//
// 没有正文时就**不写**（空 = 这一轮没有产出，本身是事实；写一个空对象就是造格）。
func (r *subsessionRecord) resultJSON() []byte {
	trimmed := strings.TrimSpace(r.lastText)
	if trimmed == "" {
		return nil
	}
	payload := map[string]any{
		"rounds": r.rounds,
		"bytes":  len(r.lastText),
	}
	if len(r.lastText) <= subsessionResultInlineLimit {
		payload["text"] = r.lastText
	} else {
		// 超限：只留不可复现的两格。**不写路径**——子进程手上没有产品自有输出文件的
		// 落点（`workunit.SubsessionSpawnRequest` 与 spec 都没有这一格），编一个就是占位。
		payload["text_sha256"] = sha256Hex(r.lastText)
		payload["truncated"] = true
	}
	if r.lastErr != nil {
		payload["error"] = r.lastErr.Error()
	}
	encoded, err := json.Marshal(payload)
	if err != nil {
		r.reportf("ResultJSON 编码失败", err)
		return nil
	}
	return encoded
}

// persistOutput 把本轮正文**全文**写进派工方给的产品自有落点。
//
// 为什么是子进程写、而不是父写完再搬：全文只在这里（`lastText` 是本进程这一轮的
// 原始答复），父手上只有记录里那份 8KiB 口径的预览。让父来写，写出去的永远是预览。
//
// 空路径 = 无落点（老 spec / 非派工路径）→ 什么都不做，旧行为逐字节不变。
// 空正文 = 没有可写的东西 → 也不建空文件（"没产出"与"产出为空"是两件事，别混）。
func (r *subsessionRecord) persistOutput() {
	path := strings.TrimSpace(r.outputPath)
	if path == "" {
		return
	}
	if strings.TrimSpace(r.lastText) == "" {
		return
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		r.reportf("正文落点目录建不出来（父侧将按无落点降级）", err)
		return
	}
	// 先写临时文件再改名：父侧拿到 done 就去读，读到半截正文比读不到更坏。
	tmp := path + ".partial"
	if err := os.WriteFile(tmp, []byte(r.lastText), 0o644); err != nil {
		r.reportf("正文落点写失败（父侧将按无落点降级）", err)
		return
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		r.reportf("正文落点改名失败（父侧将按无落点降级）", err)
	}
}

// loadOrNew 读回盘上那份（没有 = 一条空记录）。
//
// 读失败（IO/解码）时返回空记录而不是终止：记录是证据，写出错不该让这一轮不跑；
// 真正的失败由 Save 那一侧显式报出来。
func (r *subsessionRecord) loadOrNew() storeworkunit.Record {
	if stored, err := r.ledger.Load(r.projectID, r.mainSessionID, r.sessionID); err == nil {
		return stored
	}
	return storeworkunit.Record{SchemaVersion: storeworkunit.SchemaVersion}
}

func (r *subsessionRecord) reportf(format string, args ...any) {
	if r == nil || r.out == nil {
		return
	}
	_, _ = fmt.Fprintf(r.out, "[sessiond] "+format+"\n", args...)
}

// wrapTurn 把回合执行器包一层：记下每回合的产出与结论（记录的那两格）。
//
// 包在**最外层**：里面的执行器（EngineTurnRunner / TeammateTurnRunner /
// subsessionSceneTurnRunner）谁先谁后都不影响"这一回合输出了什么"这一件事实。
func (r *subsessionRecord) wrapTurn(inner TurnRunner) TurnRunner {
	if r == nil || inner == nil {
		return inner
	}
	return &subsessionRecordTurnRunner{Inner: inner, Record: r}
}

// subsessionRecordTurnRunner 是回合执行器的记录装饰层：只观察，不改变回合语义
// （返回值原样上抛——回合失败该怎么报由宿主决定，见 sessiond_host.go 的 runTurn）。
type subsessionRecordTurnRunner struct {
	Inner  TurnRunner
	Record *subsessionRecord
}

type subsessionRoundTextSinkKey struct{}

func withSubsessionRoundTextSink(ctx context.Context, sink func(string)) context.Context {
	if ctx == nil || sink == nil {
		return ctx
	}
	return context.WithValue(ctx, subsessionRoundTextSinkKey{}, sink)
}

func subsessionRoundTextSinkFromContext(ctx context.Context) func(string) {
	if ctx == nil {
		return nil
	}
	sink, _ := ctx.Value(subsessionRoundTextSinkKey{}).(func(string))
	return sink
}

func (t *subsessionRecordTurnRunner) RunTurn(ctx context.Context, sessionID, turnID, input string,
	emit func(contracthub.HostEvent)) error {
	if t == nil || t.Inner == nil {
		return errors.New("boot: 记录装饰层缺少回合执行器")
	}
	text := &deltaText{}
	ctx = withSubsessionRoundTextSink(ctx, text.add)
	forward := emit
	if emit != nil {
		forward = func(event contracthub.HostEvent) {
			text.add(hostEventDeltaText(event))
			emit(event)
		}
	}
	err := t.Inner.RunTurn(ctx, sessionID, turnID, input, forward)
	t.Record.noteRound(text.String(), err)
	return err
}

// hostEventDeltaText extracts body deltas from the current production
// application.event(message.delta) frame and the one-version legacy
// item.delta compatibility frame.
func hostEventDeltaText(event contracthub.HostEvent) string {
	switch event.Kind {
	case contracthub.HostEventItemDelta:
		return itemDeltaText(event.Payload)
	case contracthub.HostEventApplication:
		var envelope contracthub.ApplicationEventPayload
		if err := json.Unmarshal(event.Payload, &envelope); err != nil {
			return ""
		}
		switch envelope.Kind {
		case "message.delta", "item.delta":
			return itemDeltaText(envelope.Payload)
		default:
			return ""
		}
	default:
		return ""
	}
}

// deltaText 是并发安全的增量缓冲：`emit` 可能被流式回调从别的 goroutine 调用
// （`EngineTurnRunner` 把它交给 `ChatStreamFor`），裸 strings.Builder 在这里是数据竞争。
type deltaText struct {
	mu  sync.Mutex
	buf strings.Builder
}

func (d *deltaText) add(chunk string) {
	if d == nil || chunk == "" {
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	d.buf.WriteString(chunk)
}

func (d *deltaText) String() string {
	if d == nil {
		return ""
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.buf.String()
}

// itemDeltaText 取 `host.item_delta` 那一帧的增量正文（形状见 EngineTurnRunner.RunTurn）。
// 形状不对 = 空串（记录不该因为一帧读不懂就断掉回合）。
func itemDeltaText(payload json.RawMessage) string {
	if len(payload) == 0 {
		return ""
	}
	var frame struct {
		Delta string `json:"delta"`
	}
	if err := json.Unmarshal(payload, &frame); err != nil {
		return ""
	}
	return frame.Delta
}

// subsessionExitCodeFor 折出**本进程的退出码**（`Subsession.ExitCode`）。
//
// 时机先摆清：终态记录写在进程退出**之前**，所以这一格只能是"本进程将要退出的码"，
// 不是 os.Exit 之后观测到的值。它的来源唯一——`SessiondApp.Serve` 的结论，与
// `infra/sessiond/main.go` 的既有口径逐条对齐（0 正常 / 2 参数或装配错 / 3 未接线 /
// 1 其余）。2 不在这一格里：参数与装配错发生在**记录存在之前**（连 store 都没打开），
// 那时没有记录可写。
//
// 回合失败（`lastErr`）**不改**这一格：`Serve` 在回合失败之后仍然继续服务
// （sessiond_host.go 的 runTurn 只发 turn.failed 帧），进程随后按 0 退出——记一个 1
// 就会与 os 的上报相反。这一格的 0 与"未记"在盘上不可分辨是既定口径
// （store/workunit/subsession.go 末段），失败原因由 `Record.Error` 承载。
func subsessionExitCodeFor(serveErr error) int {
	switch {
	case serveErr == nil, errors.Is(serveErr, ErrHostStopped):
		return 0
	case errors.Is(serveErr, ErrRuntimeNotWired):
		return 3
	default:
		return 1
	}
}

// sha256Hex 是"正文超限时唯一还能复现的那一格"（与 spec_hash 同一套前缀口径）。
func sha256Hex(text string) string {
	sum := sha256.Sum256([]byte(text))
	return hex.EncodeToString(sum[:])
}
