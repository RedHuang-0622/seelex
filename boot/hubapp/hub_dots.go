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

// hubDotRegistry 是 apphub.DotRegistry 的真实现：`<数据根>/dot` 子树的唯一写者。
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
		ProjectID: strings.TrimSpace(projectID),
		Status:    storedot.StatusUnbound,
		CreatedAt: now, UpdatedAt: now,
	}
	registry.Dots = append(registry.Dots, item)
	if err := r.store.Write(r.dataRoot, registry); err != nil {
		return dto.DotView{}, err
	}
	_ = r.store.AppendEvent(r.dataRoot, storedot.Event{Kind: storedot.EventCreated, DotID: id, Name: normalized.Name})
	return viewOf(item), nil
}

func (r *hubDotRegistry) Delete(ctx context.Context, id string) error {
	registry, err := r.store.Read(r.dataRoot)
	if err != nil {
		return err
	}
	kept := registry.Dots[:0:0]
	found := false
	for _, item := range registry.Dots {
		if item.ID == id {
			found = true
			continue
		}
		kept = append(kept, item)
	}
	if !found {
		return fmt.Errorf("dot %q 不存在", id)
	}
	registry.Dots = kept
	if err := r.store.Write(r.dataRoot, registry); err != nil {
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
	for index, item := range registry.Dots {
		if item.ID != id {
			continue
		}
		item.ChannelRef = &storedot.Ref{Platform: channel.Platform, ChatID: channel.ChatID, Title: channel.Title}
		item.UpdatedAt = time.Now().UTC()
		registry.Dots[index] = item
		if err := r.store.Write(r.dataRoot, registry); err != nil {
			return dto.DotView{}, err
		}
		_ = r.store.AppendEvent(r.dataRoot, storedot.Event{
			Kind: storedot.EventBound, DotID: id, Name: item.Name,
			Detail: channel.Platform + ":" + channel.ChatID,
		})
		return viewOf(item), nil
	}
	return dto.DotView{}, fmt.Errorf("dot %q 不存在", id)
}

func (r *hubDotRegistry) UnbindChannel(ctx context.Context, id string) (dto.DotView, error) {
	registry, err := r.store.Read(r.dataRoot)
	if err != nil {
		return dto.DotView{}, err
	}
	for index, item := range registry.Dots {
		if item.ID != id {
			continue
		}
		item.ChannelRef = nil
		item.UpdatedAt = time.Now().UTC()
		registry.Dots[index] = item
		if err := r.store.Write(r.dataRoot, registry); err != nil {
			return dto.DotView{}, err
		}
		_ = r.store.AppendEvent(r.dataRoot, storedot.Event{Kind: storedot.EventUnbound, DotID: id, Name: item.Name})
		return viewOf(item), nil
	}
	return dto.DotView{}, fmt.Errorf("dot %q 不存在", id)
}

// BindMaster 绑定 master 会话：已绑定时显式拒绝（一个 Dot 同一时刻至多一个活跃
// master）；N4 上限在绑定这一刻判（start 的入口，防 pinned 宿主失控）。
func (r *hubDotRegistry) BindMaster(ctx context.Context, id, sessionID string) (dto.DotView, error) {
	registry, err := r.store.Read(r.dataRoot)
	if err != nil {
		return dto.DotView{}, err
	}
	for index, item := range registry.Dots {
		if item.ID == id {
			if item.Status == storedot.StatusBound {
				return dto.DotView{}, fmt.Errorf("dot %q 已绑定 master 会话（先 stop 再 start）", item.Name)
			}
			if storedot.CountBound(registry) >= r.limit {
				return dto.DotView{}, fmt.Errorf("bound Dot 数已达上限 %d（N4：pinned master 宿主预算；先停一个再启动）", r.limit)
			}
			// Dot 的 ID 绕过工作区绑定：master 会话绑定到保留 ID dot:<id>，宿主按绑定解析
			// 出的项目键即 Dot 对话（落 dots/<id>/dots_message）。先绑后写注册表；注册表
			// 写失败则回滚绑定（不留指向无人 Dot 的绑定）。停止（UnbindMaster）不解绑：
			// 对话数据与绑定都保留，下次 start 同一会话 ID 续聊。
			if err := r.bindConversation(sessionID, id); err != nil {
				return dto.DotView{}, err
			}
			item.MasterSessionID = strings.TrimSpace(sessionID)
			item.Status = storedot.StatusBound
			item.UpdatedAt = time.Now().UTC()
			registry.Dots[index] = item
			if err := r.store.Write(r.dataRoot, registry); err != nil {
				if workspaces, openErr := storeworkspace.NewRepoWithStore(r.dataRoot); openErr == nil {
					_ = workspaces.UnbindSession(strings.TrimSpace(sessionID))
				}
				return dto.DotView{}, err
			}
			_ = r.store.AppendEvent(r.dataRoot, storedot.Event{
				Kind: storedot.EventBound, DotID: id, Name: item.Name, Detail: "master=" + sessionID,
			})
			return viewOf(item), nil
		}
	}
	return dto.DotView{}, fmt.Errorf("dot %q 不存在", id)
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
	registry, err := r.store.Read(r.dataRoot)
	if err != nil {
		return dto.DotView{}, err
	}
	for index, item := range registry.Dots {
		if item.ID != id {
			continue
		}
		if item.Status == storedot.StatusUnbound {
			return viewOf(item), nil
		}
		item.MasterSessionID = ""
		item.Status = storedot.StatusUnbound
		item.UpdatedAt = time.Now().UTC()
		registry.Dots[index] = item
		if err := r.store.Write(r.dataRoot, registry); err != nil {
			return dto.DotView{}, err
		}
		_ = r.store.AppendEvent(r.dataRoot, storedot.Event{Kind: storedot.EventUnbound, DotID: id, Name: item.Name})
		return viewOf(item), nil
	}
	return dto.DotView{}, fmt.Errorf("dot %q 不存在", id)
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
