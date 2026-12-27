// Package sessiontopology 是会话拓扑表的落盘 owner：上级会话名下的下属会话表
// （一行一条指针）与里程碑清单，以及下级会话档案里的溯源读写。
//
// 模型见 docs/arch/session-lineage.md。上级与下级组成一张双向无环图，两侧各自落盘：
//   - 拓扑表 = 模块头 `metadata/session_topology.json`（layout.ModuleSessionTopology），
//     由上级进程写（追加指针行、增改里程碑）；上级的宿主停掉之后，hub 关闭级联时
//     把指针行置 end；
//   - 溯源 = 下级会话档案（guide）里的 `parents` 与 `launch`，由下级进程首次启动时写。
//
// 指针记录、状态词表、规整与判定链一律复用指针核 store/pointer；本包不抄第二份。
package sessiontopology

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"sort"
	"strings"
	"time"

	"github.com/RedHuang-0622/seelex/contract/dto"
	"github.com/RedHuang-0622/seelex/store/internal/layout"
	"github.com/RedHuang-0622/seelex/store/pointer"
)

// ModuleID 是拓扑表 head 的模块身份（metadata/session_topology.json）。
const ModuleID = layout.ModuleSessionTopology

// Row 是拓扑表里的一行：指针核的一条指针记录，加会话域的一格「属于哪个里程碑」。
// 里程碑 ID 不进 store/pointer——它不是指针核的概念。
type Row struct {
	pointer.Pointer
	MilestoneID string `json:"milestone_id,omitempty"`
}

// Topology 是一个上级会话的拓扑表整份载荷。
type Topology struct {
	// Rows 是下属会话表（含已结束的行；在册与否由指针状态决定）。
	Rows []Row `json:"rows,omitempty"`
	// Milestones 是旧版里程碑清单（保留用于历史盘面兼容读回）。
	Milestones []dto.SessionMilestone `json:"milestones,omitempty"`
	// DomainSwarms 是领域蜂群（DomainSwarm）唯一事实源；可无损投影为里程碑视图。
	DomainSwarms []dto.DomainSwarm `json:"domain_swarms,omitempty"`
}

// Locator answers "which project scope holds this session": it returns the project
// ID the store's authoritative order resolves for it. The composition root injects
// it; the domain package cannot import the root store. It speaks in primitives on
// purpose: boot/hubapp may not name store/internal/layout types.
type Locator func(sessionID string) (projectID string, ok bool)

// Store 读写拓扑表与溯源。layout 是组合根持有的共享机制实例。
type Store struct {
	layout *layout.Layout
	locate Locator
}

// New 构造拓扑表持久化面。locate 为 nil 时所有按会话 ID 寻址的读法都报「目录不存在」。
func New(layout *layout.Layout, locate Locator) *Store {
	return &Store{layout: layout, locate: locate}
}

// Normalize 规整整份拓扑表：逐行走指针核的 NormalizePointer，再要求指针 ID 唯一、
// MilestoneID 指向清单里存在的里程碑（或不填）。
func (t Topology) Normalize() (Topology, error) {
	out := Topology{}
	known := make(map[string]struct{}, len(t.Milestones))
	for _, milestone := range t.Milestones {
		id := strings.TrimSpace(milestone.ID)
		if id == "" {
			return Topology{}, errors.New("session topology: milestone id 不能为空")
		}
		if _, dup := known[id]; dup {
			return Topology{}, fmt.Errorf("session topology: milestone %q 重复", id)
		}
		known[id] = struct{}{}
		out.Milestones = append(out.Milestones, dto.SessionMilestone{
			ID: id, Title: milestone.Title, DependsOn: milestone.DependsOn, Status: milestone.Status,
		})
	}
	seenSwarm := make(map[string]struct{}, len(t.DomainSwarms))
	for _, rawSwarm := range t.DomainSwarms {
		swarm, err := dto.NormalizeDomainSwarm(rawSwarm)
		if err != nil {
			return Topology{}, err
		}
		if _, dup := seenSwarm[swarm.ID]; dup {
			return Topology{}, fmt.Errorf("session topology: domain_swarm %q 重复", swarm.ID)
		}
		seenSwarm[swarm.ID] = struct{}{}
		known[swarm.ID] = struct{}{}
		out.DomainSwarms = append(out.DomainSwarms, swarm)
	}
	seen := make(map[string]struct{}, len(t.Rows))
	for _, row := range t.Rows {
		core, err := pointer.NormalizePointer(row.Pointer)
		if err != nil {
			return Topology{}, err
		}
		if _, dup := seen[core.ID]; dup {
			return Topology{}, fmt.Errorf("session topology: pointer %q 重复", core.ID)
		}
		seen[core.ID] = struct{}{}
		milestoneID := strings.TrimSpace(row.MilestoneID)
		if milestoneID != "" {
			if _, ok := known[milestoneID]; !ok {
				return Topology{}, fmt.Errorf("session topology: pointer %q 指向不存在的里程碑 %q", core.ID, milestoneID)
			}
		}
		out.Rows = append(out.Rows, Row{Pointer: core, MilestoneID: milestoneID})
	}
	return out, nil
}

// EffectiveDomainSwarms 返回统一的领域蜂群清单（单一事实源）：优先取 DomainSwarms，
// 旧盘上仅存在于 Milestones 的历史条目按缺省 kind=milestone 无损提升，不静默丢失。
func (t Topology) EffectiveDomainSwarms() []dto.DomainSwarm {
	seen := make(map[string]struct{}, len(t.DomainSwarms)+len(t.Milestones))
	out := make([]dto.DomainSwarm, 0, len(t.DomainSwarms)+len(t.Milestones))
	for _, raw := range t.DomainSwarms {
		if norm, err := dto.NormalizeDomainSwarm(raw); err == nil {
			seen[norm.ID] = struct{}{}
			out = append(out, norm)
		}
	}
	for _, m := range t.Milestones {
		id := strings.TrimSpace(m.ID)
		if id == "" {
			continue
		}
		if _, dup := seen[id]; dup {
			continue
		}
		seen[id] = struct{}{}
		out = append(out, dto.DomainSwarmFromMilestone(m))
	}
	return out
}

// ProjectedMilestones 将统一领域蜂群清单无损投影为传统 SessionMilestone 只读视图。
func (t Topology) ProjectedMilestones() []dto.SessionMilestone {
	swarms := t.EffectiveDomainSwarms()
	out := make([]dto.SessionMilestone, 0, len(swarms))
	for _, s := range swarms {
		out = append(out, s.ProjectMilestone())
	}
	return out
}

// Authorize 是会话指针侧进入唯一判定链的入口：按 childID 找到这条上级名下的指针行
// （在册的优先），再调指针核的 AuthorizePointerOp。无指针与越权都返回指针核的
// *JurisdictionError。判定本身不在这里——这里只负责「找到那行指针」。
func (t Topology) Authorize(caller string, childID string, op string) error {
	var found *pointer.Pointer
	for index := range t.Rows {
		if t.Rows[index].SessionID != strings.TrimSpace(childID) {
			continue
		}
		if found == nil || (found.State != pointer.PointerStateActive && t.Rows[index].State == pointer.PointerStateActive) {
			found = &t.Rows[index].Pointer
		}
	}
	return pointer.AuthorizePointerOp(caller, found, op)
}

// Edges 把拓扑表投影成端口读数：一行一条边（上级 → 下级）。在册与否由指针核的
// 状态词表在这里判定一次，调用方只拿布尔值，不比对状态字符串。
func (t Topology) Edges(parentID string) []dto.SessionPointerEdge {
	out := make([]dto.SessionPointerEdge, 0, len(t.Rows))
	for _, row := range t.Rows {
		out = append(out, dto.SessionPointerEdge{
			PointerID:   row.ID,
			ParentID:    parentID,
			ChildID:     row.SessionID,
			MilestoneID: row.MilestoneID,
			Active:      row.State == pointer.PointerStateActive,
		})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].ChildID != out[j].ChildID {
			return out[i].ChildID < out[j].ChildID
		}
		return out[i].PointerID < out[j].PointerID
	})
	return out
}

// End 把给定的指针行置 end（在册的行才变更；不存在的 ID 忽略，重复置位幂等）。
func (t Topology) End(pointerIDs []string, at time.Time) (Topology, bool) {
	ended := make(map[string]struct{}, len(pointerIDs))
	for _, id := range pointerIDs {
		ended[strings.TrimSpace(id)] = struct{}{}
	}
	out := t
	out.Rows = append([]Row(nil), t.Rows...)
	changed := false
	for index := range out.Rows {
		if _, ok := ended[out.Rows[index].ID]; !ok {
			continue
		}
		if out.Rows[index].State != pointer.PointerStateActive {
			continue
		}
		out.Rows[index].State = pointer.PointerStateEnd
		out.Rows[index].UpdatedAt = at
		changed = true
	}
	return out, changed
}

// Decode 解码并规整一份拓扑表载荷。空载荷等于空表。
func Decode(payload json.RawMessage) (Topology, error) {
	if len(payload) == 0 {
		return Topology{}, nil
	}
	var topology Topology
	if err := json.Unmarshal(payload, &topology); err != nil {
		return Topology{}, fmt.Errorf("session topology: decode: %w", err)
	}
	return topology.Normalize()
}

// Read 读回某个作用域下的拓扑表。缺失 = 空表（还没派发过下级），不是错误。
func (s *Store) Read(scope layout.Scope) (Topology, error) {
	head, err := s.layout.ReadHead(scope, ModuleID)
	if err != nil {
		if layout.IsNotExist(err) {
			return Topology{}, nil
		}
		return Topology{}, err
	}
	return Decode(head.Payload)
}

// ReadIn 是 Read 的显式作用域形态：给命名不了 layout.Scope 的 boot 层用
// （拓扑表 reader 是上级会话进程，它知道 projectID 与 sessionID）。
func (s *Store) ReadIn(projectID, sessionID string) (Topology, error) {
	return s.Read(layout.Scope{
		ProjectID: strings.TrimSpace(projectID),
		SessionID: strings.TrimSpace(sessionID),
	})
}

// UpdateIn 是 Update 的显式作用域形态：整份读改写在一把模块锁内完成，
// 两个并发的里程碑写入不会互相覆盖。apply 返回 false 表示没有变化（不发布）。
//
// 它只服务上级会话进程对自己拓扑表的写入（里程碑增改）；关闭级联仍走
// WriteTopo——hub 不是本会话的写者。
func (s *Store) UpdateIn(projectID, sessionID string, apply func(*Topology) (bool, error)) error {
	scope := layout.Scope{
		ProjectID: strings.TrimSpace(projectID),
		SessionID: strings.TrimSpace(sessionID),
	}
	lock := s.layout.Lock(scope, ModuleID)
	lock.Lock()
	defer lock.Unlock()
	current, err := s.Read(scope)
	if err != nil {
		return err
	}
	changed, err := apply(&current)
	if err != nil {
		return err
	}
	if !changed {
		return nil
	}
	normalized, err := current.Normalize()
	if err != nil {
		return err
	}
	_, err = s.layout.Publish(scope, ModuleID, "", normalized, time.Now().UTC())
	return err
}

// Write 整份替换拓扑表（先规整，再经模块锁原子发布）。
func (s *Store) Write(ctx context.Context, scope layout.Scope, topology Topology) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	normalized, err := topology.Normalize()
	if err != nil {
		return err
	}
	return s.layout.Commit(scope, ModuleID, "", normalized, time.Now().UTC())
}

// Provenance 读回某个会话档案里的溯源（parents 与启动信息）。缺失的档案报
// dto.ErrSessionDirectoryNotFound；已有档案但没有溯源 = 空读数。
func (s *Store) Provenance(scope layout.Scope) (dto.SessionProvenance, error) {
	guide, err := s.layout.ReadGuide(scope)
	if err != nil {
		if layout.IsNotExist(err) {
			return dto.SessionProvenance{}, dto.ErrSessionDirectoryNotFound
		}
		return dto.SessionProvenance{}, err
	}
	return provenanceOf(guide), nil
}

// SetProvenance 整份写入溯源（下级进程首次启动时按启动参数写；parents 经
// dto.NormalizeSessionParents 规整）。没有档案时先建档。
func (s *Store) SetProvenance(scope layout.Scope, provenance dto.SessionProvenance) error {
	parents := dto.NormalizeSessionParents(provenance.Parents)
	launch := provenance.Launch
	_, err := s.layout.UpdateGuide(scope, func(guide *layout.Guide) (bool, error) {
		guide.Parents = parents
		guide.Launch = launch
		return true, nil
	})
	return err
}

// AppendPointerIn 在上级自己的拓扑表里追加一行指针（派发成功后由上级进程调用）。
//
// 作用域显式给出（boot 层命名不了 layout.Scope）。同一 child 已有在册行时不重复追加；
// 之前的行已结束时追加一条新行（一次派发一条记录，账本语义与 Dot 指针一致）。
func (s *Store) AppendPointerIn(projectID, parentID, childID, milestoneID string) error {
	scope := layout.Scope{ProjectID: strings.TrimSpace(projectID), SessionID: strings.TrimSpace(parentID)}
	parentID = strings.TrimSpace(parentID)
	childID = strings.TrimSpace(childID)
	if parentID == "" || childID == "" {
		return errors.New("session topology: 追加指针需要 parent 与 child")
	}
	lock := s.layout.Lock(scope, ModuleID)
	lock.Lock()
	defer lock.Unlock()
	current, err := s.Read(scope)
	if err != nil {
		return err
	}
	for _, row := range current.Rows {
		if row.SessionID == childID && row.State == pointer.PointerStateActive {
			return nil // 已经在册：幂等
		}
	}
	// MilestoneID 指向不存在的里程碑时 Normalize 会显式拒绝：派发方要么先在
	// 拓扑表里登记里程碑，要么不带它。
	now := time.Now().UTC()
	current.Rows = append(current.Rows, Row{
		Pointer: pointer.Pointer{
			ID:        pointer.NewPointerID(),
			SessionID: childID,
			Owner:     parentID,
			State:     pointer.PointerStateActive,
			CreatedAt: now,
			UpdatedAt: now,
		},
		MilestoneID: strings.TrimSpace(milestoneID),
	})
	normalized, err := current.Normalize()
	if err != nil {
		return err
	}
	_, err = s.layout.Publish(scope, ModuleID, "", normalized, now)
	return err
}

// SetProvenanceIn 是 SetProvenance 的显式作用域形态：给已经知道自己项目格的写者用
// （会话宿主在 boot 层，命名不了 layout.Scope，但知道 projectID 与 sessionID）。
func (s *Store) SetProvenanceIn(projectID, sessionID string, provenance dto.SessionProvenance) error {
	return s.SetProvenance(layout.Scope{ProjectID: strings.TrimSpace(projectID), SessionID: strings.TrimSpace(sessionID)}, provenance)
}

// UpsertMilestoneIn 在上级自己的拓扑表里增改一条里程碑（里程碑的唯一写入口）。
//
// 匹配先按 ID、再按标题：命中则部分更新（非空标题/状态覆盖，DependsOn 非 nil 覆盖），
// 未命中则追加。空 ID 由标题派生（trim 后的标题即稳定 ID）——这与 session_spawn 的
// 里程碑闸门对「尚未登记」的 idOrTitle 口径一致，不再引入第二套 ID 生成规则。
// 依赖允许指向尚未登记的里程碑：闸门在 Ready，不在写入；状态词表待定稿，非空值原样写入。
func (s *Store) UpsertMilestoneIn(projectID, sessionID string, milestone dto.SessionMilestone) (dto.SessionMilestone, error) {
	sessionID = strings.TrimSpace(sessionID)
	if sessionID == "" {
		return dto.SessionMilestone{}, errors.New("session topology: 里程碑写入缺少会话 ID")
	}
	var saved dto.SessionMilestone
	err := s.UpdateIn(projectID, sessionID, func(current *Topology) (bool, error) {
		next, written, changed, err := upsertMilestone(*current, milestone)
		if err != nil {
			return false, err
		}
		*current = next
		saved = written
		return changed, nil
	})
	if err != nil {
		return dto.SessionMilestone{}, err
	}
	return saved, nil
}

// upsertMilestone 是 Read-改-写闭包里唯一的那段合并判据：返回新拓扑、落盘后的那条
// 里程碑与「是否变化」。只有这一处决定「按 ID 还是标题匹配、哪些字段覆盖」。
func upsertMilestone(topology Topology, milestone dto.SessionMilestone) (Topology, dto.SessionMilestone, bool, error) {
	id := strings.TrimSpace(milestone.ID)
	title := strings.TrimSpace(milestone.Title)
	if id == "" && title == "" {
		return topology, dto.SessionMilestone{}, false, errors.New("session topology: 里程碑需要 ID 或标题")
	}
	milestones := append([]dto.SessionMilestone(nil), topology.Milestones...)
	index := -1
	if id != "" {
		for i := range milestones {
			if milestones[i].ID == id {
				index = i
				break
			}
		}
	}
	if index < 0 && title != "" {
		for i := range milestones {
			if milestones[i].Title == title {
				index = i
				break
			}
		}
	}
	status := strings.TrimSpace(milestone.Status)
	if index < 0 {
		if id == "" {
			id = title
		}
		written := dto.SessionMilestone{
			ID: id, Title: title, DependsOn: normalizeDependsOn(milestone.DependsOn), Status: status,
		}
		topology.Milestones = append(milestones, written)
		return topology, written, true, nil
	}
	written := milestones[index]
	changed := false
	if title != "" && written.Title != title {
		written.Title = title
		changed = true
	}
	if milestone.DependsOn != nil {
		deps := normalizeDependsOn(milestone.DependsOn)
		if !equalStrings(written.DependsOn, deps) {
			written.DependsOn = deps
			changed = true
		}
	}
	if status != "" && written.Status != status {
		written.Status = status
		changed = true
	}
	if !changed {
		return topology, written, false, nil
	}
	milestones[index] = written
	topology.Milestones = milestones
	return topology, written, true, nil
}

// normalizeDependsOn 去空白、去空项并按首次出现顺序去重。nil 保持 nil（=「不提供」），
// 显式空集合归一为空（=「清空依赖」）。
func normalizeDependsOn(deps []string) []string {
	if deps == nil {
		return nil
	}
	out := make([]string, 0, len(deps))
	seen := make(map[string]struct{}, len(deps))
	for _, dep := range deps {
		dep = strings.TrimSpace(dep)
		if dep == "" {
			continue
		}
		if _, dup := seen[dep]; dup {
			continue
		}
		seen[dep] = struct{}{}
		out = append(out, dep)
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func equalStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func provenanceOf(guide layout.Guide) dto.SessionProvenance {
	provenance := dto.SessionProvenance{Parents: dto.NormalizeSessionParents(guide.Parents)}
	if guide.Launch != nil {
		copied := *guide.Launch
		provenance.Launch = &copied
	}
	return provenance
}

func (s *Store) scope(sessionID string) (layout.Scope, error) {
	sessionID = strings.TrimSpace(sessionID)
	if s == nil || s.locate == nil || sessionID == "" {
		return layout.Scope{}, dto.ErrSessionDirectoryNotFound
	}
	projectID, ok := s.locate(sessionID)
	if !ok {
		return layout.Scope{}, dto.ErrSessionDirectoryNotFound
	}
	scope := layout.Scope{ProjectID: projectID, SessionID: sessionID}
	if _, err := os.Stat(s.layout.GuidePath(scope)); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return layout.Scope{}, dto.ErrSessionDirectoryNotFound
		}
		return layout.Scope{}, err
	}
	return scope, nil
}

// ListTopo 实现 apphub.SessionTopology：读上级会话的拓扑表并投影成边。会话目录不存在
// 报 dto.ErrSessionDirectoryNotFound；没有拓扑表 = 空。
func (s *Store) ListTopo(_ context.Context, sessionID string) ([]dto.SessionPointerEdge, error) {
	scope, err := s.scope(sessionID)
	if err != nil {
		return nil, err
	}
	topology, err := s.Read(scope)
	if err != nil {
		return nil, err
	}
	return topology.Edges(scope.SessionID), nil
}

// ListMilestones 实现 apphub.SessionMilestoneReader：返回上级会话拓扑表里登记的里程碑切片。
func (s *Store) ListMilestones(_ context.Context, sessionID string) ([]dto.SessionMilestone, error) {
	scope, err := s.scope(sessionID)
	if err != nil {
		return nil, err
	}
	topology, err := s.Read(scope)
	if err != nil {
		return nil, err
	}
	if len(topology.Milestones) == 0 {
		return []dto.SessionMilestone{}, nil
	}
	out := make([]dto.SessionMilestone, len(topology.Milestones))
	for i, m := range topology.Milestones {
		out[i] = m
		if len(m.DependsOn) > 0 {
			out[i].DependsOn = append([]string(nil), m.DependsOn...)
		}
	}
	return out, nil
}

// ReadProvenance 实现 apphub.SessionTopology。
func (s *Store) ReadProvenance(_ context.Context, sessionID string) (dto.SessionProvenance, error) {
	scope, err := s.scope(sessionID)
	if err != nil {
		return dto.SessionProvenance{}, err
	}
	return s.Provenance(scope)
}

// WriteTopo 实现 apphub.SessionTopology：按整批变更回写拓扑表。读改写在模块锁内完成，
// 两个并发的关闭级联不会互相覆盖对方的置位。
func (s *Store) WriteTopo(ctx context.Context, sessionID string, change dto.SessionTopologyChange) error {
	scope, err := s.scope(sessionID)
	if err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	lock := s.layout.Lock(scope, ModuleID)
	lock.Lock()
	defer lock.Unlock()
	current, err := s.Read(scope)
	if err != nil {
		return err
	}
	at := change.At
	if at.IsZero() {
		at = time.Now().UTC()
	}
	next, changed := current.End(change.EndPointerIDs, at)
	if !changed {
		return nil
	}
	normalized, err := next.Normalize()
	if err != nil {
		return err
	}
	_, err = s.layout.Publish(scope, ModuleID, "", normalized, time.Now().UTC())
	return err
}

// RemoveParent 实现 apphub.SessionTopology：从下级的溯源里去掉一个上级。整份溯源的
// 读改写在 guide 锁内完成（UpdateGuide 自己持锁）。
func (s *Store) RemoveParent(_ context.Context, childID string, parentID string) error {
	scope, err := s.scope(childID)
	if err != nil {
		return err
	}
	_, err = s.layout.UpdateGuide(scope, func(guide *layout.Guide) (bool, error) {
		kept := make([]string, 0, len(guide.Parents))
		for _, parent := range guide.Parents {
			if strings.TrimSpace(parent) != strings.TrimSpace(parentID) {
				kept = append(kept, parent)
			}
		}
		if len(kept) == len(guide.Parents) {
			return false, nil
		}
		guide.Parents = kept
		return true, nil
	})
	return err
}
