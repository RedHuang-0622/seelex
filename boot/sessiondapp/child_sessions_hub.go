package sessiondapp

// child_sessions_hub.go —— 下级会话作业端口（registry.ChildSessions / Milestones）
// 在 sessiond 宿主侧的适配器（B6-2）。
//
// 领域归属（plan §4.8）：作业契约在 backend/tool/registry；"我名下有哪些下级"的判据
// 在 hub 的图索引。本文件只是**装配处**的实现：把端口动作翻译成 hub RPC，不定义第二套
// 下级清单——List 只读 `execution.subagent_list`，不扫 store、不读拓扑表。
//
// 两个绑定点，都在宿主寄存器之后才有：
//   - hub 客户端：`RunHost` 完成 host.register 之后由 Serve 的 AfterRegister 绑定；
//   - 拓扑表：装配打开 store 之后绑定（里程碑读写只落在本会话自己的拓扑表）。
//
// 未绑定时所有方法显式回错，不静默成功：作业表不该把"没连上板"显示成"有下级"。
//
// 等待语义（plan §5.3）：Output 以 700ms 轮询并在到期前反复读列表；等待期间**不持任何
// 会话锁**，也不在上级进程里跑下级回合——它只读 hub 的投影。

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	toolreg "github.com/RedHuang-0622/seelex/backend/tool/registry"
	"github.com/RedHuang-0622/seelex/contract/dto"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
	contractport "github.com/RedHuang-0622/seelex/contract/port"
	"github.com/RedHuang-0622/seelex/store/sessiontopology"
)

// 编译期钉子：适配器结构满足 registry 的两个端口（实现留在装配处，契约在消费方）。
//
// 两个端口各自声明了 `List(ctx)`，返回类型不同——同一个 Go 类型无法同时满足两者，
// 所以适配器拆成两个结构，共享同一份绑定（sessiondapp 负责把两者一起注入 Deps）。
var (
	_ toolreg.ChildSessions          = (*childSessionHub)(nil)
	_ toolreg.ChildSessionReconciler = (*childSessionHub)(nil)
	_ toolreg.Milestones             = (*childMilestonesHub)(nil)
)

// childOutputPollInterval 是 job_output 有界等待的轮询间隔（plan §5.3）。
const childOutputPollInterval = 700 * time.Millisecond

// hubCaller 是本适配器实际用到的窄连接面（hostlink.Conn 结构满足它；测试用替身）。
type hubCaller interface {
	Call(method string, params, out any) error
}

// childSessionPorts 是 runSessionAssemblyWithScope 的装配输入：两个可选端口 + 角色开关。
// 零值 = 本角色不管理下级会话（工具面不注册、端口为 nil）。
type childSessionPorts struct {
	Children         toolreg.ChildSessions
	Milestones       toolreg.Milestones
	RegisterTools    bool
	TopologyRouter   contractport.TopologyRouter
	TopologyLogs     contractport.TopologyLogReader
	TopologySelfNode func(context.Context) dto.TopologyNode
}

// childSessionHub 把一个会话进程的作业端口落到 hub 与自己的拓扑表上。
type childSessionHub struct {
	sessionID string
	pollEvery time.Duration
	warn      func(string)

	mu     sync.RWMutex
	caller hubCaller
	topo   *sessiontopology.Store
	// projectID 是本会话的项目作用域（拓扑表按项目 + 会话寻址）。
	projectID string
}

func newChildSessionHub(sessionID string) *childSessionHub {
	return &childSessionHub{sessionID: strings.TrimSpace(sessionID), pollEvery: childOutputPollInterval}
}

// BindHub 绑定宿主连接（host.register 之后）。重复绑定以最后一次为准。
func (c *childSessionHub) BindHub(caller hubCaller) {
	c.mu.Lock()
	c.caller = caller
	c.mu.Unlock()
}

// BindTopology 绑定本会话的拓扑表与项目作用域（装配打开 store 之后）。
func (c *childSessionHub) BindTopology(store *sessiontopology.Store, projectID, sessionID string) {
	c.mu.Lock()
	c.topo = store
	c.projectID = strings.TrimSpace(projectID)
	if id := strings.TrimSpace(sessionID); id != "" {
		c.sessionID = id
	}
	c.mu.Unlock()
}

// SetWarn 接上警告口（nil = 丢弃；程序化装配不该因为没给 stderr 就 panic）。
func (c *childSessionHub) SetWarn(warn func(string)) {
	c.mu.Lock()
	c.warn = warn
	c.mu.Unlock()
}

func (c *childSessionHub) hub() (hubCaller, error) {
	c.mu.RLock()
	caller := c.caller
	c.mu.RUnlock()
	if caller == nil {
		return nil, errors.New("下级会话端口尚未连接 hub（宿主尚未完成 host.register）")
	}
	return caller, nil
}

func (c *childSessionHub) topology() (*sessiontopology.Store, string, error) {
	store, projectID, _, err := c.topologySession()
	return store, projectID, err
}

func (c *childSessionHub) topologySession() (*sessiontopology.Store, string, string, error) {
	c.mu.RLock()
	store := c.topo
	projectID := c.projectID
	sessionID := c.sessionID
	c.mu.RUnlock()
	// projectID == "" 是未绑定项目的合法作用域（store/layout 固定哈希到
	// project-e3b0c44298fc1c14），因此这里只要求 store 与 sessionID 非空。
	if store == nil || sessionID == "" {
		return nil, "", "", errors.New("下级会话端口尚未绑定本会话的拓扑表（会话作用域不可用）")
	}
	return store, projectID, sessionID, nil
}

func (c *childSessionHub) workspaceID() string {
	c.mu.RLock()
	projectID := c.projectID
	c.mu.RUnlock()
	return strings.TrimSpace(projectID)
}

func (c *childSessionHub) warning(message string) {
	c.mu.RLock()
	warn := c.warn
	c.mu.RUnlock()
	if warn != nil {
		warn(message)
	}
}

// Spawn 是 session_spawn 的落点：hub 建档（session.create{child}）→ 投递首轮（turn.on）。
//
// 建档与投递分成两条 RPC，是因为 hub 的建档只改索引与内存图、拉起由 turn.on 的
// Start 遍历负责；两者合成一条会让"建档成功但没跑"变成不可区分。
func (c *childSessionHub) Spawn(ctx context.Context, req toolreg.SpawnRequest) (toolreg.ChildSession, error) {
	caller, err := c.hub()
	if err != nil {
		return toolreg.ChildSession{}, err
	}
	title := strings.TrimSpace(req.Title)
	if title == "" {
		return toolreg.ChildSession{}, errors.New("session_spawn: title 不能为空")
	}
	params := contracthub.SessionCreateParams{
		Title:       title,
		WorkspaceID: c.workspaceID(),
		Child: &contracthub.ChildLaunchParams{
			Kind:        contracthub.SubsessionKindSubagent,
			Title:       title,
			Profile:     strings.TrimSpace(req.Profile),
			ToolsPolicy: strings.TrimSpace(req.ToolsPolicy),
			// 父子封顶原样搬运（本层不解读）：档案 → spec → 子进程装配面 → 判定面。
			ParentCap:   strings.TrimSpace(req.ParentCap),
			MilestoneID: strings.TrimSpace(req.MilestoneID),
			Persistence: dto.SubagentPersistenceBound,
		},
	}
	var created contracthub.SessionCreateResult
	if err := caller.Call(contracthub.MethodSessionCreate, params, &created); err != nil {
		return toolreg.ChildSession{}, fmt.Errorf("session.create 失败: %w", err)
	}
	childID := strings.TrimSpace(created.Session.SessionID)
	if childID == "" {
		return toolreg.ChildSession{}, errors.New("session.create 回执没有会话 ID")
	}
	if err := c.turnOn(caller, childID, req.Input); err != nil {
		return toolreg.ChildSession{}, err
	}
	// 上级是拓扑表的唯一写者：派发成功后追加指针行（B5 的同一落盘形状）。
	// 里程碑闸门已在工具层过完；这里只写，不重复判定就绪性。
	c.appendPointer(childID, strings.TrimSpace(req.MilestoneID))
	return toolreg.ChildSession{
		SessionID:     childID,
		Title:         title,
		Status:        dto.SessionStatusRunning.String(),
		LastTurnState: dto.TurnProgressing.String(),
		MilestoneID:   strings.TrimSpace(req.MilestoneID),
	}, nil
}

// Send 只投递一条 turn.on：下级的下一轮由它自己的宿主跑，本进程不代跑。
func (c *childSessionHub) Send(ctx context.Context, sessionID, text string) error {
	caller, err := c.hub()
	if err != nil {
		return err
	}
	return c.turnOn(caller, sessionID, text)
}

func (c *childSessionHub) turnOn(caller hubCaller, sessionID, text string) error {
	sessionID = strings.TrimSpace(sessionID)
	if sessionID == "" {
		return errors.New("turn.on 缺少会话 ID")
	}
	params := contracthub.TurnOnParams{
		SessionID: sessionID,
		Input:     contracthub.HostInput{Text: text},
	}
	var result contracthub.TurnOnResult
	if err := caller.Call(contracthub.MethodTurnOn, params, &result); err != nil {
		return fmt.Errorf("turn.on 失败（session=%s）: %w", sessionID, err)
	}
	return nil
}

// List 只读 `execution.subagent_list`：本会话的下级名册没有第二个来源。
func (c *childSessionHub) List(ctx context.Context) ([]toolreg.ChildSession, error) {
	caller, err := c.hub()
	if err != nil {
		return nil, err
	}
	result, err := subagentList(caller, c.sessionID)
	if err != nil {
		return nil, err
	}
	children := make([]toolreg.ChildSession, 0, len(result.Subsessions))
	for _, row := range result.Subsessions {
		// SessionID 为空的行是旧口径的进程内子代理（没有会话身份）：本端口只管理
		// 下级会话；它们仍由 job_* 的本地登记表与详情读面服务。
		if strings.TrimSpace(row.SessionID) == "" {
			continue
		}
		children = append(children, toolreg.ChildSession{
			SessionID:     row.SessionID,
			Title:         row.Title,
			Status:        row.Status.String(),
			LastTurnState: row.LastTurnStatus.String(),
			MilestoneID:   row.MilestoneID,
		})
	}
	return children, nil
}

func subagentList(caller hubCaller, sessionID string) (contracthub.SubagentListResult, error) {
	var result contracthub.SubagentListResult
	params := contracthub.SubagentListParams{SessionID: sessionID}
	if err := caller.Call(contracthub.MethodExecutionSubagentList, params, &result); err != nil {
		return contracthub.SubagentListResult{}, fmt.Errorf("execution.subagent_list 失败（session=%s）: %w", sessionID, err)
	}
	return result, nil
}

// Output 有界等待一个下级回合的终态（plan §5.3：700ms 轮询，不持会话锁）。
//
// wait <= 0 = 只读一次当前投影。到期仍未终态时返回最后一次读数，由调用方决定。
func (c *childSessionHub) Output(ctx context.Context, sessionID string, wait time.Duration) (toolreg.ChildSessionOutput, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	sessionID = strings.TrimSpace(sessionID)
	caller, err := c.hub()
	if err != nil {
		return toolreg.ChildSessionOutput{}, err
	}
	poll := func() (toolreg.ChildSessionOutput, bool, error) {
		result, err := subagentList(caller, c.sessionID)
		if err != nil {
			return toolreg.ChildSessionOutput{}, false, err
		}
		for _, row := range result.Subsessions {
			if strings.TrimSpace(row.SessionID) != sessionID {
				continue
			}
			out := toolreg.ChildSessionOutput{
				SessionID:   row.SessionID,
				Title:       row.Title,
				State:       childOutputState(row),
				MilestoneID: row.MilestoneID,
			}
			return out, childOutputTerminal(row), nil
		}
		return toolreg.ChildSessionOutput{}, false, nil
	}
	current, done, err := poll()
	if err != nil {
		return toolreg.ChildSessionOutput{}, err
	}
	if !done && wait > 0 {
		interval := c.pollEvery
		if interval <= 0 {
			interval = childOutputPollInterval
		}
		deadline := time.NewTimer(wait)
		defer deadline.Stop()
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
	waitLoop:
		for {
			select {
			case <-ctx.Done():
				return current, ctx.Err()
			case <-deadline.C:
				break waitLoop
			case <-ticker.C:
				next, finished, pollErr := poll()
				if pollErr != nil {
					return current, pollErr
				}
				if next.SessionID != "" {
					current = next
				}
				if finished {
					break waitLoop
				}
			}
		}
	}
	// 终态或非空时读取 session.snapshot 提取最近一条非空 assistant 正文；
	// 宿主不在线或读面失败时留空，由调用方按状态判断下一步。
	if current.SessionID != "" {
		if reply, replyErr := c.childReply(caller, current.SessionID); replyErr == nil {
			current.Reply = reply
		}
	}
	return current, nil
}

// childReply 从 session.snapshot 的窗口里提取最近一条非空 assistant 正文。
func (c *childSessionHub) childReply(caller hubCaller, sessionID string) (string, error) {
	if strings.TrimSpace(sessionID) == "" {
		return "", nil
	}
	var snapshot contracthub.SessionSnapshotResult
	if err := caller.Call(contracthub.MethodSessionSnapshot, contracthub.SessionSnapshotParams{
		SessionID: sessionID,
	}, &snapshot); err != nil {
		return "", err
	}
	for i := len(snapshot.Rows) - 1; i >= 0; i-- {
		row := snapshot.Rows[i]
		if row.Role != "assistant" {
			continue
		}
		if strings.TrimSpace(row.Content) != "" {
			return row.Content, nil
		}
	}
	return "", nil
}

// childOutputState 是 job_output 看到的"最近一轮终态，否则会话状态"：
// 终态优先，因为等待方问的是"这一轮跑完没有"。
func childOutputState(row contracthub.SubsessionSummary) string {
	if row.LastTurnStatus != dto.TurnUnknown {
		return row.LastTurnStatus.String()
	}
	return row.Status.String()
}

// childOutputTerminal 判定下级会话当前是否已进入可返回终态：
//   - LastTurnStatus 为明确终态（completed / failed / interrupted / blocked / needs_user_decision）；
//   - 或回合未处于 progressing 且会话状态已落到 idle / archived（非 running 态，避免恒等满 30s）。
func childOutputTerminal(row contracthub.SubsessionSummary) bool {
	if terminalTurnStatus(row.LastTurnStatus) {
		return true
	}
	if row.LastTurnStatus != dto.TurnProgressing &&
		(row.Status == dto.SessionStatusIdle || row.Status == dto.SessionStatusArchived) {
		return true
	}
	return false
}

// terminalTurnStatus 判定回合终态：Progressing / Idle / Unknown 都不是终态
// （plan §5.3 与 dto.TurnStatus 的注释同一口径）。
func terminalTurnStatus(status dto.TurnStatus) bool {
	switch status {
	case dto.TurnCompleted, dto.TurnFailed, dto.TurnInterrupted,
		dto.TurnBlocked, dto.TurnNeedsUserDecision:
		return true
	default:
		return false
	}
}

// Stop 是 job_kill：只停回合，不归档。
func (c *childSessionHub) Stop(ctx context.Context, sessionID string) error {
	caller, err := c.hub()
	if err != nil {
		return err
	}
	if err := caller.Call(contracthub.MethodTurnOff, contracthub.TurnOffParams{SessionID: sessionID}, nil); err != nil {
		return fmt.Errorf("turn.off 失败（session=%s）: %w", sessionID, err)
	}
	return nil
}

// Close 是 job_close：归档会话（归档不删正文）。
func (c *childSessionHub) Close(ctx context.Context, sessionID string) error {
	caller, err := c.hub()
	if err != nil {
		return err
	}
	if err := caller.Call(contracthub.MethodSessionArchive,
		contracthub.SessionArchiveParams{SessionID: sessionID}, nil); err != nil {
		return fmt.Errorf("session.archive 失败（session=%s）: %w", sessionID, err)
	}
	return nil
}

// appendPointer 把这次派发记进本会话自己的拓扑表。失败只告警：派发已经成功，
// 不因为记账失败回滚（与 B5 的 recordChildPointer 同一取向）。
func (c *childSessionHub) appendPointer(childID, milestoneID string) {
	store, projectID, err := c.topology()
	if err != nil {
		c.warning("[sessiond] 拓扑表未追加指针（" + err.Error() + "；child=" + childID + "）\n")
		return
	}
	if err := store.AppendPointerIn(projectID, c.sessionID, childID, milestoneID); err != nil {
		c.warning("[sessiond] 拓扑表追加指针失败（parent=" + c.sessionID + " child=" + childID + "）：" + err.Error() + "\n")
	}
}

// Reconcile 在向 hub 发现下级名册后对账父拓扑表：若父拓扑表缺少某子会话指针行，
// 补写回父拓扑表（plan §4.8 #5）。已有指针行或已归档子会话不重复/不补写；
// 若缺失指针携带的里程碑尚未登记，先补建该里程碑以免触发悬空引用校验。
func (c *childSessionHub) Reconcile(ctx context.Context, discovered []toolreg.ChildSession) error {
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return err
		}
	}
	if len(discovered) == 0 {
		return nil
	}
	store, projectID, sessionID, err := c.topologySession()
	if err != nil {
		return err
	}
	topology, err := store.ReadIn(projectID, sessionID)
	if err != nil {
		return fmt.Errorf("读取拓扑表失败: %w", err)
	}
	knownMilestones := make(map[string]struct{}, len(topology.Milestones))
	for _, milestone := range topology.Milestones {
		knownMilestones[milestone.ID] = struct{}{}
	}
	existingRows := make(map[string]struct{}, len(topology.Rows))
	for _, row := range topology.Rows {
		existingRows[strings.TrimSpace(row.SessionID)] = struct{}{}
	}
	for _, child := range discovered {
		childID := strings.TrimSpace(child.SessionID)
		if childID == "" {
			continue
		}
		if _, exists := existingRows[childID]; exists {
			continue
		}
		if strings.EqualFold(strings.TrimSpace(child.Status), dto.SessionStatusArchived.String()) {
			continue
		}
		milestoneID := strings.TrimSpace(child.MilestoneID)
		if milestoneID != "" {
			if _, ok := knownMilestones[milestoneID]; !ok {
				saved, upsertErr := store.UpsertMilestoneIn(projectID, sessionID, dto.SessionMilestone{
					ID:    milestoneID,
					Title: milestoneID,
				})
				if upsertErr != nil {
					return fmt.Errorf("对账补建里程碑 %q 失败: %w", milestoneID, upsertErr)
				}
				milestoneID = saved.ID
				knownMilestones[milestoneID] = struct{}{}
			}
		}
		if err := store.AppendPointerIn(projectID, sessionID, childID, milestoneID); err != nil {
			return fmt.Errorf("对账补写子会话指针 %q 失败: %w", childID, err)
		}
		existingRows[childID] = struct{}{}
	}
	return nil
}

// ── Milestones：读写本会话自己的拓扑表 ──────────────────────────────
//
// 与 ChildSessions 分属两个类型（方法名冲突，见文件头的编译期钉子）；
// childMilestonesHub 只借用 shared 的绑定与拓扑表，不复制任何 RPC 逻辑。

type childMilestonesHub struct {
	shared *childSessionHub
}

func newChildMilestonesHub(shared *childSessionHub) *childMilestonesHub {
	return &childMilestonesHub{shared: shared}
}

func (c *childMilestonesHub) List(ctx context.Context) ([]toolreg.Milestone, error) {
	store, projectID, sessionID, err := c.shared.topologySession()
	if err != nil {
		return nil, err
	}
	topology, err := store.ReadIn(projectID, sessionID)
	if err != nil {
		return nil, fmt.Errorf("读取拓扑表里程碑失败: %w", err)
	}
	out := make([]toolreg.Milestone, 0, len(topology.Milestones))
	for _, milestone := range topology.Milestones {
		out = append(out, toolreg.Milestone{
			ID:        milestone.ID,
			Title:     milestone.Title,
			DependsOn: append([]string(nil), milestone.DependsOn...),
			Status:    milestone.Status,
		})
	}
	return out, nil
}

// Upsert 增改本会话拓扑表里的一条领域蜂群/里程碑投影（domain_swarm 的单向投影落点）。
//
// 落盘判据只有一份：store/sessiontopology.UpsertMilestoneIn；本方法只做端口形状到
// dto 的翻译，不重新判定"按 ID 还是标题匹配"，也不校验状态词表。
func (c *childMilestonesHub) Upsert(ctx context.Context, milestone toolreg.Milestone) (toolreg.Milestone, error) {
	store, projectID, sessionID, err := c.shared.topologySession()
	if err != nil {
		return toolreg.Milestone{}, err
	}
	if err := ctx.Err(); err != nil {
		return toolreg.Milestone{}, err
	}
	var dependsOn []string
	if milestone.DependsOn != nil {
		dependsOn = append([]string{}, milestone.DependsOn...)
	}
	saved, err := store.UpsertMilestoneIn(projectID, sessionID, dto.SessionMilestone{
		ID:        milestone.ID,
		Title:     milestone.Title,
		DependsOn: dependsOn,
		Status:    milestone.Status,
	})
	if err != nil {
		return toolreg.Milestone{}, fmt.Errorf("写入拓扑表里程碑失败: %w", err)
	}
	return toolreg.Milestone{
		ID:        saved.ID,
		Title:     saved.Title,
		DependsOn: append([]string(nil), saved.DependsOn...),
		Status:    saved.Status,
	}, nil
}

// Ready 回答"这个里程碑能不能派发"。
//
//   - 按 ID 或标题找到：未完成的依赖填进返回的 DependsOn；里程碑本身已结束也算未就绪；
//   - 找不到：调用 UpsertMilestoneIn 按标题自动新建里程碑并返回真实 MilestoneID
//     （plan §1.4 与 §6.4 #2），避免返回裸标题导致后续指针行悬空引用。
func (c *childMilestonesHub) Ready(ctx context.Context, idOrTitle string) (toolreg.Milestone, bool, error) {
	store, projectID, sessionID, err := c.shared.topologySession()
	if err != nil {
		return toolreg.Milestone{}, false, err
	}
	topology, err := store.ReadIn(projectID, sessionID)
	if err != nil {
		return toolreg.Milestone{}, false, fmt.Errorf("读取拓扑表里程碑失败: %w", err)
	}
	query := strings.TrimSpace(idOrTitle)
	byID := make(map[string]dto.SessionMilestone, len(topology.Milestones))
	for _, milestone := range topology.Milestones {
		byID[milestone.ID] = milestone
	}
	for _, milestone := range topology.Milestones {
		if milestone.ID != query && milestone.Title != query {
			continue
		}
		incomplete := make([]string, 0, len(milestone.DependsOn))
		for _, dep := range milestone.DependsOn {
			dependency, ok := byID[dep]
			if !ok || !milestoneStatusComplete(dependency.Status) {
				incomplete = append(incomplete, dep)
			}
		}
		ready := len(incomplete) == 0 && !milestoneStatusComplete(milestone.Status)
		return toolreg.Milestone{
			ID:        milestone.ID,
			Title:     milestone.Title,
			DependsOn: incomplete,
			Status:    milestone.Status,
		}, ready, nil
	}
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return toolreg.Milestone{}, false, err
		}
	}
	saved, err := store.UpsertMilestoneIn(projectID, sessionID, dto.SessionMilestone{
		Title: query,
	})
	if err != nil {
		return toolreg.Milestone{}, false, fmt.Errorf("自动新建拓扑表里程碑失败: %w", err)
	}
	return toolreg.Milestone{
		ID:        saved.ID,
		Title:     saved.Title,
		DependsOn: append([]string(nil), saved.DependsOn...),
		Status:    saved.Status,
	}, true, nil
}

// milestoneStatusComplete 判定里程碑结束。状态词表尚未在契约里定稿，这里只认两个
// 明确的结束词；空与其它值一律按"未完成"（闸门宁可拦住，也不放行没做完的依赖）。
func milestoneStatusComplete(status string) bool {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "done", "completed":
		return true
	default:
		return false
	}
}
