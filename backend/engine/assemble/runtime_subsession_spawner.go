package assemble

// runtime_subsession_spawner.go — **起子进程端口**在执行面的落点。
//
// 本文件只做三件事：注入点（Set/With + RuntimeDeps）、一条"要不要委派"的判断、
// 以及委派之后**如实回报**（结果回读未接线 = 显式失败，不是空成功）。
//
// 它**不实现起进程**：`exec.Command` / `--spec` 临时文件 / `SEELEX_SUBSESSION_DEPTH`
// 累加 / `host.subsession.spawned|exited` 上报全是装配层（boot）的知识。这里出现
// 一句 `exec.Command` 就是越界——而且会让 backend 与 boot 互相认识（依赖方向反转）。
//
// 未装配（nil）时一个字也不经过这里：`RunWorker` 走原来那条进程内路径，
// 逐字节等价（判据是 `go test ./backend/... -count=1` 全绿 + 本文件的两条分支用例）。

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/RedHuang-0622/seelex/backend/multiagent/teamwork"
	"github.com/RedHuang-0622/seelex/backend/workunit"
	"github.com/RedHuang-0622/seelex/contract/dto"
)

// ErrSubsessionReadbackUnwired 是**"子进程跑完了，但结果在哪这一格还没接"**的显式结论。
//
// 为什么必须是一个可判定的错误而不是 nil：委派分支目前只做到"起进程 + 等待退出"，
// 结果回读（子写 store、父在子退出后读）属于阶段 4。返回 nil 就等于对收口说
// "这一轮成功了"，而正文其实是空的——那是**伪造成功**；返回空正文让上层自己猜，
// 就是**静默回空**。两种都比"一条明确的未接线结论"更坏：前者会把失败写进账本当成功，
// 后者会让人以为是模型没输出。
var ErrSubsessionReadbackUnwired = errors.New("subsession: 结果回读未接线（阶段 4 才接）")

// SetSubsessionSpawner 注入**起子进程端口**（nil = 撤下 = 回到父进程内执行）。
//
// 与其它启动期注入同形（SetTurnArchiver / SetSkillRegistry…）：装配点写一次，
// 运行期只读；读写都过同一把锁，因为回合跑在并发作业里。
func (r *Runtime) SetSubsessionSpawner(spawner workunit.SubsessionSpawner) {
	if r == nil {
		return
	}
	r.subsessionSpawnerMu.Lock()
	r.subsessionSpawner = spawner
	r.subsessionSpawnerMu.Unlock()
}

// WithSubsessionSpawner 是 SetSubsessionSpawner 的链式形态（装配点读起来像一句配置）。
func (r *Runtime) WithSubsessionSpawner(spawner workunit.SubsessionSpawner) *Runtime {
	r.SetSubsessionSpawner(spawner)
	return r
}

// currentSubsessionSpawner 取当前装配的端口（nil = 未装配）。
func (r *Runtime) currentSubsessionSpawner() workunit.SubsessionSpawner {
	if r == nil {
		return nil
	}
	r.subsessionSpawnerMu.RLock()
	defer r.subsessionSpawnerMu.RUnlock()
	return r.subsessionSpawner
}

// delegateWorkerSubsession 把这一轮 teammate 作业**委派给子进程**（spawner != nil 的那条分支）。
//
// 组件顺序是刻意的：**先起进程、再等它结束、最后如实回报**——中间不写本单元的运行期
// 记录（`markTeamUnitRunning`）。那份记录是"这一轮跑到哪"的事实源，跨进程之后由子进程
// 自己写（它在同一个 `store/workunit` 会话面里记自己），父再写一遍就是两份事实互相覆盖。
//
// 返回值的三种形态（都不许被上层当成"成功"）：
//   - 起不来：错误原文上抛（进程没起来，收口按失败分）；
//   - 起来了但非零退出 / 被 Kill：带退出码的错误；
//   - 起来了且零退出：ErrSubsessionReadbackUnwired——**本阶段到此为止**，结果在阶段 4 接回。
func (r *Runtime) delegateWorkerSubsession(ctx context.Context, spawner workunit.SubsessionSpawner, request teamwork.WorkerRequest, mainSessionID string) error {
	spawnRequest := workerSubsessionSpawnRequest(request, mainSessionID)
	process, err := spawner.Spawn(ctx, spawnRequest)
	if err != nil {
		return fmt.Errorf("teamwork: 起 subsession 进程失败（%s）: %w", spawnRequest.SubSessionID, err)
	}
	exit := waitSubsessionExit(ctx, process)
	if exit.Err != nil {
		return fmt.Errorf("teamwork: subsession %s（pid %d）未正常结束: %w", spawnRequest.SubSessionID, exit.PID, exit.Err)
	}
	if exit.ExitCode != 0 {
		return fmt.Errorf("teamwork: subsession %s（pid %d）以退出码 %d 结束（结果回读未接线，阶段 4）",
			spawnRequest.SubSessionID, exit.PID, exit.ExitCode)
	}
	return fmt.Errorf("%w：subsession %s（pid %d）已正常退出，但父侧还没有读结果的路径",
		ErrSubsessionReadbackUnwired, spawnRequest.SubSessionID, exit.PID)
}

// waitSubsessionExit 等子进程退出，并让**取消**能打断等待。
//
// ctx 结束时先 Kill 再等：只 Kill 不 Wait 会留一个僵尸（那正是"父退出留孤儿"的前半段），
// 只 Wait 不 Kill 则父的取消传不到子进程（父在等一个永远不会结束的东西）。Kill 的语义
// 由端口保证（`SubsessionProcess.Kill` 幂等且已退出=no-op），所以等待一定会回来。
func waitSubsessionExit(ctx context.Context, process workunit.SubsessionProcess) workunit.SubsessionExit {
	done := make(chan workunit.SubsessionExit, 1)
	go func() { done <- process.Wait() }()
	select {
	case exit := <-done:
		return exit
	case <-ctx.Done():
		_ = process.Kill(ctx.Err().Error())
		exit := <-done
		if exit.Err == nil {
			exit.Err = ctx.Err()
		}
		return exit
	}
}

// workerSubsessionSpawnRequest 把一次派活的载荷翻成"起一个子进程"的请求。
//
// 每一格都是**搬运**，不是重算：身份（SubSessionID）去 teamwork 的命名函数取，权限/插件/
// 提示词/模型档去成员表那一行取（`dto.TeamMember` 是契约层已有的那一条）。这种"只搬运"
// 是这一层的职责边界——在这里重算一次身份，就会在重启回灌时算出第二个会话号。
func workerSubsessionSpawnRequest(request teamwork.WorkerRequest, mainSessionID string) workunit.SubsessionSpawnRequest {
	role := strings.TrimSpace(request.Role)
	return workunit.SubsessionSpawnRequest{
		ParentSessionID: strings.TrimSpace(mainSessionID),
		SubSessionID:    subsessionIDFor(role, request.WorkItemID),
		Kind:            workunit.KindTeammate,
		RoleName:        role,
		WorkItemID:      strings.TrimSpace(request.WorkItemID),
		Member: dto.TeamMember{
			RoleName:         role,
			RoleSessionID:    request.RoleSessionID,
			ToolsPolicy:      request.ToolsPolicy,
			SystemPrompt:     request.SystemPrompt,
			PermissionGroups: request.PermissionGroups,
			Plugins:          request.Plugins,
		},
		Worktree: strings.TrimSpace(request.Worktree),
	}
}

// subsessionIDFor 派生子会话的稳定标识：Work Item 口径 = `<role>-<itemID>`（既有约定，
// 换算只走 teamwork.SceneNodeID 一处），非 Work Item 口径 = 角色名本身。
//
// 空 itemID 时**不**拼成 `<role>-`：那个尾巴会让"同一个角色在老口径下的两轮"变成两个
// 身份，记录与看板都对不上。
func subsessionIDFor(role, itemID string) string {
	if strings.TrimSpace(itemID) == "" {
		return role
	}
	return teamwork.SceneNodeID(role, itemID)
}
