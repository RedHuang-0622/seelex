package hubapp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	hubsrv "github.com/RedHuang-0622/seelex/application/hub/server"
	"github.com/RedHuang-0622/seelex/contract/dto"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
	"github.com/RedHuang-0622/seelex/internal/startup"
	"github.com/RedHuang-0622/seelex/internal/winhide"
	storedot "github.com/RedHuang-0622/seelex/store/dot"
	"github.com/RedHuang-0622/seelex/store/pointer"
)

// hub_memory.go —— 记忆系统 v2（方案 E+）的 Hub 侧路由、Dot 管辖权鉴权与
// seelex-memoryd 惰性拉起监督器（docs/arch/memory-system-v2.md §1.3.3 / §2.2 / §2.3）。
//
// 核心约束：
//  1. 零反向耦合：不直接 import boot/memorydapp，通过窄端口 MemoryBackend 与独立进程通信；
//  2. Hub-Signed Jurisdiction（红线 1/2/3）：
//     - 严禁 dot_chat / managed_worker 回流至 project / global 域（红线 1）；
//     - Scope=="dot" && SourceKind=="managed_worker" 必须经 store/dot 逐条校验
//       Owner / Grant 管辖权，越权在到达 memoryd 前直接以 not_in_jurisdiction 拒绝（红线 2）；
//     - AuthorizedDotsForWorker 返回某 Worker 全部合法目标 Dot（Owner + 被分享 Guest），
//       供 L1 扇出各记各账（红线 3）；
//  3. 故障物理隔离：memoryd 传输失败、超时或崩溃时记录错误并干净返回，绝不 panic，
//     绝不影响任何 sessiond 路由。

const (
	defaultMemorydDialTimeout = 3 * time.Second
	defaultMemorydCallTimeout = 15 * time.Second
	memorydBinaryName         = "seelex-memoryd"
	envMemorydBinary          = "SEELEX_MEMORYD_BIN"
)

// ErrMemorydUnavailable 表示独立记忆进程不可达、已崩溃或返回传输错误。
var ErrMemorydUnavailable = errors.New("hub: seelex-memoryd unavailable")

// MemoryBackend 是 Hub 到 seelex-memoryd 的窄端口。
// 生产由 MemorydRPCClient 实现；单测可注入进程内桩或故障注入实现。
type MemoryBackend interface {
	Enqueue(ctx context.Context, req contracthub.MemoryEnqueueRequest) (contracthub.MemoryEnqueueResponse, error)
	Status(ctx context.Context, req contracthub.MemoryStatusRequest) (contracthub.MemoryStatusResponse, error)
	Rollback(ctx context.Context, req contracthub.MemoryRollbackRequest) (contracthub.MemoryRollbackResponse, error)
	Pause(ctx context.Context, req contracthub.MemoryPauseRequest) (contracthub.MemoryPauseResponse, error)
	Resume(ctx context.Context, req contracthub.MemoryPauseRequest) (contracthub.MemoryPauseResponse, error)
}

// ComposerActivityHandler 是输入框交互心跳的可选下游回调（用于转发给对应 sessiond）。
type ComposerActivityHandler func(ctx context.Context, req contracthub.ComposerActivityRequest) (contracthub.ComposerActivityResponse, error)

// HubMemoryRouterOptions 配置 Hub 侧记忆路由、管辖权校验与进程监督。
type HubMemoryRouterOptions struct {
	DataRoot         string
	Backend          MemoryBackend
	Supervisor       *MemorydSupervisor
	ComposerActivity ComposerActivityHandler
	IdleCooldown     time.Duration
	Now              func() time.Time
	Out              io.Writer
}

// HubMemoryRouter 负责 Hub 侧 memory.* 与 session.composer_activity 的统一路由、
// Dot 管辖权鉴权（红线 1/2/3）与故障隔离。
type HubMemoryRouter struct {
	dataRoot         string
	backend          MemoryBackend
	supervisor       *MemorydSupervisor
	composerActivity ComposerActivityHandler
	idleCooldown     time.Duration
	now              func() time.Time
	out              io.Writer

	pointers *storedot.PointerStore
	dots     *storedot.Store

	mu           sync.RWMutex
	lastErr      string
	lastErrAt    time.Time
	lastActivity map[string]time.Time
}

var _ hubsrv.MemoryDispatcher = (*HubMemoryRouter)(nil)

// NewHubMemoryRouter 构造 Hub 侧记忆路由器。
func NewHubMemoryRouter(opts HubMemoryRouterOptions) *HubMemoryRouter {
	nowFn := opts.Now
	if nowFn == nil {
		nowFn = time.Now
	}
	cooldown := opts.IdleCooldown
	if cooldown <= 0 {
		cooldown = dto.DefaultMemoryConsolidationConfig().IdleCooldown
	}
	backend := opts.Backend
	if backend == nil && opts.Supervisor != nil {
		backend = NewMemorydRPCClient(opts.Supervisor, opts.Out)
	}
	return &HubMemoryRouter{
		dataRoot:         strings.TrimSpace(opts.DataRoot),
		backend:          backend,
		supervisor:       opts.Supervisor,
		composerActivity: opts.ComposerActivity,
		idleCooldown:     cooldown,
		now:              nowFn,
		out:              opts.Out,
		pointers:         storedot.NewPointerStore(),
		dots:             storedot.New(),
		lastActivity:     make(map[string]time.Time),
	}
}

func newHubMemoryRouterFromOptions(opts HubOptions) *HubMemoryRouter {
	dataRoot := ""
	if strings.TrimSpace(opts.StorePath) != "" {
		dataRoot = filepath.Dir(opts.StorePath)
	}
	var supervisor *MemorydSupervisor
	if opts.MemoryBackend == nil {
		// 即使未传 --store-path，也默认挂接 seelex-memoryd 惰性监督器与 RPC 客户端，
		// 避免 memory.status 等控制面方法误报 CAPABILITY_MISSING。
		supervisor = NewMemorydSupervisor(MemorydSupervisorOptions{
			Binary:   opts.MemorydBinary,
			DataRoot: dataRoot,
			Addr:     opts.MemorydAddr,
			Out:      opts.Out,
		})
	}
	return NewHubMemoryRouter(HubMemoryRouterOptions{
		DataRoot:   dataRoot,
		Backend:    opts.MemoryBackend,
		Supervisor: supervisor,
		Now:        opts.Now,
		Out:        opts.Out,
	})
}

// Close 停止受监管的 seelex-memoryd 子进程（幂等）。
func (r *HubMemoryRouter) Close() error {
	if r == nil || r.supervisor == nil {
		return nil
	}
	return r.supervisor.Close()
}

// LastError 返回最近一次 memoryd 故障隔离记录（用于可观测性与诊断）。
func (r *HubMemoryRouter) LastError() (string, time.Time) {
	if r == nil {
		return "", time.Time{}
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.lastErr, r.lastErrAt
}

// LastComposerActivity 返回指定会话最近一次收到输入框心跳的时间戳。
func (r *HubMemoryRouter) LastComposerActivity(sessionID string) (time.Time, bool) {
	if r == nil {
		return time.Time{}, false
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	ts, ok := r.lastActivity[strings.TrimSpace(sessionID)]
	return ts, ok
}

// IsMemoryMethod 报告方法名是否属于记忆系统 v2 路由面。
func IsMemoryMethod(method string) bool {
	switch method {
	case contracthub.MethodMemoryEnqueue,
		contracthub.MethodMemoryStatus,
		contracthub.MethodMemoryRollback,
		contracthub.MethodMemoryPause,
		contracthub.MethodMemoryResume,
		contracthub.MethodSessionComposerActivity:
		return true
	default:
		return false
	}
}

// Dispatch 分发 memory.* 与 session.composer_activity RPC 请求。
// 所有后端传输错误、超时与 panic 均在此边界隔离，绝不泄漏到主服务循环。
func (r *HubMemoryRouter) Dispatch(ctx context.Context, method string, rawParams json.RawMessage) (any, *contracthub.ProtocolError) {
	if r == nil {
		return nil, contracthub.NewProtocolError(contracthub.ErrCodeCapabilityMissing, "memory router is not wired")
	}
	params := rawParams
	if len(strings.TrimSpace(string(params))) == 0 {
		params = json.RawMessage(`{}`)
	}
	switch method {
	case contracthub.MethodMemoryEnqueue:
		var req contracthub.MemoryEnqueueRequest
		if err := json.Unmarshal(params, &req); err != nil {
			return nil, badMemoryParamsError(method, err)
		}
		resp, err := r.Enqueue(ctx, req)
		if err != nil {
			return nil, r.mapError(method, err)
		}
		return resp, nil

	case contracthub.MethodMemoryStatus:
		var req contracthub.MemoryStatusRequest
		if err := json.Unmarshal(params, &req); err != nil {
			return nil, badMemoryParamsError(method, err)
		}
		resp, err := r.Status(ctx, req)
		if err != nil {
			return nil, r.mapError(method, err)
		}
		return resp, nil

	case contracthub.MethodMemoryRollback:
		var req contracthub.MemoryRollbackRequest
		if err := json.Unmarshal(params, &req); err != nil {
			return nil, badMemoryParamsError(method, err)
		}
		resp, err := r.Rollback(ctx, req)
		if err != nil {
			return nil, r.mapError(method, err)
		}
		return resp, nil

	case contracthub.MethodMemoryPause:
		var req contracthub.MemoryPauseRequest
		if err := json.Unmarshal(params, &req); err != nil {
			return nil, badMemoryParamsError(method, err)
		}
		resp, err := r.Pause(ctx, req)
		if err != nil {
			return nil, r.mapError(method, err)
		}
		return resp, nil

	case contracthub.MethodMemoryResume:
		var req contracthub.MemoryPauseRequest
		if err := json.Unmarshal(params, &req); err != nil {
			return nil, badMemoryParamsError(method, err)
		}
		resp, err := r.Resume(ctx, req)
		if err != nil {
			return nil, r.mapError(method, err)
		}
		return resp, nil

	case contracthub.MethodSessionComposerActivity:
		var req contracthub.ComposerActivityRequest
		if err := json.Unmarshal(params, &req); err != nil {
			return nil, badMemoryParamsError(method, err)
		}
		resp, err := r.ComposerActivity(ctx, req)
		if err != nil {
			return nil, r.mapError(method, err)
		}
		return resp, nil

	default:
		return nil, contracthub.NewUnknownMethodError(method)
	}
}

// Enqueue 校验请求、执行 Hub-Signed Dot 管辖权门禁（红线 1/2/3），再隔离转发至 memoryd。
func (r *HubMemoryRouter) Enqueue(ctx context.Context, req contracthub.MemoryEnqueueRequest) (contracthub.MemoryEnqueueResponse, error) {
	if err := req.Validate(); err != nil {
		return contracthub.MemoryEnqueueResponse{}, err
	}
	if err := r.enforceJurisdiction(req); err != nil {
		return contracthub.MemoryEnqueueResponse{}, err
	}
	if r.backend == nil {
		return contracthub.MemoryEnqueueResponse{}, contracthub.NewProtocolError(
			contracthub.ErrCodeCapabilityMissing,
			"memory backend is not configured",
		)
	}
	return callMemoryBackendIsolated(r, contracthub.MethodMemoryEnqueue, func() (contracthub.MemoryEnqueueResponse, error) {
		return r.backend.Enqueue(ctx, req)
	})
}

// Status 查询 seelex-memoryd 队列、并发槽、暂停域与 L2 去重状态。
func (r *HubMemoryRouter) Status(ctx context.Context, req contracthub.MemoryStatusRequest) (contracthub.MemoryStatusResponse, error) {
	if r.backend == nil {
		return contracthub.MemoryStatusResponse{}, contracthub.NewProtocolError(
			contracthub.ErrCodeCapabilityMissing,
			"memory backend is not configured",
		)
	}
	return callMemoryBackendIsolated(r, contracthub.MethodMemoryStatus, func() (contracthub.MemoryStatusResponse, error) {
		return r.backend.Status(ctx, req)
	})
}

// Rollback 按 consolidation_id 整批回滚指定作用域的记忆账本。
func (r *HubMemoryRouter) Rollback(ctx context.Context, req contracthub.MemoryRollbackRequest) (contracthub.MemoryRollbackResponse, error) {
	if err := req.Validate(); err != nil {
		return contracthub.MemoryRollbackResponse{}, err
	}
	if r.backend == nil {
		return contracthub.MemoryRollbackResponse{}, contracthub.NewProtocolError(
			contracthub.ErrCodeCapabilityMissing,
			"memory backend is not configured",
		)
	}
	return callMemoryBackendIsolated(r, contracthub.MethodMemoryRollback, func() (contracthub.MemoryRollbackResponse, error) {
		return r.backend.Rollback(ctx, req)
	})
}

// Pause 暂停指定作用域的异步记忆收敛队列。
func (r *HubMemoryRouter) Pause(ctx context.Context, req contracthub.MemoryPauseRequest) (contracthub.MemoryPauseResponse, error) {
	if err := req.Validate(); err != nil {
		return contracthub.MemoryPauseResponse{}, err
	}
	if r.backend == nil {
		return contracthub.MemoryPauseResponse{}, contracthub.NewProtocolError(
			contracthub.ErrCodeCapabilityMissing,
			"memory backend is not configured",
		)
	}
	return callMemoryBackendIsolated(r, contracthub.MethodMemoryPause, func() (contracthub.MemoryPauseResponse, error) {
		return r.backend.Pause(ctx, req)
	})
}

// Resume 恢复指定作用域的异步记忆收敛队列。
func (r *HubMemoryRouter) Resume(ctx context.Context, req contracthub.MemoryPauseRequest) (contracthub.MemoryPauseResponse, error) {
	if err := req.Validate(); err != nil {
		return contracthub.MemoryPauseResponse{}, err
	}
	if r.backend == nil {
		return contracthub.MemoryPauseResponse{}, contracthub.NewProtocolError(
			contracthub.ErrCodeCapabilityMissing,
			"memory backend is not configured",
		)
	}
	return callMemoryBackendIsolated(r, contracthub.MethodMemoryResume, func() (contracthub.MemoryPauseResponse, error) {
		return r.backend.Resume(ctx, req)
	})
}

// ComposerActivity 受理前端 15 秒节流上报的输入框交互心跳并记录最新活跃时间。
func (r *HubMemoryRouter) ComposerActivity(ctx context.Context, req contracthub.ComposerActivityRequest) (contracthub.ComposerActivityResponse, error) {
	if err := req.Validate(); err != nil {
		return contracthub.ComposerActivityResponse{}, err
	}
	ts := req.Timestamp
	if ts.IsZero() {
		ts = r.now().UTC()
	}
	sid := strings.TrimSpace(req.SessionID)
	r.mu.Lock()
	r.lastActivity[sid] = ts
	r.mu.Unlock()

	if r.composerActivity != nil {
		return callMemoryBackendIsolated(r, contracthub.MethodSessionComposerActivity, func() (contracthub.ComposerActivityResponse, error) {
			return r.composerActivity(ctx, req)
		})
	}
	nextAt := ts.Add(r.idleCooldown)
	return contracthub.ComposerActivityResponse{
		Accepted:            true,
		NextConsolidationAt: &nextAt,
	}, nil
}

// AuthorizedDotsForWorker 查询 store/dot 的指针所有权、分享授权与派工/主观所有权账本，
// 返回有权接收该 Worker L1 增量的全部 Dot ID（升序去重，红线 2 & 3）。
func (r *HubMemoryRouter) AuthorizedDotsForWorker(workerSessionID string) []string {
	if r == nil {
		return nil
	}
	return AuthorizedDotsForWorker(r.dataRoot, workerSessionID)
}

// AuthorizedDotsForWorker 是数据根级辅助函数：查 store/dot 权威账本返回所有对
// workerSessionID 拥有 Owner 或合法 Grant 的 Dot ID（升序去重）。
func AuthorizedDotsForWorker(dataRoot, workerSessionID string) []string {
	dataRoot = strings.TrimSpace(dataRoot)
	workerSessionID = strings.TrimSpace(workerSessionID)
	if dataRoot == "" || workerSessionID == "" {
		return nil
	}
	pointers := storedot.NewPointerStore()
	dots := storedot.New()
	return authorizedDotsForWorkerWithStores(pointers, dots, dataRoot, workerSessionID)
}

func authorizedDotsForWorkerWithStores(pointers *storedot.PointerStore, dots *storedot.Store, dataRoot, workerSessionID string) []string {
	if dataRoot == "" || workerSessionID == "" {
		return nil
	}
	authorized := make(map[string]struct{})

	// 1. 权威指针账本（owner + 被分享的 guest grants）。
	if ptr, ok, err := pointers.FindBySession(dataRoot, workerSessionID); err == nil && ok {
		if ptr.State == pointer.PointerStateOrphan || ptr.State == pointer.PointerStateSessionGone {
			return nil
		}
		if owner := strings.TrimSpace(ptr.Owner); owner != "" {
			authorized[owner] = struct{}{}
		}
		for guest, ops := range ptr.Grants {
			if len(ops) > 0 && strings.TrimSpace(guest) != "" {
				authorized[strings.TrimSpace(guest)] = struct{}{}
			}
		}
		return sortedSetKeys(authorized)
	}

	// 2. 派工 KV 账本反向索引（未取消的派发单 owner）。
	if lookup, ok, err := dots.FindDispatchByWorker(dataRoot, workerSessionID); err == nil && ok {
		if !lookup.Dispatch.Cancelled && strings.TrimSpace(lookup.Dispatch.OwnerDotID) != "" {
			authorized[strings.TrimSpace(lookup.Dispatch.OwnerDotID)] = struct{}{}
		}
	}

	// 3. 主观所有权账本（RoleOwner 或显式 GrantRead）。
	if registry, err := dots.Read(dataRoot); err == nil {
		for _, item := range registry.Dots {
			if strings.TrimSpace(item.ID) == "" {
				continue
			}
			rows, listErr := dots.ListOwnership(dataRoot, item.ID)
			if listErr != nil {
				continue
			}
			for _, rec := range rows {
				if rec.Removed || rec.SessionID != workerSessionID {
					continue
				}
				if rec.Role == storedot.RoleOwner || hasOwnershipGrant(rec.Grants, storedot.GrantRead) {
					authorized[item.ID] = struct{}{}
				}
			}
		}
	}

	return sortedSetKeys(authorized)
}

// enforceJurisdiction 强制执行记忆系统 v2 的 Dot 治理红线（红线 1/2/3）：
//   - 红线 1（单向汇聚）：dot_chat 与 managed_worker 绝不允许投递至 project / global 域；
//   - 红线 2（Hub-Signed Jurisdiction）：scope=="dot" && source_kind=="managed_worker"
//     必须逐条通过 store/dot 管辖权校验，越权在到达 memoryd 前以 not_in_jurisdiction 拒绝。
func (r *HubMemoryRouter) enforceJurisdiction(req contracthub.MemoryEnqueueRequest) error {
	scope := strings.TrimSpace(req.Scope)
	dotID := strings.TrimSpace(req.DotID)

	// 红线 1：Dot 来源严禁回流至 project / global。
	if scope != "dot" && (req.SourceKind == dto.MemorySourceDotChat || req.SourceKind == dto.MemorySourceManagedWorker) {
		return &pointer.JurisdictionError{
			Code:    pointer.RefusalNotInJurisdiction,
			Message: fmt.Sprintf("source_kind %q 禁止写入非 dot 作用域 %q（单向汇聚红线）", req.SourceKind, scope),
		}
	}

	if scope != "dot" {
		return nil
	}

	if dotID == "" {
		return &pointer.JurisdictionError{
			Code:    pointer.RefusalNotInJurisdiction,
			Message: "dot 作用域的 memory.enqueue 缺少 dot_id",
		}
	}

	if req.SourceKind != dto.MemorySourceManagedWorker {
		return nil
	}

	// 红线 2：managed_worker 必须携带可验证的 worker_deliveries 或 session_id，
	// 且每一项都必须处于目标 dot_id 的 store/dot 管辖范围内。
	if len(req.WorkerDeliveries) > 0 {
		for _, delivery := range req.WorkerDeliveries {
			if err := r.authorizeDotForWorker(dotID, delivery.SessionID, delivery.ProjectID); err != nil {
				return err
			}
		}
		return nil
	}
	if strings.TrimSpace(req.SessionID) != "" {
		return r.authorizeDotForWorker(dotID, req.SessionID, req.ProjectID)
	}
	return &pointer.JurisdictionError{
		Code:    pointer.RefusalNotInJurisdiction,
		Message: fmt.Sprintf("dot %q 的 managed_worker 请求缺少可校验的 worker session_id 或 worker_deliveries", dotID),
	}
}

func (r *HubMemoryRouter) authorizeDotForWorker(dotID, workerSessionID, projectID string) error {
	dotID = strings.TrimSpace(dotID)
	workerSessionID = strings.TrimSpace(workerSessionID)
	projectID = strings.TrimSpace(projectID)
	if dotID == "" || workerSessionID == "" {
		return &pointer.JurisdictionError{
			Code:    pointer.RefusalNotInJurisdiction,
			Message: "缺少 dot_id 或 worker session_id，拒绝越权投递",
		}
	}
	if r.dataRoot == "" {
		return &pointer.JurisdictionError{
			Code:    pointer.RefusalNotInJurisdiction,
			Message: fmt.Sprintf("hub 未配置数据根，无法校验 dot %q 对 worker %q 的管辖权", dotID, workerSessionID),
		}
	}

	// 1. 优先查 store/dot 权威指针账本。
	if ptr, ok, err := r.pointers.FindBySession(r.dataRoot, workerSessionID); err != nil {
		return &pointer.JurisdictionError{
			Code:    pointer.RefusalNotInJurisdiction,
			Message: fmt.Sprintf("读取 worker %q 指针账本失败: %v", workerSessionID, err),
		}
	} else if ok {
		if ptr.State == pointer.PointerStateOrphan || ptr.State == pointer.PointerStateSessionGone {
			return &pointer.JurisdictionError{
				Code:    pointer.RefusalNotInJurisdiction,
				Message: fmt.Sprintf("worker %q 指针状态为 %s，不在 dot %q 管辖内", workerSessionID, ptr.State, dotID),
			}
		}
		if projectID != "" && strings.TrimSpace(ptr.WorkspaceID) != "" && strings.TrimSpace(ptr.WorkspaceID) != projectID {
			return &pointer.JurisdictionError{
				Code:    pointer.RefusalNotInJurisdiction,
				Message: fmt.Sprintf("worker %q 归属工作区 %q，与请求项目 %q 不一致", workerSessionID, ptr.WorkspaceID, projectID),
			}
		}
		if ptr.Owner == dotID || len(ptr.Grants[dotID]) > 0 {
			return nil
		}
		// 复用 pointer.AuthorizePointerOp 生成权威拒绝语义。
		if authErr := pointer.AuthorizePointerOp(dotID, &ptr, pointer.PointerOpContinue); authErr != nil {
			return authErr
		}
		return &pointer.JurisdictionError{
			Code:    pointer.RefusalNotInJurisdiction,
			Message: fmt.Sprintf("dot %q 对 worker %q 无管辖权", dotID, workerSessionID),
		}
	}

	// 2. 兜底查派工 KV 账本。
	if lookup, ok, err := r.dots.FindDispatchByWorker(r.dataRoot, workerSessionID); err == nil && ok {
		if !lookup.Dispatch.Cancelled && lookup.Dispatch.OwnerDotID == dotID {
			if projectID != "" && strings.TrimSpace(lookup.Worker.TargetWorkspaceID) != "" &&
				strings.TrimSpace(lookup.Worker.TargetWorkspaceID) != projectID {
				return &pointer.JurisdictionError{
					Code:    pointer.RefusalNotInJurisdiction,
					Message: fmt.Sprintf("worker %q 派工工作区 %q 与请求项目 %q 不一致", workerSessionID, lookup.Worker.TargetWorkspaceID, projectID),
				}
			}
			return nil
		}
	}

	// 3. 兜底查主观所有权账本（Owner 或 GrantRead）。
	if rows, err := r.dots.ListOwnership(r.dataRoot, dotID); err == nil {
		for _, rec := range rows {
			if rec.Removed || rec.SessionID != workerSessionID {
				continue
			}
			if rec.Role == storedot.RoleOwner || hasOwnershipGrant(rec.Grants, storedot.GrantRead) {
				return nil
			}
		}
	}

	return &pointer.JurisdictionError{
		Code:    pointer.RefusalNotInJurisdiction,
		Message: fmt.Sprintf("dot %q 不在 worker %q 的 store/dot 管辖权账本中", dotID, workerSessionID),
	}
}

func callMemoryBackendIsolated[T any](r *HubMemoryRouter, method string, fn func() (T, error)) (resp T, err error) {
	defer func() {
		if recovered := recover(); recovered != nil {
			err = fmt.Errorf("%w: %s panic: %v", ErrMemorydUnavailable, method, recovered)
			r.recordFailure(method, err)
		}
	}()
	resp, err = fn()
	if err != nil {
		r.recordFailure(method, err)
		return resp, err
	}
	return resp, nil
}

func (r *HubMemoryRouter) recordFailure(method string, err error) {
	if r == nil || err == nil {
		return
	}
	// 业务级管辖权拒绝不属于 memoryd 进程崩溃，不覆盖故障记录。
	if pointer.JurisdictionCodeOf(err) != "" {
		return
	}
	now := r.now().UTC()
	msg := fmt.Sprintf("%s: %v", method, err)
	r.mu.Lock()
	r.lastErr = msg
	r.lastErrAt = now
	r.mu.Unlock()
	if r.out != nil {
		fmt.Fprintf(r.out, "hub: memoryd isolation error (%s): %v\n", method, err)
	}
}

func (r *HubMemoryRouter) mapError(method string, err error) *contracthub.ProtocolError {
	if err == nil {
		return nil
	}
	var protoErr *contracthub.ProtocolError
	if errors.As(err, &protoErr) && protoErr != nil {
		return protoErr
	}
	if code := pointer.JurisdictionCodeOf(err); code != "" {
		return &contracthub.ProtocolError{
			Code:    code,
			Message: err.Error(),
			Remedy:  "检查 store/dot 指针所有权与分享授权；未管辖 Worker 禁止向该 Dot 投递记忆增量",
		}
	}
	if errors.Is(err, ErrMemorydUnavailable) {
		return contracthub.NewProtocolError(
			contracthub.ErrCodeHostUnreachable,
			err.Error(),
		).WithRemedy("seelex-memoryd 不可达或已崩溃，sessiond 主会话链路不受影响；稍后重试将自动拉起")
	}
	return &contracthub.ProtocolError{
		Code:    "BAD_FRAME",
		Message: fmt.Sprintf("%s 失败: %v", method, err),
		Remedy:  "检查请求参数或 seelex-memoryd 状态",
	}
}

func badMemoryParamsError(method string, err error) *contracthub.ProtocolError {
	return &contracthub.ProtocolError{
		Code:    "BAD_FRAME",
		Message: fmt.Sprintf("%s 参数无法解析: %v", method, err),
		Remedy:  "按 contract/hub/memory.go 契约传入合法 JSON 参数",
	}
}

func hasOwnershipGrant(grants []string, target string) bool {
	for _, g := range grants {
		if strings.TrimSpace(g) == target {
			return true
		}
	}
	return false
}

func sortedSetKeys(set map[string]struct{}) []string {
	if len(set) == 0 {
		return nil
	}
	out := make([]string, 0, len(set))
	for k := range set {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// MemorydSupervisorOptions 配置 seelex-memoryd 的轻量惰性拉起监督器。
type MemorydSupervisorOptions struct {
	Binary       string
	DataRoot     string
	Addr         string
	DialTimeout  time.Duration
	CallTimeout  time.Duration
	Out          io.Writer
	StartProcess func(ctx context.Context, addr string) (io.Closer, error)
}

// MemorydSupervisor 管理 seelex-memoryd 的惰性拉起与崩溃后重建。
type MemorydSupervisor struct {
	opts MemorydSupervisorOptions

	mu      sync.Mutex
	addr    string
	running bool
	proc    io.Closer
}

// NewMemorydSupervisor 构造惰性拉起监督器（此时不启动任何子进程）。
func NewMemorydSupervisor(opts MemorydSupervisorOptions) *MemorydSupervisor {
	if opts.DialTimeout <= 0 {
		opts.DialTimeout = defaultMemorydDialTimeout
	}
	if opts.CallTimeout <= 0 {
		opts.CallTimeout = defaultMemorydCallTimeout
	}
	return &MemorydSupervisor{
		opts: opts,
		addr: strings.TrimSpace(opts.Addr),
	}
}

// EnsureStarted 在首次调用或崩溃后惰性拉起 seelex-memoryd，并返回可拨号地址。
func (s *MemorydSupervisor) EnsureStarted(ctx context.Context) (string, error) {
	if s == nil {
		return "", fmt.Errorf("%w: supervisor is nil", ErrMemorydUnavailable)
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.running && s.addr != "" {
		return s.addr, nil
	}
	// 如果仅配置了外部已监听地址且未提供启动钩子/二进制，直接复用该地址。
	if s.addr != "" && s.opts.StartProcess == nil && strings.TrimSpace(s.opts.Binary) == "" {
		s.running = true
		return s.addr, nil
	}

	targetAddr := s.addr
	if targetAddr == "" {
		picked, err := reserveLoopbackAddr()
		if err != nil {
			return "", fmt.Errorf("%w: reserve loopback addr: %v", ErrMemorydUnavailable, err)
		}
		targetAddr = picked
	}

	if s.opts.StartProcess != nil {
		proc, err := s.opts.StartProcess(ctx, targetAddr)
		if err != nil {
			return "", fmt.Errorf("%w: start memoryd hook: %v", ErrMemorydUnavailable, err)
		}
		if err := waitMemorydReady(ctx, targetAddr, s.opts.DialTimeout, nil); err != nil {
			_ = proc.Close()
			return "", fmt.Errorf("%w: wait memoryd ready on %s: %v", ErrMemorydUnavailable, targetAddr, err)
		}
		s.proc = proc
		s.addr = targetAddr
		s.running = true
		return s.addr, nil
	}

	binary, err := resolveMemorydBinary(s.opts.Binary)
	if err != nil {
		return "", fmt.Errorf("%w: %v", ErrMemorydUnavailable, err)
	}
	args := []string{"-addr", targetAddr}
	if strings.TrimSpace(s.opts.DataRoot) != "" {
		args = append(args, "-data-root", strings.TrimSpace(s.opts.DataRoot))
	}
	cmd := exec.Command(binary, args...)
	winhide.Apply(cmd)
	if s.opts.Out != nil {
		cmd.Stdout = s.opts.Out
		cmd.Stderr = s.opts.Out
	}
	if err := cmd.Start(); err != nil {
		return "", fmt.Errorf("%w: launch %s: %v", ErrMemorydUnavailable, binary, err)
	}
	done := make(chan struct{})
	go func() {
		_ = cmd.Wait()
		close(done)
		s.mu.Lock()
		if s.proc != nil {
			s.running = false
		}
		s.mu.Unlock()
	}()
	proc := &supervisedCmd{cmd: cmd, done: done}
	if err := waitMemorydReady(ctx, targetAddr, s.opts.DialTimeout, done); err != nil {
		_ = proc.Close()
		return "", fmt.Errorf("%w: wait memoryd ready on %s: %v", ErrMemorydUnavailable, targetAddr, err)
	}
	s.proc = proc
	s.addr = targetAddr
	s.running = true
	return s.addr, nil
}

// waitMemorydReady 轮询目标 TCP 地址直到就绪、进程提前退出或超时，
// 避免首次 RPC 与 seelex-memoryd 异步启动监听产生竞态拒绝连接。
func waitMemorydReady(ctx context.Context, addr string, timeout time.Duration, exited <-chan struct{}) error {
	if timeout <= 0 {
		timeout = defaultMemorydDialTimeout
	}
	deadline := time.Now().Add(timeout)
	if ctxDeadline, ok := ctx.Deadline(); ok && ctxDeadline.Before(deadline) {
		deadline = ctxDeadline
	}
	for {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		select {
		case <-exited:
			return errors.New("process exited before listening")
		default:
		}
		remaining := time.Until(deadline)
		if remaining <= 0 {
			return fmt.Errorf("timed out after %v", timeout)
		}
		probeTimeout := 100 * time.Millisecond
		if remaining < probeTimeout {
			probeTimeout = remaining
		}
		conn, err := net.DialTimeout("tcp", addr, probeTimeout)
		if err == nil {
			_ = conn.Close()
			return nil
		}
		sleep := 25 * time.Millisecond
		if rem := time.Until(deadline); rem < sleep {
			sleep = rem
		}
		if sleep <= 0 {
			return fmt.Errorf("timed out after %v: %v", timeout, err)
		}
		timer := time.NewTimer(sleep)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-exited:
			timer.Stop()
			return errors.New("process exited before listening")
		case <-timer.C:
		}
	}
}

// MarkUnhealthy 在检测到传输故障/崩溃时标记当前实例失效，便于下次请求惰性重启。
func (s *MemorydSupervisor) MarkUnhealthy() {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.running = false
	if s.proc != nil {
		_ = s.proc.Close()
		s.proc = nil
	}
}

// Close 停止受监管进程（幂等）。
func (s *MemorydSupervisor) Close() error {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	proc := s.proc
	s.proc = nil
	s.running = false
	s.mu.Unlock()
	if proc != nil {
		return proc.Close()
	}
	return nil
}

type supervisedCmd struct {
	cmd  *exec.Cmd
	done <-chan struct{}
}

func (c *supervisedCmd) Close() error {
	if c == nil || c.cmd == nil || c.cmd.Process == nil {
		return nil
	}
	_ = c.cmd.Process.Kill()
	select {
	case <-c.done:
	case <-time.After(2 * time.Second):
	}
	return nil
}

func reserveLoopbackAddr() (string, error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return "", err
	}
	addr := ln.Addr().String()
	_ = ln.Close()
	return addr, nil
}

func resolveMemorydBinary(explicit string) (string, error) {
	if candidate := strings.TrimSpace(explicit); candidate != "" {
		if _, err := os.Stat(candidate); err != nil {
			return "", fmt.Errorf("memoryd binary %q: %w", candidate, err)
		}
		return candidate, nil
	}
	if fromEnv := strings.TrimSpace(os.Getenv(envMemorydBinary)); fromEnv != "" {
		if _, err := os.Stat(fromEnv); err != nil {
			return "", fmt.Errorf("%s=%q: %w", envMemorydBinary, fromEnv, err)
		}
		return fromEnv, nil
	}
	if exe, err := os.Executable(); err == nil {
		sibling := filepath.Join(filepath.Dir(exe), memorydBinaryName+startup.ExeSuffix())
		if _, statErr := os.Stat(sibling); statErr == nil {
			return sibling, nil
		}
	}
	if path, err := exec.LookPath(memorydBinaryName + startup.ExeSuffix()); err == nil {
		return path, nil
	}
	return "", fmt.Errorf("cannot locate %s (set %s or HubOptions.MemorydBinary)", memorydBinaryName, envMemorydBinary)
}

// MemorydRPCClient 是基于 contract/hub.Frame JSONL 线协议的 seelex-memoryd RPC 客户端。
type MemorydRPCClient struct {
	supervisor *MemorydSupervisor
	out        io.Writer
	seq        atomic.Uint64
}

var _ MemoryBackend = (*MemorydRPCClient)(nil)

// NewMemorydRPCClient 构造基于惰性监督器的 memoryd RPC 客户端。
func NewMemorydRPCClient(supervisor *MemorydSupervisor, out io.Writer) *MemorydRPCClient {
	return &MemorydRPCClient{supervisor: supervisor, out: out}
}

func (c *MemorydRPCClient) Enqueue(ctx context.Context, req contracthub.MemoryEnqueueRequest) (contracthub.MemoryEnqueueResponse, error) {
	var resp contracthub.MemoryEnqueueResponse
	err := c.call(ctx, contracthub.MethodMemoryEnqueue, req, &resp)
	return resp, err
}

func (c *MemorydRPCClient) Status(ctx context.Context, req contracthub.MemoryStatusRequest) (contracthub.MemoryStatusResponse, error) {
	var resp contracthub.MemoryStatusResponse
	err := c.call(ctx, contracthub.MethodMemoryStatus, req, &resp)
	return resp, err
}

func (c *MemorydRPCClient) Rollback(ctx context.Context, req contracthub.MemoryRollbackRequest) (contracthub.MemoryRollbackResponse, error) {
	var resp contracthub.MemoryRollbackResponse
	err := c.call(ctx, contracthub.MethodMemoryRollback, req, &resp)
	return resp, err
}

func (c *MemorydRPCClient) Pause(ctx context.Context, req contracthub.MemoryPauseRequest) (contracthub.MemoryPauseResponse, error) {
	var resp contracthub.MemoryPauseResponse
	err := c.call(ctx, contracthub.MethodMemoryPause, req, &resp)
	return resp, err
}

func (c *MemorydRPCClient) Resume(ctx context.Context, req contracthub.MemoryPauseRequest) (contracthub.MemoryPauseResponse, error) {
	var resp contracthub.MemoryPauseResponse
	err := c.call(ctx, contracthub.MethodMemoryResume, req, &resp)
	return resp, err
}

func (c *MemorydRPCClient) call(ctx context.Context, method string, req any, out any) error {
	if c == nil || c.supervisor == nil {
		return fmt.Errorf("%w: client not configured", ErrMemorydUnavailable)
	}
	addr, err := c.supervisor.EnsureStarted(ctx)
	if err != nil {
		return err
	}
	dialTimeout := c.supervisor.opts.DialTimeout
	if dialTimeout <= 0 {
		dialTimeout = defaultMemorydDialTimeout
	}
	callTimeout := c.supervisor.opts.CallTimeout
	if callTimeout <= 0 {
		callTimeout = defaultMemorydCallTimeout
	}
	dialer := &net.Dialer{Timeout: dialTimeout}
	conn, err := dialer.DialContext(ctx, "tcp", addr)
	if err != nil {
		c.supervisor.MarkUnhealthy()
		return fmt.Errorf("%w: dial %s: %v", ErrMemorydUnavailable, addr, err)
	}
	defer conn.Close()

	deadline := time.Now().Add(callTimeout)
	if ctxDeadline, ok := ctx.Deadline(); ok && ctxDeadline.Before(deadline) {
		deadline = ctxDeadline
	}
	_ = conn.SetDeadline(deadline)

	id := fmt.Sprintf("mem-%d", c.seq.Add(1))
	frame, err := contracthub.NewRequestFrame(id, method, req)
	if err != nil {
		return err
	}
	writer := contracthub.NewFrameWriter(conn)
	if err := writer.WriteFrame(frame); err != nil {
		c.supervisor.MarkUnhealthy()
		return fmt.Errorf("%w: write %s: %v", ErrMemorydUnavailable, method, err)
	}
	reader := contracthub.NewFrameReader(conn)
	reply, err := reader.ReadFrame()
	if err != nil {
		c.supervisor.MarkUnhealthy()
		return fmt.Errorf("%w: read %s: %v", ErrMemorydUnavailable, method, err)
	}
	if reply.Error != nil {
		return reply.Error
	}
	if out != nil {
		if err := reply.DecodeResult(out); err != nil {
			return fmt.Errorf("hub: decode %s result: %w", method, err)
		}
	}
	return nil
}
