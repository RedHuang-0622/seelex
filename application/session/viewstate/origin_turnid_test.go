package view_state

import (
	"testing"

	session "github.com/RedHuang-0622/seelex/application/session/state"
	"github.com/RedHuang-0622/seelex/contract"
	"github.com/RedHuang-0622/seelex/contract/dto"
	protocol "github.com/RedHuang-0622/seelex/contract/protocol"
	"github.com/RedHuang-0622/seelex/kernel/state"
)

// TestAppendMessageCarriesOriginTurnID 是 2026-11-14 QA run3 M2 残留
// （loading 期用户输入瞬态双渲染）根因链的红测（内存视图半边）：
//
// contract/protocol/message.go 把 Message.TurnID 定为前端清理
// turn:<turn_id>:user 临时行的**单一身份源**——事件载荷带它，但视图投影
// （MessageOrigin → 可见行）漏了这一格。快照权威行因此认不出"自己就是
// 本轮那一行"，前端 overlay 补出第二条同文临时行。
//
// 判据：origin.TurnID 必须随行复制进可见消息（与 ClientMsgIDs 同一纪律：
// "提交身份随可见消息走，不能在视图投影时丢失"——TurnID 是同一族身份，
// 同一条纪律）。
func TestAppendMessageCarriesOriginTurnID(t *testing.T) {
	units := session.NewDomain()
	defer units.Close()
	core := state.New(contract.Dependencies{})
	core.Snapshot = protocol.Snapshot{
		ProtocolVersion: protocol.ProtocolVersion,
		Session:         protocol.SessionState{ID: "session-turnid"},
	}
	unit, unitErr := session.NewSessionUnit("session-turnid")
	if unitErr != nil {
		t.Fatalf("NewSessionUnit: %v", unitErr)
	}
	units.Register(unit)
	coordinator := NewCoordinator(Deps{Core: core, Units: units, Limits: func() dto.ViewLimits {
		return dto.ViewLimits{HistoryWindow: 50}
	}})

	row := coordinator.AppendMessageWithOriginLockedFor("session-turnid", "user", "帮我看一下这段日志", nil, protocol.MessageOrigin{
		ID:           "message-2",
		ClientMsgIDs: []string{"submit-1"},
		TurnID:       "chat-1794629782954158000-2",
	})
	if row == nil {
		t.Fatal("append 返回 nil")
	}
	if row.TurnID != "chat-1794629782954158000-2" {
		t.Fatalf("可见行 TurnID = %q, want origin.TurnID 随行复制；完整行=%#v", row.TurnID, row)
	}
}

// 旧 origin（无 TurnID）：可见行 TurnID 缺席，前端退回既有识别链。
func TestAppendMessageTurnIDAbsentForLegacyOrigin(t *testing.T) {
	units := session.NewDomain()
	defer units.Close()
	core := state.New(contract.Dependencies{})
	core.Snapshot = protocol.Snapshot{
		ProtocolVersion: protocol.ProtocolVersion,
		Session:         protocol.SessionState{ID: "session-legacy"},
	}
	unit, unitErr := session.NewSessionUnit("session-legacy")
	if unitErr != nil {
		t.Fatalf("NewSessionUnit: %v", unitErr)
	}
	units.Register(unit)
	coordinator := NewCoordinator(Deps{Core: core, Units: units, Limits: func() dto.ViewLimits {
		return dto.ViewLimits{HistoryWindow: 50}
	}})

	row := coordinator.AppendMessageWithOriginLockedFor("session-legacy", "user", "legacy", nil, protocol.MessageOrigin{})
	if row == nil {
		t.Fatal("append 返回 nil")
	}
	if row.TurnID != "" {
		t.Fatalf("旧 origin 行 TurnID 应为空，实际 %q", row.TurnID)
	}
}
