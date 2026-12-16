package test

// driver_ports_grade_test.go —— D17 的台账门禁：**每一格要么真接上，要么在账上写明为什么没接**。
//
// `boot.DriverPorts` 是本仓库唯一的驱动端口聚合体（D17 把 TUI 的第二份声明合并进来了）。
// 它扩容时只有两种合法落法，本文件把两种都变成机器判据：
//
//	①**已接线**：聚合体有字段 ⇔ `*hubclient.Client` 真实现了这个接口 ⇔ 板上真有那个方法。
//	  字段有了而实现没了 = 恒 nil 装饰字段（D17 明令禁止，plan §5.2-4）；
//	②**还没接**：`next`（下批接，缺的是协议面）或 `never`（永不过界，或线上形状由别的格
//	  承载）。这两种**一格都不许出现在聚合体里**，而且**线上实现一出现就必须红**——
//	  红消息会点名"该加字段、该定性、该改台账"。
//
// 所以这张台账不是文档，是"扩容不许偷偷发生"的判据：W4 把某条方法接上线上、
// `hubclient` 一实现某个接口，`TestDriverPortsLedgerMatchesWiring` 立刻变红，
// 逼着同一批里把字段、关键/边缘定性、调用方一起补上。
//
// 分级（关键/边缘）在这一侧**再钉一遍**（`driverPortGrades`）：定性不是注释，是判据——
// boot 那张分级表被悄悄改档、或加了一格没定性，两处会互相打红。

import (
	"reflect"
	"strings"
	"testing"

	"github.com/RedHuang-0622/seelex/boot"
	"github.com/RedHuang-0622/seelex/driver/hubclient"
	"github.com/RedHuang-0622/seelex/driver/port"
)

// portWireStatus 是台账里一格的接线状态。
type portWireStatus int

const (
	// portWired 已接线：聚合体有字段 + 线上有实现（两件缺一不可）。
	portWired portWireStatus = iota
	// portNextBatch 下批接：缺的是协议面（板上还没有那个方法），本批**不许**先摆字段。
	portNextBatch
	// portNeverBound 不接：永不过界（本地状态 / 不下发 / 本机读数），或线上形状由别的格承载。
	portNeverBound
)

// portLevel 是 D7 的两档（与 `boot` 的分级表逐格对照）。
type portLevel int

const (
	portCritical portLevel = iota
	portOptional
)

// portLedgerRow 是台账的一行：一个 `driver/port` 接口 + 它在驱动面上的去向。
type portLedgerRow struct {
	iface  any    // 该接口的 typed nil 指针（用来取 reflect 类型）
	unit   string // 板侧 unit（plan §2.1 的映射表）；"—" = 不属于任何 unit（永不过界）
	status portWireStatus
	reason string // wired：线上方法名；next：缺哪条面；never：为什么不接
}

// portLedger 是 `driver/port` **全部接口**的去向表（一格一行，不许漏）。
func portLedger() []portLedgerRow {
	return []portLedgerRow{
		// —— sessionunit ——
		{(*port.Catalog)(nil), "sessionunit", portWired, "session.list"},
		{(*port.Reads)(nil), "sessionunit", portWired, "session.snapshot / session.history"},
		{(*port.EventReads)(nil), "sessionunit", portWired, "session.events（after_seq 缺口恢复）"},
		{(*port.SessionLifecycle)(nil), "sessionunit", portWired, "session.create / resume / evict / pin|unpin"},
		{(*port.DraftStarter)(nil), "sessionunit", portNeverBound,
			"线上形状是 SessionLifecycle.CreateSession（不同形不合并，见 driver/port/session.go 的命名纪律）"},
		{(*port.SessionResumer)(nil), "sessionunit", portNeverBound,
			"线上形状是 SessionLifecycle.ResumeSession"},
		{(*port.SessionCatalog)(nil), "sessionunit", portNeverBound,
			"线上只认 Catalog（列表）+ Reads（一屏）；WaitCatalogRefresh 是装配内部等待，不过界"},
		{(*port.ViewSnapshot)(nil), "sessionunit", portNeverBound,
			"纯进程内渲染基线（mono）；线上那一屏是 Reads.Snapshot，同名不同物"},
		{(*port.SessionForker)(nil), "sessionunit", portWired,
			"session.fork"},
		{(*port.SessionDeleter)(nil), "sessionunit", portWired,
			"session.delete（与 evict 不同义）"},
		{(*port.SessionArchiver)(nil), "sessionunit", portWired,
			"session.archive"},
		{(*port.Dots)(nil), "dotunit", portWired, "dot.list（v26；im 渠道路由 + GUI 面板读数）"},
		{(*port.DotActions)(nil), "dotunit", portWired, "dot.edit（v26；create/delete/bind/unbind/start/stop 显式管理动作）"},
		{(*port.DotPointers)(nil), "dotunit", portWired, "dot.session.* / dot.share / dot.revoke（v29；Dot 任务会话指针与管辖权）"},
		{(*port.DotChatSessions)(nil), "dotunit", portWired, "dot.chat.{list,create,invite,leave,delete}（v30；Dot 聊天窗口管理面）"},
		{(*port.DotTaskBoard)(nil), "dotunit", portWired, "dot.dispatch.{list,cancel,resume}（v30；Dot 任务派发看板与干预面）"},
		{(*port.PromptOptimizer)(nil), "promptunit", portWired, "prompt.optimize（v30；提示词三目标优化）"},
		{(*port.Telemetry)(nil), "boardunit", portWired, "telemetry.configure / telemetry.status（外挂监控启停与状态）"},
		{(*port.ToolCapabilityActions)(nil), "boardunit", portWired,
			"runtime.tool_capabilities / runtime.tool_capabilities.set（工具族开关面板）"},
		{(*port.BrowserProjectionActions)(nil), "boardunit", portWired,
			"browser.action{projection|tabs|focus|handoff|user_input}（受控浏览器投影与人工接管面）"},
		{(*port.SessionMetaWriter)(nil), "sessionunit", portWired,
			"session.meta"},

		// —— turnunit ——
		{(*port.Turns)(nil), "turnunit", portWired, "turn.on / turn.off"},
		{(*port.Answers)(nil), "turnunit", portWired, "interaction.answer"},
		{(*port.OrphanDisposals)(nil), "turnunit", portWired, "orphan.list / orphan.dispose"},
		{(*port.InteractionResolver)(nil), "turnunit", portNeverBound,
			"线上形状是 Answers.AnswerInteraction"},
		{(*port.TurnControl)(nil), "turnunit", portNeverBound,
			"同一接口混了本地视图状态（AnyChatRunning / WaitForIdle）；线上两格已由 Turns（turn.off）与 Residency（board.shutdown）承载"},
		{(*port.SessionSubmitter)(nil), "turnunit", portWired,
			"turn.on{session_id,attachments}（带图引用由 media.attach 产生）"},

		// —— conversationunit ——
		{(*port.History)(nil), "conversationunit", portNeverBound,
			"线上形状是 Reads.History；翻页窗口（LoadMore/LoadLatest）是驱动本地状态"},
		{(*port.ConversationSessions)(nil), "conversationunit", portWired,
			"conversation.view / conversation.chat / conversation.recover"},
		{(*port.MessageEdit)(nil), "conversationunit", portWired,
			"session.edit_and_fork"},
		{(*port.Queue)(nil), "conversationunit", portWired,
			"queue.reorder / queue.recall"},
		{(*port.HistorySearch)(nil), "conversationunit", portNextBatch,
			"history.search 未上线（plan §1 #25）"},
		{(*port.HistorySearchActions)(nil), "conversationunit", portWired,
			"history.search（显式 session_id）"},

		// —— policyunit ——
		{(*port.Switches)(nil), "policyunit", portNextBatch,
			"policy.read/write 未上线（plan §1 #2）"},
		{(*port.SwitchActions)(nil), "policyunit", portWired,
			"policy.read / policy.write（显式 session_id 的既有旋钮方法）"},
		{(*port.RoleSettings)(nil), "policyunit", portWired,
			"policy.read / policy.write（RoleSettings 既有 2 方法：角色默认账号）"},

		// —— boardunit ——
		{(*port.Observations)(nil), "boardunit", portWired, "observer.register / observer.ack"},
		{(*port.Residency)(nil), "boardunit", portWired, "board.shutdown"},

		// —— workspaceunit / mediaunit / scheduleunit / toolrecordunit / workitemunit ——
		{(*port.WorkspaceCatalog)(nil), "workspaceunit", portNextBatch,
			"workspace.read 未上线（plan §1 #27）"},
		{(*port.WorkspaceActions)(nil), "workspaceunit", portNextBatch,
			"当前会话形状由 WorkspaceWriteActions 适配；宽接口本身不由 Client 实现"},
		{(*port.WorkspaceWriteActions)(nil), "workspaceunit", portWired,
			"显式 session_id 的 workspace 读写动作"},
		{(*port.ComposerMedia)(nil), "mediaunit", portNextBatch,
			"MediaFilePath 永不过界；其余三格由 MediaActions 承担"},
		{(*port.MediaActions)(nil), "mediaunit", portWired,
			"media.attach / media.resolve / media.read"},
		{(*port.ScheduledTasks)(nil), "scheduleunit", portNextBatch,
			"当前会话形状由 ScheduledTaskActions 适配；宽接口本身不由 Client 实现"},
		{(*port.ScheduledTaskActions)(nil), "scheduleunit", portWired,
			"显式 session_id 的 schedule 动作"},
		{(*port.ToolRecords)(nil), "toolrecordunit", portNeverBound,
			"线上显式会话形状是 ToolRecordActions"},
		{(*port.ToolRecordActions)(nil), "toolrecordunit", portWired,
			"tool_record.board{op=board|enabled|set_enabled}"},
		{(*port.AccountViewActions)(nil), "accountunit", portWired,
			"account.list / account.details / account.select / account.balance（显式 session_id）"},
		{(*port.WorkspaceReadActions)(nil), "workspaceunit", portWired,
			"workspace.read{op=envs|tree|count|file|diff|git_log|repos|changes|commit}（显式 session_id）"},
		{(*port.WorkItems)(nil), "workitemunit", portNextBatch,
			"当前会话形状由 WorkItemActions 适配；宽接口本身不由 Client 实现"},
		{(*port.WorkItemActions)(nil), "workitemunit", portWired,
			"显式 session_id 的 work_item 动作"},

		// —— accountunit / goalunit / referenceunit / roleunit / sshunit ——
		{(*port.Accounts)(nil), "accountunit", portNextBatch,
			"account.* 未上线（受限搬：凭据永不出主机，plan §1 #1）"},
		{(*port.AccountActions)(nil), "accountunit", portWired,
			"account.details / upsert / delete / window（显式 session_id）"},
		{(*port.Goals)(nil), "goalroute", portNeverBound,
			"GUI 当前会话绑定由本地 DriverView 适配；线上显式会话形状是 GoalActions"},
		{(*port.GoalActions)(nil), "goalroute", portWired,
			"goal.pause / goal.continue（显式 session_id）"},
		{(*port.References)(nil), "referenceunit", portNeverBound,
			"线上显式会话形状是 ReferenceActions"},
		{(*port.ReferenceActions)(nil), "referenceunit", portWired,
			"reference.tool_result"},
		{(*port.RoleSessionReader)(nil), "roleunit", portNeverBound,
			"线上显式会话形状是 RoleSessionActions"},
		{(*port.RoleSessionActions)(nil), "roleunit", portWired,
			"role_session.read"},

		// —— subagentunit ——
		{(*port.Subagents)(nil), "subagentunit", portWired, "execution.subagent_list"},
		{(*port.SubagentInspector)(nil), "subagentunit", portNeverBound,
			"GUI 内部详情/清理面：ClearTree 是写面、板上没有 execution.subagent_clear"},

		// —— 永不过界（plan §1 的四个"不搬"）——
		{(*port.Completion)(nil), "—", portNeverBound,
			"本地输入补全，永不过界（plan §1 #5）"},
		{(*port.Submitter)(nil), "—", portNeverBound,
			"'当前视图会话'是前端本地状态，永不过界（plan §1 #17）"},
		{(*port.Prompts)(nil), "—", portNeverBound,
			"私有指令前缀不得下发，永不过界（plan §1 #20）"},
		{(*port.PerfReader)(nil), "—", portNeverBound,
			"本机进程指标，永不过界（plan §1 #21）"},
	}
}

// driverPortGrades 是 D7 逐格定性在判据侧的副本（与 boot 的分级表逐格对照）。
var driverPortGrades = map[string]portLevel{
	"Catalog":               portCritical,
	"Reads":                 portCritical,
	"EventReads":            portOptional,
	"Turns":                 portCritical,
	"Answers":               portCritical,
	"Observations":          portCritical,
	"Lifecycle":             portOptional,
	"Orphans":               portOptional,
	"Residency":             portOptional,
	"Subagents":             portOptional,
	"GoalActions":           portOptional,
	"ToolRecordActions":     portOptional,
	"ReferenceActions":      portOptional,
	"RoleSessionActions":    portOptional,
	"AccountViewActions":    portOptional,
	"WorkspaceReadActions":  portOptional,
	"Queue":                 portOptional,
	"MessageEdit":           portOptional,
	"Conversation":          portOptional,
	"HistorySearchActions":  portOptional,
	"SwitchActions":         portOptional,
	"RoleSettings":          portOptional,
	"WorkspaceWriteActions": portOptional,
	"MediaActions":          portOptional,
	"WorkItemActions":       portOptional,
	"ScheduledTaskActions":  portOptional,
	"SessionSubmitter":      portOptional,
	"AccountActions":        portOptional,
	"SessionForker":         portOptional,
	"SessionDeleter":        portOptional,
	"SessionArchiver":       portOptional,
	"SessionMetaWriter":     portOptional,
	"Dots":                  portOptional,
	"DotActions":            portOptional,
	"DotPointers":           portOptional,
	"DotChatSessions":       portOptional,
	"DotTaskBoard":          portOptional,
	"PromptOptimizer":       portOptional,
	"Telemetry":             portOptional,
	"ToolCapabilities":      portOptional,
	"BrowserProjection":     portOptional,
}

// TestDriverPortsLedgerMatchesWiring 钉住台账与现场的三向一致：
// 聚合体字段、线上实现、台账状态三者必须同对同错。
func TestDriverPortsLedgerMatchesWiring(t *testing.T) {
	portsType := reflect.TypeOf(boot.DriverPorts{})
	fields := make(map[reflect.Type]string, portsType.NumField())
	for index := 0; index < portsType.NumField(); index++ {
		field := portsType.Field(index)
		fields[field.Type] = field.Name
	}
	clientType := reflect.TypeOf((*hubclient.Client)(nil))

	seen := make(map[string]struct{}, len(portLedger()))
	wired := 0
	for _, row := range portLedger() {
		ifaceType := reflect.TypeOf(row.iface).Elem()
		if ifaceType.Kind() != reflect.Interface {
			t.Fatalf("台账里的 %s 不是接口类型（举证材料本身错了）", ifaceType)
		}
		name := ifaceType.Name()
		if _, duplicated := seen[name]; duplicated {
			t.Fatalf("%s 在台账里出现了两次（一格一行，重复行会让另一行静默失效）", name)
		}
		seen[name] = struct{}{}
		if strings.TrimSpace(row.reason) == "" {
			t.Errorf("%s：台账没写理由（接/不接都要能被人复核）", name)
		}
		if row.status != portWired && row.unit == "" {
			t.Errorf("%s：未接线的格子也要点名 unit（不接也要说清它归属哪里）", name)
		}

		fieldName, hasField := fields[ifaceType]
		implements := clientType.Implements(ifaceType)
		switch row.status {
		case portWired:
			wired++
			delete(fields, ifaceType)
			if !hasField {
				t.Errorf("%s 记的是已接线（%s），但 boot.DriverPorts 没有这一格："+
					"驱动取不到这一面，等于它没接线", name, row.reason)
			}
			if !implements {
				t.Errorf("%s 记的是已接线，但 *hubclient.Client 没实现它："+
					"字段即装饰（D17 禁止），要么补线上实现，要么把台账改成未接线", name)
			}
		case portNextBatch, portNeverBound:
			statusWord := "下批接"
			if row.status == portNeverBound {
				statusWord = "不接"
			}
			if hasField {
				t.Errorf("%s 记的是%s（%s），但 boot.DriverPorts 已经有字段 %s："+
					"字段存在而没人读就是装饰（plan §5.2-4）。要接就同批接线 + 定性（关键/边缘）+ 改台账",
					name, statusWord, row.reason, fieldName)
			}
			if implements {
				t.Errorf("%s 记的是%s（%s），但 *hubclient.Client 已经实现了它："+
					"线上实现出现了，必须同批加字段 + 分级卡 + 改这张台账（这条红就是要它红）",
					name, statusWord, row.reason)
			}
		}
	}
	if len(fields) != 0 {
		unaccounted := make([]string, 0, len(fields))
		for ifaceType, fieldName := range fields {
			unaccounted = append(unaccounted, fieldName+"("+ifaceType.Name()+")")
		}
		t.Errorf("boot.DriverPorts 里有没入账的字段：%v（每个字段都必须在台账里有一行）", unaccounted)
	}
	if wired != portsType.NumField() {
		t.Fatalf("台账说已接线 %d 格，聚合体有 %d 个字段（上下限一致才算对账）",
			wired, portsType.NumField())
	}
	t.Logf("driver/port %d 个接口：已接线 %d 格 / 下批接 %d 格 / 不接 %d 格",
		len(portLedger()), wired,
		countStatus(portNextBatch), countStatus(portNeverBound))
}

// countStatus 数台账里某个状态的格数（只为日志可读，不参与判定）。
func countStatus(status portWireStatus) int {
	count := 0
	for _, row := range portLedger() {
		if row.status == status {
			count++
		}
	}
	return count
}

// TestDriverPortsGradingCoversEveryField 钉住"每一格都定性了，而且定性是两份一致"：
// 聚合体字段 ⇔ 分级表里的名字（关键/边缘各一份），并且与 boot 的分级表逐格一致。
func TestDriverPortsGradingCoversEveryField(t *testing.T) {
	portsType := reflect.TypeOf(boot.DriverPorts{})
	empty := boot.DriverPorts{}

	reported := make(map[string]portLevel, portsType.NumField())
	for _, entry := range empty.Critical() {
		reported[gradeNameOf(t, entry)] = portCritical
	}
	for _, entry := range empty.Optional() {
		name := gradeNameOf(t, entry)
		if _, duplicated := reported[name]; duplicated {
			t.Fatalf("%s 同时出现在关键与边缘两份报告里（两份报告必须是两个集合）", name)
		}
		reported[name] = portOptional
	}

	for index := 0; index < portsType.NumField(); index++ {
		fieldName := portsType.Field(index).Name
		want, graded := driverPortGrades[fieldName]
		if !graded {
			t.Fatalf("%s：聚合体有这一格但判据侧没有定性（关键/边缘必须逐格标，D7）", fieldName)
		}
		got, said := reported[strings.ToLower(fieldName)]
		if !said {
			t.Fatalf("%s：boot 的 Critical()/Optional() 都没报这一格——加字段忘了加分级卡", fieldName)
		}
		if got != want {
			t.Fatalf("%s 的定性与判据侧不一致（boot 报 %v，判据侧要 %v）", fieldName, got, want)
		}
	}
	if len(reported) != portsType.NumField() {
		t.Fatalf("分级报告 %d 格 vs 聚合体字段 %d：分级表里有对不上字段的格", len(reported), portsType.NumField())
	}
	// 关键面钉死为 plan §4 那五条：多一格会把边缘当关键（拒绝启动），少一格会把关键当边缘（静默降级）。
	critical := make([]string, 0, 5)
	for name, level := range reported {
		if level == portCritical {
			critical = append(critical, name)
		}
	}
	if len(critical) != 5 {
		t.Fatalf("关键格必须是 plan §4 的那 5 条，实得 %d 条：%v", len(critical), critical)
	}
	for _, name := range []string{"catalog", "reads", "turns", "answers", "observations"} {
		if level, ok := reported[name]; !ok || level != portCritical {
			t.Fatalf("%q 必须是关键格（plan §4），实得 %v/%v", name, level, ok)
		}
	}
}

// gradeNameOf 取"名字（unit：缺了怎样）"这句话里的名字部分。
func gradeNameOf(t *testing.T, entry string) string {
	t.Helper()
	name, _, found := strings.Cut(entry, "（")
	if !found || name == "" {
		t.Fatalf("分级报告的一格没带人话原因：%q（装配期只看得见这条消息）", entry)
	}
	return name
}
