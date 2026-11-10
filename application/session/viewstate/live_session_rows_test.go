package view_state

import (
	"testing"

	session "github.com/RedHuang-0622/seelex/application/session/state"
	"github.com/RedHuang-0622/seelex/contract"
	"github.com/RedHuang-0622/seelex/kernel/state"
	"github.com/RedHuang-0622/seelex/middle/protocol/model"
)

// 活体补行不得把子代理会话补进左侧列表（2026-10-30 用户口径）。
//
// 症状（现场）：`team_dispatch` 派出活之后，左侧会话列表**立刻**多出一条
// `...-wi-i1` 的条目，点进去又读不到正文。来路就是这里——补行本是给"首轮在跑、
// 还没落盘"的**用户会话**用的（见 TestRunningSessionVisibleInDirectory 那条口径），
// 而子代理会话同样跑在本进程、状态同样是 running，于是被一视同仁地补了一行。
//
// 反向判据一起钉：根会话（这里是主会话）必须照旧补行——否则"新建会话要等回合
// 收尾才出现在列表里"的老问题会回来。
func TestWithLiveSessionRowsSkipsDerivedSubagentSessions(t *testing.T) {
	domain := session.NewDomain()
	defer domain.Close()

	const mainID = "seelex-1793372056559500700-4"
	const subagentID = mainID + "-panel-probe-probe-wi-i1"
	const scheduledID = "sched_1793319600054631700_1"

	for _, id := range []string{mainID, subagentID, scheduledID} {
		unit, err := session.NewSessionUnit(id)
		if err != nil {
			t.Fatalf("NewSessionUnit(%q): %v", id, err)
		}
		unit.SetChatState(model.ChatState{Running: true, RequestID: "req-" + id}, nil)
		domain.Register(unit)
	}

	coordinator := NewCoordinator(Deps{Core: state.New(contract.Dependencies{}), Units: domain})
	rows := coordinator.WithLiveSessionRowsLocked(nil)

	listed := map[string]bool{}
	for _, row := range rows {
		listed[row.ID] = true
	}
	if listed[subagentID] {
		t.Fatalf("子代理会话被补进目录行：%+v（派活后左栏会多一条读不出正文的条目）", rows)
	}
	for _, want := range []string{mainID, scheduledID} {
		if !listed[want] {
			t.Fatalf("根会话 %q 没有补行：%+v（这会让「新建会话等落盘才出现」的老问题回来）", want, rows)
		}
	}
}

func TestWithLiveSessionRowsIncludesMaterializedFirstRequestBeforeCommit(t *testing.T) {
	const titledID = "seelex-first-request-title"
	const untitledID = "seelex-idle-no-title"
	domain := session.NewDomain()
	defer domain.Close()

	for _, id := range []string{titledID, untitledID} {
		unit, err := session.NewSessionUnit(id)
		if err != nil {
			t.Fatalf("NewSessionUnit(%q): %v", id, err)
		}
		if id == titledID {
			unit.SetResident(true)
		}
		domain.Register(unit)
	}

	coordinator := NewCoordinator(Deps{
		Core:  state.New(contract.Dependencies{}),
		Units: domain,
		TitleForSession: func(sessionID string) string {
			if sessionID == titledID {
				return "第一条消息立即生成标题"
			}
			return ""
		},
	})
	rows := coordinator.WithLiveSessionRowsLocked(nil)

	if len(rows) != 1 || rows[0].ID != titledID || rows[0].Name != "第一条消息立即生成标题" {
		t.Fatalf("live rows = %+v, want only the titled materialized session", rows)
	}
}

func TestEnrichDirectoryRowsFillsMissingNameFromTitleTable(t *testing.T) {
	const sessionID = "s-existing-title"
	domain := session.NewDomain()
	defer domain.Close()
	unit, err := session.NewSessionUnit(sessionID)
	if err != nil {
		t.Fatalf("NewSessionUnit: %v", err)
	}
	domain.Register(unit)

	coordinator := NewCoordinator(Deps{
		Core:  state.New(contract.Dependencies{}),
		Units: domain,
		TitleForSession: func(id string) string {
			if id == sessionID {
				return "Previous session title"
			}
			return ""
		},
	})
	rows := coordinator.EnrichDirectoryRowsLocked([]model.SessionInfo{
		{ID: sessionID},
		{ID: "s-explicit-name", Name: "Keep this title"},
	})

	if rows[0].Name != "Previous session title" {
		t.Fatalf("missing directory name = %q, want title-table fallback", rows[0].Name)
	}
	if rows[1].Name != "Keep this title" {
		t.Fatalf("explicit directory name was overwritten: %q", rows[1].Name)
	}
}
