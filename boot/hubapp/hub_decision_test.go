package hubapp

import (
	"context"
	"testing"
	"time"

	apphub "github.com/RedHuang-0622/seelex/application/hub"
	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
	storedecision "github.com/RedHuang-0622/seelex/store/decision"
)

func TestOrphanLedgerListsDispositionsBySession(t *testing.T) {
	ledger := &orphanLedger{ledger: storedecision.NewLedger(t.TempDir())}
	card := contracthub.InteractionView{
		ID: "dec-1", Question: "continue?", Options: []contracthub.InteractionOption{
			{ID: "approve", Label: "yes"},
		},
	}
	const sessionID = "s-ledger-reader"
	if _, err := ledger.RecordOrphanDispose(context.Background(), apphub.OrphanDisposeRequest{
		SessionID: sessionID, DecisionID: "dec-1",
		Action: contracthub.OrphanActionVoid, Actor: "tester", Surface: "test",
		OpenedAt: time.Now().UTC(), OpenedSeq: 7, Interaction: &card, At: time.Now().UTC(),
	}); err != nil {
		t.Fatal(err)
	}
	dispositions, err := ledger.ListOrphanDispositions(context.Background(), sessionID)
	if err != nil {
		t.Fatal(err)
	}
	if len(dispositions) != 1 || dispositions[0].DecisionID != "approval-dec-1" ||
		dispositions[0].Action != contracthub.OrphanActionVoid {
		t.Fatalf("dispositions = %+v", dispositions)
	}
}
