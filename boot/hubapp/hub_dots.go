package hubapp

import (
	"context"
	"fmt"
	"os"
	"sort"
	"strings"
	"time"

	apphub "github.com/RedHuang-0622/seelex/application/hub"
	"github.com/RedHuang-0622/seelex/contract/dto"
	storedot "github.com/RedHuang-0622/seelex/store/dot"
	storeroot "github.com/RedHuang-0622/seelex/store/root"
	storeworkspace "github.com/RedHuang-0622/seelex/store/workspace"
)

// hub_dots.go —— Dot 注册表的板侧装配（v26，plan.md C-2/N4/N5）。
//
// 为什么在 boot：application/hub/server 只认窄端口（apphub.DotRegistry），
// "注册表在数据根哪个文件、怎么落盘"属于装配事实（与 SessiondLauncher 同层）。
// 端口实现是业务判据的唯一落点（渠道防串线 / master 唯一 / N4 上限），
// hub 处理器只做协议翻译与会话活性检查。

// hubDotRegistry 是 apphub.DotRegistry 的真实现：`<数据根>/dots` 子树的唯一写者。
type hubDotRegistry struct {
	store    *storedot.Store
	dataRoot string
	limit    int
}

// newHubDotRegistry 装配 Dot 注册表（dataRoot = 数据根；limit = N4 上限，0 = 出厂值）。
func newHubDotRegistry(dataRoot string, limit int) apphub.DotRegistry {
	if limit <= 0 {
		limit = storedot.DefaultMaxBoundDots
	}
	return &hubDotRegistry{store: storedot.New(), dataRoot: dataRoot, limit: limit}
}

// viewOf 把持久行投影成 dto.DotView（wire 形状唯一映射；防裸 id：Name 必在）。
func viewOf(item storedot.Dot) dto.DotView {
	view := dto.DotView{
		ID:        item.ID,
		Name:      item.Name,
		Plugin:    item.PluginName,
		Project:   item.ProjectID,
		Status:    dto.DotStatus(item.Status),
		CreatedAt: item.CreatedAt.UTC().Format(time.RFC3339Nano),
		UpdatedAt: item.UpdatedAt.UTC().Format(time.RFC3339Nano),
	}
	// v30 D9/D10 投影：自定义提示词与多项目派工路由（store/dot 字面量 → dto 形状）。
	view.CustomPrompt = item.CustomPrompt
	view.MergedRoutingSummary = item.RoutingSummary
	if len(item.ProjectMap) > 0 {
		view.ProjectMap = make([]dto.ProjectRouteEntry, 0, len(item.ProjectMap))
		for _, route := range item.ProjectMap {
			view.ProjectMap = append(view.ProjectMap, dto.ProjectRouteEntry{
				WorkspaceID: route.WorkspaceID, ProjectName: route.ProjectName,
				ResponsibilityNote: route.ResponsibilityNote,
			})
		}
	}
	if item.ID != "" {
		view.ConversationRef = &dto.DotConversationRef{
			DotID:     item.ID,
			SessionID: dto.DotConversationSessionID(item.ID),
		}
	}
	if item.ChannelRef != nil {
		view.Channel = &dto.DotChannel{
			Platform: item.ChannelRef.Platform,
			ChatID:   item.ChannelRef.ChatID,
			Title:    item.ChannelRef.Title,
		}
	}
	if item.MasterSessionID != "" {
		view.MasterSessionRef = &dto.ConversationSessionRef{
			Kind:      dto.ConversationMain,
			SessionID: item.MasterSessionID,
		}
	}
	return view
}

func (r *hubDotRegistry) List(ctx context.Context) ([]dto.DotView, error) {
	registry, err := r.store.Read(r.dataRoot)
	if err != nil {
		return nil, err
	}
	views := make([]dto.DotView, 0, len(registry.Dots))
	for _, item := range registry.Dots {
		views = append(views, viewOf(item))
	}
	return views, nil
}

func (r *hubDotRegistry) Limit() int { return r.limit }

func (r *hubDotRegistry) Create(ctx context.Context, spec dto.DotSpec, projectID string) (dto.DotView, error) {
	normalized, err := dto.NormalizeDotSpec(spec)
	if err != nil {
		return dto.DotView{}, err
	}
	registry, err := r.store.Read(r.dataRoot)
	if err != nil {
		return dto.DotView{}, err
	}
	for _, item := range registry.Dots {
		if item.Name == normalized.Name {
			return dto.DotView{}, fmt.Errorf("dot 名字 %q 已存在（重名显式拒绝；改名或删除旧 Dot）", normalized.Name)
		}
	}
	id := storedot.NewID()
	now := time.Now().UTC()
	item := storedot.Dot{
		ID: id, Name: normalized.Name, PluginName: normalized.Plugin,
		ProjectID:      strings.TrimSpace(projectID),
		Status:         storedot.StatusUnbound,
		CustomPrompt:   normalized.CustomPrompt,
		RoutingSummary: normalized.ProjectMap.MergedRoutingSummary,
		CreatedAt:      now, UpdatedAt: now,
	}
	if len(normalized.ProjectMap.Projects) > 0 {
		item.ProjectMap = make([]storedot.DotProjectRoute, 0, len(normalized.ProjectMap.Projects))
		for _, route := range normalized.ProjectMap.Projects {
			item.ProjectMap = append(item.ProjectMap, storedot.DotProjectRoute{
				WorkspaceID: route.WorkspaceID, ProjectName: route.ProjectName,
				ResponsibilityNote: route.ResponsibilityNote,
			})
		}
	}
	if err := r.store.WriteDotRecord(r.dataRoot, storedot.DotRecord{
		SchemaVersion: storedot.SchemaVersion,
		Dot:           item,
		UpdatedAt:     now,
	}); err != nil {
		return dto.DotView{}, err
	}
	_ = r.store.AppendEvent(r.dataRoot, storedot.Event{Kind: storedot.EventCreated, DotID: id, Name: normalized.Name})
	return viewOf(item), nil
}

// Update 编辑身份包（v30 D10）：提示词/路由/名字可改；渠道与 master 绑定、
// 状态不动（那些是各自的显式生命周期命令）。改名沿用 create 的唯一性判据。
func (r *hubDotRegistry) Update(ctx context.Context, id string, spec dto.DotSpec) (dto.DotView, error) {
	normalized, err := dto.NormalizeDotSpec(spec)
	if err != nil {
		return dto.DotView{}, err
	}
	registry, err := r.store.Read(r.dataRoot)
	if err != nil {
		return dto.DotView{}, err
	}
	for _, item := range registry.Dots {
		if item.ID == id {
			continue
		}
		if item.Name == normalized.Name {
			return dto.DotView{}, fmt.Errorf("dot 名字 %q 已存在（重名显式拒绝；改名或删除旧 Dot）", normalized.Name)
		}
	}
	rec, exists, err := r.store.ReadDotRecord(r.dataRoot, id)
	if err != nil {
		return dto.DotView{}, err
	}
	if !exists {
		return dto.DotView{}, fmt.Errorf("dot %q 不存在", id)
	}
	now := time.Now().UTC()
	rec.Dot.Name = normalized.Name
	rec.Dot.PluginName = normalized.Plugin
	rec.Dot.CustomPrompt = normalized.CustomPrompt
	rec.Dot.RoutingSummary = normalized.ProjectMap.MergedRoutingSummary
	rec.Dot.ProjectMap = nil
	if len(normalized.ProjectMap.Projects) > 0 {
		rec.Dot.ProjectMap = make([]storedot.DotProjectRoute, 0, len(normalized.ProjectMap.Projects))
		for _, route := range normalized.ProjectMap.Projects {
			rec.Dot.ProjectMap = append(rec.Dot.ProjectMap, storedot.DotProjectRoute{
				WorkspaceID: route.WorkspaceID, ProjectName: route.ProjectName,
				ResponsibilityNote: route.ResponsibilityNote,
			})
		}
	}
	rec.Dot.UpdatedAt = now
	rec.UpdatedAt = now
	if err := r.store.WriteDotRecord(r.dataRoot, rec); err != nil {
		return dto.DotView{}, err
	}
	return viewOf(rec.Dot), nil
}

func (r *hubDotRegistry) Delete(ctx context.Context, id string) error {
	if _, exists, err := r.store.ReadDotRecord(r.dataRoot, id); err != nil {
		return err
	} else if !exists {
		return fmt.Errorf("dot %q 不存在", id)
	}
	if err := r.store.DeleteDotRecord(r.dataRoot, id); err != nil {
		return err
	}
	_ = r.store.AppendEvent(r.dataRoot, storedot.Event{Kind: storedot.EventDeleted, DotID: id})
	return nil
}

// BindChannel 换绑渠道：一个渠道同一时刻只属一个 Dot（防串线不变式，
// plan §1）——被别的 Dot 持有时显式拒绝，绝不静默改绑。
func (r *hubDotRegistry) BindChannel(ctx context.Context, id string, channel dto.DotChannel) (dto.DotView, error) {
	registry, err := r.store.Read(r.dataRoot)
	if err != nil {
		return dto.DotView{}, err
	}
	for _, item := range registry.Dots {
		if item.ID == id {
			continue
		}
		if item.ChannelRef != nil && item.ChannelRef.Platform == channel.Platform && item.ChannelRef.ChatID == channel.ChatID {
			return dto.DotView{}, fmt.Errorf("渠道 %s:%s 已绑定给 dot %q（一个渠道只属一个 Dot；先解绑再绑）",
				channel.Platform, channel.ChatID, item.Name)
		}
	}
	rec, exists, err := r.store.ReadDotRecord(r.dataRoot, id)
	if err != nil {
		return dto.DotView{}, err
	}
	if !exists {
		return dto.DotView{}, fmt.Errorf("dot %q 不存在", id)
	}
	now := time.Now().UTC()
	rec.Dot.ChannelRef = &storedot.Ref{Platform: channel.Platform, ChatID: channel.ChatID, Title: channel.Title}
	rec.Dot.UpdatedAt = now
	rec.UpdatedAt = now
	if err := r.store.WriteDotRecord(r.dataRoot, rec); err != nil {
		return dto.DotView{}, err
	}
	_ = r.store.AppendEvent(r.dataRoot, storedot.Event{
		Kind: storedot.EventBound, DotID: id, Name: rec.Dot.Name,
		Detail: channel.Platform + ":" + channel.ChatID,
	})
	return viewOf(rec.Dot), nil
}

func (r *hubDotRegistry) UnbindChannel(ctx context.Context, id string) (dto.DotView, error) {
	rec, exists, err := r.store.ReadDotRecord(r.dataRoot, id)
	if err != nil {
		return dto.DotView{}, err
	}
	if !exists {
		return dto.DotView{}, fmt.Errorf("dot %q 不存在", id)
	}
	now := time.Now().UTC()
	rec.Dot.ChannelRef = nil
	rec.Dot.UpdatedAt = now
	rec.UpdatedAt = now
	if err := r.store.WriteDotRecord(r.dataRoot, rec); err != nil {
		return dto.DotView{}, err
	}
	_ = r.store.AppendEvent(r.dataRoot, storedot.Event{Kind: storedot.EventUnbound, DotID: id, Name: rec.Dot.Name})
	return viewOf(rec.Dot), nil
}

// BindMaster 绑定 master 会话：已绑定时显式拒绝（一个 Dot 同一时刻至多一个活跃
// master）；N4 上限在绑定这一刻判（start 的入口，防 pinned 宿主失控）。
func (r *hubDotRegistry) BindMaster(ctx context.Context, id, sessionID string) (dto.DotView, error) {
	rec, exists, err := r.store.ReadDotRecord(r.dataRoot, id)
	if err != nil {
		return dto.DotView{}, err
	}
	if !exists {
		return dto.DotView{}, fmt.Errorf("dot %q 不存在", id)
	}
	if rec.Dot.Status == storedot.StatusBound {
		return dto.DotView{}, fmt.Errorf("dot %q 已绑定 master 会话（先 stop 再 start）", rec.Dot.Name)
	}
	// v30 D14（裁决 15）：废除"最多 8 个 bound Dot"的身份硬上限——Dot 是身份、
	// 会话才是进程，身份建档不占常驻内存；驻留预算落在真正消耗资源的活跃
	// seelex-dot-sessiond 会话进程池上（既有 --idle-suspend 休眠 + hub LRU 淘汰）。
	// Dot 的 ID 绕过工作区绑定：master 会话绑定到保留 ID dot:<id>，宿主按绑定解析
	// 出的项目键即 Dot 对话（落 dots/<id>/dots_message）。先绑后写注册表；注册表
	// 写失败则回滚绑定（不留指向无人 Dot 的绑定）。停止（UnbindMaster）不解绑：
	// 对话数据与绑定都保留，下次 start 同一会话 ID 续聊。
	if err := r.bindConversation(sessionID, id); err != nil {
		return dto.DotView{}, err
	}
	now := time.Now().UTC()
	rec.Dot.MasterSessionID = strings.TrimSpace(sessionID)
	rec.Dot.Status = storedot.StatusBound
	rec.Dot.UpdatedAt = now
	rec.UpdatedAt = now
	if err := r.store.WriteDotRecord(r.dataRoot, rec); err != nil {
		if workspaces, openErr := storeworkspace.NewRepoWithStore(r.dataRoot); openErr == nil {
			_ = workspaces.UnbindSession(strings.TrimSpace(sessionID))
		}
		return dto.DotView{}, err
	}
	_ = r.store.AppendEvent(r.dataRoot, storedot.Event{
		Kind: storedot.EventBound, DotID: id, Name: rec.Dot.Name, Detail: "master=" + sessionID,
	})
	return viewOf(rec.Dot), nil
}

// bindConversation 把 Dot 对话会话绑定到保留项目 ID `dot:<dot_id>` 并建好虚拟工作目录。
// 工作区索引与注册表同数据根；与 hub_edit_fork 等同层一样，各自按数据根开 Repo
// （Repo 的变更事务带文件锁，读改写互斥）。
func (r *hubDotRegistry) bindConversation(sessionID, dotID string) error {
	workspaces, err := storeworkspace.NewRepoWithStore(r.dataRoot)
	if err != nil {
		return fmt.Errorf("打开工作区索引失败: %w", err)
	}
	if err := os.MkdirAll(storeroot.DotWorkdir(r.dataRoot, dotID), 0o700); err != nil {
		return fmt.Errorf("创建 dot 工作目录失败: %w", err)
	}
	if err := workspaces.BindSession(strings.TrimSpace(sessionID), storeroot.DotConversationProject(dotID)); err != nil {
		return fmt.Errorf("绑定 dot 对话会话失败: %w", err)
	}
	return nil
}

// UnbindMaster 解绑 master（stop / master 会话删除后的善后；幂等）。
func (r *hubDotRegistry) UnbindMaster(ctx context.Context, id string) (dto.DotView, error) {
	rec, exists, err := r.store.ReadDotRecord(r.dataRoot, id)
	if err != nil {
		return dto.DotView{}, err
	}
	if !exists {
		return dto.DotView{}, fmt.Errorf("dot %q 不存在", id)
	}
	if rec.Dot.Status == storedot.StatusUnbound {
		return viewOf(rec.Dot), nil
	}
	now := time.Now().UTC()
	rec.Dot.MasterSessionID = ""
	rec.Dot.Status = storedot.StatusUnbound
	rec.Dot.UpdatedAt = now
	rec.UpdatedAt = now
	if err := r.store.WriteDotRecord(r.dataRoot, rec); err != nil {
		return dto.DotView{}, err
	}
	_ = r.store.AppendEvent(r.dataRoot, storedot.Event{Kind: storedot.EventUnbound, DotID: id, Name: rec.Dot.Name})
	return viewOf(rec.Dot), nil
}

func (r *hubDotRegistry) BySession(ctx context.Context, sessionID string) (dto.DotView, bool, error) {
	views, err := r.List(ctx)
	if err != nil {
		return dto.DotView{}, false, err
	}
	for _, view := range views {
		if view.MasterSessionRef != nil && view.MasterSessionRef.SessionID == sessionID {
			return view, true, nil
		}
	}
	return dto.DotView{}, false, nil
}

func (r *hubDotRegistry) ByChannel(ctx context.Context, platform, chatID string) (dto.DotView, bool, error) {
	views, err := r.List(ctx)
	if err != nil {
		return dto.DotView{}, false, err
	}
	for _, view := range views {
		if view.Channel != nil && view.Channel.Platform == platform && view.Channel.ChatID == chatID {
			return view, true, nil
		}
	}
	return dto.DotView{}, false, nil
}

var _ apphub.DotRegistry = (*hubDotRegistry)(nil)

// sortedDotNames 是诊断辅助（错误文案点名"现在有哪些 Dot"）。
func sortedDotNames(views []dto.DotView) []string {
	names := make([]string, 0, len(views))
	for _, view := range views {
		names = append(names, view.Name)
	}
	sort.Strings(names)
	return names
}
