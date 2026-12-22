package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	apphub "github.com/RedHuang-0622/seelex/application/hub"
	"github.com/RedHuang-0622/seelex/contract/dto"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
)

// dot_rpc.go —— v26 的 Dot 管理面（`dot.list` / `dot.edit`）的板侧处理器。
//
// 分工（判据唯一性）：
//   - 结构不变式（词表/唯一性/bound ⇔ master）在 store/dot.Normalize；
//   - 业务不变式（渠道防串线、master 唯一、N4 上限）在 DotRegistry 实现
//     （boot/hubapp）；
//   - **会话活着没**（delete/stop 前要不要先收会话）只有本包知道（路由表 +
//     evict/Wake 就在这里）——所以 lifecycle 类检查在本文件，不沉到端口里。
//
// nil 端口 = 未装配：显式回 METHOD_NOT_IMPLEMENTED，不退化成空实现。

// dotPort 取装配的 Dot 注册表端口；未装配时给出可读的拒绝。
func (s *Server) dotPort() (apphub.DotRegistry, *contracthub.ProtocolError) {
	if s.opts.Dots == nil {
		return nil, protocolError(contracthub.ErrCodeCapabilityMissing, "本板未装配 Dot 注册表（--store-path 缺失或 boot 未接线）",
			"dot.list/dot.edit 需要数据根上的 <数据根>/dot 注册表；确认 hub 以带 store 的方式启动")
	}
	return s.opts.Dots, nil
}

// handleDotList 是 dot.list（v26，纯读幂等）。
func handleDotList(ctx context.Context, s *Server, _ *connState, frame contracthub.Frame) (any, *contracthub.ProtocolError) {
	dots, refused := s.dotPort()
	if refused != nil {
		return nil, refused
	}
	var params contracthub.DotListParams
	if err := json.Unmarshal(paramsOrEmpty(frame), &params); err != nil {
		return nil, protocolError(LocalCodeBadFrame, "dot.list 参数无法解析: "+err.Error(),
			`参数形如 {"project_id":"…"}（可空）`)
	}
	views, err := dots.List(ctx)
	if err != nil {
		return nil, protocolError(LocalCodeBadFrame, "读 Dot 注册表失败: "+err.Error(),
			"注册表在 <数据根>/dot/dots.json；损坏时按 store/dot 的诊断处置，不要手改")
	}
	// 任务运行看板（v26 增量）：给每个 bound Dot 富化 master 会话的运行态投影。
	// 判据复用既有实现：状态/busy 词表来自索引行 + residency.Reasons（与
	// session.list 的 enrich 同一份判据来源，不造第二份）。
	for index := range views {
		views[index].MasterState = s.dotMasterStateOf(ctx, views[index])
	}
	if params.ProjectID != "" {
		filtered := make([]dto.DotView, 0, len(views))
		for _, view := range views {
			if view.Project == params.ProjectID {
				filtered = append(filtered, view)
			}
		}
		views = filtered
	}
	if views == nil {
		views = []dto.DotView{}
	}
	var installed []string
	if cat, ok := dots.(apphub.DotPluginCatalog); ok {
		installed = cat.InstalledPlugins()
	}
	var workspaces []dto.WorkspaceCreateResult
	if wsCat, ok := dots.(apphub.DotWorkspaceCatalog); ok {
		workspaces = wsCat.InstalledWorkspaces()
	}
	return &contracthub.DotListResult{
		Dots:             views,
		PinnedLimit:      dots.Limit(),
		InstalledPlugins: installed,
		Workspaces:       workspaces,
	}, nil
}

// handleDotEdit 是 dot.edit（v26，显式写面：create/delete/bind/unbind/start/stop）。
func handleDotEdit(ctx context.Context, s *Server, _ *connState, frame contracthub.Frame) (any, *contracthub.ProtocolError) {
	dots, refused := s.dotPort()
	if refused != nil {
		return nil, refused
	}
	var params contracthub.DotEditParams
	if err := json.Unmarshal(paramsOrEmpty(frame), &params); err != nil {
		return nil, protocolError(LocalCodeBadFrame, "dot.edit 参数无法解析: "+err.Error(),
			`参数形如 {"op":"create","spec":{...}} / {"op":"bind","id":"…","channel":{...}}`)
	}
	if err := params.Validate(); err != nil {
		return nil, protocolError(LocalCodeBadFrame, "dot.edit 参数非法: "+err.Error(),
			"op 词表：create/delete/bind/unbind/start/stop（bind 需要 channel，create 需要 spec）")
	}
	switch params.Op {
	case contracthub.DotOpCreate:
		return dotCreate(ctx, s, dots, params)
	case contracthub.DotOpUpdate:
		return dotUpdate(ctx, dots, params.ID, *params.Spec)
	case contracthub.DotOpDelete:
		return dotDelete(ctx, s, dots, params.ID)
	case contracthub.DotOpBind:
		return dotBindChannel(ctx, dots, params.ID, *params.Channel)
	case contracthub.DotOpUnbind:
		return dotUnbindChannel(ctx, dots, params.ID)
	case contracthub.DotOpStart:
		return dotStart(ctx, s, dots, params.ID)
	case contracthub.DotOpStop:
		return dotStop(ctx, s, dots, params.ID)
	default:
		return nil, protocolError(LocalCodeBadFrame, fmt.Sprintf("未知 dot.edit op %q", params.Op),
			"op 词表：create/delete/bind/unbind/start/stop")
	}
}

// dotCreate 新建 Dot（unbound）。N4 上限在端口实现里判；这里翻译错误。
func dotCreate(ctx context.Context, s *Server, dots apphub.DotRegistry, params contracthub.DotEditParams) (any, *contracthub.ProtocolError) {
	spec, err := dto.NormalizeDotSpec(*params.Spec)
	if err != nil {
		return nil, protocolError(LocalCodeBadFrame, "dot.edit create 的 spec 非法: "+err.Error(),
			"name 必填且匹配 ^[a-z0-9][a-z0-9_-]*$；plugin 同词表（可空）")
	}
	view, err := dots.Create(ctx, spec, strings.TrimSpace(params.ProjectID))
	if err != nil {
		return nil, dotWriteFailure(err)
	}
	// 1:1 私聊预热：注册 Dot 那一刻即在索引落一条 dormant 行（不拉起进程），
	// 首次点击进入私聊时直接恢复空会话并惰性拉起 seelex-dot-sessiond。
	if directID := dto.DotConversationSessionID(view.ID); directID != "" {
		if seedErr := s.seedDormantSessionRow(ctx, directID, view.Name); seedErr != nil {
			s.logf("dot.create 预热私聊索引失败（id=%s session=%s）: %v", view.ID, directID, seedErr)
		}
		s.publishBoardEvent(contracthub.MethodBoardEvent, "", map[string]any{
			"kind": "sessions.changed", "session_ids": []string{directID},
		})
	}
	s.logf("dot.create: id=%s name=%s plugin=%s project=%s", view.ID, view.Name, view.Plugin, params.ProjectID)
	return &contracthub.DotEditResult{Dot: view}, nil
}

// dotUpdate 编辑身份包（v30 D10：自定义提示词 / 多项目路由说明 / 名字）。
// 纯端口转发：判据（重名拒绝、不动渠道与 master 绑定）在注册表实现里。
func dotUpdate(ctx context.Context, dots apphub.DotRegistry, id string, spec dto.DotSpec) (any, *contracthub.ProtocolError) {
	view, err := dots.Update(ctx, strings.TrimSpace(id), spec)
	if err != nil {
		return nil, dotWriteFailure(err)
	}
	return &contracthub.DotEditResult{Dot: view}, nil
}

// dotDelete 删除 Dot：master 仍活跃时显式拒绝（先 stop 再删，防静默丢会话）。
func dotDelete(ctx context.Context, s *Server, dots apphub.DotRegistry, id string) (any, *contracthub.ProtocolError) {
	view, ok, err := dotByID(ctx, dots, id)
	if err != nil {
		return nil, dotWriteFailure(err)
	}
	if ok && view.MasterSessionRef != nil {
		if _, _, bound := s.hostBindingOf(view.MasterSessionRef.SessionID); bound {
			return nil, protocolError(contracthub.ErrCodeSessionBusy,
				fmt.Sprintf("dot %q 的 master 会话仍在运行（先 stop 再 delete）", id),
				"dot.edit stop 收掉 master 会话后再 delete；直接删会让常驻会话失去归属")
		}
	}
	if err := dots.Delete(ctx, id); err != nil {
		return nil, dotWriteFailure(err)
	}
	if s.opts.DotPointers != nil {
		if _, orphanErr := s.opts.DotPointers.OrphanByOwner(ctx, id); orphanErr != nil {
			s.logf("dot.delete 后孤立指针失败（dot=%s）：%v", id, orphanErr)
		}
	}
	s.logf("dot.delete: id=%s", id)
	if directID := dto.DotConversationSessionID(id); directID != "" {
		s.publishBoardEvent(contracthub.MethodBoardEvent, "", map[string]any{
			"kind": "sessions.changed", "session_ids": []string{directID},
		})
	}
	return &contracthub.DotEditResult{Dot: view}, nil
}

// dotBindChannel / dotUnbindChannel 是渠道换绑的两个显式命令（防串线不变式）。
func dotBindChannel(ctx context.Context, dots apphub.DotRegistry, id string, channel dto.DotChannel) (any, *contracthub.ProtocolError) {
	view, err := dots.BindChannel(ctx, id, channel)
	if err != nil {
		return nil, dotWriteFailure(err)
	}
	return &contracthub.DotEditResult{Dot: view}, nil
}

func dotUnbindChannel(ctx context.Context, dots apphub.DotRegistry, id string) (any, *contracthub.ProtocolError) {
	view, err := dots.UnbindChannel(ctx, id)
	if err != nil {
		return nil, dotWriteFailure(err)
	}
	return &contracthub.DotEditResult{Dot: view}, nil
}

// dotStart 启动 master：**先绑后醒**（绑定落盘 → Wake；顺序不能反——launcher
// 唤醒时要按 master 会话反查身份包，绑不落盘它就不知道这是谁）。
func dotStart(ctx context.Context, s *Server, dots apphub.DotRegistry, id string) (any, *contracthub.ProtocolError) {
	view, ok, err := dotByID(ctx, dots, id)
	if err != nil {
		return nil, dotWriteFailure(err)
	}
	if !ok {
		return nil, protocolError(contracthub.ErrCodeSessionNotFound, fmt.Sprintf("dot %q 不存在", id),
			"先 dot.list 看现有 Dot")
	}
	// Dot 对话的会话 ID 是 Dot ID 的确定性函数：启停之间同一条对话（dots_message），
	// 不再每次 start 新生成一条 master 会话。
	sessionID := dto.DotConversationSessionID(id)
	bound := view
	alreadyBound := view.MasterSessionRef != nil
	if alreadyBound {
		existingID := strings.TrimSpace(view.MasterSessionRef.SessionID)
		if existingID != "" {
			sessionID = existingID
		}
		// 正常已绑定且索引行完好 → 维持「同一时刻至多一个活跃 master」返回 SESSION_BUSY；
		// 若索引行缺失（master_state.missing=true，例如旧库迁移/索引重建后的悬空绑定），
		// 不得死锁在 SESSION_BUSY，直接幂等补建索引行并唤醒。
		if _, idxErr := s.opts.Index.Get(ctx, sessionID); idxErr == nil {
			return nil, protocolError(contracthub.ErrCodeSessionBusy,
				fmt.Sprintf("dot %q 已绑定 master 会话（一个 Dot 同一时刻至多一个活跃 master）", id),
				"先 dot.edit stop 再 start；要换会话请走 stop→start")
		}
	} else {
		var bindErr error
		bound, bindErr = dots.BindMaster(ctx, id, sessionID)
		if bindErr != nil {
			return nil, dotWriteFailure(bindErr)
		}
	}
	// 索引行先行（dormant）：Wake 唤醒的会话必须在索引里。补行实现与 Wake 的
	// "已绑定 Dot master 缺行"共用 seedDormantSessionRow（派生数据只写一份）。
	if err := s.seedDormantSessionRow(ctx, sessionID, bound.Name); err != nil {
		if !alreadyBound {
			_, _ = dots.UnbindMaster(ctx, id)
		}
		return nil, protocolError(LocalCodeBadFrame, "写索引失败: "+err.Error(),
			"master 会话的索引行没建成；绑定已回滚")
	}
	if _, err := s.Wake(ctx, sessionID, "dot.start"); err != nil {
		// 唤醒失败：绑定保留（会话还在索引里，可以 session.resume 重试），
		// 但回执要如实说"没醒"。
		return nil, wakeFailure(err, sessionID)
	}
	s.logf("dot.start: id=%s master=%s", id, sessionID)
	s.publishBoardEvent(contracthub.MethodBoardEvent, "", map[string]any{
		"kind": "sessions.changed", "session_ids": []string{sessionID},
	})
	return &contracthub.DotEditResult{Dot: bound}, nil
}

// dotStop 停止 master：收会话（evict 走既有淘汰语义）→ 解绑。
func dotStop(ctx context.Context, s *Server, dots apphub.DotRegistry, id string) (any, *contracthub.ProtocolError) {
	view, ok, err := dotByID(ctx, dots, id)
	if err != nil {
		return nil, dotWriteFailure(err)
	}
	if !ok {
		return nil, protocolError(contracthub.ErrCodeSessionNotFound, fmt.Sprintf("dot %q 不存在", id),
			"先 dot.list 看现有 Dot")
	}
	if view.MasterSessionRef == nil {
		// 幂等成功：本来就没有 master。
		return &contracthub.DotEditResult{Dot: view}, nil
	}
	sessionID := view.MasterSessionRef.SessionID
	if _, _, bound := s.hostBindingOf(sessionID); bound {
		if err := s.evict(ctx, sessionID, apphub.EvictionRequested); err != nil {
			var busy *SessionBusyError
			if errors.As(err, &busy) {
				return nil, protocolError(contracthub.ErrCodeSessionBusy, busy.Error(), busyRemedy(busy.Reasons))
			}
			return nil, protocolError(contracthub.ErrCodeHostUnreachable, "停止 master 会话失败: "+err.Error(),
				"宿主可能已经退出；稍后重试或等租约 TTL 兜底")
		}
	}
	unbound, err := dots.UnbindMaster(ctx, id)
	if err != nil {
		return nil, dotWriteFailure(err)
	}
	s.logf("dot.stop: id=%s master=%s", id, sessionID)
	s.publishBoardEvent(contracthub.MethodBoardEvent, "", map[string]any{
		"kind": "sessions.changed", "session_ids": []string{sessionID},
	})
	return &contracthub.DotEditResult{Dot: unbound}, nil
}

// dotByID 是"按 ID 拿一行"的统一入口（错误文案统一）。
func dotByID(ctx context.Context, dots apphub.DotRegistry, id string) (dto.DotView, bool, error) {
	views, err := dots.List(ctx)
	if err != nil {
		return dto.DotView{}, false, err
	}
	for _, view := range views {
		if view.ID == id {
			return view, true, nil
		}
	}
	return dto.DotView{}, false, nil
}

// seedDormantSessionRow 在索引缺行时补一条 dormant 行（派生数据补建的**唯一**实现）。
//
// 两个调用方：dot.start 的"绑定先行"（新绑定或 alreadyBound-but-missing），以及
// Wake 的"已绑定 Dot master 缺行"。索引是 sessions-json 扫描出来的派生读数，而
// Dot 注册表的 bound ⇔ master 绑定才是权威不变式——Dot 从未落过转录时，冷启动的
// 扫描看不见这条会话，但绑定仍然断言它存在。
//
// 已存在的索引行一律不动（活态、标题、置顶理由都是运行期事实，补建只填空）。
func (s *Server) seedDormantSessionRow(ctx context.Context, sessionID, title string) error {
	if s.opts.Index == nil {
		return nil
	}
	if _, err := s.opts.Index.Get(ctx, sessionID); err == nil {
		return nil
	}
	now := s.opts.Now().UTC()
	title = strings.TrimSpace(title)
	if title == "" {
		title = sessionID
	}
	if err := s.opts.Index.Put(ctx, contracthub.SessionEntry{
		SessionID: sessionID, State: contracthub.SessionStateDormant,
		Title: title, UpdatedAt: now, LastActiveAt: now,
	}); err != nil {
		return err
	}
	return nil
}

// healBoundDotMasterIndex 判定"这个会话是不是某个已绑定 Dot 的 master"，是则
// 幂等补建索引行；返回 true 表示索引行现在存在（原本就有或刚补上）。
//
// 为什么放在 Wake 之前而不是让调用方各补一次：所有 driver-facing 激活（host.invoke
// 读面、session.resume、turn.on）最终都走 Wake，把判据钉在这里，同一条规则就只会
// 出现一次。非 Dot 会话或注册表未装配时零影响（返回 false，Wake 照旧回
// SESSION_NOT_FOUND）。
func (s *Server) healBoundDotMasterIndex(ctx context.Context, sessionID string) (bool, error) {
	sessionID = strings.TrimSpace(sessionID)
	if sessionID == "" || s.opts.Dots == nil || s.opts.Index == nil {
		return false, nil
	}
	view, ok, err := s.opts.Dots.BySession(ctx, sessionID)
	if err != nil {
		return false, fmt.Errorf("查 Dot master 归属失败: %w", err)
	}
	if !ok {
		// 1:1 私聊预热兜底：即便 Dot 尚未显式 bind master，其确定性私聊 s-<dot_id>
		// 仍属于已注册 Dot——冷重启后索引无行时一并幂等补行。
		views, listErr := s.opts.Dots.List(ctx)
		if listErr != nil {
			return false, fmt.Errorf("列 Dot 查 1:1 私聊归属失败: %w", listErr)
		}
		for _, candidate := range views {
			if dto.DotConversationSessionID(candidate.ID) == sessionID {
				view = candidate
				ok = true
				break
			}
		}
	}
	if !ok {
		return false, nil
	}
	if _, err := s.opts.Index.Get(ctx, sessionID); err == nil {
		return true, nil
	}
	if err := s.seedDormantSessionRow(ctx, sessionID, view.Name); err != nil {
		return false, err
	}
	s.logf("Dot master 索引补建：session=%s dot=%s", sessionID, view.ID)
	return true, nil
}

// dotWriteFailure 把端口错误翻成协议拒绝（错误是**显式**的：渠道串线、超上限、
// 不存在……端口实现应返回可读的 sentinel/包装错误，这里不吞）。
func dotWriteFailure(err error) *contracthub.ProtocolError {
	return protocolError(LocalCodeBadFrame, "dot.edit 失败: "+err.Error(),
		"业务判据（渠道串线/master 唯一/上限 N4）在注册表实现里；按错误文案处置")
}

// dotMasterStateOf 取一个 Dot 的 master 会话运行态投影（任务运行看板）。
// 判据来源与 session.list 的 enrich 完全同源：状态机六态在索引行、busy 理由在
// residency.Reasons。unbound / 索引无行 → nil / Missing（读面如实，不猜活态）。
func (s *Server) dotMasterStateOf(ctx context.Context, view dto.DotView) *dto.DotMasterState {
	if view.MasterSessionRef == nil || strings.TrimSpace(view.MasterSessionRef.SessionID) == "" {
		return nil
	}
	sessionID := view.MasterSessionRef.SessionID
	entry, err := s.opts.Index.Get(ctx, sessionID)
	if err != nil {
		return &dto.DotMasterState{Missing: true}
	}
	entry = entry.Clone()
	entry.BusyReasons = s.residency.Reasons(sessionID, entry)
	state := &dto.DotMasterState{
		State:        string(entry.State),
		Subsessions:  entry.SubsessionCount,
		LastActiveAt: entry.LastActiveAt.UTC().Format(time.RFC3339Nano),
	}
	for _, reason := range entry.BusyReasons {
		state.BusyReasons = append(state.BusyReasons, string(reason))
	}
	return state
}
