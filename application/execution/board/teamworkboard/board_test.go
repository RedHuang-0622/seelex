package teamworkboard

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/RedHuang-0622/seelex/contract/dto"
)

func TestTeamworkBoardCarriesIndependentViewPayload(t *testing.T) {
	board := New("s-1")
	defer board.Close()
	view := &dto.TeamworkBoardView{TeamID: "team-1"}
	changed, applied, err := board.Apply(context.Background(), Fact{View: view})
	if err != nil || !applied || len(changed.Rows) != 0 {
		t.Fatalf("apply = %+v/%v/%v", changed, applied, err)
	}
	var decoded dto.TeamworkBoardView
	if err := json.Unmarshal(changed.Payload, &decoded); err != nil || decoded.TeamID != "team-1" {
		t.Fatalf("payload = %s err=%v", changed.Payload, err)
	}
}
