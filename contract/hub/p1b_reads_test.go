package hub_test

import (
	"reflect"
	"strings"
	"testing"

	"github.com/RedHuang-0622/seelex/contract/dto"
	hub "github.com/RedHuang-0622/seelex/contract/hub"
	protocol "github.com/RedHuang-0622/seelex/contract/protocol"
)

func TestWorkspaceReadValidationCoversEveryOp(t *testing.T) {
	for _, op := range []string{
		hub.WorkspaceReadOpEnvs,
		hub.WorkspaceReadOpTree,
		hub.WorkspaceReadOpFile,
		hub.WorkspaceReadOpDiff,
		hub.WorkspaceReadOpGitLog,
		hub.WorkspaceReadOpRepos,
		hub.WorkspaceReadOpChanges,
		hub.WorkspaceReadOpCommit,
		hub.WorkspaceReadOpCatalog,
	} {
		t.Run(op, func(t *testing.T) {
			params := hub.WorkspaceReadParams{
				SessionID: "s-1",
				Op:        op,
				ProjectID: "p-1",
				RelPath:   "README.md",
				Repo:      ".",
				Hash:      "abc",
				Diff:      dto.WorkspaceDiffQuery{Targets: []dto.WorkspaceDiffTarget{{Path: "README.md"}}},
			}
			if err := params.Validate(); err != nil {
				t.Fatalf("Validate(%q) = %v", op, err)
			}
		})
	}
	if err := (hub.WorkspaceReadParams{SessionID: "s-1", Op: "unknown"}).Validate(); err == nil {
		t.Fatal("unknown workspace.read op was accepted")
	}
	if err := (hub.WorkspaceReadParams{Op: hub.WorkspaceReadOpEnvs}).Validate(); err == nil {
		t.Fatal("workspace.read without session_id was accepted")
	}
}

func TestAccountWireShapesCarryNoCredentialField(t *testing.T) {
	info := reflect.TypeOf(protocol.AccountInfo{})
	for index := 0; index < info.NumField(); index++ {
		name := strings.ToLower(info.Field(index).Name)
		if name == "apikey" || name == "token" || name == "password" || name == "secret" {
			t.Fatalf("AccountInfo exposes credential field %q", info.Field(index).Name)
		}
	}
	if _, exists := info.FieldByName("APIKey"); exists {
		t.Fatal("AccountInfo.APIKey exists; credentials must never cross the host boundary")
	}
	if _, exists := info.FieldByName("APIKeySet"); !exists {
		t.Fatal("AccountInfo.APIKeySet missing; callers cannot distinguish configured from absent")
	}
}

func TestAccountAndWorkspaceRouteValidation(t *testing.T) {
	if err := (hub.AccountRouteParams{SessionID: "s-1"}).Validate(); err != nil {
		t.Fatal(err)
	}
	if err := (hub.AccountRouteParams{}).Validate(); err == nil {
		t.Fatal("account route without session_id was accepted")
	}
	if err := (hub.AccountRefParams{SessionID: "s-1", Name: "agent-1"}).Validate(); err != nil {
		t.Fatal(err)
	}
	for _, params := range []hub.AccountRefParams{
		{Name: "agent-1"},
		{SessionID: "s-1"},
	} {
		if err := params.Validate(); err == nil {
			t.Fatalf("invalid account ref accepted: %+v", params)
		}
	}
}
