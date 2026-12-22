package hubapp

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	apphub "github.com/RedHuang-0622/seelex/application/hub"
	"github.com/RedHuang-0622/seelex/contract/dto"
	chatstore "github.com/RedHuang-0622/seelex/store/chatsession"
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
	store          *storedot.Store
	dataRoot       string
	limit          int
	pluginsDir     string
	validatePlugin bool
	index          apphub.SessionIndex
}

// newHubDotRegistry 装配 Dot 注册表（dataRoot = 数据根；limit = N4 上限，0 = 出厂值）。
func newHubDotRegistry(dataRoot string, limit int) apphub.DotRegistry {
	if limit <= 0 {
		limit = storedot.DefaultMaxBoundDots
	}
	return &hubDotRegistry{store: storedot.New(), dataRoot: dataRoot, limit: limit}
}

// newHubDotRegistryWithPlugins 装配带身份包存在性校验与已装列表查询的 Dot 注册表。
func newHubDotRegistryWithPlugins(dataRoot string, limit int, pluginsDir string) apphub.DotRegistry {
	return newHubDotRegistryWithPluginsAndIndex(dataRoot, limit, pluginsDir, nil)
}

// newHubDotRegistryWithPluginsAndIndex 装配带身份包校验与 Hub SessionIndex 同步的 Dot 注册表。
func newHubDotRegistryWithPluginsAndIndex(dataRoot string, limit int, pluginsDir string, index apphub.SessionIndex) apphub.DotRegistry {
	if limit <= 0 {
		limit = storedot.DefaultMaxBoundDots
	}
	return &hubDotRegistry{
		store:          storedot.New(),
		dataRoot:       dataRoot,
		limit:          limit,
		pluginsDir:     strings.TrimSpace(pluginsDir),
		validatePlugin: true,
		index:          index,
	}
}

// InstalledPlugins 返回当前板可见的已装身份包列表（供 dot.list 随回执下发给前端下拉框）。
func (r *hubDotRegistry) InstalledPlugins() []string {
	_, names, _, err := lookupInstalledPlugin(r.pluginsDir, "")
	if err != nil {
		return nil
	}
	return names
}

// InstalledWorkspaces 返回当前数据根下已登记的全部工作区（供前端下拉直选，免手输 ID）。
func (r *hubDotRegistry) InstalledWorkspaces() []dto.WorkspaceCreateResult {
	repo, err := storeworkspace.NewRepoWithStore(r.dataRoot)
	if err != nil {
		return nil
	}
	infos := repo.List()
	out := make([]dto.WorkspaceCreateResult, 0, len(infos))
	for _, info := range infos {
		out = append(out, dto.WorkspaceCreateResult{
			ID:        info.ID,
			Name:      info.Name,
			RootPath:  info.RootPath,
			GitRemote: info.GitRemote,
		})
	}
	return out
}

// resolveProjectRoutes 将用户经「选择文件夹」上送的 RootPath 幂等注册/去重为权威工作区，
// 并回填 WorkspaceID / ProjectName / RootPath（复用 store/workspace.Repo.Create，不写第二套工作区建档）。
func (r *hubDotRegistry) resolveProjectRoutes(spec *dto.DotSpec) error {
	if spec == nil || len(spec.ProjectMap.Projects) == 0 {
		return nil
	}
	var repo *storeworkspace.Repo
	openRepo := func() (*storeworkspace.Repo, error) {
		if repo != nil {
			return repo, nil
		}
		var err error
		repo, err = storeworkspace.NewRepoWithStore(r.dataRoot)
		return repo, err
	}
	for i := range spec.ProjectMap.Projects {
		entry := &spec.ProjectMap.Projects[i]
		wsID := strings.TrimSpace(entry.WorkspaceID)
		rootPath := strings.TrimSpace(entry.RootPath)
		name := strings.TrimSpace(entry.ProjectName)
		if wsID == "" && rootPath != "" {
			wsRepo, err := openRepo()
			if err != nil {
				return fmt.Errorf("打开工作区索引失败: %w", err)
			}
			if name == "" {
				name = filepath.Base(filepath.Clean(rootPath))
			}
			created, err := wsRepo.Create(name, rootPath, "")
			if err != nil {
				return fmt.Errorf("注册管辖工作区 %q 失败: %w", rootPath, err)
			}
			entry.WorkspaceID = created.ID
			entry.ProjectName = created.Name
			entry.RootPath = created.RootPath
		} else if wsID != "" {
			if wsRepo, err := openRepo(); err == nil {
				if info, getErr := wsRepo.Get(wsID); getErr == nil {
					if entry.ProjectName == "" {
						entry.ProjectName = info.Name
					}
					if entry.RootPath == "" {
						entry.RootPath = info.RootPath
					}
				}
			}
		}
	}
	return nil
}

func (r *hubDotRegistry) enrichView(view dto.DotView) dto.DotView {
	if len(view.ProjectMap) == 0 {
		return view
	}
	repo, err := storeworkspace.NewRepoWithStore(r.dataRoot)
	if err != nil {
		return view
	}
	for i := range view.ProjectMap {
		info, getErr := repo.Get(view.ProjectMap[i].WorkspaceID)
		if getErr != nil {
			continue
		}
		if view.ProjectMap[i].ProjectName == "" {
			view.ProjectMap[i].ProjectName = info.Name
		}
		if view.ProjectMap[i].RootPath == "" {
			view.ProjectMap[i].RootPath = info.RootPath
		}
	}
	return view
}

func (r *hubDotRegistry) checkPluginInstalled(name string) error {
	target := strings.TrimSpace(name)
	if !r.validatePlugin || target == "" {
		return nil
	}
	_, names, found, err := lookupInstalledPlugin(r.pluginsDir, target)
	if err != nil {
		return fmt.Errorf("读身份包（plugin=%s）: %w", target, err)
	}
	// 若未显式指定 pluginsDir 且默认链上没有任何已装插件（例如裸临时目录单测），不误拦合成名。
	if !found && (r.pluginsDir != "" || len(names) > 0) {
		return fmt.Errorf("身份包 %q 未定义（已装 %v）", target, names)
	}
	return nil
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
		views = append(views, r.enrichView(viewOf(item)))
	}
	return views, nil
}

// Limit 返回 0：v30 D14/S24 废除身份数硬上限，驻留预算落在活跃进程池上。
func (r *hubDotRegistry) Limit() int { return 0 }

func (r *hubDotRegistry) Create(ctx context.Context, spec dto.DotSpec, projectID string) (dto.DotView, error) {
	if err := r.resolveProjectRoutes(&spec); err != nil {
		return dto.DotView{}, err
	}
	normalized, err := dto.NormalizeDotSpec(spec)
	if err != nil {
		return dto.DotView{}, err
	}
	if err := r.checkPluginInstalled(normalized.Plugin); err != nil {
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
	// v30 1:1 私聊预热：注册 Dot 那一刻即建档 chat_sessions/s-<dot_id> 与专属工作目录，
	// 零进程开销；真正点击私聊或发消息时才按需 Wake 拉起 seelex-dot-sessiond。
	if err := r.bindConversation(ctx, dto.DotConversationSessionID(id), id, normalized.Name); err != nil {
		_ = r.store.DeleteDotRecord(r.dataRoot, id)
		return dto.DotView{}, err
	}
	_ = r.store.AppendEvent(r.dataRoot, storedot.Event{Kind: storedot.EventCreated, DotID: id, Name: normalized.Name})
	return r.enrichView(viewOf(item)), nil
}

// Update 编辑身份包（v30 D10）：提示词/路由/名字可改；渠道与 master 绑定、
// 状态不动（那些是各自的显式生命周期命令）。改名沿用 create 的唯一性判据。
func (r *hubDotRegistry) Update(ctx context.Context, id string, spec dto.DotSpec) (dto.DotView, error) {
	if err := r.resolveProjectRoutes(&spec); err != nil {
		return dto.DotView{}, err
	}
	normalized, err := dto.NormalizeDotSpec(spec)
	if err != nil {
		return dto.DotView{}, err
	}
	if err := r.checkPluginInstalled(normalized.Plugin); err != nil {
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
	return r.enrichView(viewOf(rec.Dot)), nil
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
	// v30 D3/D14：默认私聊 s-<dot_id> 统一在 store/chatsession 建档，并绑定到
	// chat:<session_id>（不再写回旧 dot:<dot_id>）且同步所有权账本。
	if err := r.bindConversation(ctx, sessionID, id, rec.Dot.Name); err != nil {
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

// bindConversation 幂等确保默认私聊在 store/chatsession 建档，并同步 chat:<session_id>
// 工作区绑定与所有权行（不再写回旧 dot:<dot_id>）。
func (r *hubDotRegistry) bindConversation(ctx context.Context, sessionID, dotID, dotName string) error {
	sessionID = strings.TrimSpace(sessionID)
	if err := os.MkdirAll(storeroot.DotWorkdir(r.dataRoot, dotID), 0o700); err != nil {
		return fmt.Errorf("创建 dot 工作目录失败: %w", err)
	}
	chats := chatstore.New()
	session, found, err := chats.Get(r.dataRoot, sessionID)
	if err != nil {
		return fmt.Errorf("读默认私聊索引失败: %w", err)
	}
	if !found {
		title := strings.TrimSpace(dotName)
		if title == "" {
			title = dotID
		}
		session, err = chats.Create(r.dataRoot, chatstore.CreateInput{
			SessionID:  sessionID,
			Kind:       chatstore.KindDirect,
			Title:      title,
			OwnerDotID: dotID,
		})
		if err != nil {
			return fmt.Errorf("建档默认私聊会话失败: %w", err)
		}
	}
	return syncChatSessionBindingsAndOwnership(ctx, r.dataRoot, r.index, r.store, session, nil, false)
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
