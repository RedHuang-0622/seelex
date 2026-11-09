package assemble

// runtime_worker_scene_binding.go 鈥斺€?worker 鍥炲悎鐨?*鐜板満缁戝畾**锛氬洟闃熸垚鍛樹笉鎸佹湁 worktree锛?// 鎸佹湁鐨勬槸 Work Item锛泈ork item 鎸佹湁 worktree銆傛墍浠?杩欎竴杞鐪嬪摢涓幇鍦?鍙寜
// <role>-<item> 杩欎釜閿幓娉ㄥ唽琛ㄩ噷鎵撅紝鎵句笉鍒板氨缁戜富浼氳瘽鏍癸紝骞剁暀涓€鏉″彲瑙佺棔杩癸紙涓嶉潤榛樺洖閫€锛夈€?//
// 浠?runtime_teamwork.go 鍒囧嚭鏉ュ彧涓鸿閭ｄ釜鏂囦欢鍥炲埌浣撶Н棰勭畻鍐咃紙contract 鐨?// TestBM001FileSizeBudget锛氳秴棰勭畻灏辨媶鏂囦欢锛屼笉璁告斁瀹介绠楋級銆傞€昏緫涓庢敞閲婁竴瀛楁湭鏀广€?
import (
	"fmt"
	"log"
	"strings"
	"time"

	"github.com/RedHuang-0622/seelex/backend/multiagent/teamwork"
	seeletelemetry "github.com/RedHuang-0622/seelex/internal/telemetry"
)

// bindWorkerProjectRoot 把角色会话的工具根绑到它这一轮该看到的**现场**：
// **Work Item 级现场是唯一现场**，没有就绑主会话根，并留一条可见痕迹（不静默）。
//
// 口径（用户决定）：**团队成员不持有 worktree，持有 Work Item；work item 持有 worktree**。
// 于是"这一轮该看哪儿"只有一问——这件事有没有自己的现场。teammate 级现场
// （`seelex/<role>`，nodeID = 角色名）不再是 worker 回合的落点：绑根这一侧不认它，
// 也不为角色另建场景（角色级建现场的老路只留在团队收口那条路上，见 ReleaseWorkspace）。
//
// **两处命名必须是同一个键**：进计划与账本的 Worktree 是**指派名**（带 `seelex/`
// 分支前缀，见 teamwork.WorkItemWorktreeName），而 worktree 管理器的注册键是**裸
// nodeID**（branch = "seelex/" + nodeID，见 workItemNodeID）。拿指派名直接查注册表
// 必然查空 → 静默回退主会话项目根，teammate 的 read_file/write_file/bash 因此全落在
// main 上（"worktree 的归属总是去到 main"）。去前缀的换算只有 workItemNodeID 一处，
// 这里复用它，不重新拼命名。
func (r *Runtime) bindWorkerProjectRoot(mainSessionID string, request teamwork.WorkerRequest) {
	roleSessionID := strings.TrimSpace(request.RoleSessionID)
	if r == nil || r.projectScope == nil || roleSessionID == "" {
		return
	}
	if scenePath := r.workItemScenePath(request.Role, request.WorkItemID, request.Worktree); scenePath != "" {
		_ = r.projectScope.BindFor(roleSessionID, scenePath)
		return
	}
	root := strings.TrimSpace(r.projectScope.RootFor(strings.TrimSpace(mainSessionID)))
	if root == "" {
		return
	}
	_ = r.projectScope.BindFor(roleSessionID, root)
	// 回退是**显式**的：这件事没有现场本身是一条事实，缺了它下一次"归属总是去到 main"
	// 又只能从现场日志倒着猜（见 noteSceneFallback）。
	r.noteSceneFallback(request, root)
}

// workItemScenePath 返回这件事的**现场路径**；空串 = 这件事没有自己的现场。
//
// "有现场"的判据只有一条：注册表里有没有 `<role>-<item>` 这个键
// （teamwork.SceneNodeID，与 BindWorkspace 建现场**同一个键**）。指派名与这个键不
// 一致时不绑——宁可退回主会话根并留痕，也不把别人的现场认成这一轮的落点。
func (r *Runtime) workItemScenePath(role, workItemID, worktreeName string) string {
	role, workItemID = strings.TrimSpace(role), strings.TrimSpace(workItemID)
	if role == "" || workItemID == "" || r.worktreeMgr == nil {
		return "" // 非 Work Item 口径的派发：没有现场可取（成员不持有 worktree）
	}
	nodeID := teamwork.SceneNodeID(role, workItemID)
	if assigned := workItemNodeID(worktreeName); assigned != "" && assigned != nodeID {
		return ""
	}
	info, ok := r.worktreeMgr.Info(nodeID)
	if !ok {
		return ""
	}
	return strings.TrimSpace(info.Path)
}

// workerSiteWorktree 把一次 worker 派工折成子进程 spec 要的**绝对现场路径**。
//
// 判据与 bindWorkerProjectRoot 同源：先取 Work Item 现场；没有现场时回落主会话
// 项目根。空串只表示父侧本身没有项目根——不是“让子进程猜宿主根”。
func (r *Runtime) workerSiteWorktree(request teamwork.WorkerRequest, mainSessionID string) string {
	if r == nil {
		return ""
	}
	if scenePath := r.workItemScenePath(request.Role, request.WorkItemID, request.Worktree); scenePath != "" {
		return scenePath
	}
	if r.projectScope == nil {
		return ""
	}
	return strings.TrimSpace(r.projectScope.RootFor(strings.TrimSpace(mainSessionID)))
}

// noteSceneFallback 把"这一轮没有现场、退回主会话根"记成一条**可见痕迹**：
// 一条进程日志（运维在控制台/日志里就能看见）+ 一条 B 类摘要（durable，与统一事件库
// 同库落盘，Kind=scene / Status=failed——它不是成功，是降级）。
//
// 为什么两条：日志回答"刚才发生了什么"，摘要回答"这件事发生过几次、属于哪个节点"，
// 而"掉回 main 却查不出来"正是这条降级路径上一次的现场。
func (r *Runtime) noteSceneFallback(request teamwork.WorkerRequest, mainRoot string) {
	role := strings.TrimSpace(request.Role)
	itemID := strings.TrimSpace(request.WorkItemID)
	nodeID := role
	if itemID != "" {
		nodeID = teamwork.SceneNodeID(role, itemID)
	}
	detail := fmt.Sprintf("work_item=%q role=%q session=%q 无 item 现场，退回主会话根 %q",
		itemID, role, strings.TrimSpace(request.RoleSessionID), mainRoot)
	log.Printf("seelex: teammate 现场缺失（%s）", detail)
	if r.summaryLog == nil {
		return
	}
	r.summaryLog.RecordSummary(seeletelemetry.SummaryEvent{
		Kind:   "scene",
		Name:   "worktree_fallback",
		Status: "failed",
		At:     time.Now(),
		NodeID: nodeID,
		Detail: detail,
	})
}
