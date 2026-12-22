package hubapp

import (
	"context"
	"path/filepath"
	"strings"
	"time"

	apphub "github.com/RedHuang-0622/seelex/application/hub"
	"github.com/RedHuang-0622/seelex/backend/engine/agentprofile"
	"github.com/RedHuang-0622/seelex/backend/engine/plugin"
	"github.com/RedHuang-0622/seelex/contract/dto"
	protocol "github.com/RedHuang-0622/seelex/contract/protocol"
	"github.com/RedHuang-0622/seelex/internal/startup"
	"github.com/RedHuang-0622/seelex/store"
	"github.com/RedHuang-0622/seelex/store/topologyroute"
)

// hub_topology.go —— 泛化通信拓扑、按行日志读面与 UI 视图租约的 Hub 组合根装配。

type hubTopologyRouteStore struct {
	inner *topologyroute.Store
}

func (s *hubTopologyRouteStore) UpsertEdge(ctx context.Context, edge dto.TopologyEdge) (uint64, error) {
	snap, err := s.inner.UpsertEdge(ctx, edge)
	return snap.Version, err
}

func (s *hubTopologyRouteStore) RemoveEdge(ctx context.Context, edgeID string) (uint64, error) {
	snap, err := s.inner.RemoveEdge(ctx, edgeID)
	return snap.Version, err
}

func (s *hubTopologyRouteStore) UpsertDomainSwarm(ctx context.Context, swarm dto.DomainSwarm) (uint64, error) {
	snap, err := s.inner.UpsertDomainSwarm(ctx, swarm)
	return snap.Version, err
}

func (s *hubTopologyRouteStore) AppendMailbox(ctx context.Context, targetNodeID string, env dto.NotificationEnvelope) error {
	return s.inner.AppendMailbox(ctx, targetNodeID, env)
}

type hubEventRangeBackend struct {
	router *store.Router
}

func (b *hubEventRangeBackend) ReadEventRange(ctx context.Context, sessionID string, seqFrom, seqTo uint64) ([]dto.TopologyLogLine, uint64, error) {
	if b.router == nil {
		return []dto.TopologyLogLine{}, 0, nil
	}
	events, err := b.router.LoadEventTail(sessionID, 1<<20, 4096)
	if err != nil {
		return nil, 0, err
	}
	var watermark uint64
	if len(events) > 0 {
		watermark = events[0].Seq
	}
	lines := make([]dto.TopologyLogLine, 0)
	for _, ev := range events {
		if ev.Seq < seqFrom {
			continue
		}
		if seqTo > 0 && ev.Seq > seqTo {
			continue
		}
		lines = append(lines, dto.TopologyLogLine{
			Seq:       ev.Seq,
			CommitID:  ev.CommitID,
			Role:      ev.Role,
			Kind:      string(ev.Kind),
			Content:   ev.Content,
			CreatedAt: ev.CreatedAt,
		})
	}
	return lines, watermark, nil
}

// assembleHubTopology 在 Hub 组合根统一装配 ViewLeaseManager、TopologyRouter 与 TopologyLogReader，
// 并从 <dataRoot>/topology_route/routes.json 冷恢复已有拓扑边与 DomainSwarm。
func assembleHubTopology(
	storePath string,
	eventStores *store.Stores,
	now func() time.Time,
) (*apphub.TopologyRouter, *apphub.TopologyLogReader, *apphub.ViewLeaseManager) {
	viewLeases := apphub.NewViewLeaseManager(now, nil)
	var routeStore apphub.TopologyRouteStore
	var diskStore *topologyroute.Store
	if strings.TrimSpace(storePath) != "" {
		diskStore = topologyroute.New(filepath.Dir(storePath))
		routeStore = &hubTopologyRouteStore{inner: diskStore}
	}
	router := apphub.NewTopologyRouter(apphub.TopologyRouterOptions{
		Store:      routeStore,
		ViewLeases: viewLeases,
		Now:        now,
	})
	if diskStore != nil {
		if snap, err := diskStore.LoadRoutes(context.Background()); err == nil {
			for _, node := range snap.Nodes {
				router.UpsertNode(node)
			}
			for _, swarm := range snap.DomainSwarms {
				_ = router.UpsertDomainSwarm(context.Background(), swarm)
			}
			for _, edge := range snap.Edges {
				_ = router.UpsertEdge(context.Background(), edge)
			}
		}
	}
	var rangeBackend apphub.EventRangeBackend
	if eventStores != nil && eventStores.Router != nil {
		rangeBackend = &hubEventRangeBackend{router: eventStores.Router}
	}
	logReader := apphub.NewTopologyLogReader(router.CanRead, rangeBackend)
	return router, logReader, viewLeases
}

// loadStaticPluginCatalog 复用 startup.PluginRoots + plugin.NewLoader（唯一插件扫描实现），
// 为 split 模式冷启动空草稿快照提供静态插件与随包 Skill 目录投影，无需唤醒空闲 sessiond。
func loadStaticPluginCatalog(pluginsDir string) []protocol.PluginInfo {
	roots := startup.PluginRoots(pluginsDir)
	loader := plugin.NewLoader(roots...)
	loaded, err := loader.LoadAll()
	if err != nil || len(loaded) == 0 {
		return nil
	}
	names := pluginNamesFrom(loaded)
	var curated plugin.CuratedCatalog
	for _, root := range roots {
		if cat, _, loadErr := plugin.LoadCuratedForRuntime(root, names); loadErr == nil {
			curated = cat
			break
		}
	}
	out := make([]protocol.PluginInfo, 0, len(loaded))
	for _, item := range loaded {
		skills := make([]protocol.SkillInfo, 0, len(item.Skills))
		for _, sk := range item.Skills {
			skills = append(skills, protocol.SkillInfo{
				Name:        sk.Name,
				Description: sk.Description,
			})
		}
		info := protocol.PluginInfo{
			Name:        item.Name,
			Description: item.Description,
			Skills:      skills,
			SourceRoot:  item.RootDir,
		}
		if reading, ok := curated.ReadSource(item.Name); ok {
			info.SourceKind = reading.Kind
			info.SourceURL = reading.URL
		}
		out = append(out, info)
	}
	return out
}

// loadStaticAgentProfileCatalog 复用 agentprofile.NewRegistry（与 sessiondworkerapp 唯一同源实现），
// 为 split 冷启动空草稿快照提供完整出厂 + 用户自建子代理 Role 目录。
func loadStaticAgentProfileCatalog(storePath string) []dto.AgentProfile {
	userDir := ""
	if trimmed := strings.TrimSpace(storePath); trimmed != "" {
		userDir = filepath.Join(filepath.Dir(trimmed), "agents")
	}
	reg, err := agentprofile.NewRegistry(agentprofile.ResolveBuiltinDir(), userDir, "")
	if err != nil {
		return nil
	}
	return reg.List()
}
