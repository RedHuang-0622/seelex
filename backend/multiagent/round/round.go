// Package round 是 job / subagent / teammate 三层共用的**一轮回合执行核**：
// `RunRound(Scene + Member + Task) → Record` —— 一处实现、两处调用（W6 / D10）。
//
// 两条既有执行路径此前各写一遍"跑一轮"，而且是**同一件事**：
//
//	subagent（父进程内的协程）：`backend/tool/node/agent_node.go` 的 `AgentNode.Run`
//	    节点会话 SetMaxLoops → `ChatStream`（分片投进节点实时面）→ 完成节点记录；
//	teammate（独立进程 / 进程内两种宿主）：`backend/engine/assemble/runtime_role_turn.go`
//	    的 `runRoleRound` 角色引擎 → 重设系统提示 → `ChatStream`（分片交给 OnDelta）→ 单元记录。
//
// 两边重复的**不是**"怎么装配执行面"（那边差得远：节点走 PromptBlocks/SceneScope，
// 角色走权限主体/插件装配/项目根绑定——那些留在各自的装配处，一处也没搬），而是**一轮回合
// 本身的协议**：
//
//   - 一轮**恰好一条** Record（跑挂也是记录，不是"没产出"）；
//   - 正文分片在**跑的过程中**经注入的端口扇出（不在回合结束后补投影）；
//   - 空分片不是"正在写什么"，不投；
//   - 执行面取不到 / 不支持本轮要求 ⇒ 显式错误，绝不假装跑过一轮。
//
// 为什么 Record 的**落点**不做成端口：两处的落点语义本来就不同（subagent 是"完成节点记录"
// 一格，teammate 是"running 先写、终态后补"的两阶段单元记录 + 作业输出文件）。把落点抽成
// 端口，只会得到一个双方各写一遍、谁也不共用的空壳；**共用的是 Record 的形状与不变量**，
// 落点由调用方拿返回值自己落（这正是 Job 面与 Lifecycle 面已有的分工）。
//
// 刻意**不**装什么（装了就是为抽象而抽象）：
//
//   - 会话获取：`Ports.Open` 由调用方给（哪一份会话、是否 Register、权限怎么分，都是宿主事实）；
//   - 循环上限：`SetMaxLoops` 是**引擎构造**的一部分（角色会话开一次、节点会话每节点一次），
//     不是每轮动作——放进本包就会对"已经设好的引擎"再设一遍，语义反而变糊；
//   - 工具事件 / 回合收口回调：那是观察面与台账，`LoopHooks` 与装配层的观察者已经在做，
//     再立一条统一事件流就是第二份进度真相（见 `backend/workunit/contract.go` 的同一句判据）。
package round

import (
	"context"
	"fmt"
	"time"

	"github.com/RedHuang-0622/seelex/backend/workunit"
)

// Engine 是一次回合真正要驱动的执行面：角色会话引擎与框架会话在这一点上同形
// （`roleEngine` 与 `*session.Session` 都满足它）。
//
// 只要求**跑**这一格：系统提示与历史清空按需协商（见 `systemPromptSetter` /
// `historyClearer`）——subagent 的系统提示是装配期给的（PromptBlocks），回合里根本不该改，
// 强行要求 SetSystemPrompt 只会逼出一个 no-op 实现来掩盖"这里不支持"。
type Engine interface {
	// ChatStream 跑一轮有界回合，正文分片逐段回调（onChunk 为 nil = 不要分片）。
	ChatStream(ctx context.Context, input string, onChunk func(string)) (string, error)
}

// systemPromptSetter 是"按轮重设系统提示"的能力（角色会话引擎有；节点会话没有）。
type systemPromptSetter interface{ SetSystemPrompt(prompt string) }

// historyClearer 是"清空历史"的能力（本轮上下文完全由正文自带的回合需要它）。
type historyClearer interface{ ClearHistory() }

// Member 是本轮**是谁在跑**的读数：角色名 + 本轮装配出来的系统提示。
//
// 系统提示是"这一轮装配的那一份"（含技能目录、中断恢复说明、作业纪律），因此按轮给：
// 引擎的 prompt 是建会话那一刻定死的，而装配集合会变。
type Member struct {
	// Role 是逻辑角色名（teammate 的角色名；subagent 留空，它的身份就是场景节点号）。
	// 它只用于记录与错误文案，**不作任何判据**。
	Role string
	// SystemPrompt 是本轮的系统提示；空 = 不改引擎现有的那一份。
	//
	// "空 = 不改"不是省事：`SetSystemPrompt("")` 会把一条**空系统消息**顶进历史
	// （见框架 `session.Session.SetSystemPrompt`），等于把节点会话装配期的提示清成空串。
	SystemPrompt string
}

// Task 是本轮要跑的那件事的正文与上下文口径。
type Task struct {
	// Input 是本轮交给执行面的正文（工作正文 / 对话轮次的消息原文）。
	Input string
	// FreshContext 表示本轮的模型上下文完全由 Input 自带，跑之前清空引擎历史
	// （员工要连续历史；ADVISOR 评审恰恰相反——隔离由构造保证）。
	FreshContext bool
}

// Request 是一次回合的**全部输入**：Scene + Member + Task。
type Request struct {
	Scene  workunit.Scene
	Member Member
	Task   Task
}

// identity 是错误文案里的"这一轮是谁的活"（优先角色名，其次场景节点号）。
func (r Request) identity() string {
	if role := r.Member.Role; role != "" {
		return role
	}
	if node := r.Scene.NodeID; node != "" {
		return node
	}
	return "（未命名单元）"
}

// Record 是一轮回合的结论：**一轮一条**，跑挂也是记录。
//
// Output 是执行面**原样**返回的正文（不裁剪、不改写）：trim 与否是读面的口径
// （teammate 交结论要 trim，子代理的节点产出原样进 merge-back），在这里统一处理就会
// 悄悄改掉某一侧的既有字节。
type Record struct {
	Scene     workunit.Scene
	Role      string
	Output    string
	Err       error
	StartedAt time.Time
	EndedAt   time.Time
}

// Ports 是两种宿主形态的差异所在（注入，不在本包里 `if kind == ...`）。
type Ports struct {
	// Open 取（必要时开）本单元的执行面：会话从哪来、要不要注册、权限怎么分，是宿主事实。
	// 返回错误 = 这一轮没有跑起来（仍产出一条失败的 Record）。
	Open func(ctx context.Context, request Request) (Engine, error)
	// Deltas 是正文分片的落点：父进程内直连实时面（`LiveDispatcher.RecordAssistant`），
	// 独立进程里换成事件流（分片过边界后再由宿主投进分发器）。nil = 不扇出。
	Deltas func(delta string)
}

// RunRound 跑一轮：取执行面 → 按需设提示 / 清历史 → 跑 → 交出一条 Record。
//
// **恰好一条 Record**是这条实现唯一的硬不变量：三个失败出口（端口未装配 / 取执行面失败 /
// 执行面不支持本轮要求）与成功路径走同一个返回点，没有"没产出"这种第四种结局。
func RunRound(ctx context.Context, ports Ports, request Request) Record {
	if ctx == nil {
		ctx = context.Background()
	}
	record := Record{Scene: request.Scene, Role: request.Member.Role, StartedAt: time.Now()}
	// finish 是唯一的出口：任何分支都在这里收口（时刻 + 返回同一个 record 值）。
	finish := func() Record {
		record.EndedAt = time.Now()
		return record
	}

	if ports.Open == nil {
		record.Err = fmt.Errorf("回合 %s：执行面获取端口未装配", request.identity())
		return finish()
	}
	engine, err := ports.Open(ctx, request)
	if err != nil {
		record.Err = fmt.Errorf("回合 %s：取执行面失败: %w", request.identity(), err)
		return finish()
	}
	if engine == nil {
		record.Err = fmt.Errorf("回合 %s：执行面端口交回空引擎", request.identity())
		return finish()
	}

	if prompt := request.Member.SystemPrompt; prompt != "" {
		setter, ok := engine.(systemPromptSetter)
		if !ok {
			// 显式失败而不是"跳过设提示继续跑"：跳过会让这一轮跑在一份**不是本轮装配的**
			// prompt 上，而它照样交出一条看起来成功的 Record（静默错装配）。
			record.Err = fmt.Errorf("回合 %s：执行面不支持按轮重设系统提示", request.identity())
			return finish()
		}
		setter.SetSystemPrompt(prompt)
	}
	if request.Task.FreshContext {
		clearer, ok := engine.(historyClearer)
		if !ok {
			record.Err = fmt.Errorf("回合 %s：执行面不支持清空历史（本轮要求上下文由正文自带）", request.identity())
			return finish()
		}
		clearer.ClearHistory()
	}

	record.Output, record.Err = engine.ChatStream(ctx, request.Task.Input, deltaSink(ports.Deltas))
	return finish()
}

// deltaSink 把分片落点包成执行面要的回调：空分片不投（它不是"正在写什么"，只是噪声）。
func deltaSink(sink func(delta string)) func(string) {
	if sink == nil {
		return nil
	}
	return func(delta string) {
		if delta == "" {
			return
		}
		sink(delta)
	}
}
