// projection.go —— 子代理读面与进度面的**投影判据**（包级说明与台账见 doc.go）。
//
// 它拥有的不变量只有两句：
//  1. `execution.subagent_list` 的回执是索引投影的**副本**，且空集合回 `[]`；
//  2. `host.subsession.progress` 的幂等键是 `(sub_id, seq)`：`seq <= 已有` 一律
//     不动投影（重投与乱序旧帧同一个处置方向），空 `state` 不覆盖已有格。
//
// 边界：这里**不知道**连接、帧、路由表、索引实现、日志去处。输入只有契约类型，
// 输出只有契约类型与布尔。所以它搬得走、也测得了（progress_test.go 只 import
// 本包与契约）。
package subagentunit

import (
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
)

// ListProjection 把索引行里的子代理摘要投影成回执形状。
//
// 两条判据（契约注释写死，`contract/hub/subsession.go` `SubagentListResult`）：
//   - nil 在 JSON 里序列化成 null，驱动侧要为此多写一个分支，而"这个会话没有子进程"
//     本来就是常态——所以空集合必须回 `[]`；
//   - 回执与索引行**不共享底层数组**：调用方（或索引实现的复用缓冲）怎么改都
//     影响不到对方。
func ListProjection(subsessions []contracthub.SubsessionSummary) []contracthub.SubsessionSummary {
	out := make([]contracthub.SubsessionSummary, 0, len(subsessions))
	return append(out, subsessions...)
}

// MergeProgress 把一帧进度并进父会话索引投影里的那条摘要。
//
// 返回 (新的摘要, 真的改了, 是重投)。三种"没改"必须分清：
//   - 重投（`seq <= 已有`）：幂等命中，投影与计数都不动，duplicate=true；
//   - 乱序旧帧（同样 `seq <= 已有`）：进度只有"最新一格"这一个语义，按丢弃处理，
//     与重投同一个方向，duplicate=true；
//   - 空 `state`：`Seq` 会前进（"我收到了第 N 帧"是事实）但阶段格不被空值抹掉。
//
// 判据顺序不能换：先比 `Seq` 再判 `state`。反过来会让一帧空 state 的重投被读成
// "改了投影"，把幂等命中报成落地（`applied`/`duplicate` 两个读数就再也分不清）。
func MergeProgress(summary contracthub.SubsessionSummary,
	progress contracthub.SubsessionProgress) (contracthub.SubsessionSummary, bool, bool) {
	if progress.Seq <= summary.Seq {
		return summary, false, true
	}
	if progress.State != "" {
		summary.State = progress.State
	}
	summary.Seq = progress.Seq
	return summary, true, false
}
