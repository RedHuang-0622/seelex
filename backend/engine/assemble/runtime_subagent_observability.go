package assemble

// runtime_subagent_observability.go —— 子代理**可观测性**读面：详情读数 + 活性判据的输入。
//
// 为什么独立成文件：子代理详情那一格要折出**活性三态**（live / unobserved / dead），
// 判据唯一一份在 backend/multiagent/subagent/liveness.go（ResolveLiveness）。
// 本文件只做两件事，且都不含判据：
//  ① 把读数算好（会话是否可见 / 记录是否说在跑 / 树与任务是否已终态 / 子进程是否还活着）；
//  ② 把结论折成 wire 上的恢复态词（live / cold / interrupted / missing / unobserved）。
//
// 旧口径把「本进程看不到它的内容」折成「已中断」：跨进程派发的子代理**从不**注册会话，
// 父进程于是永远看不到它的内容，正在跑的事被误报成中断——用户看到的是假的"已停"。
// 现在「看不到」与「已停」分成两格：看不到只说 unobserved（在跑，内容不在本进程），
// 只有**确凿证据**表明它停了才说 interrupted。

import (
	"errors"
	"fmt"
	"strings"

	subagentsession "github.com/RedHuang-0622/seelex/backend/multiagent/subagent"
	"github.com/RedHuang-0622/seelex/backend/workunit"
	"github.com/RedHuang-0622/seelex/contract/dto"
	storeworkunit "github.com/RedHuang-0622/seelex/store/workunit"
)

// subagentConversationRecords 读子代理会话详情。
//
// recovery 那一格走**活性三态的唯一判据**（backend/multiagent/subagent/liveness.go 的
// ResolveLiveness）：live（本进程有它的内容通道）/ unobserved（记录说在跑，但内容不在
// 本进程，且没有任何"已停"证据）/ dead（有确凿证据表明它已停）。
//
// 旧口径把「本进程看不到它的内容」折成「已中断」——跨进程派发的子代理**从不**注册
// 会话，父进程于是永远看不到它的内容，正在跑的事被误报成中断。
func (r *Runtime) subagentConversationRecords(ref dto.ConversationSessionRef) ([]dto.ConversationRecord, string, dto.SessionRecoveryState, error) {
	nodeID := strings.TrimSpace(ref.SessionID)
	if nodeID == "" {
		return nil, "", dto.RecoveryMissing, errors.New("conversation: subagent session ID is required")
	}
	history, live := r.subagentSessions.Conversation(nodeID)
	record, hasRecord := r.loadSubagentRecord(ref.MainSessionID, nodeID)
	liveness := subagentsession.ResolveLiveness(r.subagentLivenessEvidence(nodeID, live, record, hasRecord))
	recovery := dto.RecoveryMissing
	status := ""
	switch {
	case liveness == subagentsession.LivenessLive:
		// 内容通道在本进程：正常展示实时内容。
		recovery = dto.RecoveryLive
		// "live" 这个对外词只在契约里定义一次（dto.SessionRecoveryState 的 live 一格），
		// 这里引它而不是再写一份字面量（状态词词表纪律）。
		status = string(dto.RecoveryLive)
	case !hasRecord:
		// 没有记录也没有内容通道：如实说"无记录"（不是冷恢复，更不是中断）。
		recovery = dto.RecoveryMissing
	case liveness == subagentsession.LivenessUnobserved:
		// 记录说在跑、内容不在本进程、无"已停"证据：在跑，只是看不见。
		history = record.History
		status = record.Status
		recovery = dto.RecoveryUnobserved
	default:
		// dead：有确凿证据表明它已停。记录说在跑 → 中断；记录已是终态 → 冷恢复。
		history = record.History
		status = record.Status
		if workunit.InFlight(record.Status) {
			recovery = dto.RecoveryInterrupted
		} else {
			recovery = dto.RecoveryCold
		}
	}
	records := conversationRecordsFromHistory(history)
	if hasRecord {
		records = ensureSystemRecord(records, r.subagentConversationPrompt(nodeID, record))
	}
	if hasRecord && recovery != dto.RecoveryLive {
		records = prependRecoveryNote(records, record, workunit.KindSubagent)
	}
	for index, stage := range r.subagentSessions.StageLogs(nodeID) {
		records = append(records, dto.ConversationRecord{
			ID: fmt.Sprintf("stage:%d", index+1), Kind: dto.ConversationRecordStage,
			Content: stage.Stage, Reasoning: stage.Preview,
		})
	}
	return records, status, recovery, nil
}

// subagentLivenessEvidence 采集子代理活性判据的**输入**（每一格都是已算好的读数）。
//
// 判据本身只有一份（backend/multiagent/subagent/liveness.go 的 ResolveLiveness）；
// 本层只负责把读数算好交进去——因此这里不另写"什么算终态/什么算在跑"的折法，
// 只调用既有判据（workunit.InFlight 与 dto 的状态枚举）。
func (r *Runtime) subagentLivenessEvidence(nodeID string, sessionVisible bool, record storeworkunit.Record, hasRecord bool) subagentsession.LivenessEvidence {
	return subagentsession.LivenessEvidence{
		SessionVisible: sessionVisible,
		RecordInFlight: hasRecord && workunit.InFlight(record.Status),
		TreeTerminal:   r.subagentTreeTerminal(nodeID),
		TaskTerminal:   r.subagentTaskTerminal(nodeID),
		ProcessAlive:   r.subagentProcessAlive(nodeID),
	}
}

// subagentTreeTerminal 报告子代理**树节点**是否已终态（读面 = 子代理树只读投影）。
//
// 树是进程内内存态：跨进程派发的子代理也会被登记进来（EnsureNode），所以它能回答
// "这一件收口了没有"。节点不在树上 = 树这一格没有证据（**不是**"已停"）。
func (r *Runtime) subagentTreeTerminal(nodeID string) bool {
	if r == nil || r.subagentTree == nil {
		return false
	}
	node := findSubagentTreeNodeByID(r.SubAgentTree(), nodeID)
	if node == nil {
		return false
	}
	switch node.Status {
	case dto.SubAgentDone, dto.SubAgentFailed, dto.SubAgentInterrupted:
		return true
	default:
		return false
	}
}

// findSubagentTreeNodeByID 在子代理树投影里递归找节点。
//
// 为什么像 application/execution/subagentview 的那份却不并：那是**应用层**的读面，
// 本处在**引擎层**——引擎不能反向 import 应用（依赖方向单向）。两份都是"在同一棵
// 投影树里按 id 找节点"，语义相同，因此共用同一份投影，不共用同一份函数。
func findSubagentTreeNodeByID(nodes []dto.SubAgentTreeNode, nodeID string) *dto.SubAgentTreeNode {
	for index := range nodes {
		node := &nodes[index]
		if node.ID == nodeID {
			return node
		}
		if found := findSubagentTreeNodeByID(node.Children, nodeID); found != nil {
			return found
		}
	}
	return nil
}

// subagentTaskTerminal 报告**任务表**里这个子代理的行是否已终态。
//
// 行由既有写点建（backend/tool/fork 的 TaskAddFor、application/execution/table 的
// syncSubagentTask），认领方式 = Phase=subagent + SourceID=节点 id；这里只读，不建行。
func (r *Runtime) subagentTaskTerminal(nodeID string) bool {
	if r == nil || r.tasks == nil {
		return false
	}
	for _, record := range r.tasks.Snapshot() {
		if record.Phase != dto.TaskPhaseSubagent || record.SourceID != nodeID {
			continue
		}
		switch record.Status {
		case dto.TaskCompleted, dto.TaskFailed, dto.TaskInterrupted:
			return true
		default:
			return false
		}
	}
	return false
}

// subagentProcessAlive 读子代理**子进程**的存活读数（窄端口 workunit.SubsessionLivenessPort）。
//
// 端口由装配层实现（boot/sessiondapp 的活进程登记簿）；执行面**不假设**它一定在：
// 未装配 = nil（读不到），判据据此回落 unobserved——读不到 ≠ 已停。
func (r *Runtime) subagentProcessAlive(nodeID string) *bool {
	spawner := r.currentSubsessionSpawner()
	if spawner == nil {
		return nil
	}
	port, ok := spawner.(workunit.SubsessionLivenessPort)
	if !ok {
		return nil
	}
	alive := port.SubagentAlive(nodeID)
	return &alive
}
