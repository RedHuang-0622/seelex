# store/sessiontopology

## 生态位

会话拓扑表的落盘 owner（store 领域包）：上级会话名下的下属会话表（一行一条指针）与
里程碑清单，以及下级会话档案里的溯源（`parents` / `launch`）读写。

设计来源：`docs/2026-12-12-child-session-management/plan.md` §4.4 B2-2；
模型见 `docs/arch/session-lineage.md`（双向无环图：子存溯源、父存拓扑）。

主要调用方：`boot/hubapp` 的装配（`newHubSessionTopology`）把本包结构满足成
`application/hub.SessionTopology` 窄端口，供 `application/hub.SessionGraph`（hub 内存
派生图索引）与关闭级联使用。指针记录、状态词表、规整与判定链一律复用
`store/pointer`，本包不抄第二份。

## 职责与非职责

**做**：

- 读写上级会话的模块头 `metadata/session_topology.json`（`layout.ModuleSessionTopology`）：
  指针行（`Row` = `pointer.Pointer` 加一格 `MilestoneID`）与里程碑清单（`dto.SessionMilestone`）；
- 读写下级档案里的溯源与启动信息（`dto.SessionProvenance`，落 `guide.Parents` / `guide.Launch`）；
- 把拓扑表投影成端口读数（`Edges`）与反查一个调用方对某条指针的管辖权（`Authorize`）；
- 关闭级联的两种写：把给定指针行置 `end`（`WriteTopo` / `Topology.End`）、
  从下级溯源里去掉一个上级（`RemoveParent`）。

**刻意不做**：

- 不建图、不遍历：内存图索引与 `Start` / `Close` 在 `application/hub/session_graph.go`；
- 不判定「谁是谁的上级」的政策：判定链是指针核 `pointer.AuthorizePointerOp`；
- 不 import 根 `store`、Application、Backend，也不 import 其它领域包
  （可 import 机制包 `store/internal/layout`、`store/pointer`）。

## 目录结构

| 文件 | 职责 |
|---|---|
| `topology.go` | `ModuleID`、`Row`、`Topology`（`Normalize` / `Authorize` / `Edges` / `End`）、`Decode`、`Store`（`Read` / `Write` / `Provenance` / `SetProvenance` / `AppendPointerIn` / `UpsertMilestoneIn` / `ListTopo` / `ReadProvenance` / `WriteTopo` / `RemoveParent`）、`New` |
| `topology_test.go` | 拓扑表往返与投影成边、`Normalize` 的结构性拒绝、`WriteTopo` 只结束在册行且幂等、溯源往返与 `RemoveParent`、目录不存在报 `dto.ErrSessionDirectoryNotFound` |
| `milestones_test.go` | `UpsertMilestoneIn`：按标题派生 ID、按 ID/标题匹配的部分更新、依赖去空去重、允许悬空依赖、ID 与标题皆空时显式拒绝 |

## 核心实现

- `New(layout *layout.Layout, locate Locator)`：`locate` 把会话 ID 解析成项目 ID（
  组合根注入 store 的权威定序），本包只拿 `(projectID, ok)` 原语，不认识绑定实现；
  目录是否存在由本包自己核（`os.Stat`，不存在报 `dto.ErrSessionDirectoryNotFound`）。
- `Topology.Normalize`：逐行走 `pointer.NormalizePointer`，要求指针 ID 唯一、
  `MilestoneID` 指向清单里存在的里程碑（或为空）、里程碑 ID 非空且不重复。
- `Topology.Edges(parentID)`：一行一条边，`Active` 由指针核状态词表判定一次，
  调用方只拿布尔值，不比对状态字符串。
- `Topology.Authorize(caller, childID, op)`：在表里找到那条指针行（在册的优先），
  再调 `pointer.AuthorizePointerOp`——判定本身不在本包。
- `Store.Read` / `Write`：缺失 = 空表（还没派发过下级），不是错误；写先规整再经
  模块锁原子发布（`layout.Commit`）。
- `Store.Provenance` / `SetProvenance`：溯源缺失的档案报
  `dto.ErrSessionDirectoryNotFound`；写侧经 `layout.UpdateGuide` 的单一写缝
  （档案锁内读改写），`parents` 经 `dto.NormalizeSessionParents` 规整。
- `Store.WriteTopo(change EndPointerIDs)`：读改写在模块锁内完成，两个并发的关闭级联
  不会互相覆盖对方的置位；无变化则不写。
- `Store.AppendPointerIn(projectID, parentID, childID, milestoneID)`：派发成功后追加一行
  指针；同一 child 在册时幂等；`MilestoneID` 指向不存在的里程碑由 `Normalize` 显式拒绝。
- `Store.UpsertMilestoneIn(projectID, sessionID, milestone)`：里程碑的**唯一写入口**。
  匹配先按 ID、再按标题；命中做部分更新（非空标题/状态覆盖，`DependsOn` 非 nil 覆盖），
  未命中则追加。空 ID 由标题派生稳定 ID（与 `session_spawn` 对未登记 `idOrTitle` 的
  口径一致）；依赖去空去重并**允许指向尚未登记的里程碑**（闸门在 `Ready`）；
  `status` 接受任意非空字符串，**状态词表待定稿**，本包不自造第二份词表。
  整段读改写经 `UpdateIn` 的模块锁完成，并把结果再过一次 `Normalize`。
- `Store.RemoveParent(childID, parentID)`：在 `UpdateGuide` 里从 `guide.Parents` 去掉
  一个上级，幂等。

## 数据流与生命周期

- **派发（未来里程碑接线）**：上级进程在自己的拓扑表里追加一行指针 →
  `Store.Write(scope, topology)`；下级进程首次启动时 `Store.SetProvenance(scope, …)`
  把 `parents` 与 `launch` 写进自己的档案。
- **里程碑增改**：`goal_milestone` 经端口 `Milestones.Upsert` → `UpsertMilestoneIn`，
  写进本会话自己的拓扑表；`session_spawn{milestone}` 的闸门随后用同一条读链路
  （`Ready`）看到刚写入的依赖与状态。
- **冷启动重建**：`store` 扫描（`SessionScanner`）读出每个会话档案的 `parents` / `launch`
  与拓扑表载荷 → `application/hub.Reindex` 取并集 → `SessionGraph.Rebuild` 建图并逐边核对。
- **关闭级联**：上级宿主停止后，hub 经端口 `WriteTopo` 把指针行置 `end`、
  `RemoveParent` 从下级溯源里去掉该上级；溯源因此为空的下级被递归关闭。

## 依赖方向

依赖 `contract/dto`（跨层形状）、`store/internal/layout`（模块头与档案机制）、
`store/pointer`（指针核）。禁止 import 根 `store`、Application、Backend 及其它领域包。

## 并发、存储与错误语义

- 所有读写都经 `layout` 的模块锁 / 档案锁；`WriteTopo` 的读改写整段持模块锁。
- 缺失数据与故障严格区分：目录不存在 = `dto.ErrSessionDirectoryNotFound`；
  缺失的拓扑表 = 空表；损坏载荷由 `Decode` 报错（调用方决定降级）。
- 跨层值（边、溯源、变更、里程碑）定义在 `contract/dto`，本包只搬运不复制。

## 扩展方式

- 新增拓扑表字段：改 `Row` / `Topology` 并同步 `Normalize` 的不变式与测试；
  指针本身的词表不要在这里加，回 `store/pointer`。
- 新的写动作：只新增窄端口方法并在组合根装配，不要把写序塞进本包（跨领域写归应用层）。
- 里程碑状态词表定稿时，只改这一处判据（`Ready` 的完成判定在消费方），不要在存储包
  与工具包各写一份词表。

## Review 指南

- 指针词表 / 判定链有没有被复制进本包？（应为零，`Authorize` 只调指针核）
- 里程碑 ID 是否只在本包与会话域出现，没进 `store/pointer`？
- 里程碑是否只有 `UpsertMilestoneIn` 一个落盘入口？依赖是否仍允许悬空（闸门在 `Ready`）？
- 缺失与故障是否仍被区分？有没有把「目录不存在」当成功静默？
- `WriteTopo` 的读改写是否仍整段持锁？

## 测试与验证

```text
go test ./store/sessiontopology/ ./store/pointer/ -count=1
go test ./boot/sessiondapp/ -run 'ChildMilestones' -count=1   # Upsert 写 → Ready 读
go test ./application/hub/ -run 'Graph|Start|Close|Cycle' -count=1 -v
go test ./e2e/ -run 'PointerJudgment|StoreBoundary|EveryGoPackageDirectoryHasReadme' -count=1
```

## 文件与函数索引

> 由源码 doc 注释自动提取（首行摘要）；描述源码行为，与实现保持同步。
> 刷新方式：`python scripts/gen_core_readme_index.py`。

### milestones_test.go

- `func TestUpsertMilestoneInCreatesMatchesAndDedupes(t *testing.T)`
- `func TestUpsertMilestoneInRequiresIDOrTitle(t *testing.T)`
- `func TestListMilestonesReturnsDefensiveCopy(t *testing.T)`

### topology.go

- `func New(layout *layout.Layout, locate Locator) *Store` — New 构造拓扑表持久化面。locate 为 nil 时所有按会话 ID 寻址的读法都报「目录不存在」。
- `func (t Topology) Normalize() (Topology, error)` — Normalize 规整整份拓扑表：逐行走指针核的 NormalizePointer，再要求指针 ID 唯一、
- `func (t Topology) Authorize(caller string, childID string, op string) error` — Authorize 是会话指针侧进入唯一判定链的入口：按 childID 找到这条上级名下的指针行
- `func (t Topology) Edges(parentID string) []dto.SessionPointerEdge` — Edges 把拓扑表投影成端口读数：一行一条边（上级 → 下级）。在册与否由指针核的
- `func (t Topology) End(pointerIDs []string, at time.Time) (Topology, bool)` — End 把给定的指针行置 end（在册的行才变更；不存在的 ID 忽略，重复置位幂等）。
- `func Decode(payload json.RawMessage) (Topology, error)` — Decode 解码并规整一份拓扑表载荷。空载荷等于空表。
- `func (s *Store) Read(scope layout.Scope) (Topology, error)` — Read 读回某个作用域下的拓扑表。缺失 = 空表（还没派发过下级），不是错误。
- `func (s *Store) ReadIn(projectID, sessionID string) (Topology, error)` — ReadIn 是 Read 的显式作用域形态：给命名不了 layout.Scope 的 boot 层用
- `func (s *Store) UpdateIn(projectID, sessionID string, apply func(*Topology) (bool, error)) error` — UpdateIn 是 Update 的显式作用域形态：整份读改写在一把模块锁内完成，
- `func (s *Store) Write(ctx context.Context, scope layout.Scope, topology Topology) error` — Write 整份替换拓扑表（先规整，再经模块锁原子发布）。
- `func (s *Store) Provenance(scope layout.Scope) (dto.SessionProvenance, error)` — Provenance 读回某个会话档案里的溯源（parents 与启动信息）。缺失的档案报
- `func (s *Store) SetProvenance(scope layout.Scope, provenance dto.SessionProvenance) error` — SetProvenance 整份写入溯源（下级进程首次启动时按启动参数写；parents 经
- `func (s *Store) AppendPointerIn(projectID, parentID, childID, milestoneID string) error` — AppendPointerIn 在上级自己的拓扑表里追加一行指针（派发成功后由上级进程调用）。
- `func (s *Store) SetProvenanceIn(projectID, sessionID string, provenance dto.SessionProvenance) error` — SetProvenanceIn 是 SetProvenance 的显式作用域形态：给已经知道自己项目格的写者用
- `func (s *Store) UpsertMilestoneIn(projectID, sessionID string, milestone dto.SessionMilestone) (dto.SessionMilestone, error)` — UpsertMilestoneIn 在上级自己的拓扑表里增改一条里程碑（里程碑的唯一写入口）。
- `func upsertMilestone(topology Topology, milestone dto.SessionMilestone) (Topology, dto.SessionMilestone, bool, error)` — upsertMilestone 是 Read-改-写闭包里唯一的那段合并判据：返回新拓扑、落盘后的那条
- `func normalizeDependsOn(deps []string) []string` — normalizeDependsOn 去空白、去空项并按首次出现顺序去重。nil 保持 nil（=「不提供」），
- `func equalStrings(a, b []string) bool`
- `func provenanceOf(guide layout.Guide) dto.SessionProvenance`
- `func (s *Store) scope(sessionID string) (layout.Scope, error)`
- `func (s *Store) ListTopo(_ context.Context, sessionID string) ([]dto.SessionPointerEdge, error)` — ListTopo 实现 apphub.SessionTopology：读上级会话的拓扑表并投影成边。会话目录不存在
- `func (s *Store) ListMilestones(_ context.Context, sessionID string) ([]dto.SessionMilestone, error)` — ListMilestones 实现 apphub.SessionMilestoneReader：返回上级会话拓扑表里登记的里程碑切片。
- `func (s *Store) ReadProvenance(_ context.Context, sessionID string) (dto.SessionProvenance, error)` — ReadProvenance 实现 apphub.SessionTopology。
- `func (s *Store) WriteTopo(ctx context.Context, sessionID string, change dto.SessionTopologyChange) error` — WriteTopo 实现 apphub.SessionTopology：按整批变更回写拓扑表。读改写在模块锁内完成，
- `func (s *Store) RemoveParent(_ context.Context, childID string, parentID string) error` — RemoveParent 实现 apphub.SessionTopology：从下级的溯源里去掉一个上级。整份溯源的

### topology_test.go

- `func newTestStore(t *testing.T) (*Store, *layout.Layout, map[string]bool)`
- `func ensure(t *testing.T, shared *layout.Layout, exists map[string]bool, sessionID string) layout.Scope`
- `func activeRow(id, child, milestone string) Row`
- `func TestTopologyRoundTripAndEdges(t *testing.T)`
- `func TestTopologyNormalizeRejectsStructuralDamage(t *testing.T)`
- `func TestWriteTopoEndsOnlyActiveRowsIdempotently(t *testing.T)`
- `func TestProvenanceRoundTripAndRemoveParent(t *testing.T)`
- `func TestAppendPointerInIsIdempotent(t *testing.T)` — TestAppendPointerInIsIdempotent —— B5 步骤 4：上级派发成功后追加指针行；
