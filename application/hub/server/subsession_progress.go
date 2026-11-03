package server

import (
	"context"
	"fmt"
	"strings"

	"github.com/RedHuang-0622/seelex/application/hub/units/subagentunit"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
)

// 本文件是 `host.subsession.progress`（宿主/子进程 → 板，单向 push）的落点。
//
// 四条口径（docs/2026-11-09-subsession-dataflow/README.md §4.1 幂等列 + §6）：
//  1. **幂等键是 `(sub_id, seq)`**（`contract/hub/subsession.go` `SubsessionProgress.Key()`）：
//     重投只是重复事实，投影与计数都逐字不变（去重靠投影里那条摘要的 `Seq`，不另建表）；
//  2. **不进 pending 表、不回 `host.query_result`**：progress 是既成事实、不需要被回答。
//     板侧本来就没有 pending 表（`rg pending application/hub/server` 只命中 listener 的
//     IO 挂起与 observer 的挂起订阅），这里也不许为它开一张（§6.2）；
//  3. **不参与计数**：`SubsessionCount` 只由 `spawned`/`exited` 的 ±delta 维护
//     （`lru_rpc.go` `bumpSubsessionCount`），进度**一格都不碰**；
//  4. **不进事件库**：进度是高频小事件，落点是索引行里的可选摘要（§6.3），
//     走 `host.append` 会把时间线撑爆。
//
// 归属解析（载荷里**没有** `session_id`，§4.1 target=subsession）：按发送连接的身份定，
// 走 `hostlink.go` 的同一张路由表（`hostOrigin`），不新建"子进程 → 会话"查找表（§6.5）。

// subsessionProgressResult 是这一帧的**帧级回执**（协议要求每个请求有 result/error）。
//
// 它不是业务回执：progress 没有"被回答"这回事。三个字段只是让发送方与判据能分清
// "收到了"、"真的改了投影"、"这是重投"三件事——特别是 `applied=false` 必须能看见，
// 否则丢弃与落地在发送方看起来一模一样。
type subsessionProgressResult struct {
	Accepted bool `json:"accepted"`
	// Applied 表示这一帧真的改动了索引投影（false = 重投 / 没有可落的摘要）。
	Applied bool `json:"applied"`
	// Duplicate 表示同一 `(sub_id, seq)` 已经落过（幂等命中，投影未写）。
	Duplicate bool `json:"duplicate,omitempty"`
}

// handleHostSubsessionProgress 收一帧子进程进度：先校验，再去重，最后并进索引投影。
//
// 畸形帧（解不出来 / `Validate()` 不过）回**本地** `BAD_FRAME`（`server.go` 的
// `LocalCodeBadFrame`），不是协议码——13 个协议错误码一个都不许加，这条路上也确实
// 没有"协议语义上的拒绝"可表达（§4.1 错误码列写的就是"无回执错误"）。
func handleHostSubsessionProgress(_ context.Context, s *Server, conn *connState,
	frame contracthub.Frame) (any, *contracthub.ProtocolError) {
	var progress contracthub.SubsessionProgress
	if err := frame.DecodeParams(&progress); err != nil {
		return nil, protocolError(LocalCodeBadFrame,
			"host.subsession.progress 载荷无法解析: "+err.Error(),
			`载荷形如 {"sub_id":"arch-1","seq":7,"state":"running","step":"read_file"}`)
	}
	progress.SubID = strings.TrimSpace(progress.SubID)
	if err := progress.Validate(); err != nil {
		return nil, protocolError(LocalCodeBadFrame,
			"host.subsession.progress 载荷非法: "+err.Error(),
			"sub_id 必填；seq 必须为正（去重键是 (sub_id, seq)，0 与\"未赋值\"不可区分）；"+
				"state 取 contract/hub.SubsessionStates() 词表（queued/running/done/failed）")
	}
	sessionID, owner, ok := s.hostOrigin(conn)
	if !ok {
		return nil, protocolError(LocalCodeBadFrame,
			"host.subsession.progress 来自一条还没 host.register 的连接",
			"progress 的归属靠路由表定：先 host.register（子进程带 parent 块），再推进度")
	}
	if owner != nil && owner.subID != progress.SubID {
		// 身份取自 register 的 parent 块，不取自载荷：子进程不许替别人推进度，
		// 否则一个子进程就能改花父会话里任意一条摘要。
		return nil, protocolError(LocalCodeBadFrame,
			fmt.Sprintf("子进程连接 %q 上报了别人的 sub_id=%q", owner.subID, progress.SubID),
			"子进程只许推自己的进度；父会话要报子进程进度请用父宿主那条连接")
	}

	applied, duplicate := s.applySubsessionProgress(context.Background(), sessionID, progress)
	switch {
	case duplicate:
		s.logf("subsession.progress: session=%s key=%s 重投（投影与计数不动）",
			sessionID, progress.Key())
	case !applied:
		// 首帧早到（progress 先于 spawned）在这里**丢弃**并留一条可解释日志：
		// 建占位摘要会让 SubsessionCount 与投影打架（新建那一支按口径要 +1，
		// 而进度不许参与计数），spawned 到了之后还会因为"摘要已存在"漏掉那次 +1；
		// 记一笔日志则把"发生过这一帧、它被丢了、为什么"留在现场。
		// 代价有界：进度是流（seq 递增），下一帧就能落到 spawned 建好的那条摘要上。
		s.logf("subsession.progress: session=%s key=%s state=%s 找不到对应摘要（spawned 尚未到达"+
			"或该会话未被索引），按丢弃处理——下一帧（更大 seq）会重新落地",
			sessionID, progress.Key(), progress.State)
	default:
		// `At`（事实发生时刻）与 `Step` 在摘要里没有对应的格（不许改 contract），
		// 只进日志：日志是这两格唯一的落点，也是"当时那一步"唯一可回查的地方。
		s.logf("subsession.progress: session=%s key=%s state=%s step=%s at=%s",
			sessionID, progress.Key(), progress.State, progress.Step, formatProgressAt(progress))
	}
	return &subsessionProgressResult{
		Accepted: true, Applied: applied, Duplicate: duplicate,
	}, nil
}

// applySubsessionProgress 把一帧进度并进父会话索引投影里的那条摘要。
//
// 返回 (真的改了, 是重投)。两种"没改"必须分清：重投（幂等命中，不写盘）与
// 无行可落（首帧早到，见上面的丢弃口径）。
//
// 复用 `upsertSubsessionWith`（同一份 Get/改/Put 骨架）与 `mergeSubsessionIdentity`
// （身份只并、非空才覆盖），**不新建**第二份索引；`createIfMissing=false` 是这条路径
// 与 `spawned` 的唯一区别，也是"进度不参与计数"的实现保证——新建那一支会 +1。
func (s *Server) applySubsessionProgress(ctx context.Context, sessionID string,
	progress contracthub.SubsessionProgress) (applied, duplicate bool) {
	found := false
	// 身份段只带 sub_id（progress 不携带身份：身份的第一手事实是 spawned 与子进程
	// 自己的 register）。交给 mergeSubsessionIdentity 处理，空值一律不覆盖已有格。
	s.upsertSubsessionWith(ctx, sessionID,
		contracthub.SubsessionIdentity{SubID: progress.SubID}, false,
		func(summary *contracthub.SubsessionSummary) bool {
			found = true
			// 去重方向（`seq <= 已有` 一律不动、空 state 不覆盖已有格）是
			// `subagentunit.MergeProgress` 的判据；这里只负责把结果写回索引行。
			merged, changed, wasDuplicate := subagentunit.MergeProgress(*summary, progress)
			duplicate = wasDuplicate
			if !changed {
				return false
			}
			*summary = merged
			return true
		})
	return found && !duplicate, duplicate
}

// formatProgressAt 只用于日志：事实时刻优先，缺省写"未上报"。
func formatProgressAt(progress contracthub.SubsessionProgress) string {
	if progress.At.IsZero() {
		return "(未上报，按板子收到时刻)"
	}
	return progress.At.UTC().Format("2006-01-02T15:04:05.000Z07:00")
}
