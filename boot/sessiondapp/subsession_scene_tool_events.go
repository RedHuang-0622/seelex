package sessiondapp

// subsession_scene_tool_events.go — subsession 回合的「工具步要上报」标记（wi-m2-progress-producer）。
//
// 缺口：隔离出去的子会话进程跑完 3 个 `read_file` 工具步，板上 **0 帧**。
// 事件源那一侧（`boot/subsession_progress.go` 的上报器）是接好的，卡在闸门上：
// `backend/multiagent/subagent/tool_events.go` 的 `Middleware` 只认
// `dto.SceneScope{SceneID: 非空, Role: RoleSubAgent}`——那是"同进程里 fork 出来的
// 子代理节点"的记号。子会话进程跑的是一轮**普通会话**，没有、也不该有场景作用域。
//
// 修法的选择（以及为什么不是"往 ctx 里塞一个 RoleSubAgent 的 SceneScope"）：
//
//	`SceneScope.Role` 在别处有读者，塞进去会连着改它们的行为——
//	  · `backend/engine/account/manager.go` 的 `nodeRequest`：`roleAccounts[scope.Role]`
//	    → `leastBusyForRole` → `ResolveForBranch`，即**按角色选账户**：子会话回合的
//	    选账号会从"默认"变成"按 subagent 角色"，池子/可用性直接影响回合能不能跑；
//	  · `backend/tool/registry/policy.go`（工具可见面）与 `delegatedExecutionPlane`
//	    （SceneScope 的 subagent 记号会让整轮被当成被委派执行面：零审批卡 + mandate
//	    沙箱档）；
//	  · `internal/stream/stream.go` 的路由通告标签会从 agent 变 subagent。
//
//	反过来说，本文件只放一枚**专用标记**（`subagent.WithSceneToolEvents`），
//	它在这两个包之外的读者是**零**：爆炸半径锁在 tool_events.go 一个文件里。
//
// 为什么标记打在回合执行器这一层而不是引擎里：工具可见性、权限面都是"每轮从 ctx
// 现算"的口径（见 `boot/sessiond_teammate.go` 的注释），标记跟着同一个 ctx 走，
// 工具派发时自然看得到；而且这一层是**装配知识**（"这个进程承载的是哪个子会话"），
// 引擎不知道、也不该知道。

import (
	"context"
	"errors"

	subagentsession "github.com/RedHuang-0622/seelex/backend/multiagent/subagent"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
)

// subsessionSceneTurnRunner 给 subsession 的每一轮打上「工具步要上报」的标记，
// 节点 ID 就是本进程承载的那个子会话（= 父宿主 `host.subsession.spawned` 报出去的
// `sub_id`，也是本进程进度帧里的 `sub_id`——三者必须逐字相同，否则板子会把同一
// 个子进程当成两个）。
//
// 它**装在 TeammateTurnRunner 外面**（`boot/sessiond.go` 的 Serve）：teammate 那一层
// 管的是"这一轮装哪些权限/插件"（每轮现算的能力轴），这一层管的是"这一轮的活动归谁"
// （身份轴）。两层顺序不改变任何一方的语义：外层只 prepend 一枚 ctx 值，内层照旧
// 先权限面、后插件面。
//
// 不带 `--kind=teammate` 的子会话（wiring 为空、走裸 `EngineTurnRunner`）也装：
// 判据 2 要的是"子进程自己的工具步能被板上看到"，那跟它装没装员工装配面无关。
type subsessionSceneTurnRunner struct {
	Inner TurnRunner
}

// RunTurn 跑一轮：ctx 上带"本回合的工具步属于本子会话"这一格。
func (r *subsessionSceneTurnRunner) RunTurn(ctx context.Context, sessionID, turnID, input string, emit func(contracthub.HostEvent)) error {
	if r == nil || r.Inner == nil {
		return errors.New("boot: subsession 回合缺少执行器")
	}
	return r.Inner.RunTurn(subagentsession.WithSceneToolEvents(ctx, sessionID), sessionID, turnID, input, emit)
}
