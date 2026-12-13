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
