package assembly

import (
	"context"
	"errors"
	"log"

	applicationadmin "github.com/RedHuang-0622/seelex/application/admin"
	view_state "github.com/RedHuang-0622/seelex/application/session/viewstate"
	"github.com/RedHuang-0622/seelex/contract/dto"
	model "github.com/RedHuang-0622/seelex/contract/protocol"
	protocol "github.com/RedHuang-0622/seelex/contract/protocol"
)

type serviceRuntimeProjectionPort struct {
	service *Service
}

func (port serviceRuntimeProjectionPort) CollectProjection(ctx context.Context) view_state.RuntimeStateProjection {
	return port.service.components.view.CollectRuntimeProjection(ctx)
}

func (port serviceRuntimeProjectionPort) LockView() {
	port.service.ViewMu.Lock()
}

func (port serviceRuntimeProjectionPort) ApplyRuntimeProjectionLocked(projection view_state.RuntimeStateProjection) {
	port.service.components.view.ApplyRuntimeProjectionLocked(projection)
}

func (port serviceRuntimeProjectionPort) BumpLocked() uint64 {
	return port.service.components.view.BumpLocked()
}

func (port serviceRuntimeProjectionPort) UnlockView() {
	port.service.ViewMu.Unlock()
}

func (port serviceRuntimeProjectionPort) CurrentViewSessionID() string {
	return port.service.currentViewSessionID()
}

func (port serviceRuntimeProjectionPort) RuntimeSnapshot() model.RuntimeState {
	_, runtime := viewRuntime(port.service.components.frontendSnapshot)
	return runtime
}

func (port serviceRuntimeProjectionPort) PublishRuntimeChanged(revision uint64, sessionID string, runtime model.RuntimeState) {
	port.service.publishSessionEvent(EventRuntimeChanged, revision, "", sessionID, runtime)
}

func (port serviceRuntimeProjectionPort) PublishTaskDeltas() {
	port.service.components.workTableRuntime.PublishTaskDeltas()
}

// publishRuntimeProjections copies application-owned state under the view lock
// and publishes immutable values after unlocking.
func (service *Service) publishRuntimeProjections() {
	service.ViewMu.RLock()
	var goalGovernance *dto.GoalGovernanceView
	if service.components.goal != nil {
		goalGovernance = service.components.goal.GoalGovernanceViewFor(service.Core.Snapshot.Session.ID)
	}
	projection := applicationadmin.RuntimeVisibility(service.components.tasks.GoalSkillActive(), goalGovernance)
	service.ViewMu.RUnlock()
	if service.Deps.Runtime != nil {
		service.Deps.Runtime.SetRuntimeVisibilityProjection(projection)
	}
}

func PublishInitialRuntimeProjections(service *Service) { service.publishRuntimeProjections() }

func viewSnapshot(application *view_state.SnapshotApplication) protocol.Snapshot {
	snapshot, err := application.Snapshot()
	if err != nil {
		log.Printf("assembly: 视图快照不可用，零值兜底：%v", err)
	}
	return snapshot
}

// viewRuntime 读取 live 事件发布需要的 revision 与 runtime 只读投影，避免
// 为发布一条事件构建整份前端快照（含会话正文深拷贝与注释/看板阶段）。
func viewRuntime(application *view_state.SnapshotApplication) (uint64, model.RuntimeState) {
	revision, runtime, err := application.RuntimeView()
	if err != nil {
		log.Printf("assembly: 视图快照不可用，零值兜底：%v", err)
		return 0, model.RuntimeState{}
	}
	return revision, runtime
}

func FrontendSnapshot(service *Service) (protocol.Snapshot, error) {
	if service == nil || service.components.frontendSnapshot == nil {
		return protocol.Snapshot{}, errors.New("assembly: frontend snapshot is not assembled")
	}
	return service.components.frontendSnapshot.Snapshot()
}
