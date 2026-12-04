package sessiondapp

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/RedHuang-0622/seelex/contract/dto"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
	protocol "github.com/RedHuang-0622/seelex/contract/protocol"
)

type auditWorkspaceOwner struct{}

func (auditWorkspaceOwner) CreateWorkspaceAndBind(string, string, string) (protocol.WorkspaceInfo, error) {
	return protocol.WorkspaceInfo{ID: "ws-created", Name: "created"}, nil
}
func (auditWorkspaceOwner) BindWorkspace(string) error { return nil }
func (auditWorkspaceOwner) UnbindWorkspace() error     { return nil }
func (auditWorkspaceOwner) Tree(string, int) (dto.TreeListing, error) {
	return dto.TreeListing{}, nil
}
func (auditWorkspaceOwner) FileCount() (dto.TreeCount, error) { return dto.TreeCount{}, nil }
func (auditWorkspaceOwner) FileContent(string, int64) (dto.FileContent, error) {
	return dto.FileContent{}, nil
}
func (auditWorkspaceOwner) WriteFile(string, string) (dto.FileWriteResult, error) {
	return dto.FileWriteResult{}, nil
}

func TestWorkspaceAuditRunsAfterSuccessfulSessiondMutation(t *testing.T) {
	var emitted contracthub.HostEvent
	audit := func(_ context.Context, event contracthub.HostEvent) (uint64, error) {
		emitted = event
		return 42, nil
	}
	handler := workspaceWriteHandler(auditWorkspaceOwner{}, nil, audit)
	ctx := withInvocationActor(context.Background(), &contracthub.HostInvokeActor{
		DriverID: "gui-1", DriverKind: "gui",
	})
	raw, err := json.Marshal(contracthub.WorkspaceWriteParams{
		SessionID: "s-audit", Op: contracthub.WorkspaceWriteOpCreate,
		Name: "project", RootPath: `C:\work`,
	})
	if err != nil {
		t.Fatal(err)
	}
	value, err := handler(ctx, raw)
	if err != nil {
		t.Fatalf("workspace create: %v", err)
	}
	result := value.(contracthub.WorkspaceWriteResult)
	if result.WorkspaceID != "ws-created" || result.AuditSeq != 42 || result.AuditError != "" {
		t.Fatalf("result = %+v", result)
	}
	if emitted.Kind != "workspace.changed" || emitted.At.IsZero() {
		t.Fatalf("audit event = %+v", emitted)
	}
	var payload contracthub.WorkspaceAuditPayload
	if err := json.Unmarshal(emitted.Payload, &payload); err != nil {
		t.Fatalf("decode audit payload: %v", err)
	}
	if payload.SessionID != "s-audit" || payload.Op != contracthub.WorkspaceWriteOpCreate ||
		payload.DriverID != "gui-1" || payload.DriverKind != "gui" ||
		payload.WorkspaceID != "ws-created" {
		t.Fatalf("audit payload = %+v", payload)
	}
	if _, err := time.Parse(time.RFC3339Nano, payload.At); err != nil {
		t.Fatalf("audit timestamp = %q: %v", payload.At, err)
	}
}

func TestWorkspaceAuditFailureDoesNotTurnCommittedWriteIntoRetryableError(t *testing.T) {
	audit := func(context.Context, contracthub.HostEvent) (uint64, error) {
		return 7, context.DeadlineExceeded
	}
	handler := workspaceWriteHandler(auditWorkspaceOwner{}, nil, audit)
	raw, _ := json.Marshal(contracthub.WorkspaceWriteParams{
		SessionID: "s-audit-degraded", Op: contracthub.WorkspaceWriteOpCreate,
		Name: "project", RootPath: `C:\work`,
	})
	value, err := handler(context.Background(), raw)
	if err != nil {
		t.Fatalf("committed workspace write must remain successful: %v", err)
	}
	result := value.(contracthub.WorkspaceWriteResult)
	if result.WorkspaceID != "ws-created" || result.AuditSeq != 7 ||
		result.AuditError != context.DeadlineExceeded.Error() {
		t.Fatalf("result = %+v", result)
	}
}
