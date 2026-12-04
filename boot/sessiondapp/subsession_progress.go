package sessiondapp

// subsession_progress.go — 子进程「各自在干什么」的生产上报点（wi-m2-progress-emit）。
//
// 缺口（docs/2026-11-09-subsession-dataflow/README.md §1.1 末尾那一条）：全仓只有
// `boot/app.go:434` 一处注入 `SubagentToolCallback`，而隔离出来的子进程走的是
// `RunSessionAssembly`——它**没有**注入，于是子进程今天没有任何工具活动来源：
// 板子侧 `host.subsession.progress` 就算接好了也无话可报。
//
// 本文件把那一格补上。四条口径先写在前面，实现阶段不要各写一遍：
//
//  1. **只调用既有接口**：注入点就是 `Runtime.SetSubagentToolCallback`
//     （`backend/engine/assemble/runtime_node.go:57` → `subagent.ToolEventState.SetCallback`，
//     `backend/multiagent/subagent/tool_events.go:37`）。backend 一行不改：工具步怎么收敛成
//     `contract/hub.SubsessionProgress` 帧，全部在本包。
//  2. **一帧一件事**：`ToolEventState` 每发布一条事件（起手 running / 终态 success|error）
//     就发一帧，即一个工具步 ≤ 2 帧。帧里只有工具名 / 状态 / 产物引用
//     `(node_id, event_id)`——**正文与参数一律不进帧**（一次 write_file 的参数可以是整份文件，
//     把它塞进推送等于把进度变成第二条时间线）。
//  3. **帧有硬上限**（自己定的，写在这里就当契约）：payload ≤ `MaxSubsessionProgressPayloadBytes`
//     （2 KiB）、step ≤ 128 字节、error ≤ 256 字节、node_id ≤ 128 字节。超了按
//     "先丢错误原文 → 再丢整段 payload"降级（只留 step+状态），并记一行。
//  4. **失败不连坐**：progress 发不出去只记一行日志（含累计计数），回合照跑；但绝不静默——
//     每一次失败都有一条可 grep 的 `[sessiond] host.subsession.progress 上报失败` 记录，
//     `Stats()` 另给累计读数。反过来（就地报错）会让一次推送失败拖垮整个回合。
//
// 身份口径：`sub_id` 取**本进程承载的子会话 ID**（子进程的 `--session-id`，也就是父宿主
// `host.subsession.spawned` 报出去的那个键）。帧里的 `sub_id` 与 `spawned` 必须逐字相同，
// 否则板子把 `(sub_id, seq)` 当成另一个子进程——首帧找不到摘要就被丢弃（hub 侧有日志）。
//
// 进程内唯一：一个进程一个上报器（一个进程只承载一个会话），`seq` 由本类型的计数器发，
// 与板子的去重键逐字对应；装配面重复注入时后到的覆盖先到的（同一个 Runtime 只有一个回调）。

import (
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/RedHuang-0622/seelex/backend/engine/assemble"
	"github.com/RedHuang-0622/seelex/contract/dto"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
)

const (
	// MaxSubsessionProgressPayloadBytes 是一帧 `payload` 的上限（2 KiB）。
	//
	// 为什么是 2 KiB 而不是更小/更大：帧本身就是"这一步在干什么"的一行摘要，
	// 2 KiB 足够放下工具名 + 状态 + 产物引用 + 一段截断的错误原文；而一条工具步的
	// 输出正文（read_file 一整份文件、bash 一整段日志）是几十 KiB 到 MiB 级——
	// 一个上限落在这里，就等于把"进度"和"正文"在**尺寸**上分了家。
	MaxSubsessionProgressPayloadBytes = 2048
	// MaxSubsessionProgressStepBytes 是 `step`（人读的一步，通常是工具名）的上限。
	MaxSubsessionProgressStepBytes = 128
	// MaxSubsessionProgressErrorBytes 是帧内错误原文的上限（原文更长的部分只留在本地日志/读面）。
	MaxSubsessionProgressErrorBytes = 256
	// MaxSubsessionProgressNodeBytes 是帧内 `node_id` 的上限（与 step 同量级）。
	MaxSubsessionProgressNodeBytes = 128
)

// subsessionProgressSender 是子进程进度的宿主上报口（`*SessiondHost` 满足它）。
//
// 用接口而不是具体类型，理由与 `approvalReporter` 一样：这样"接线是否真把帧送出去了"
// 可以用假上报口断在 boot 包里；生产路径传的是 `*SessiondHost` 自己。
type subsessionProgressSender interface {
	ReportSubsessionProgress(progress contracthub.SubsessionProgress) error
}

// subsessionProgressPayload 是一帧的 `payload`（hub **不解释**它：原样重放，§6 第 5 条）。
//
// 只有五格有意义，且每一格都是"有界的一行"：
//   - EventID / NodeID 是**产物引用**：同一对 `(node_id, event_id)` 是读面上找回那次
//     调用的锚点——**但读面不是** `host.query{op:"subagent.detail"}`：那条通道 2026-11-02
//     已被砍、代码里不存在（`contract/hub/methods.go` 里没有这个方法），列表与详情都走
//     同一份索引投影（`execution.subagent_list`），增量由 `host.subsession.progress` 推送维护
//     （口径同 `contract/hub/subsession.go` 的 `SubagentListParams`，不要恢复旧读面）；
//   - ResultBytes 只说"产物多大"，不搬产物；
//   - Arguments 一律不出现（它可能是一整份文件的内容）。
type subsessionProgressPayload struct {
	EventID     string `json:"event_id,omitempty"`
	NodeID      string `json:"node_id,omitempty"`
	Tool        string `json:"tool,omitempty"`
	Status      string `json:"status,omitempty"` // dto.ToolEventStatus 的词：running|success|error
	DurationMS  int64  `json:"duration_ms,omitempty"`
	ResultBytes int    `json:"result_bytes,omitempty"`
	Error       string `json:"error,omitempty"`
}

// SubsessionProgressReporter 把本进程的子代理工具活动收敛成 `host.subsession.progress` 帧。
//
// 生命周期：`NewSubsessionProgressReporter`（装配时就建，`RunSessionAssembly`）
// → 注入回调（同一处）→ `Attach` 接上报口（宿主 register 之后，`wireSubsessionProgress`）。
// 三段时间顺序是硬的：装配那一刻还没有连接，接早了就只能接个空。
type SubsessionProgressReporter struct {
	subID string

	mu       sync.Mutex
	sender   subsessionProgressSender
	errOut   io.Writer
	now      func() time.Time
	disabled string // 非空 = 本进程不报（附原因，一次也不发、也不刷日志）
	seq      uint64

	sent     uint64
	failed   uint64
	dropped  uint64 // 未接上报口（装配期/非 subsession）就来了事件
	oversize uint64 // 帧因超限降级（错误原文被丢或整段 payload 被丢）

	loggedNoSender bool
}

// NewSubsessionProgressReporter 建一个上报器（`subID` = 本进程承载的子会话 ID）。
//
// nil 的 errOut 退化成 io.Discard：日志口缺失不该让上报器不敢出声（那才是静默）。
func NewSubsessionProgressReporter(subID string, errOut io.Writer) *SubsessionProgressReporter {
	if errOut == nil {
		errOut = io.Discard
	}
	return &SubsessionProgressReporter{
		subID:  strings.TrimSpace(subID),
		errOut: errOut,
		now:    func() time.Time { return time.Now().UTC() },
	}
}

// SubID 返回帧里要写的 `sub_id`（空 = 这个上报器发不出合法帧，见 Observe）。
func (r *SubsessionProgressReporter) SubID() string {
	if r == nil {
		return ""
	}
	return r.subID
}

// Attach 接上上报口（宿主 register 之后调用；重复调用以后到的为准）。
//
// 接了就在回显里写一行：这是"子进程真的有进度可报"这件事在人这一侧的唯一凭据
// ——没有这一行，读日志的人分不清"没报"和"报不出去"。
func (r *SubsessionProgressReporter) Attach(sender subsessionProgressSender) {
	if r == nil || sender == nil {
		return
	}
	r.mu.Lock()
	r.sender = sender
	r.mu.Unlock()
	_, _ = fmt.Fprintf(r.errOut,
		"子进程进度上报点已接：sub=%s（一工具步一帧，payload≤%d 字节）\n",
		r.subID, MaxSubsessionProgressPayloadBytes)
}

// SetOutput 换日志口（装配时 ErrOut 还没有，随后由 SessiondApp 补上）。
func (r *SubsessionProgressReporter) SetOutput(errOut io.Writer) {
	if r == nil || errOut == nil {
		return
	}
	r.mu.Lock()
	r.errOut = errOut
	r.mu.Unlock()
}

// Disable 让上报器变成空操作（本进程不是 subsession 时用）。
//
// 为什么顶层会话要显式关掉而不是"发出去让板子丢"：顶层会话的 `session_id` 在板子的
// 索引里不是一条子进程摘要，每帧都会被 hub 按"找不到对应摘要"丢弃并写日志——
// 那是拿别人的日志刷自己的白屏。关掉并留一行原因，比发垃圾帧干净。
func (r *SubsessionProgressReporter) Disable(reason string) {
	if r == nil {
		return
	}
	r.mu.Lock()
	r.disabled = strings.TrimSpace(reason)
	errOut := r.errOut
	r.mu.Unlock()
	_, _ = fmt.Fprintf(errOut, "子进程进度上报点不接：%s\n", reason)
}

// Stats 返回累计读数 (已送达, 失败, 未接上报口, 超限降级)。
func (r *SubsessionProgressReporter) Stats() (sent, failed, dropped, oversize uint64) {
	if r == nil {
		return 0, 0, 0, 0
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.sent, r.failed, r.dropped, r.oversize
}

// Observe 是注入给 `Runtime.SetSubagentToolCallback` 的回调本体（一事件一帧）。
//
// 不做会话归属过滤：一进程一会话（D11），本进程里所有子代理节点都属于它承载的那个会话，
// 归属就是 `sub_id` 自己。过滤只会多一个"" 也要判断的分支。
//
// **不返回错误、不 panic**：它跑在工具调用的热路径上，任何把错误往上冒的写法都等于
// 让"进度报不上去"变成"工具调用失败"。
func (r *SubsessionProgressReporter) Observe(observation assemble.SubagentToolObservation) {
	if r == nil {
		return
	}
	r.emit(observation.Event)
}

// emit 把一个工具事件折成一帧发出去（串行：同一把锁里取号 + 送出去，顺序即 seq 顺序）。
func (r *SubsessionProgressReporter) emit(event dto.SubagentToolEvent) {
	step := clipText(event.Name, MaxSubsessionProgressStepBytes)
	if step == "" {
		step = "tool"
	}
	payload, oversize := subsessionProgressPayloadFor(event)

	r.mu.Lock()
	defer r.mu.Unlock()
	if r.disabled != "" {
		return
	}
	if r.subID == "" {
		// 没有 sub_id 就没有去重键，板子一定回 BAD_FRAME；发出去只是把一次可解释的
		// 本地丢失换成一次远程拒绝，所以在这里就停下并出声（只出一次）。
		r.failed++
		if !r.loggedNoSender {
			r.loggedNoSender = true
			_, _ = fmt.Fprintf(r.errOut,
				"[sessiond] host.subsession.progress 未上报：本上报器没有 sub_id（工具步 %q），后续同样不再重复打印\n",
				step)
		}
		return
	}
	if oversize {
		r.oversize++
	}
	r.seq++
	frame := contracthub.SubsessionProgress{
		SubID: r.subID,
		Seq:   r.seq,
		// 词表里的 running 说的是"这个子进程还在跑"，帧本身不代表状态迁移：
		// 终态（done/failed）由父宿主的 exited 与板子的对账决定，不在这里猜。
		State:   contracthub.SubsessionStateRunning,
		Step:    step,
		At:      r.now(),
		Payload: payload,
	}
	if err := frame.Validate(); err != nil {
		r.failed++
		_, _ = fmt.Fprintf(r.errOut,
			"[sessiond] host.subsession.progress 帧形状非法，丢弃（sub=%s seq=%d）：%v\n",
			r.subID, frame.Seq, err)
		return
	}
	if r.sender == nil {
		r.dropped++
		if !r.loggedNoSender {
			r.loggedNoSender = true
			_, _ = fmt.Fprintf(r.errOut,
				"[sessiond] host.subsession.progress 未接上报口，按丢弃处理（sub=%s seq=%d step=%s）；"+
					"接上之后不再打印这一行\n", r.subID, frame.Seq, step)
		}
		return
	}
	if err := r.sender.ReportSubsessionProgress(frame); err != nil {
		// **失败不连坐**：只记一行（含累计计数），本帧丢弃，工具调用与回合照旧往下走。
		// 不重试也不排队：进度是流，下一帧（更大 seq）就能接上；重试会把顺序变成尽力而为。
		r.failed++
		_, _ = fmt.Fprintf(r.errOut,
			"[sessiond] host.subsession.progress 上报失败（sub=%s seq=%d step=%s，累计失败 %d）：%v（本帧丢弃，回合继续）\n",
			r.subID, frame.Seq, step, r.failed, err)
		return
	}
	r.sent++
}

// subsessionProgressPayloadFor 把一次工具事件折成有界的 payload。
//
// 返回 (payload, 是否超限降级)。降级顺序写在注释里就是口径：
//   - 先丢 `error` 原文（错误原文本来就同时留在本地日志与读面）；
//   - 再丢整段 payload（只留 step + 状态），因为一帧"说明不了什么"也好过一帧"塞爆推送"。
func subsessionProgressPayloadFor(event dto.SubagentToolEvent) (json.RawMessage, bool) {
	payload := subsessionProgressPayload{
		EventID:     clipText(event.ID, MaxSubsessionProgressStepBytes),
		NodeID:      clipText(event.NodeID, MaxSubsessionProgressNodeBytes),
		Tool:        clipText(event.Name, MaxSubsessionProgressStepBytes),
		Status:      event.Status.String(),
		DurationMS:  event.Duration.Milliseconds(),
		ResultBytes: len(event.Result),
		Error:       clipText(event.Error, MaxSubsessionProgressErrorBytes),
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return nil, false
	}
	if len(raw) <= MaxSubsessionProgressPayloadBytes {
		return raw, false
	}
	payload.Error = ""
	if raw, err = json.Marshal(payload); err == nil && len(raw) <= MaxSubsessionProgressPayloadBytes {
		return raw, true
	}
	return nil, true
}

// clipText 按**字节上限**截断，但不把一个 UTF-8 字符切成两半（切坏了 Board 侧日志会乱码）。
//
// 空白值一律折成空串：`"  "` 会被 `SubsessionIdentity.Validate` 一类判据当成"已上报"，
// 这里是同一个取向——空就是空，不要占位。
func clipText(value string, max int) string {
	value = strings.TrimSpace(value)
	if value == "" || max <= 0 {
		return ""
	}
	if len(value) <= max {
		return value
	}
	cut := max
	for cut > 0 && !utf8.RuneStart(value[cut]) {
		cut--
	}
	return strings.TrimSpace(value[:cut]) + "…"
}

// subagentToolSetter 是装配面要的那一格：`*assemble.Runtime` 的实现委托
// `subagent.ToolEventState.SetCallback`（`backend/multiagent/subagent/tool_events.go:37`）。
//
// 声明成接口只为"接线是否真的注入了"能在这个包里断言（判据用例的替身与
// `*assemble.Runtime` 的方法签名逐字相同）。
type subagentToolSetter interface {
	SetSubagentToolCallback(callback func(observation assemble.SubagentToolObservation))
}

// attachSubagentToolProgress 把上报器接到工具活动分发器上（**子进程装配面的那一行**）。
//
// nil 一侧直接返回：没有 Runtime（装配失败）或没有上报器时，宁可"没有进度来源"，
// 也不留一个只在运行时才炸的回调。
func attachSubagentToolProgress(setter subagentToolSetter, reporter *SubsessionProgressReporter) {
	if setter == nil || reporter == nil {
		return
	}
	setter.SetSubagentToolCallback(reporter.Observe)
}
