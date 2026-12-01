package gui

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/RedHuang-0622/seelex/contract/dto"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
	"github.com/RedHuang-0622/seelex/driver/port"
)

// bridge_dots.go —— Dot 管理面板的 Wails 桥（v26）。
//
// 桥的原则（bridge_team.go 同款）：只做参数归一 + deps 转发，不持状态、不写
// 业务判定。方法名自动进 Wails Bind（run_wails.go 的整体绑定），前端按名反射调用。

// DotList 返回全部 Dot 投影与本板的 bound 上限读数。
//
// 回执用 contracthub.DotListResult（与 hub 协议 dot.list 同一份形状）：Wails v2 的
// Call 只序列化 ≤2 个返回值，三返回值在 JS 侧解析成 null（见
// bridge_wails_arity_test.go 的反射钉子）。
func (bridge *Bridge) DotList() (contracthub.DotListResult, error) {
	ctx := bridge.requestContext()
	if cat, ok := bridge.deps.Dots.(port.DotCatalog); ok {
		return cat.ListDotCatalog(ctx)
	}
	dots, pinnedLimit, err := bridge.deps.Dots.ListDots(ctx)
	if err != nil {
		return contracthub.DotListResult{}, err
	}
	return contracthub.DotListResult{Dots: dots, PinnedLimit: pinnedLimit}, nil
}

// DotCreate 新建一个 Dot（unbound，无渠道无 master）。
func (bridge *Bridge) DotCreate(name, plugin, projectID string) (dto.DotView, error) {
	return bridge.deps.DotActions.DotCreate(bridge.requestContext(), dto.DotSpec{Name: name, Plugin: plugin}, projectID)
}

// DotUpdate 干净编辑 Dot 的身份包/自定义提示词/多项目路由（不动渠道与 master）。
// 回执是更新后的投影；判据（词表、路由合法性）在板侧 dot.edit update。
//
// projects 是**逐项目路由行**（workspace_id + 责任说明；运维面板可增删行），
// routingSummary 是多项目合并说明。两者一起进 ProjectMap（v30 D9 形状）。
func (bridge *Bridge) DotUpdate(id, name, plugin, customPrompt, routingSummary string, projects []dto.ProjectRouteEntry) (dto.DotView, error) {
	return bridge.deps.DotActions.DotUpdate(bridge.requestContext(), id, dto.DotSpec{
		Name: name, Plugin: plugin, CustomPrompt: customPrompt,
		ProjectMap: dto.ProjectRoutingBundle{
			Projects:             projects,
			MergedRoutingSummary: routingSummary,
		},
	})
}

// DotDelete 删除 Dot（master 仍活跃时板侧显式拒绝）。
func (bridge *Bridge) DotDelete(id string) (dto.DotView, error) {
	return bridge.deps.DotActions.DotDelete(bridge.requestContext(), id)
}

// DotBindChannel 换绑渠道（显式命令；串线由板侧拒绝）。
func (bridge *Bridge) DotBindChannel(id, platform, chatID, title string) (dto.DotView, error) {
	return bridge.deps.DotActions.DotBindChannel(bridge.requestContext(), id, dto.DotChannel{
		Platform: platform, ChatID: chatID, Title: title,
	})
}

// DotUnbindChannel 解除渠道绑定。
func (bridge *Bridge) DotUnbindChannel(id string) (dto.DotView, error) {
	return bridge.deps.DotActions.DotUnbindChannel(bridge.requestContext(), id)
}

// DotStart 启动 master（生成会话 + 绑定 + 唤醒；N4 上限板侧判）。
func (bridge *Bridge) DotStart(id string) (dto.DotView, error) {
	return bridge.deps.DotActions.DotStart(bridge.requestContext(), id)
}

// DotStop 停止 master（收会话 + 解绑；幂等）。
func (bridge *Bridge) DotStop(id string) (dto.DotView, error) {
	return bridge.deps.DotActions.DotStop(bridge.requestContext(), id)
}

// DotPointers 列出指定 Dot 拥有或被分享的任务会话指针（v29，≤2 返回值满足 Wails 约束）。
func (bridge *Bridge) DotPointers(dotID string) ([]dto.DotPointerView, error) {
	return bridge.deps.DotPointers.ListDotPointers(bridge.requestContext(), dotID)
}

// DotSessionEnd 结束一条受管辖的任务会话指针（owner 或被授 end 权的 guest 可调）。
func (bridge *Bridge) DotSessionEnd(dotID, sessionID string) (dto.DotPointerView, error) {
	return bridge.deps.DotPointers.DotSessionEnd(bridge.requestContext(), dotID, sessionID)
}

// DotSessionDelete 删除一条任务会话（仅 owner 可调；客场地由板侧返回 guest_cannot_delete）。
func (bridge *Bridge) DotSessionDelete(dotID, sessionID string) (dto.DotPointerView, error) {
	return bridge.deps.DotPointers.DotSessionDelete(bridge.requestContext(), dotID, sessionID)
}

// DotShare 把一条 active 指针分享给 guestDotID（grants 只允许 continue / end）。
func (bridge *Bridge) DotShare(dotID, sessionID, guestDotID string, grants []string) (dto.DotPointerView, error) {
	return bridge.deps.DotPointers.DotShare(bridge.requestContext(), dotID, sessionID, guestDotID, grants)
}

// DotRevoke 撤销 guestDotID 对会话的分享授权。
func (bridge *Bridge) DotRevoke(dotID, sessionID, guestDotID string) (dto.DotPointerView, error) {
	return bridge.deps.DotPointers.DotRevoke(bridge.requestContext(), dotID, sessionID, guestDotID)
}

// DotTaskBoard 是该 Dot 的任务 KV 看板（v30 M4/S19）：K（指令）→ []Workers。
// 同 Dot 跨窗口共享直读；跨 Dot 由板侧结构性拒绝（cannot_read_other_dot_tasks）。
// markRead=true 表示用户点阅即消费（unread → read）。
func (bridge *Bridge) DotTaskBoard(dotID string, markRead bool) ([]dto.TaskDispatchKVView, error) {
	return bridge.deps.DotTaskBoard.ListDotDispatches(bridge.requestContext(), dotID, markRead)
}

// DotChatSessions 是该 Dot 的聊天窗口列表（v30 M4/S19）：私聊/群聊/传唤，
// 群头栏"驻群 Dots 头像组"与窗口切换的数据源。
func (bridge *Bridge) DotChatSessions(dotID string) ([]dto.ChatSessionView, error) {
	return bridge.deps.DotChatSessions.ListDotChatSessions(bridge.requestContext(), dotID)
}

// DotChatCreate 新建私聊或项目群聊（dot.chat.create）。
func (bridge *Bridge) DotChatCreate(ownerDotID, kind, title, coordinatorDotID string, memberDotIDs []string) (dto.ChatSessionView, error) {
	return bridge.deps.DotChatSessions.CreateDotChat(bridge.requestContext(), ownerDotID, kind, title, coordinatorDotID, memberDotIDs)
}

// DotChatInvite 拉 Dot 入群（dot.chat.invite；非 owner/coordinator 由板侧拒绝）。
func (bridge *Bridge) DotChatInvite(sessionID, actorDotID, dotID, role string) (dto.ChatSessionView, error) {
	return bridge.deps.DotChatSessions.InviteDotChat(bridge.requestContext(), sessionID, actorDotID, dotID, role)
}

// DotChatLeave 成员退群（dot.chat.leave；owner 退群触发顺位继承 S25）。
func (bridge *Bridge) DotChatLeave(sessionID, dotID string) (dto.ChatSessionView, error) {
	return bridge.deps.DotChatSessions.LeaveDotChat(bridge.requestContext(), sessionID, dotID)
}

// DotChatDelete 解散群聊（dot.chat.delete；仅 owner 可删，member 收 guest_cannot_delete）。
func (bridge *Bridge) DotChatDelete(sessionID, actorDotID string) (bool, error) {
	if err := bridge.deps.DotChatSessions.DeleteDotChat(bridge.requestContext(), sessionID, actorDotID); err != nil {
		return false, err
	}
	return true, nil
}

// DotCancelDispatch 级联刹停在途派发单（dot.cancel.dispatch）。
func (bridge *Bridge) DotCancelDispatch(actorDotID, dispatchID string) (contracthub.DotCancelDispatchResult, error) {
	return bridge.deps.DotTaskBoard.CancelDotDispatch(bridge.requestContext(), actorDotID, dispatchID)
}

// DotResumeWorker 携人类确认锚点提权续跑 Worker（dot.resume.worker）。
func (bridge *Bridge) DotResumeWorker(actorDotID, workerSessionID, consentMessageID, mandateUpgrade string) (contracthub.DotResumeWorkerResult, error) {
	return bridge.deps.DotTaskBoard.ResumeDotWorker(bridge.requestContext(), actorDotID, workerSessionID, consentMessageID, mandateUpgrade)
}

// DotMemorySummary 读取当前 Dot 的专属记忆条目（dots/<id>/dots_memory）与最近一次
// Dream 巩固摘要（session_ownership.json 的主观摘要 + dream_state.json）。
// 纯只读本地投影；目录不存在时返回空列表而非报错。
func (bridge *Bridge) DotMemorySummary(dotID string) (map[string]any, error) {
	dotID = strings.TrimSpace(dotID)
	if dotID == "" {
		return map[string]any{"dot_id": "", "memories": []map[string]any{}, "digests": []map[string]any{}}, nil
	}
	root := strings.TrimSpace(bridge.info.Project.Root)
	var dataRoot string
	for _, candidate := range []string{filepath.Join(root, ".seelex"), root} {
		if candidate == "" {
			continue
		}
		if _, err := os.Stat(filepath.Join(candidate, "dots", dotID)); err == nil {
			dataRoot = candidate
			break
		}
	}
	memories := make([]map[string]any, 0)
	digests := make([]map[string]any, 0)
	lastDreamAt := ""
	if dataRoot != "" {
		memDir := filepath.Join(dataRoot, "dots", dotID, "dots_memory")
		if entries, err := os.ReadDir(memDir); err == nil {
			sort.Slice(entries, func(i, j int) bool { return entries[i].Name() < entries[j].Name() })
			for _, entry := range entries {
				if entry.IsDir() {
					continue
				}
				name := entry.Name()
				if strings.HasSuffix(name, ".tmp") {
					continue
				}
				info, _ := entry.Info()
				raw, readErr := os.ReadFile(filepath.Join(memDir, name))
				if readErr != nil {
					continue
				}
				if name == "dream_state.json" {
					var ds struct {
						LastSuccessAt string `json:"last_success_at"`
					}
					if json.Unmarshal(raw, &ds) == nil && ds.LastSuccessAt != "" {
						lastDreamAt = ds.LastSuccessAt
					}
					continue
				}
				snippet := strings.TrimSpace(string(raw))
				runes := []rune(snippet)
				if len(runes) > 200 {
					snippet = string(runes[:200]) + "…"
				}
				updatedAt := ""
				if info != nil {
					updatedAt = info.ModTime().UTC().Format("2006-01-02 15:04")
				}
				memories = append(memories, map[string]any{
					"name":       name,
					"snippet":    snippet,
					"updated_at": updatedAt,
				})
			}
		}
		if raw, err := os.ReadFile(filepath.Join(dataRoot, "dots", dotID, "session_ownership.json")); err == nil {
			var rows []struct {
				SessionID             string `json:"session_id"`
				Role                  string `json:"role"`
				SubjectiveDreamDigest string `json:"subjective_dream_digest"`
				Removed               bool   `json:"removed"`
			}
			if json.Unmarshal(raw, &rows) == nil {
				for _, row := range rows {
					if row.Removed || strings.TrimSpace(row.SubjectiveDreamDigest) == "" {
						continue
					}
					digests = append(digests, map[string]any{
						"session_id": row.SessionID,
						"role":       row.Role,
						"digest":     row.SubjectiveDreamDigest,
					})
				}
			}
		}
	}
	return map[string]any{
		"dot_id":        dotID,
		"memories":      memories,
		"digests":       digests,
		"last_dream_at": lastDreamAt,
	}, nil
}

// DotBoard 是 Dot 的**任务运行看板**（v26）：读 master 会话快照的 View 投影
// （runtime.teamwork_board / scheduled_tasks），原样带给前端——状态词表与任务
// 判定都在板侧投影里，桥只搬运（不分组、不造第二份判据；IM 侧 /activity 的
// 分组是它自己的展示策略，GUI 侧直接渲染权威状态）。
//
// 返回形状（前端 dot-view.js 消费）：
//
//	{ dot: DotView, master: {state, busy_reasons, subsessions, missing},
//	  board: {session_id, state, recovered,
//	          work_items:[{id,name,role,status,live,interrupted,note,gate,next,
//	                      session_id,worktree,workspace_mode,started_at,finished_at}],
//	          milestones:[{id,content,status}], jobs:[{handle,title,kind,state,role}],
//	          members:[{role,status,worktree,tools_policy,current_session_id,queue}] } }
func (bridge *Bridge) DotBoard(dotID string) (map[string]any, error) {
	dots, _, err := bridge.deps.Dots.ListDots(bridge.requestContext())
	if err != nil {
		return nil, err
	}
	var view *dto.DotView
	for index := range dots {
		if dots[index].ID == dotID {
			view = &dots[index]
			break
		}
	}
	if view == nil {
		return nil, errDotNotFound(dotID)
	}
	result := map[string]any{"dot": *view}
	if view.MasterState != nil {
		result["master"] = view.MasterState
	}
	if view.MasterSessionRef == nil || view.MasterSessionRef.SessionID == "" {
		return result, nil
	}
	snapshot, err := bridge.deps.Reads.Snapshot(bridge.requestContext(), view.MasterSessionRef.SessionID, 1)
	if err != nil {
		// master 在但读不到（宿主未起/cold）：看板区如实显示原因，不返回空对象。
		result["board_error"] = err.Error()
		return result, nil
	}
	result["board"] = dotBoardFromView(view.MasterSessionRef.SessionID, snapshot.View)
	return result, nil
}

// dotBoardFromView 从 View 投影解出看板格子（只解需要的字段）。
//
// v26.1（工作台改造）：work item 行补齐**任务会话的上下文面**（session_id / worktree /
// gate / next / interrupted / 时间戳）——主区任务进程条要"hover 看上下文、点击跳会话"，
// 这些字段就是那两件事的数据面；members 一并下发（worker 的 status / worktree /
// current_session_id 是进程条的 worker 段）。仍然只搬运不判定：状态词表与 gate/next
// 的语义都在板侧投影（dto.TeamworkBoardView），前端照字面渲染。
func dotBoardFromView(sessionID string, raw json.RawMessage) map[string]any {
	var parsed struct {
		Runtime struct {
			TeamworkBoard *struct {
				State     string `json:"state,omitempty"`
				Recovered bool   `json:"recovered,omitempty"`
				WorkItems []struct {
					ID            string `json:"id"`
					Milestone     string `json:"milestone,omitempty"`
					Role          string `json:"role,omitempty"`
					Name          string `json:"name,omitempty"`
					Description   string `json:"description,omitempty"`
					Status        string `json:"status,omitempty"`
					SessionID     string `json:"session_id,omitempty"`
					Worktree      string `json:"worktree,omitempty"`
					WorkspaceMode string `json:"workspace_mode,omitempty"`
					Note          string `json:"note,omitempty"`
					StartedAt     int64  `json:"started_at,omitempty"`
					FinishedAt    int64  `json:"finished_at,omitempty"`
					Live          bool   `json:"live,omitempty"`
					Interrupted   bool   `json:"interrupted,omitempty"`
					Gate          string `json:"gate,omitempty"`
					Next          string `json:"next,omitempty"`
				} `json:"work_items,omitempty"`
				Milestones []struct {
					ID      string `json:"id"`
					Content string `json:"content,omitempty"`
					Status  string `json:"status,omitempty"`
				} `json:"milestones,omitempty"`
				Jobs []struct {
					Handle   string `json:"handle"`
					Title    string `json:"title,omitempty"`
					Kind     string `json:"kind,omitempty"`
					State    string `json:"state,omitempty"`
					ExitCode int    `json:"exit_code,omitempty"`
					Node     string `json:"node,omitempty"`
					Role     string `json:"role,omitempty"`
				} `json:"jobs,omitempty"`
				Members []struct {
					Role             string   `json:"role"`
					RoleSessionID    string   `json:"role_session_id,omitempty"`
					Worktree         string   `json:"worktree,omitempty"`
					ToolsPolicy      string   `json:"tools_policy,omitempty"`
					Status           string   `json:"status,omitempty"`
					CurrentSessionID string   `json:"current_session_id,omitempty"`
					CurrentWorkItem  string   `json:"current_work_item,omitempty"`
					Queue            []string `json:"queue,omitempty"`
				} `json:"members,omitempty"`
			} `json:"teamwork_board,omitempty"`
			ScheduledTasks []struct {
				ID    string `json:"id"`
				Title string `json:"title,omitempty"`
			} `json:"scheduled_tasks,omitempty"`
			ScheduledCommands []string `json:"scheduled_commands,omitempty"`
		} `json:"runtime"`
	}
	if len(raw) > 0 {
		_ = json.Unmarshal(raw, &parsed)
	}
	board := map[string]any{"session_id": sessionID}
	if tb := parsed.Runtime.TeamworkBoard; tb != nil {
		board["state"] = tb.State
		board["recovered"] = tb.Recovered
		board["work_items"] = tb.WorkItems
		board["milestones"] = tb.Milestones
		board["jobs"] = tb.Jobs
		board["members"] = tb.Members
	}
	board["scheduled_tasks"] = parsed.Runtime.ScheduledTasks
	return board
}

func errDotNotFound(id string) error {
	return fmt.Errorf("dot %q 不存在（先刷新 Dot 列表）", id)
}
