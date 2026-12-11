package hubapp

import (
	"context"
	"strings"
	"time"

	apphub "github.com/RedHuang-0622/seelex/application/hub"
	"github.com/RedHuang-0622/seelex/contract/dto"
	storedot "github.com/RedHuang-0622/seelex/store/dot"
	"github.com/RedHuang-0622/seelex/store/pointer"
)

// hub_dot_sessions.go —— Dot 任务会话指针与管辖权的板侧端口实现（v29，
// docs/arch/dots-storage-jurisdiction.md §1.3 / §2.4）。
//
// 判据唯一性：所有越权判定全部委托给指针核 store/pointer.AuthorizePointerOp，
// 不在本文件复制第二份权限判断分支；越权返回 *pointer.JurisdictionError（结构满足
// apphub.DotJurisdictionRefusal），绝不产生审批卡。落盘仍走 store/dot.PointerStore。

type hubDotSessionPointers struct {
	store    *storedot.PointerStore
	dataRoot string
}

// newHubDotSessionPointers 装配数据根级 Dot 指针仓储端口。
func newHubDotSessionPointers(dataRoot string) apphub.DotSessionPointers {
	return &hubDotSessionPointers{
		store:    storedot.NewPointerStore(),
		dataRoot: dataRoot,
	}
}

func pointerViewOf(ptr pointer.Pointer, viewerDotID string) dto.DotPointerView {
	role := ""
	viewer := strings.TrimSpace(viewerDotID)
	if viewer != "" {
		if ptr.Owner == viewer {
			role = "owner"
		} else if len(ptr.Grants[viewer]) > 0 {
			role = "guest"
		}
	}
	var grants map[string][]string
	if len(ptr.Grants) > 0 {
		grants = make(map[string][]string, len(ptr.Grants))
		for guest, ops := range ptr.Grants {
			copied := make([]string, len(ops))
			copy(copied, ops)
			grants[guest] = copied
		}
	}
	view := dto.DotPointerView{
		ID:          ptr.ID,
		SessionID:   ptr.SessionID,
		WorkspaceID: ptr.WorkspaceID,
		Owner:       ptr.Owner,
		Grants:      grants,
		State:       ptr.State,
		Role:        role,
	}
	if !ptr.CreatedAt.IsZero() {
		view.CreatedAt = ptr.CreatedAt.UTC().Format(time.RFC3339Nano)
	}
	if !ptr.UpdatedAt.IsZero() {
		view.UpdatedAt = ptr.UpdatedAt.UTC().Format(time.RFC3339Nano)
	}
	return view
}

func (p *hubDotSessionPointers) Register(_ context.Context, dotID, sessionID, workspaceID string) (dto.DotPointerView, error) {
	ptr, _, err := p.store.Register(p.dataRoot, sessionID, workspaceID, dotID)
	if err != nil {
		return dto.DotPointerView{}, err
	}
	return pointerViewOf(ptr, dotID), nil
}

func (p *hubDotSessionPointers) List(_ context.Context, dotID string) ([]dto.DotPointerView, error) {
	pointers, err := p.store.ListForDot(p.dataRoot, dotID)
	if err != nil {
		return nil, err
	}
	views := make([]dto.DotPointerView, 0, len(pointers))
	for _, ptr := range pointers {
		views = append(views, pointerViewOf(ptr, dotID))
	}
	return views, nil
}

func (p *hubDotSessionPointers) Authorize(_ context.Context, dotID, sessionID, op string) (dto.DotPointerView, error) {
	ptr, ok, err := p.store.FindBySession(p.dataRoot, sessionID)
	if err != nil {
		return dto.DotPointerView{}, err
	}
	var ref *pointer.Pointer
	if ok {
		ref = &ptr
	}
	if err := pointer.AuthorizePointerOp(dotID, ref, op); err != nil {
		return dto.DotPointerView{}, err
	}
	return pointerViewOf(ptr, dotID), nil
}

func (p *hubDotSessionPointers) End(_ context.Context, dotID, sessionID string) (dto.DotPointerView, error) {
	ptr, err := p.store.End(p.dataRoot, dotID, sessionID)
	if err != nil {
		return dto.DotPointerView{}, err
	}
	return pointerViewOf(ptr, dotID), nil
}

func (p *hubDotSessionPointers) Share(_ context.Context, dotID, sessionID, guestDotID string, grants []string) (dto.DotPointerView, error) {
	ptr, err := p.store.Share(p.dataRoot, dotID, sessionID, guestDotID, grants)
	if err != nil {
		return dto.DotPointerView{}, err
	}
	return pointerViewOf(ptr, dotID), nil
}

func (p *hubDotSessionPointers) Revoke(_ context.Context, dotID, sessionID, guestDotID string) (dto.DotPointerView, error) {
	ptr, err := p.store.Revoke(p.dataRoot, dotID, sessionID, guestDotID)
	if err != nil {
		return dto.DotPointerView{}, err
	}
	return pointerViewOf(ptr, dotID), nil
}

func (p *hubDotSessionPointers) MarkSessionGone(_ context.Context, sessionID string) (bool, error) {
	_, changed, err := p.store.MarkSessionGone(p.dataRoot, sessionID)
	return changed, err
}

func (p *hubDotSessionPointers) OrphanByOwner(_ context.Context, ownerDotID string) (int, error) {
	return p.store.OrphanByOwner(p.dataRoot, ownerDotID)
}

var _ apphub.DotSessionPointers = (*hubDotSessionPointers)(nil)
