package contract

import (
	"github.com/RedHuang-0622/seelex/contract/dto"
)

// WorkspaceDiffPort 是「工作区未提交改动的只读 unified diff」optional 端口
// （HITL 证据面 H1：审批卡与 review chip 共用同一条通道）。
//
// 为什么单独一个端口，而不是塞进 WorkspaceTreePort：元数据面（列改动）
// 与证据面（看 diff）的调用频率与代价差着两三个数量级——前者一次列全部路径，
// 后者按需拉一两条补丁。合成一个端口会让"只读元数据"这句承诺失效（谁都能
// 顺手从元数据入口拖出全文）。同时它是 optional 的：只读宿主（最小装配 / 测试
// 桩）没有 diff 面时必须显式提示「暂不支持 diff」，而不是让元数据端口被动
// 升级成带正文的通道。
//
// 实现方（workspace.Repo.GitDiff）必须与元数据面共用**同一条**可见性边界：
// 相对路径 + containment、忽略目录与敏感文件名过滤在这里同样生效，被拦下的
// 条目计入 Result.Filtered（显式"另有 N 条未展示"，不静默省略）；每条 diff 的
// 字节/行数上限由实现钳制并如实标记 Truncated。
type WorkspaceDiffPort interface {
	// GitDiff 拉取 root 内若干路径的 unified diff（只读；固定 argv、带超时；
	// 非 git 仓库或 git 不可用以 Result.Error 描述，不返回 Go error）。
	// 请求目标是工作区相对路径（+ 可选原路径，重命名两侧都要在 pathspec 里才
	// 配得上对），非法路径形状（空串）是调用方传错参数，返回 Go error。
	GitDiff(root string, query dto.WorkspaceDiffQuery) (dto.WorkspaceDiffResult, error)
}
