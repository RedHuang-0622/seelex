package execution

import (
	"github.com/RedHuang-0622/seelex/contract"
	"github.com/RedHuang-0622/seelex/contract/dto"
)

// BoardReader is the read-only live session projection consumed by WorkItem.
type BoardReader interface {
	SessionLiveFor(sessionID string) dto.TeammateSessionLiveView
	SessionLivePageFor(sessionID string, offset, limit int) dto.TeammateSessionLiveView
}

// boardReader 把宿主运行面适配成 BoardReader：宿主实现可选的窄端口时转发，
// 未装配时返回各自的空视图。
type boardReader struct{ source any }

// NewBoardReader 绑定宿主运行面（传 service.Deps.Runtime 这类接口值）。
func NewBoardReader(source any) BoardReader { return boardReader{source: source} }

func (reader boardReader) SessionLiveFor(sessionID string) dto.TeammateSessionLiveView {
	if projection, ok := reader.source.(contract.TeammateSessionProjection); ok {
		return projection.TeammateSessionLive(sessionID)
	}
	return dto.TeammateSessionLiveView{SessionID: sessionID}
}

func (reader boardReader) SessionLivePageFor(sessionID string, offset, limit int) dto.TeammateSessionLiveView {
	if projection, ok := reader.source.(contract.TeammateSessionProjection); ok {
		return projection.TeammateSessionLivePage(sessionID, offset, limit)
	}
	return dto.TeammateSessionLiveView{SessionID: sessionID, Offset: offset, Limit: limit}
}
