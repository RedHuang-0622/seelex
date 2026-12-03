package tui

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/RedHuang-0622/seelex/driver/port"
)

type emptyCatalogStub struct{}

func (emptyCatalogStub) ListSessions(context.Context) ([]port.SessionSummary, error) {
	return nil, nil
}

type lifecycleStub struct {
	port.SessionLifecycle
	created   []port.CreateSessionRequest
	resumed   []string
	createID  string
	createErr error
}

func (s *lifecycleStub) CreateSession(_ context.Context, request port.CreateSessionRequest) (port.CreateSessionReceipt, error) {
	s.created = append(s.created, request)
	if s.createErr != nil {
		return port.CreateSessionReceipt{}, s.createErr
	}
	id := s.createID
	if id == "" {
		id = "s-generated"
	}
	return port.CreateSessionReceipt{
		Session: port.SessionSummary{SessionID: id},
		Created: true,
	}, nil
}

func (s *lifecycleStub) ResumeSession(_ context.Context, sessionID string) (port.ResumeSessionReceipt, error) {
	s.resumed = append(s.resumed, sessionID)
	return port.ResumeSessionReceipt{SessionID: sessionID, State: "live"}, nil
}

// 空板不是错误：TUI 自己建第一条会话，否则首次启动连一条输入都发不出去。
func TestEnterSessionBootstrapsFirstSessionOnEmptyBoard(t *testing.T) {
	lifecycle := &lifecycleStub{createID: "s-first"}
	client := NewDriverClient(DriverPortSet{
		Catalog:   emptyCatalogStub{},
		Lifecycle: lifecycle,
	}, DriverOptions{})

	got, err := client.enterSession(context.Background())
	if err != nil {
		t.Fatalf("enterSession: %v", err)
	}
	if got != "s-first" {
		t.Fatalf("session = %q, want s-first", got)
	}
	if len(lifecycle.created) != 1 {
		t.Fatalf("session.create calls = %d", len(lifecycle.created))
	}
	if len(lifecycle.resumed) != 1 || lifecycle.resumed[0] != "s-first" {
		t.Fatalf("new session must be woken before use: %v", lifecycle.resumed)
	}
	if client.view.SessionID() != "s-first" {
		t.Fatalf("view not selected: %q", client.view.SessionID())
	}

	// 第二次进会话应直接用已选中的 ID，不再建会话。
	if _, err := client.enterSession(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(lifecycle.created) != 1 {
		t.Fatalf("second enter created another session: %d", len(lifecycle.created))
	}
}

// 没装配 Lifecycle 时给出可执行的原因，而不是含糊的"没有会话"。
func TestEnterSessionEmptyBoardWithoutLifecycleExplainsWhy(t *testing.T) {
	client := NewDriverClient(DriverPortSet{Catalog: emptyCatalogStub{}}, DriverOptions{})
	_, err := client.enterSession(context.Background())
	if err == nil {
		t.Fatal("expected an error")
	}
	if !strings.Contains(err.Error(), "session.create") {
		t.Fatalf("error should name the missing port: %v", err)
	}
}

// create 失败要把底层错误带出来，且不把视图切到不存在的会话上。
func TestEnterSessionCreateFailureIsReported(t *testing.T) {
	lifecycle := &lifecycleStub{createErr: errors.New("board down")}
	client := NewDriverClient(DriverPortSet{
		Catalog:   emptyCatalogStub{},
		Lifecycle: lifecycle,
	}, DriverOptions{})

	if _, err := client.enterSession(context.Background()); err == nil {
		t.Fatal("expected create failure")
	} else if !strings.Contains(err.Error(), "board down") {
		t.Fatalf("underlying error lost: %v", err)
	}
	if client.view.SessionID() != "" {
		t.Fatalf("view must stay empty, got %q", client.view.SessionID())
	}
}
