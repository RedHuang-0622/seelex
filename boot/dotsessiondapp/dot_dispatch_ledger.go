package dotsessiondapp

// dot_dispatch_ledger.go —— B7：dot 管家的下级会话端口（registry.ChildSessions）
// 的**派工账本实现**。
//
// 判据（plan §4.9 B7 / §6.5 裁决 4、6、16）：dot 管家与 agent 使用同一套
// session_spawn / job_send / job_list / job_output / job_kill / job_close；差别只在
// 端口实现——agent 读 hub 图索引，dot 读自己的派工账本。dot 的下级关系**不并进
// 会话图**：Worker 是顶层 session，创建走既有派工路径（hub 建档 + turn.on），
// 不带 parents、不写拓扑表。
//
// 清单只有一个来源：`dot.dispatch.list`（store/dot 的派工账本是唯一事实）。
// 本文件不扫会话目录、不读拓扑表，也不写第二份 Worker 名册。
//
// 所有方法在账本缺失 / Worker 不存在时显式报错，不静默成功。

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	assemble "github.com/RedHuang-0622/seelex/backend/engine/assemble"
	toolreg "github.com/RedHuang-0622/seelex/backend/tool/registry"
	"github.com/RedHuang-0622/seelex/boot/sessiondapp"
	"github.com/RedHuang-0622/seelex/contract/dto"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
	seetelemetry "github.com/RedHuang-0622/seelex/internal/telemetry"
	storedot "github.com/RedHuang-0622/seelex/store/dot"
)

// dotLedgerPollInterval 是 job_output 有界等待的轮询间隔（与 hub 适配器同一口径，
// plan §5.3：700ms；等待期间不持任何会话锁）。
const dotLedgerPollInterval = 700 * time.Millisecond

// dotLedgerConfig 是派工账本适配器的装配输入。
type dotLedgerConfig struct {
	dotID       string
	sessionID   string
	workspaceID string
	pipePath    string
	stateDir    string
	dataRoot    string
	// link 是包内测试缝（生产恒 nil：由 pipePath/stateDir/sessionID 懒拨号）。
	link *stewardBoardLink
}

// dotLedgerChildSessions 实现 toolreg.ChildSessions：清单来自派工账本。
type dotLedgerChildSessions struct {
	cfg  dotLedgerConfig
	link *stewardBoardLink
}

// 编译期钉子：结构满足消费者定义的端口（实现留在装配处）。
var _ toolreg.ChildSessions = (*dotLedgerChildSessions)(nil)

func newDotLedgerChildSessions(cfg dotLedgerConfig) *dotLedgerChildSessions {
	link := cfg.link
	if link == nil && strings.TrimSpace(cfg.pipePath) != "" {
		link = &stewardBoardLink{
			dotID:     cfg.dotID,
			pipePath:  cfg.pipePath,
			stateDir:  cfg.stateDir,
			sessionID: cfg.sessionID,
		}
	}
	return &dotLedgerChildSessions{cfg: cfg, link: link}
}

func (c *dotLedgerChildSessions) board() (*stewardBoardLink, error) {
	if c == nil || c.link == nil {
		return nil, errors.New("dot 派工账本：上行通道未装配（本进程无板可连）")
	}
	if strings.TrimSpace(c.cfg.dotID) == "" {
		return nil, errors.New("dot 派工账本：缺少 Dot 身份（无法定位自己的看板）")
	}
	return c.link, nil
}

// dispatchRecords 读一次派工账本（`dot.dispatch.list`，不消费未读交付）。
func (c *dotLedgerChildSessions) dispatchRecords(ctx context.Context) ([]dto.TaskDispatchKVView, error) {
	link, err := c.board()
	if err != nil {
		return nil, err
	}
	raw, err := link.call(ctx, contracthub.MethodDotDispatchList, contracthub.DotDispatchListParams{DotID: c.cfg.dotID})
	if err != nil {
		return nil, fmt.Errorf("dot 派工账本不可读: %w", err)
	}
	var result contracthub.DotDispatchListResult
	if err := json.Unmarshal([]byte(raw), &result); err != nil {
		return nil, fmt.Errorf("dot 派工账本回执无法解析: %w", err)
	}
	return result.Records, nil
}

// findLedgerWorker 在账本里定位一个 Worker（唯一判据：会话号）。
func findLedgerWorker(records []dto.TaskDispatchKVView, sessionID string) (dto.TaskDispatchKVView, dto.WorkerAssignmentView, bool) {
	sessionID = strings.TrimSpace(sessionID)
	for _, record := range records {
		for _, worker := range record.Workers {
			if strings.TrimSpace(worker.WorkerSessionID) == sessionID {
				return record, worker, true
			}
		}
	}
	return dto.TaskDispatchKVView{}, dto.WorkerAssignmentView{}, false
}

// ledgerWorkerTitle 是行标题：工种优先，其次指令摘要（账本里没有会话标题列）。
func ledgerWorkerTitle(record dto.TaskDispatchKVView, worker dto.WorkerAssignmentView) string {
	if role := strings.TrimSpace(worker.RoleID); role != "" {
		return role
	}
	return strings.TrimSpace(record.InstructionSummary)
}

// ledgerWorkerLastTurn 把账本状态折成"最近回合终态"；running / blocked 不是终态。
func ledgerWorkerLastTurn(status string) string {
	switch status {
	case storedot.WorkerDone:
		return dto.TurnCompleted.String()
	case storedot.WorkerFailed:
		return dto.TurnFailed.String()
	case storedot.WorkerCancelled, storedot.WorkerInterrupted:
		return dto.TurnInterrupted.String()
	default:
		return ""
	}
}

// ledgerWorkerAsyncState 是 job_output 报出去的状态词（dto.AsyncState 的五个词）。
func ledgerWorkerAsyncState(status string) string {
	switch status {
	case storedot.WorkerRunning:
		return dto.AsyncStateRunning.String()
	case storedot.WorkerDone:
		return dto.AsyncStateDone.String()
	case storedot.WorkerFailed:
		return dto.AsyncStateFailed.String()
	case storedot.WorkerCancelled, storedot.WorkerInterrupted:
		return dto.AsyncStateKilled.String()
	default:
		// blocked_permission 是等人类授权的驻留态：既不是 running 也不是终态，
		// 不认识就如实报 unknown，不冒充在跑。
		return dto.AsyncStateUnknown.String()
	}
}

// ledgerWorkerTerminal 判定 Worker 是否已终态（blocked_permission 可续跑，不算终态）。
func ledgerWorkerTerminal(status string) bool {
	switch status {
	case storedot.WorkerDone, storedot.WorkerFailed,
		storedot.WorkerCancelled, storedot.WorkerInterrupted:
		return true
	default:
		return false
	}
}

// List 读派工账本，把每个 Worker 映射成作业表的一行。
// 账本为空 = 本 Dot 名下没有 Worker（空表是事实，不是错误）；账本不可读才报错。
func (c *dotLedgerChildSessions) List(ctx context.Context) ([]toolreg.ChildSession, error) {
	records, err := c.dispatchRecords(ctx)
	if err != nil {
		return nil, err
	}
	children := make([]toolreg.ChildSession, 0, len(records))
	for _, record := range records {
		for _, worker := range record.Workers {
			if strings.TrimSpace(worker.WorkerSessionID) == "" {
				continue
			}
			children = append(children, toolreg.ChildSession{
				SessionID:     worker.WorkerSessionID,
				Title:         ledgerWorkerTitle(record, worker),
				Status:        worker.Status,
				LastTurnState: ledgerWorkerLastTurn(worker.Status),
			})
		}
	}
	return children, nil
}

// Spawn 复用既有派工路径建 Worker：`dot.dispatch.create` 在板侧建档（顶层
// session，不带 parents、不写会话图）并投递首回合。返回 Worker 的会话句柄。
//
// 账本没有 Agent Profile / 工具策略列，session_spawn 的 profile/tools_policy 在
// dot 侧不生效（Worker 按目标项目缺省装配）；目标工作区取本会话绑定的工作区，
// 未绑定时显式报错并指回 dot_dispatch_workers（它带 target_workspace_id）。
func (c *dotLedgerChildSessions) Spawn(ctx context.Context, req toolreg.SpawnRequest) (toolreg.ChildSession, error) {
	link, err := c.board()
	if err != nil {
		return toolreg.ChildSession{}, err
	}
	title := strings.TrimSpace(req.Title)
	if title == "" {
		return toolreg.ChildSession{}, errors.New("session_spawn: title 不能为空")
	}
	input := strings.TrimSpace(req.Input)
	if input == "" {
		return toolreg.ChildSession{}, errors.New("session_spawn: input 不能为空（首个回合正文）")
	}
	keySession, keyMessage := dispatchKeyAnchorFromContext(ctx)
	if keySession == "" || keyMessage == "" {
		return toolreg.ChildSession{}, errors.New("session_spawn: 无法定位指令锚点（本回合不在聊天会话里或没有提交身份）；" +
			"dot 派发必须在人类指令的聊天回合内进行")
	}
	workspaceID := strings.TrimSpace(c.cfg.workspaceID)
	if workspaceID == "" {
		return toolreg.ChildSession{}, errors.New("session_spawn: 无法确定 Worker 的目标工作区（本会话未绑定工作区）；" +
			"请用 dot_dispatch_workers 显式指定 target_workspace_id")
	}
	raw, err := link.call(ctx, contracthub.MethodDotDispatchCreate, contracthub.DotDispatchCreateParams{
		OwnerDotID:         c.cfg.dotID,
		KeySessionID:       keySession,
		KeyMessageID:       keyMessage,
		InstructionSummary: title,
		Workers: []contracthub.DotDispatchWorkerSpec{{
			TargetWorkspaceID: workspaceID,
			TaskPrompt:        input,
		}},
	})
	if err != nil {
		return toolreg.ChildSession{}, fmt.Errorf("session_spawn: %w", err)
	}
	var created contracthub.DotDispatchCreateResult
	if err := json.Unmarshal([]byte(raw), &created); err != nil {
		return toolreg.ChildSession{}, fmt.Errorf("session_spawn: 派工回执无法解析: %w", err)
	}
	if len(created.Record.Workers) == 0 || strings.TrimSpace(created.Record.Workers[0].WorkerSessionID) == "" {
		return toolreg.ChildSession{}, errors.New("session_spawn: 派工回执没有 Worker 会话号")
	}
	worker := created.Record.Workers[0]
	if ledgerWorkerTerminal(worker.Status) {
		return toolreg.ChildSession{}, fmt.Errorf("session_spawn: Worker %q 未能启动（账本状态 %s）",
			worker.WorkerSessionID, worker.Status)
	}
	return toolreg.ChildSession{
		SessionID:     worker.WorkerSessionID,
		Title:         title,
		Status:        worker.Status,
		LastTurnState: ledgerWorkerLastTurn(worker.Status),
	}, nil
}

// Send 投一条 turn.on（Worker 自己的宿主跑下一轮）；与 dot_resume_worker 共用
// sendDispatchWorkerCommand（撞权限墙时它拒绝并要求人类同意锚点）。
func (c *dotLedgerChildSessions) Send(ctx context.Context, sessionID, text string) error {
	link, err := c.board()
	if err != nil {
		return err
	}
	_, err = sendDispatchWorkerCommand(ctx, link, c.cfg.dotID, sessionID, text, "", "")
	return err
}

// Output 读一个 Worker 的最近回复：状态来自账本，正文来自既有读面
// `session.snapshot`（最近一条 assistant 行）。正文拿不到时留空，不伪造。
func (c *dotLedgerChildSessions) Output(ctx context.Context, sessionID string, wait time.Duration) (toolreg.ChildSessionOutput, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	sessionID = strings.TrimSpace(sessionID)
	if sessionID == "" {
		return toolreg.ChildSessionOutput{}, errors.New("job_output: 缺少 Worker 会话号")
	}
	link, err := c.board()
	if err != nil {
		return toolreg.ChildSessionOutput{}, err
	}

	lookup := func() (toolreg.ChildSessionOutput, bool, bool, error) {
		records, listErr := c.dispatchRecords(ctx)
		if listErr != nil {
			return toolreg.ChildSessionOutput{}, false, false, listErr
		}
		record, worker, ok := findLedgerWorker(records, sessionID)
		if !ok {
			return toolreg.ChildSessionOutput{}, false, false, nil
		}
		return toolreg.ChildSessionOutput{
			SessionID: worker.WorkerSessionID,
			Title:     ledgerWorkerTitle(record, worker),
			State:     ledgerWorkerAsyncState(worker.Status),
		}, ledgerWorkerTerminal(worker.Status), true, nil
	}

	current, done, found, err := lookup()
	if err != nil {
		return toolreg.ChildSessionOutput{}, err
	}
	if !found {
		return toolreg.ChildSessionOutput{}, fmt.Errorf("job_output: Worker %q 不在派工账本里（本 Dot 名下没有这个下级）", sessionID)
	}
	if !done && wait > 0 {
		interval := dotLedgerPollInterval
		deadline := time.NewTimer(wait)
		defer deadline.Stop()
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
	waitLoop:
		for {
			select {
			case <-ctx.Done():
				break waitLoop
			case <-deadline.C:
				break waitLoop
			case <-ticker.C:
				next, finished, stillThere, pollErr := lookup()
				if pollErr != nil {
					return toolreg.ChildSessionOutput{}, pollErr
				}
				if stillThere && next.SessionID != "" {
					current = next
				}
				if finished {
					break waitLoop
				}
			}
		}
	}
	// 正文是"读面能给就给"：宿主不在线时留空，由调用方按状态判断下一步。
	if reply, replyErr := c.workerReply(ctx, link, sessionID); replyErr == nil {
		current.Reply = reply
	}
	return current, nil
}

// workerReply 从 session.snapshot 的窗口里取最近一条 assistant 正文。
func (c *dotLedgerChildSessions) workerReply(ctx context.Context, link *stewardBoardLink, sessionID string) (string, error) {
	raw, err := link.call(ctx, contracthub.MethodSessionSnapshot, contracthub.SessionSnapshotParams{SessionID: sessionID})
	if err != nil {
		return "", err
	}
	var snapshot contracthub.SessionSnapshotResult
	if err := json.Unmarshal([]byte(raw), &snapshot); err != nil {
		return "", err
	}
	for i := len(snapshot.Rows) - 1; i >= 0; i-- {
		row := snapshot.Rows[i]
		if row.Role != "assistant" {
			continue
		}
		if text := strings.TrimSpace(row.Content); text != "" {
			return row.Content, nil
		}
	}
	return "", nil
}

// Stop 是 job_kill：复用现有级联刹停路径（dot.cancel.dispatch，按 Worker 定位
// 它所属的派发单）。只停不归档。
func (c *dotLedgerChildSessions) Stop(ctx context.Context, sessionID string) error {
	return c.endWorkerDispatch(ctx, sessionID, "job_kill")
}

// Close 是 job_close：账本收口。派工账本没有归档动作，结束一张派发单的唯一
// 既有路径同样是 dot.cancel.dispatch（落 cancelled + read）。
func (c *dotLedgerChildSessions) Close(ctx context.Context, sessionID string) error {
	return c.endWorkerDispatch(ctx, sessionID, "job_close")
}

// endWorkerDispatch 是 Stop / Close 的唯一实现：按 Worker 找到派发单，经板级联收口。
func (c *dotLedgerChildSessions) endWorkerDispatch(ctx context.Context, sessionID, verb string) error {
	link, err := c.board()
	if err != nil {
		return err
	}
	records, err := c.dispatchRecords(ctx)
	if err != nil {
		return err
	}
	dispatch, _, ok := findLedgerWorker(records, sessionID)
	if !ok {
		return fmt.Errorf("%s: Worker %q 不在派工账本里（本 Dot 名下没有这个下级）", verb, sessionID)
	}
	if _, err := link.call(ctx, contracthub.MethodDotCancelDispatch, contracthub.DotCancelDispatchParams{
		ActorDotID: c.cfg.dotID,
		DispatchID: dispatch.DispatchID,
	}); err != nil {
		return fmt.Errorf("%s: %w", verb, err)
	}
	return nil
}

// registerDotChildSessionTools 把作业契约的工具面注册到纯管家运行时：dot 不装
// RegisterBuiltins，所以这套工具由本函数显式注册（与 agent 的工具面同一实现）。
func registerDotChildSessionTools(runtime *assemble.Runtime, children toolreg.ChildSessions) {
	if runtime == nil || children == nil {
		return
	}
	// 与 bash_bg / read_batch 同一开关（limits.async_exec.enabled）：关就是关，
	// 不因为 dot 的派工是跨进程的就绕开运营者的配置。
	if !sessiondapp.RuntimeLimits().AsyncExec.Enabled {
		return
	}
	router := toolreg.NewRouter(toolreg.Deps{
		RegisterTool:              runtime.RegisterTool,
		SessionKey:                seetelemetry.SessionIDFromContext,
		AsyncExecEnabled:          true,
		RegisterChildSessionTools: true,
		ChildSessions:             children,
	})
	router.RegisterJobVerbTools()
	router.RegisterChildSessionTools()
}

// dotChildSessionPortsFactory 是组合根注入给 sessiond 内核的工厂：dot-session
// 角色装配时把下级会话端口落到派工账本上。Milestones 为空——dot 没有拓扑表，
// 带里程碑的 session_spawn 会在工具层的里程碑闸门显式失败。
func dotChildSessionPortsFactory(input sessiondapp.DotChildSessionPortInput) (sessiondapp.DotChildSessionPorts, error) {
	ledger := newDotLedgerChildSessions(dotLedgerConfig{
		dotID:       input.DotID,
		sessionID:   input.SessionID,
		workspaceID: input.WorkspaceID,
		pipePath:    input.PipePath,
		stateDir:    input.StateDir,
		dataRoot:    input.DataRoot,
	})
	return sessiondapp.DotChildSessionPorts{Children: ledger}, nil
}

// sendDispatchWorkerCommand 是 dot 向 Worker 发指令的**唯一实现**：job_send
// （端口 Send）与 dot_resume_worker 都到这里。
//
//   - consentMessageID 非空 = 人类同意锚点续跑：直接走既有 dot.resume.worker，
//     锚点存在性与人类性由板侧唯一判据校验（本函数不复制判据）；
//   - 否则查账本：Worker 处于 blocked_permission 就拒绝并指回 dot_resume_worker
//     （不绕过人类同意）；其余状态投 turn.on。
func sendDispatchWorkerCommand(ctx context.Context, link *stewardBoardLink, dotID, workerSessionID, text, consentMessageID, mandateUpgrade string) (string, error) {
	workerSessionID = strings.TrimSpace(workerSessionID)
	if workerSessionID == "" {
		return "", errors.New("Worker 会话号不能为空")
	}
	if link == nil {
		return "", errors.New("上行通道未装配（本进程无板可连）")
	}
	dotID = strings.TrimSpace(dotID)
	if dotID == "" {
		return "", errors.New("缺少 Dot 身份（无法定位派工账本）")
	}
	if consent := strings.TrimSpace(consentMessageID); consent != "" {
		return link.call(ctx, contracthub.MethodDotResumeWorker, contracthub.DotResumeWorkerParams{
			ActorDotID:       dotID,
			WorkerSessionID:  workerSessionID,
			ConsentMessageID: consent,
			MandateUpgrade:   strings.TrimSpace(mandateUpgrade),
		})
	}
	if strings.TrimSpace(text) == "" {
		return "", errors.New("job_send 需要 text")
	}
	raw, err := link.call(ctx, contracthub.MethodDotDispatchList, contracthub.DotDispatchListParams{DotID: dotID})
	if err != nil {
		return "", fmt.Errorf("dot 派工账本不可读: %w", err)
	}
	var listed contracthub.DotDispatchListResult
	if err := json.Unmarshal([]byte(raw), &listed); err != nil {
		return "", fmt.Errorf("dot 派工账本回执无法解析: %w", err)
	}
	_, worker, ok := findLedgerWorker(listed.Records, workerSessionID)
	if !ok {
		return "", fmt.Errorf("Worker %q 不在派工账本里（本 Dot 名下没有这个下级）", workerSessionID)
	}
	if worker.Status == storedot.WorkerBlockedPermission {
		return "", fmt.Errorf("Worker %q 撞权限墙（blocked_permission）：必须取得人类同意后用 dot_resume_worker "+
			"携带 consent_message_id 续跑，job_send 不能绕过这个锚点", workerSessionID)
	}
	return link.call(ctx, contracthub.MethodTurnOn, contracthub.TurnOnParams{
		SessionID: workerSessionID,
		Input:     contracthub.HostInput{Text: text},
	})
}
