package host

import (
	"context"
	"errors"
	"time"

	assemble "github.com/RedHuang-0622/seelex/backend/engine/assemble"
	"github.com/RedHuang-0622/seelex/backend/engine/plugin"
	"github.com/RedHuang-0622/seelex/backend/engine/skill"
	"github.com/RedHuang-0622/seelex/contract/dto"
	"github.com/RedHuang-0622/seelex/internal/host/sessionadapter"
	"github.com/RedHuang-0622/seelex/internal/host/workspaceadapter"
	"github.com/RedHuang-0622/seelex/middle/protocol/model"
	"github.com/RedHuang-0622/seelex/store"
	storesession "github.com/RedHuang-0622/seelex/store/session"
)

type PluginPort struct {
	Manager *plugin.Manager
	// Runtime 只用于重扫后失效**冻结的工具视图**（与 plugins_reload 工具同一口径，
	// 见 assemble.Runtime.InvalidateToolEpochs）；nil = 该宿主没有引擎运行时，跳过。
	Runtime *assemble.Runtime
}

// ReloadPlugins 重新扫描插件根并事务式应用差异，再把本次发现的本机自建插件登记
// 进精选目录——它就是 agent `plugins_reload` 工具的实现本体（GUI 刷新键共用）。
func (port PluginPort) ReloadPlugins(ctx context.Context) error {
	if port.Manager == nil {
		return errors.New("plugin reload: manager is not configured")
	}
	if _, err := port.Manager.Reload(ctx); err != nil {
		return err
	}
	if _, err := port.Manager.RegisterDiscoveredPlugins(); err != nil {
		// 登记失败不改判定：插件已经按磁盘事实加载/卸载完成，目录下次启动还会重试。
		// 但要让调用方看见——"刷新成功、目录没跟上"不是纯成功。
		return err
	}
	if port.Runtime != nil {
		port.Runtime.InvalidateToolEpochs()
	}
	return nil
}

// ReadPluginDocument 按需读取已加载插件的 plugin.md、README.md 或指定 Skill 的 SKILL.md。
func (port PluginPort) ReadPluginDocument(_ context.Context, pluginName, kind, skillName string) (dto.PluginDocument, error) {
	if port.Manager == nil {
		return dto.PluginDocument{}, errors.New("plugin doc: manager is not configured")
	}
	doc, err := port.Manager.ReadDocument(pluginName, kind, skillName)
	if err != nil {
		return dto.PluginDocument{}, err
	}
	return dto.PluginDocument{
		Plugin:  doc.Plugin,
		Kind:    doc.Kind,
		Skill:   doc.Skill,
		Title:   doc.Title,
		Path:    doc.Path,
		Exists:  doc.Exists,
		Content: doc.Content,
	}, nil
}

func (port PluginPort) Activate(ctx context.Context, name string) error {
	return port.Manager.Activate(ctx, name)
}
func (port PluginPort) Deactivate(ctx context.Context) error { return port.Manager.Deactivate(ctx) }
func (port PluginPort) Current() (model.PluginInfo, bool) {
	current, ok := port.Manager.Current()
	if !ok {
		return model.PluginInfo{}, false
	}
	return port.pluginInfo(current), true
}
func (port PluginPort) All() []model.PluginInfo {
	plugins := port.Manager.All()
	result := make([]model.PluginInfo, 0, len(plugins))
	for _, item := range plugins {
		result = append(result, port.pluginInfo(item))
	}
	return result
}

// pluginInfo 把加载器的 Plugin 投影成应用模型，并补上「从哪来」两个面：
//   - SourceRoot 是**载入位置**（RootDir；多根 first-wins 后就是链上先出现的那个根）；
//   - SourceKind/SourceURL 是**来源类型**，判定来自 manager 挂着的精选目录
//     （plugin.CuratedCatalog.ReadSource，与 SourceSummary 同源同一次判定）。
//
// 未登记（目录里没这个名字 / 目录根本没读到）⇒ 两项留空，**不编默认值**：缺失来源与
// "随发行包（builtin）"是两件完全不同的事，编一个默认值就等于伪造出处。
func (port PluginPort) pluginInfo(item plugin.Plugin) model.PluginInfo {
	info := sessionadapter.AdaptPlugin(item)
	info.SourceRoot = item.RootDir
	if reading, ok := port.Manager.SourceReading(item.Name); ok {
		info.SourceKind, info.SourceURL = reading.Kind, reading.URL
	}
	return info
}

type WorkspacePort = workspaceadapter.Port

type SkillPort struct{ Registry *skill.Registry }

func (port SkillPort) Get(name string) (model.SkillInfo, bool) {
	item, ok := port.Registry.Get(name)
	if !ok {
		return model.SkillInfo{}, false
	}
	return sessionadapter.AdaptSkill(item), true
}
func (port SkillPort) All() []model.SkillInfo {
	skills := port.Registry.All()
	result := make([]model.SkillInfo, 0, len(skills))
	for _, item := range skills {
		result = append(result, sessionadapter.AdaptSkill(item))
	}
	return result
}

// GetSkillForPlugins 实现角色范围技能激活的可选读面：按角色装配插件集合查一个
// 技能（get-for-assembly 与目录同源、忽略全局 activePlugin），并由 GetForAssembly
// 补全 metadata-only 加载的懒正文；不读/不改 activePlugin。
func (port SkillPort) GetSkillForPlugins(plugins []string, name string) (model.SkillInfo, bool) {
	item, ok := port.Registry.GetForAssembly(plugins, name)
	if !ok {
		return model.SkillInfo{}, false
	}
	return sessionadapter.AdaptSkill(item), true
}

type TurnRowWriter struct {
	router   *store.Router
	projects *store.SessionGranularStore
}

// NewTurnRowWriter 绑定本进程打开的那一份存储（不另开数据根）。
func NewTurnRowWriter(router *store.Router) *TurnRowWriter {
	if router == nil {
		return nil
	}
	return &TurnRowWriter{router: router, projects: store.NewSessionGranularStore(router)}
}

// AppendTurn 落这一轮的行（幂等：同一 turn_id 重复投递不重复写）。
//
// clientMsgIDs 是宿主 ctx 透传的前端提交身份：只随用户行落盘，缺席 = 旧调用方。
//
// 项目归属在这里解析（绑定优先 → 数据实际所在 → 未关联/默认项目）：落错项目格
// 不是"少一行"，而是同一会话多出一份点不开的幽灵目录。
func (writer *TurnRowWriter) AppendTurn(
	sessionID, turnID, input, reply string, clientMsgIDs []string, replyKnown bool, startedAt, finishedAt time.Time,
) error {
	if writer == nil || writer.router == nil {
		return nil
	}
	projectID := ""
	if writer.projects != nil {
		projectID = writer.projects.ResolveProjectForSession(sessionID)
	}
	_, err := store.AppendTurnConversation(writer.router, projectID, storesession.TurnConversation{
		SessionID: sessionID, TurnID: turnID, Input: input, Reply: reply,
		ClientMsgIDs: append([]string(nil), clientMsgIDs...),
		ReplyKnown:   replyKnown, StartedAt: startedAt, FinishedAt: finishedAt,
	})
	return err
}
