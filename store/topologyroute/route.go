// Package topologyroute 是泛化通信拓扑路由表、领域蜂群（DomainSwarm）与
// Agent 独立收件箱（Mailbox）的独立持久化领域包（遵循 AGENTS.md §10，
// 严禁挂到根 store 上帝类型）。
//
// 所有磁盘写入均经 store/internal/filelock.WithPathContext 有界跨进程锁保护，
// 并采用原子临时文件 + 重命名落盘，杜绝半写与无限阻塞。
package topologyroute

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/RedHuang-0622/seelex/contract/dto"
	"github.com/RedHuang-0622/seelex/store/internal/filelock"
)

const (
	dirName        = "topology_route"
	routesFileName = "routes.json"
	lockSuffix     = ".lock"
)

// RouteSnapshot 是 routes.json 的持久化载荷。
type RouteSnapshot struct {
	Version      uint64             `json:"version"`
	Nodes        []dto.TopologyNode `json:"nodes,omitempty"`
	Edges        []dto.TopologyEdge `json:"edges,omitempty"`
	DomainSwarms []dto.DomainSwarm  `json:"domain_swarms,omitempty"`
}

// Store 管理 <dataRoot>/topology_route/ 下的路由图与每节点独立 Mailbox。
type Store struct {
	dataRoot string
}

// New 构造绑定到指定数据根的拓扑路由存储。
func New(dataRoot string) *Store {
	return &Store{dataRoot: strings.TrimSpace(dataRoot)}
}

func (s *Store) baseDir() string {
	return filepath.Join(s.dataRoot, dirName)
}

func (s *Store) routesPath() string {
	return filepath.Join(s.baseDir(), routesFileName)
}

func (s *Store) lockCtx(ctx context.Context) (context.Context, context.CancelFunc) {
	if ctx == nil {
		ctx = context.Background()
	}
	if _, hasDeadline := ctx.Deadline(); hasDeadline {
		return ctx, func() {}
	}
	return context.WithTimeout(ctx, filelock.DefaultAcquireBudget)
}

// LoadRoutes 读取当前持久化的拓扑路由与领域蜂群快照；文件尚不存在时返回零值快照与 nil 错误。
func (s *Store) LoadRoutes(ctx context.Context) (RouteSnapshot, error) {
	if s.dataRoot == "" {
		return RouteSnapshot{}, errors.New("topologyroute: dataRoot is empty")
	}
	lctx, cancel := s.lockCtx(ctx)
	defer cancel()
	var snap RouteSnapshot
	err := filelock.WithPathContext(lctx, s.routesPath()+lockSuffix, func() error {
		loaded, readErr := s.readRoutesUnlocked()
		if readErr != nil {
			return readErr
		}
		snap = loaded
		return nil
	})
	return snap, err
}

// UpsertEdge 原子写入或更新一条有向拓扑边并递增版本号。
func (s *Store) UpsertEdge(ctx context.Context, edge dto.TopologyEdge) (RouteSnapshot, error) {
	norm, err := dto.NormalizeTopologyEdge(edge)
	if err != nil {
		return RouteSnapshot{}, err
	}
	return s.mutateRoutes(ctx, func(snap *RouteSnapshot) error {
		replaced := false
		for i := range snap.Edges {
			if snap.Edges[i].ID == norm.ID {
				snap.Edges[i] = norm
				replaced = true
				break
			}
		}
		if !replaced {
			snap.Edges = append(snap.Edges, norm)
		}
		sort.Slice(snap.Edges, func(i, j int) bool { return snap.Edges[i].ID < snap.Edges[j].ID })
		return nil
	})
}

// RemoveEdge 按 ID 删除一条拓扑边（不存在时幂等返回）。
func (s *Store) RemoveEdge(ctx context.Context, edgeID string) (RouteSnapshot, error) {
	edgeID = strings.TrimSpace(edgeID)
	if edgeID == "" {
		return RouteSnapshot{}, errors.New("topologyroute: edge_id is required")
	}
	return s.mutateRoutes(ctx, func(snap *RouteSnapshot) error {
		out := snap.Edges[:0]
		for _, e := range snap.Edges {
			if e.ID != edgeID {
				out = append(out, e)
			}
		}
		snap.Edges = out
		return nil
	})
}

// UpsertDomainSwarm 原子写入或更新一个领域蜂群（DomainSwarm）并递增版本号。
func (s *Store) UpsertDomainSwarm(ctx context.Context, swarm dto.DomainSwarm) (RouteSnapshot, error) {
	norm, err := dto.NormalizeDomainSwarm(swarm)
	if err != nil {
		return RouteSnapshot{}, err
	}
	return s.mutateRoutes(ctx, func(snap *RouteSnapshot) error {
		replaced := false
		for i := range snap.DomainSwarms {
			if snap.DomainSwarms[i].ID == norm.ID {
				snap.DomainSwarms[i] = norm
				replaced = true
				break
			}
		}
		if !replaced {
			snap.DomainSwarms = append(snap.DomainSwarms, norm)
		}
		sort.Slice(snap.DomainSwarms, func(i, j int) bool { return snap.DomainSwarms[i].ID < snap.DomainSwarms[j].ID })
		return nil
	})
}

func (s *Store) mutateRoutes(ctx context.Context, fn func(*RouteSnapshot) error) (RouteSnapshot, error) {
	if s.dataRoot == "" {
		return RouteSnapshot{}, errors.New("topologyroute: dataRoot is empty")
	}
	if err := os.MkdirAll(s.baseDir(), 0o700); err != nil {
		return RouteSnapshot{}, fmt.Errorf("topologyroute: mkdir %s: %w", s.baseDir(), err)
	}
	lctx, cancel := s.lockCtx(ctx)
	defer cancel()
	var snap RouteSnapshot
	err := filelock.WithPathContext(lctx, s.routesPath()+lockSuffix, func() error {
		loaded, readErr := s.readRoutesUnlocked()
		if readErr != nil {
			return readErr
		}
		if err := fn(&loaded); err != nil {
			return err
		}
		loaded.Version++
		if err := s.writeRoutesUnlocked(loaded); err != nil {
			return err
		}
		snap = loaded
		return nil
	})
	return snap, err
}

func (s *Store) readRoutesUnlocked() (RouteSnapshot, error) {
	raw, err := os.ReadFile(s.routesPath())
	if errors.Is(err, os.ErrNotExist) {
		return RouteSnapshot{}, nil
	}
	if err != nil {
		return RouteSnapshot{}, fmt.Errorf("topologyroute: read routes: %w", err)
	}
	if len(strings.TrimSpace(string(raw))) == 0 {
		return RouteSnapshot{}, nil
	}
	var snap RouteSnapshot
	if err := json.Unmarshal(raw, &snap); err != nil {
		return RouteSnapshot{}, fmt.Errorf("topologyroute: decode routes: %w", err)
	}
	return snap, nil
}

func (s *Store) writeRoutesUnlocked(snap RouteSnapshot) error {
	raw, err := json.MarshalIndent(snap, "", "  ")
	if err != nil {
		return fmt.Errorf("topologyroute: encode routes: %w", err)
	}
	raw = append(raw, '\n')
	tmp := fmt.Sprintf("%s.%d.tmp", s.routesPath(), os.Getpid())
	if err := os.WriteFile(tmp, raw, 0o600); err != nil {
		return fmt.Errorf("topologyroute: write temp routes: %w", err)
	}
	if err := os.Rename(tmp, s.routesPath()); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("topologyroute: commit routes: %w", err)
	}
	return nil
}
