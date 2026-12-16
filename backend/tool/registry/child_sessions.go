package registry

// child_sessions.go — 下级会话（subagent 的唯一实现形态）在作业契约里的端口与工具面。
//
// 领域归属（plan §4.8）：作业契约在 backend/tool/registry；"我名下有哪些下级"的判据
// 在 hub 的图索引。本包**只认端口**：ChildSessions 由消费者（本包）定义，实现由装配处
// （B6-2 的 boot/sessiondapp hub 适配器；B7 的 dot 账本适配器）注入。registry 不落盘、
// 不解析拓扑表、不直接调 hub。
//
// 与既有作业表的关系：后台进程 / 批量读作业是 Kind=process / inline，经 async 登记表
// 管理；下级会话是同一张作业面上的另一个执行体类别。job_* 因此同时接受 bt-* 句柄与
// 下级会话 ID——不再有"跨表一律拒绝"的判据（plan §4.8 改动 4）。

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/RedHuang-0622/seelex/contract/dto"
)

const (
	// sessionSpawnToolName / jobSendToolName 与 bash_bg、read_batch 并列，受同一个
	// async 开关（limits.async_exec.enabled）与角色装配开关约束。
	sessionSpawnToolName = "session_spawn"
	jobSendToolName      = "job_send"

	// childOutputWaitCap 是 job_output{wait_ms} 的硬上限（plan §4.8 / §5.3：30 秒）。
	// 有界等待的轮询间隔由端口实现负责（plan §5.3：700ms），registry 只夹取预算。
	childOutputWaitCap = 30 * time.Second

	// DefaultSubagentProfileID 是"通用子代理"（内置 Agent Profile `general-purpose`）：
	// 派发请求里的角色（`profile`）不存在或语法非法时，该子代理回退到它继续派发，
	// 同时派发回执以异常点名是哪一个子代理没有对应的角色。
	DefaultSubagentProfileID = "general-purpose"
)

// ChildSession 是"我名下一个下级会话"的只读行（作业表里的一个执行体）。
type ChildSession struct {
	SessionID string
	Title     string
	// Status 是会话级状态（running / pending / idle / …，由实现给出）。
	Status string
	// LastTurnState 是最近一轮的终态（running / done / failed / killed）。
	LastTurnState string
	MilestoneID   string
}

// ChildSessionOutput 是一次有界等待的读数。
type ChildSessionOutput struct {
	SessionID   string
	Title       string
	State       string
	Reply       string
	MilestoneID string
}

// SpawnRequest 是派发一个下级会话的全部输入。
type SpawnRequest struct {
	// Title 是行标题兼新会话标题（必填）。
	Title string
	// Input 是首个回合正文（必填）。
	Input string
	// Profile / ToolsPolicy 是可选的下级装配。
	// Profile 到实现手里时**已经不是空串**：调用方省略 profile 由
	// ResolveSubagentRole 回退成 general-purpose（空装配 = 裸跑，不留这条路）。
	// ToolsPolicy 到实现手里时已经过 NormalizeToolPolicy 的闭集归一
	// （"" | readonly | readwrite）；实现不必再判闭集。
	Profile     string
	ToolsPolicy string
	// MilestoneID 非空表示把这个下级挂在上级拓扑表的该里程碑下。
	// 里程碑闸门已在工具层过完；实现只负责写入。
	MilestoneID string
	// ParentCap 是**父会话对子代理的权限上限** = 父会话的权限档（四模式 id，见
	// ParentCapString；空 = 不设上限）。派发期由 Router.parentDelegationCap 算出：
	// 父是主会话 / Dot master 时它按口径全权（full，上限是恒等），父是 worker agent
	// 时是它自己收到的那条上限（继承）。
	//
	// 实现**原样搬运、不解读**：它必须活着走到子进程的装配面（spec → wiring →
	// WithDelegatedExecution），判定面才封得住子代理。
	ParentCap string
}

// ChildSessions 是下级会话的**消费者定义端口**：六个动作与 job_* 的动词一一对应。
// 实现留在装配处（B6-2 / B7），本包只调用。
type ChildSessions interface {
	Spawn(ctx context.Context, req SpawnRequest) (ChildSession, error)
	Send(ctx context.Context, sessionID, text string) error
	List(ctx context.Context) ([]ChildSession, error)
	Output(ctx context.Context, sessionID string, wait time.Duration) (ChildSessionOutput, error)
	Stop(ctx context.Context, sessionID string) error
	Close(ctx context.Context, sessionID string) error
}

// ChildSessionReconciler 是可选的对账回写端口：拥有父拓扑表的实现（如 sessiond 的
// hub 适配器）在发现 hub 侧下级名册后，将父拓扑表缺失的子会话指针行补写回父拓扑表
// （plan §4.8 #5）。不拥有拓扑表的实现（如 dot 派工账本）无需实现该接口。
type ChildSessionReconciler interface {
	Reconcile(ctx context.Context, discovered []ChildSession) error
}

// Milestone 是上级拓扑表里的一个里程碑（只读视图）。
type Milestone struct {
	ID        string
	Title     string
	DependsOn []string
	Status    string
}

// Milestones 是里程碑读写的窄端口：实现（B6-2）读写上级会话的拓扑表，registry 不落盘。
type Milestones interface {
	List(ctx context.Context) ([]Milestone, error)
	// Ready 按 ID 或标题查里程碑；未找到时实现按"新建"处理（ok=true）。
	Ready(ctx context.Context, idOrTitle string) (Milestone, bool, error)
	// Upsert 增改一条里程碑：按 ID 或标题匹配，不存在则追加。
	// DependsOn 为 nil = 不提供（更新时保留原依赖），显式空集合 = 清空依赖。
	Upsert(ctx context.Context, milestone Milestone) (Milestone, error)
}

// childSessionRows 是 Router 的只读对账缓存：按上级会话键存最近一次 List 的结果。
//
// 它只是 Discovery 的落点，不是第二份拓扑表：写入只来自 ChildSessions.List，
// 拓扑表的唯一写者仍是上级会话进程（plan §0「单写者」）。
type childSessionRows struct {
	mu       sync.Mutex
	rows     map[string]map[string]ChildSession
	activity chan struct{}
}

func (c *childSessionRows) store(sessionID string, list []ChildSession) {
	rows := make(map[string]ChildSession, len(list))
	for _, child := range list {
		if child.SessionID == "" {
			continue
		}
		rows[child.SessionID] = child
	}
	c.mu.Lock()
	if c.rows == nil {
		c.rows = map[string]map[string]ChildSession{}
	}
	c.rows[sessionID] = rows
	c.mu.Unlock()
}

func (c *childSessionRows) lookup(sessionID, handle string) (ChildSession, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	rows := c.rows[sessionID]
	if rows == nil {
		return ChildSession{}, false
	}
	child, ok := rows[handle]
	return child, ok
}

// RegisterChildSessionTools 注册下级会话工具面（session_spawn / job_send）。
// 与 bash_bg、read_batch 并列受同一个 async 开关；角色装配开关由调用点判定。
func (r *Router) RegisterChildSessionTools() {
	r.deps.RegisterTool(sessionSpawnToolName, sessionSpawnDescription(), sessionSpawnSchema(), r.scopedSessionSpawn)
	r.deps.RegisterTool(jobSendToolName, jobSendDescription(), jobSendSchema(), r.scopedJobSend)
}

func sessionSpawnSchema() map[string]interface{} {
	return map[string]interface{}{
		"type": "object",
		"properties": map[string]interface{}{
			"title":        map[string]interface{}{"type": "string", "description": "行标题兼新会话标题（必填）"},
			"input":        map[string]interface{}{"type": "string", "description": "首个回合正文（必填）"},
			"profile":      map[string]interface{}{"type": "string", "description": "可选子代理角色（Agent Profile id，如 backend-coding / general-purpose）；省略或空串 = general-purpose（不会裸跑）；不存在的角色同样回退到 general-purpose，并在回执里点名报错"},
			"tools_policy": map[string]interface{}{"type": "string", "description": "可选工具策略，闭集：readonly（不写盘、不执行命令）|readwrite（沙箱内读/写/执行）；省略或空串 = 交给子会话默认 readonly。其它值（含 full）在派发前显式拒绝"},
			"milestone":    map[string]interface{}{"type": "string", "description": "可选里程碑 ID 或标题；缺省不挂里程碑，直接挂在上级会话下"},
		},
		"required": []string{"title", "input"},
	}
}

func jobSendSchema() map[string]interface{} {
	return map[string]interface{}{
		"type": "object",
		"properties": map[string]interface{}{
			"handle": map[string]interface{}{"type": "string", "description": "下级会话句柄（会话 ID）"},
			"text":   map[string]interface{}{"type": "string", "description": "发给下级的消息正文"},
		},
		"required": []string{"handle", "text"},
	}
}

func sessionSpawnDescription() string {
	return "Spawn a child session and return its handle immediately (the tool call is the whole " +
		"acceptance receipt; do not wait). title and input are required. Without a milestone the " +
		"child is attached directly to this session — no plan, milestone, or work item is needed. " +
		"Pass milestone (id or title) only when the child belongs to one; the milestone gate runs " +
		"before dispatch and refuses unready dependencies. profile names the child's role (an Agent " +
		"Profile id); omitting it (or an unknown / malformed role) falls back to general-purpose — a " +
		"child is never dispatched with no assembly at all — and an unknown role still dispatches " +
		"with the error naming that child. Manage the child with job_list / " +
		"job_output / job_send / job_kill / job_close."
}

func jobSendDescription() string {
	return "Send a follow-up message to a child session (job handle from session_spawn). " +
		"It only accepts child-session handles; bt-* background jobs are read with job_output. " +
		"The child runs the next turn under its own host — this session does not run it in-process."
}

type sessionSpawnInput struct {
	Title       string `json:"title"`
	Input       string `json:"input"`
	Profile     string `json:"profile,omitempty"`
	ToolsPolicy string `json:"tools_policy,omitempty"`
	Milestone   string `json:"milestone,omitempty"`
}

type jobSendInput struct {
	Handle string `json:"handle"`
	Text   string `json:"text"`
}

// ValidSubagentRoleSyntax 是角色名的**语法检查**（角色是否真实存在由目录端口判）：
// 只接受字母、数字与 `-` `_` `.`，首字符必须是字母或数字。空白、路径分隔符与相对
// 路径段（`.` / `..`）在这里就拒绝——它们进不了 Agent Profile 目录，放行只会把
// 错误推迟到宿主拉起子会话那一刻。
func ValidSubagentRoleSyntax(role string) bool {
	if role == "" || role == "." || role == ".." {
		return false
	}
	for index, r := range role {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
		case index > 0 && (r == '-' || r == '_' || r == '.'):
		default:
			return false
		}
	}
	return true
}

// ResolveSubagentRole 做派发期角色校验并给出实际写进 SpawnRequest 的 profile：
//
//   - 空串 = 调用方没指定角色 → **回退到通用子代理 general-purpose**（判据只有一条缺省，
//     且它不出现在 fault 里：省略 profile 是合法用法，不是异常）；
//   - 语法非法，或目录里查不到 / 不可派发（如 main）→ 回退到通用子代理
//     general-purpose，并把"哪一个角色不行、为什么"写进 fault（派发完成后由调用方
//     作为异常返回；这次派发不回滚——其它有对应角色的子代理照常派发）；
//   - 合法且存在 → 原样返回，fault 为空。
//
// 为什么空串也要回退（而不是原样透传空串 = 不做任何装配）：空装配的子会话没有
// system prompt、没有 plugins，等于"裸跑"，而调用方看到的是"派发成功"。同一个
// session_spawn 参数格留出"什么都不装配"的隐式分支，是漏传 profile 时最坏的落点。
// 因此"没指定"与"指定了一个查不到的角色"在这里归到同一个缺省：general-purpose。
//
// resolve 为 nil = 本角色没有可查的角色目录（Dot 纯管家不装配 Agent Profile）：
// 只做语法检查，profile 原样透传（空串仍按上面的规则回退）。
func ResolveSubagentRole(role string, resolve func(string) error) (actual, fault string) {
	if role == "" {
		return DefaultSubagentProfileID, ""
	}
	if !ValidSubagentRoleSyntax(role) {
		return DefaultSubagentProfileID, fmt.Sprintf(
			"角色 %q 语法非法（只允许字母、数字与 - _ .，且首字符须为字母或数字；不能含空白或路径分隔符）", role)
	}
	if resolve != nil {
		if err := resolve(role); err != nil {
			return DefaultSubagentProfileID, fmt.Sprintf("角色 %q 不存在或不可派发（%v）", role, err)
		}
	}
	return role, ""
}

// scopedSessionSpawn 派发一个下级会话：里程碑闸门 → 端口 Spawn → 受理回执。
//
// 闸门在调用 Spawn 之前完成：里程碑未就绪、或工具策略不在闭集内时**不**产生任何
// 派发副作用（端口计数可为证）。
func (r *Router) scopedSessionSpawn(ctx context.Context, argsJSON string) (string, error) {
	if !r.asyncEnabled() {
		return "", fmt.Errorf("%s: %s", sessionSpawnToolName, asyncDisabledText)
	}
	var input sessionSpawnInput
	if err := json.Unmarshal([]byte(argsJSON), &input); err != nil {
		return "", fmt.Errorf("%s: invalid args: %w", sessionSpawnToolName, err)
	}
	title := strings.TrimSpace(input.Title)
	if title == "" {
		return "", fmt.Errorf("%s: title is required（它同时是新会话标题与作业表行标题）", sessionSpawnToolName)
	}
	if strings.TrimSpace(input.Input) == "" {
		return "", fmt.Errorf("%s: input is required（首个回合正文）", sessionSpawnToolName)
	}
	if r.deps.ChildSessions == nil {
		return "", fmt.Errorf("%s: 下级会话端口未装配", sessionSpawnToolName)
	}
	// 派发期角色校验：请求的角色先过语法检查，再对 Agent Profile 目录落"真实存在
	// 且可派发"的判据；不成立的子代理回退到通用子代理，异常在派发完成后点名它。
	profile, roleFault := ResolveSubagentRole(strings.TrimSpace(input.Profile), r.deps.ResolveSubagentProfile)
	// 派发期工具策略闭集：与 delegatedSandboxFor 共用 NormalizeToolPolicy 那一份归一
	// （不另写第二份可接受集）。闭集之外的值（含 full）必须在这里就拒绝——放行会让
	// 它先 accepted 派发成功、到子进程启动期才被拒（sessiondapp 只接受
	// readonly|readwrite），留下"派发成功但起不来"的破状态；而 delegatedSandboxFor
	// 对未知值返回 ""（= 不收窄），等于把乱写的值读成 workspace_write。这次拒绝发生在
	// 调 Spawn 端口之前：没有派发副作用（假端口计数 = 0 可为证）。
	toolsPolicy, err := NormalizeToolPolicy(input.ToolsPolicy)
	if err != nil {
		return "", fmt.Errorf("%s: %w", sessionSpawnToolName, err)
	}
	request := SpawnRequest{
		Title:       title,
		Input:       input.Input,
		Profile:     profile,
		ToolsPolicy: toolsPolicy,
		// 父子封顶（2026-12-07 用户裁决）：父会话的档在**派发时点**取（父档只有派
		// 发方才拿得到），随请求搬到子进程的装配面，判定面在 knobsFor 那一层应用。
		ParentCap: r.parentDelegationCap(ctx),
	}
	if milestone := strings.TrimSpace(input.Milestone); milestone != "" {
		resolved, err := r.milestoneGate(ctx, milestone)
		if err != nil {
			return "", err
		}
		request.MilestoneID = resolved
	}
	created, err := r.deps.ChildSessions.Spawn(ctx, request)
	if err != nil {
		return "", fmt.Errorf("%s: %w", sessionSpawnToolName, err)
	}
	if created.SessionID == "" {
		return "", fmt.Errorf("%s: 端口未返回会话 ID", sessionSpawnToolName)
	}
	r.notifyChildActivity()
	// 对账是只读发现：Spawn 已在 hub 侧建档，下一次 List 就能看到；这里立刻刷新
	// 只为了让紧随其后的 job_list 不必再等一轮。失败不影响派发回执。
	_, _ = r.reconcileChildSessions(ctx)
	if roleFault != "" {
		// 角色不存在/非法的子代理**照样派发**（回退到通用子代理），但异常必须点
		// 名是哪一个子代理、请求的是什么角色，并带上句柄供调用方继续管理；同批
		// 其它子代理不受影响（每个派发各自过自己的校验）。
		return "", fmt.Errorf("%s: 子代理「%s」的%s；已改用通用子代理 %q 完成派发（句柄 %s，同批其它子代理不受影响）",
			sessionSpawnToolName, title, roleFault, DefaultSubagentProfileID, created.SessionID)
	}
	return string(mustEncodePayload(asyncPayload{
		Status: "accepted", Handle: created.SessionID, Kind: "child_session",
		State:   asyncStateRunning,
		Summary: title,
		Hint: "下级会话已派发。切勿 sleep 或轮询等待；用 job_list 观察、job_output(handle, wait_ms) " +
			"有界等待、job_send 追问、job_kill 停止、job_close 归档。",
	})), nil
}

// scopedJobSend 把一条消息发给下级会话；只接受下级会话句柄。
func (r *Router) scopedJobSend(ctx context.Context, argsJSON string) (string, error) {
	if !r.asyncEnabled() {
		return "", fmt.Errorf("%s: %s", jobSendToolName, asyncDisabledText)
	}
	var input jobSendInput
	if err := json.Unmarshal([]byte(argsJSON), &input); err != nil {
		return "", fmt.Errorf("%s: invalid args: %w", jobSendToolName, err)
	}
	handle := strings.TrimSpace(input.Handle)
	if handle == "" {
		return "", fmt.Errorf("%s: handle is required", jobSendToolName)
	}
	if strings.TrimSpace(input.Text) == "" {
		return "", fmt.Errorf("%s: text is required", jobSendToolName)
	}
	child, ok, err := r.childSessionForHandle(ctx, handle)
	if err != nil {
		return "", err
	}
	if !ok {
		return "", r.notAChildSessionError(handle)
	}
	if r.deps.ChildSessions == nil {
		return "", fmt.Errorf("%s: 下级会话端口未装配", jobSendToolName)
	}
	if err := r.deps.ChildSessions.Send(ctx, child.SessionID, input.Text); err != nil {
		return "", fmt.Errorf("%s: %w", jobSendToolName, err)
	}
	r.notifyChildActivity()
	return string(mustEncodePayload(asyncPayload{
		Status: "sent", Handle: child.SessionID, Kind: "child_session",
		State: asyncStateRunning,
		Hint:  "消息已投递给下级会话；它的下一轮由 hub 拉起，本会话不会就地多跑一轮。",
	})), nil
}

// reconcileChildSessions 向端口发现一次下级名册并刷新只读缓存（"每回合开始"的最小落点：
// job_* 的 scoped 方法在入口各调一次；B6-2 也会在挂载与回合开始时直接调它）。
//
// 只在端口存在时动作；端口未装配 = 本角色不管理下级，不是错误。
func (r *Router) reconcileChildSessions(ctx context.Context) ([]ChildSession, error) {
	if r == nil || r.deps.ChildSessions == nil {
		return nil, nil
	}
	sessionID := r.sessionKey(ctx)
	list, err := r.deps.ChildSessions.List(ctx)
	if err != nil {
		return nil, fmt.Errorf("job: 对账下级会话失败: %w", err)
	}
	r.children.store(sessionID, list)
	return list, nil
}

// ReconcileChildSessions 是给装配面（B6-2）的显式入口：挂载与每回合开始时调一次，
// 让作业表补齐缺的下级行；若端口实现支持拓扑回写（ChildSessionReconciler），同时把
// 父拓扑表缺失的子会话指针行补写回父拓扑表（plan §4.8 #5）。
func (r *Router) ReconcileChildSessions(ctx context.Context) error {
	list, err := r.reconcileChildSessions(ctx)
	if err != nil {
		return err
	}
	if r == nil || r.deps.ChildSessions == nil {
		return nil
	}
	if reconciler, ok := r.deps.ChildSessions.(ChildSessionReconciler); ok {
		if err := reconciler.Reconcile(ctx, list); err != nil {
			return fmt.Errorf("job: 对账补写父拓扑表失败: %w", err)
		}
	}
	return nil
}

func (r *Router) childSessionForHandle(ctx context.Context, handle string) (ChildSession, bool, error) {
	if r.deps.ChildSessions == nil {
		return ChildSession{}, false, nil
	}
	// 带命名空间 token 的句柄一定属于本机作业表（bt-* / bs-* / bteam-*），不可能是
	// 下级会话 ID：不必为它触发一次 List 对账。
	if _, known := dto.JobNamespaceOf(handle); known {
		return ChildSession{}, false, nil
	}
	if _, err := r.reconcileChildSessions(ctx); err != nil {
		return ChildSession{}, false, err
	}
	child, ok := r.children.lookup(r.sessionKey(ctx), handle)
	return child, ok, nil
}

// notAChildSessionError 把"不是下级会话句柄"说成能照做的错误：bt-* 指回现有工具，
// 其它未知句柄直接说清。
func (r *Router) notAChildSessionError(handle string) error {
	if namespace, known := dto.JobNamespaceOf(handle); known {
		return fmt.Errorf("%s: 句柄 %q 是后台工具作业（%s-*），不是下级会话；查看输出请用 job_output",
			jobSendToolName, handle, namespace)
	}
	return fmt.Errorf("%s: 未知句柄 %q（不是本会话名下的下级会话）", jobSendToolName, handle)
}

// childSessionLine 渲染作业表里的一行下级会话（与 jobSummaryLine 同一"一段时间一行"口径）。
func childSessionLine(child ChildSession) string {
	fields := []string{"-", child.SessionID, "child_session", child.Status}
	if child.Title != "" {
		fields = append(fields, child.Title)
	}
	if child.LastTurnState != "" {
		fields = append(fields, "last_turn="+child.LastTurnState)
	}
	if child.MilestoneID != "" {
		fields = append(fields, "milestone="+child.MilestoneID)
	}
	return strings.Join(fields, " ")
}

// childSessionLines 把一批下级会话折成表行（稳定顺序按入参）。
func childSessionLines(children []ChildSession) []string {
	lines := make([]string, 0, len(children))
	for _, child := range children {
		lines = append(lines, childSessionLine(child))
	}
	return lines
}
